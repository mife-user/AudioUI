package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"audio-ui/internal/domain/valueobject"
)

var ErrWorkspaceScopeInvalid = errors.New("WORKSPACE_SCOPE_INVALID")

// RunGuard validates paths exactly as the agent process will interpret them
// from a topic tree cwd. Built-in reads may access only steps on chainPath,
// writes only the current node step, while Resolve intentionally retains the
// broader topic-tree boundary used by the cooperative Bash policy.
type RunGuard struct {
	tree           *Guard
	runtime        *Guard
	protectedRoots []string
	readRoots      []string
	readGuards     []*Guard
	writeRoot      string
	currentID      string
	chainPath      []string
}

func NewRunGuard(treeDir, currentNodeID string, chainPath []string, sharedRuntimeDir ...string) (*RunGuard, error) {
	if currentNodeID == "" || len(chainPath) == 0 {
		return nil, fmt.Errorf("%w: active node and chain path are required", ErrWorkspaceScopeInvalid)
	}
	if err := valueobject.ValidateID(currentNodeID); err != nil {
		return nil, fmt.Errorf("%w: current node: %v", ErrWorkspaceScopeInvalid, err)
	}
	if chainPath[len(chainPath)-1] != currentNodeID {
		return nil, fmt.Errorf("%w: chain path must end at current node", ErrWorkspaceScopeInvalid)
	}

	seen := make(map[string]struct{}, len(chainPath))
	for _, nodeID := range chainPath {
		if err := valueobject.ValidateID(nodeID); err != nil {
			return nil, fmt.Errorf("%w: chain path: %v", ErrWorkspaceScopeInvalid, err)
		}
		if _, exists := seen[nodeID]; exists {
			return nil, fmt.Errorf("%w: duplicate node %s", ErrWorkspaceScopeInvalid, nodeID)
		}
		seen[nodeID] = struct{}{}
	}

	treeAbs, err := filepath.Abs(treeDir)
	if err != nil {
		return nil, fmt.Errorf("%w: tree path: %v", ErrWorkspaceScopeInvalid, err)
	}
	if err := rejectReparseAncestors(treeAbs); err != nil {
		return nil, err
	}
	info, err := os.Lstat(treeAbs)
	if err != nil {
		return nil, fmt.Errorf("%w: tree path: %v", ErrWorkspaceScopeInvalid, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: tree path is not a directory", ErrWorkspaceScopeInvalid)
	}
	reparse, err := isReparsePoint(treeAbs)
	if err != nil {
		return nil, fmt.Errorf("%w: inspect tree path: %v", ErrWorkspaceScopeInvalid, err)
	}
	if reparse {
		return nil, fmt.Errorf("%w: tree path is a reparse point/junction", ErrWorkspaceScopeInvalid)
	}

	base, err := NewGuard(treeAbs, treeAbs)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWorkspaceScopeInvalid, err)
	}
	readRoots := make([]string, 0, len(chainPath))
	for _, nodeID := range chainPath {
		readRoots = append(readRoots, filepath.Join(treeAbs, "steps", nodeID))
	}
	var runtime *Guard
	var protectedRoots []string
	if len(sharedRuntimeDir) > 0 && sharedRuntimeDir[0] != "" {
		var rtErr error
		runtime, protectedRoots, rtErr = resolveSharedRuntimeGuard(sharedRuntimeDir[0])
		if rtErr != nil {
			return nil, rtErr
		}
	}
	readGuards, err := runReadGuards(readRoots)
	if err != nil {
		return nil, err
	}
	return &RunGuard{
		tree:           base,
		runtime:        runtime,
		protectedRoots: protectedRoots,
		readRoots:      readRoots,
		readGuards:     readGuards,
		writeRoot:      filepath.Join(treeAbs, "steps", currentNodeID),
		currentID:      currentNodeID,
		chainPath:      append([]string(nil), chainPath...),
	}, nil
}

func NewRunGuardWithRoots(cwdDir, currentNodeID string, readRoots []string, writeRoot string, sharedRuntimeDir ...string) (*RunGuard, error) {
	if currentNodeID == "" {
		return nil, fmt.Errorf("%w: active node is required", ErrWorkspaceScopeInvalid)
	}
	if err := valueobject.ValidateID(currentNodeID); err != nil {
		return nil, fmt.Errorf("%w: current node: %v", ErrWorkspaceScopeInvalid, err)
	}
	cwdAbs, err := filepath.Abs(cwdDir)
	if err != nil {
		return nil, fmt.Errorf("%w: cwd path: %v", ErrWorkspaceScopeInvalid, err)
	}
	if err := validateRunDirectory(cwdAbs); err != nil {
		return nil, err
	}
	base, err := NewGuard(cwdAbs, cwdAbs)
	if err != nil {
		return nil, err
	}
	writeAbs, err := filepath.Abs(writeRoot)
	if err != nil || !within(cwdAbs, writeAbs) {
		return nil, fmt.Errorf("%w: write root must be within the run workspace", ErrWorkspaceScopeInvalid)
	}
	readAbs := make([]string, 0, len(readRoots))
	for _, root := range readRoots {
		absolute, absErr := filepath.Abs(root)
		if absErr != nil {
			return nil, fmt.Errorf("%w: read root: %v", ErrWorkspaceScopeInvalid, absErr)
		}
		if err := rejectReparseAncestors(absolute); err != nil {
			return nil, err
		}
		readAbs = append(readAbs, absolute)
	}
	readGuards, err := runReadGuards(readAbs)
	if err != nil {
		return nil, err
	}
	var runtime *Guard
	var protectedRoots []string
	if len(sharedRuntimeDir) > 0 && sharedRuntimeDir[0] != "" {
		var rtErr error
		runtime, protectedRoots, rtErr = resolveSharedRuntimeGuard(sharedRuntimeDir[0])
		if rtErr != nil {
			return nil, rtErr
		}
	}
	return &RunGuard{
		tree: base, runtime: runtime, protectedRoots: protectedRoots,
		readRoots: readAbs, readGuards: readGuards,
		writeRoot: writeAbs, currentID: currentNodeID,
	}, nil
}

func runReadGuards(roots []string) ([]*Guard, error) {
	guards := make([]*Guard, 0, len(roots))
	for _, root := range roots {
		guard, err := NewGuard(root, root)
		if err != nil {
			return nil, err
		}
		guards = append(guards, guard)
	}
	return guards, nil
}

func validateRunDirectory(path string) error {
	if err := rejectReparseAncestors(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("%w: workspace path: %v", ErrWorkspaceScopeInvalid, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: workspace path is not a directory", ErrWorkspaceScopeInvalid)
	}
	reparse, err := isReparsePoint(path)
	if err != nil {
		return fmt.Errorf("%w: inspect workspace path: %v", ErrWorkspaceScopeInvalid, err)
	}
	if reparse {
		return fmt.Errorf("%w: workspace path is a reparse point/junction", ErrWorkspaceScopeInvalid)
	}
	return nil
}

// Resolve enforces only the topic-tree boundary. It is used for Bash because
// shell write targets cannot be parsed reliably in M2 (RM-017).
func (g *RunGuard) Resolve(input string) (string, error) {
	if err := g.rejectProtectedInput(input); err != nil {
		return "", err
	}
	resolved, err := g.tree.Resolve(input)
	if err != nil {
		return "", err
	}
	if err := g.rejectProtectedTarget(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

func (g *RunGuard) ResolveRead(input string) (string, error) {
	if err := g.rejectProtectedInput(input); err != nil {
		return "", err
	}
	if err := validateRawInputSegments(input); err != nil {
		return "", err
	}
	resolved, err := g.tree.Resolve(input)
	if err == nil {
		if err := g.rejectProtectedTarget(resolved); err != nil {
			return "", err
		}
		for _, root := range g.readRoots {
			if within(root, resolved) {
				return resolved, nil
			}
		}
	}
	if filepath.IsAbs(input) || filepath.VolumeName(input) != "" {
		absolute, absErr := filepath.Abs(input)
		if absErr == nil {
			if err := g.rejectProtectedTarget(absolute); err != nil {
				return "", err
			}
			for _, guard := range g.readGuards {
				if within(guard.Workspace, absolute) {
					relative, relErr := filepath.Rel(guard.Workspace, absolute)
					if relErr == nil {
						resolvedRead, resolveErr := guard.Resolve(relative)
						if resolveErr != nil {
							return "", resolveErr
						}
						if err := g.rejectProtectedTarget(resolvedRead); err != nil {
							return "", err
						}
						return resolvedRead, nil
					}
				}
			}
		}
	}
	if g.runtime != nil {
		runtimePath := input
		if !filepath.IsAbs(runtimePath) && filepath.VolumeName(runtimePath) == "" {
			runtimePath = filepath.Join(g.tree.Workspace, runtimePath)
		}
		absolute, absErr := filepath.Abs(runtimePath)
		if absErr == nil && within(g.runtime.Workspace, absolute) {
			if err := g.rejectProtectedTarget(absolute); err != nil {
				return "", err
			}
			relative, relErr := filepath.Rel(g.runtime.Workspace, absolute)
			if relErr == nil {
				if resolved, resolveErr := g.runtime.Resolve(relative); resolveErr == nil {
					if err := g.rejectProtectedTarget(resolved); err != nil {
						return "", err
					}
					return resolved, nil
				}
			}
		}
	}
	return "", fmt.Errorf("%w: read is outside the active path", ErrPathDenied)
}

func (g *RunGuard) ResolveWrite(input string) (string, error) {
	if err := g.rejectProtectedInput(input); err != nil {
		return "", err
	}
	resolved, err := g.tree.Resolve(input)
	if err != nil {
		return "", err
	}
	if err := g.rejectProtectedTarget(resolved); err != nil {
		return "", err
	}
	if !within(g.writeRoot, resolved) {
		return "", fmt.Errorf("%w: write is outside steps/%s", ErrPathDenied, g.currentID)
	}
	return resolved, nil
}

func (g *RunGuard) TreeDir() string     { return g.tree.Workspace }
func (g *RunGuard) WriteDir() string    { return g.writeRoot }
func (g *RunGuard) ChainPath() []string { return append([]string(nil), g.chainPath...) }

func rejectReparseAncestors(target string) error {
	current := filepath.Clean(target)
	for {
		info, err := os.Lstat(current)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%w: path ancestor is not a directory: %s", ErrWorkspaceScopeInvalid, current)
			}
			reparse, inspectErr := isReparsePoint(current)
			if inspectErr != nil {
				return fmt.Errorf("%w: inspect path ancestor %s: %v", ErrWorkspaceScopeInvalid, current, inspectErr)
			}
			if reparse {
				return fmt.Errorf("%w: path ancestor is a reparse point/junction: %s", ErrWorkspaceScopeInvalid, current)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("%w: inspect path ancestor %s: %v", ErrWorkspaceScopeInvalid, current, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}

func IsWorkspaceScopeInvalid(err error) bool {
	return errors.Is(err, ErrWorkspaceScopeInvalid)
}

func resolveSharedRuntimeGuard(sharedRuntimeDir string) (*Guard, []string, error) {
	runtimeAbs, absErr := filepath.Abs(sharedRuntimeDir)
	if absErr != nil {
		return nil, nil, fmt.Errorf("%w: runtime path: %v", ErrWorkspaceScopeInvalid, absErr)
	}
	if isToolsOrSecretsName(filepath.Base(runtimeAbs)) {
		return nil, nil, fmt.Errorf("%w: runtime path points to protected target", ErrWorkspaceScopeInvalid)
	}
	if err := rejectReparseAncestors(runtimeAbs); err != nil {
		return nil, nil, err
	}
	runtimeGuard, err := NewGuard(runtimeAbs, runtimeAbs)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: runtime path: %v", ErrWorkspaceScopeInvalid, err)
	}
	appRoot := filepath.Dir(runtimeAbs)
	protectedRoots := []string{
		filepath.Join(appRoot, "tools"),
		filepath.Join(appRoot, "data", "secrets"),
	}
	return runtimeGuard, protectedRoots, nil
}

func (g *RunGuard) rejectProtectedInput(input string) error {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil
	}
	unquoted := strings.Trim(trimmed, `"'`)
	if !filepath.IsAbs(unquoted) && filepath.VolumeName(unquoted) == "" {
		if part, protected := firstToolsOrSecretsSegment(unquoted); protected {
			return fmt.Errorf("%w: protected path segment %s", ErrPathDenied, part)
		}
	}
	if isSecretBaseName(filepath.Base(unquoted)) || isSecretBaseName(filepath.Base(trimmed)) {
		return fmt.Errorf("%w: protected credential file", ErrPathDenied)
	}
	return nil
}

func firstToolsOrSecretsSegment(rel string) (string, bool) {
	for _, part := range splitPathSegments(rel) {
		if part == "" || part == "." {
			continue
		}
		if isToolsOrSecretsName(part) {
			return part, true
		}
	}
	return "", false
}

func (g *RunGuard) rejectProtectedTarget(abs string) error {
	clean := filepath.Clean(abs)
	if isSecretBaseName(filepath.Base(clean)) {
		return fmt.Errorf("%w: protected credential file", ErrPathDenied)
	}
	for _, root := range g.protectedRoots {
		if within(root, clean) {
			return fmt.Errorf("%w: protected directory %s", ErrPathDenied, filepath.Base(root))
		}
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		if isSecretBaseName(filepath.Base(resolved)) {
			return fmt.Errorf("%w: protected credential file", ErrPathDenied)
		}
		for _, root := range g.protectedRoots {
			if within(root, resolved) {
				return fmt.Errorf("%w: protected directory %s", ErrPathDenied, filepath.Base(root))
			}
		}
	}
	return nil
}

func isToolsOrSecretsName(name string) bool {
	lower := normalizePathSegment(name)
	return lower == "tools" || isSecretBaseName(lower)
}

func isSecretBaseName(name string) bool {
	lower := normalizePathSegment(name)
	return lower == "secrets" || strings.HasPrefix(lower, "secrets.")
}
