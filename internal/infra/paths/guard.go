package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var ErrPathDenied = errors.New("PATH_DENIED")

type Guard struct {
	Root      string
	Workspace string
}

func NewGuard(root, workspace string) (*Guard, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	workspaceAbs, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	return &Guard{Root: rootAbs, Workspace: workspaceAbs}, nil
}

// ResolveRead and ResolveWrite preserve the M1 single-workspace behaviour.
// M2 run paths use RunGuard to narrow these operations independently.
func (g *Guard) ResolveRead(input string) (string, error)  { return g.Resolve(input) }
func (g *Guard) ResolveWrite(input string) (string, error) { return g.Resolve(input) }

// Resolve resolves a workspace-relative path and rejects escapes, UNC/device
// paths, drive-relative paths, and protected directories.
func (g *Guard) Resolve(input string) (string, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return "", fmt.Errorf("%w: empty path", ErrPathDenied)
	}
	if strings.HasPrefix(raw, `\`) || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%w: UNC/device path", ErrPathDenied)
	}

	var abs string
	if len(raw) >= 2 && raw[1] == ':' {
		if !filepath.IsAbs(raw) {
			return "", fmt.Errorf("%w: drive-relative path", ErrPathDenied)
		}
		// 跳过合法盘符前缀（如 C:），校验后续各路径段，防止 ADS 冒号、末尾点/空格或通配符穿透。
		if err := validatePathSegments(raw[2:], false); err != nil {
			return "", err
		}
		abs = filepath.Clean(raw)
	} else if filepath.IsAbs(raw) {
		return "", fmt.Errorf("%w: absolute path", ErrPathDenied)
	} else {
		if err := validatePathSegments(raw, false); err != nil {
			return "", err
		}
		cleaned := filepath.Clean(raw)
		if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("%w: path escapes workspace", ErrPathDenied)
		}
		abs = filepath.Join(g.Workspace, cleaned)
	}
	if !within(g.Workspace, abs) {
		return "", fmt.Errorf("%w: path escapes workspace", ErrPathDenied)
	}

	rel, err := filepath.Rel(g.Workspace, abs)
	if err != nil {
		return "", fmt.Errorf("%w: path escapes workspace", ErrPathDenied)
	}
	if err := validatePathSegments(rel, false); err != nil {
		return "", err
	}
	if part, protected := firstProtectedSegment(rel); protected {
		return "", fmt.Errorf("%w: protected directory %s", ErrPathDenied, part)
	}

	if err := g.rejectReparse(abs); err != nil {
		return "", err
	}

	// If the path (or its nearest existing parent) is a symlink/junction,
	// verify the resolved target is still inside the workspace.
	check := abs
	for {
		resolved, err := filepath.EvalSymlinks(check)
		if err == nil {
			if !within(g.Workspace, resolved) {
				return "", fmt.Errorf("%w: symlink/junction escape", ErrPathDenied)
			}
			if resolvedRel, relErr := filepath.Rel(g.Workspace, resolved); relErr == nil {
				if part, protected := firstProtectedSegment(resolvedRel); protected {
					return "", fmt.Errorf("%w: protected directory %s", ErrPathDenied, part)
				}
			}
			break
		}
		parent := filepath.Dir(check)
		if parent == check || !within(g.Workspace, parent) {
			break
		}
		check = parent
	}

	return abs, nil
}

func (g *Guard) rejectReparse(abs string) error {
	if info, err := os.Lstat(g.Workspace); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%w: workspace is not a directory", ErrPathDenied)
		}
		reparse, reparseErr := isReparsePoint(g.Workspace)
		if reparseErr != nil {
			return fmt.Errorf("%w: inspect workspace: %v", ErrPathDenied, reparseErr)
		}
		if reparse {
			return fmt.Errorf("%w: workspace is a reparse point/junction", ErrPathDenied)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("%w: inspect workspace: %v", ErrPathDenied, err)
	}

	rel, err := filepath.Rel(g.Workspace, abs)
	if err != nil {
		return fmt.Errorf("%w: path escapes workspace", ErrPathDenied)
	}
	current := g.Workspace
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." || part == "" {
			continue
		}
		current = filepath.Join(current, part)
		if _, err := os.Lstat(current); err != nil {
			break
		}
		reparse, err := isReparsePoint(current)
		if err == nil && reparse {
			return fmt.Errorf("%w: reparse point/junction", ErrPathDenied)
		}
	}
	return nil
}

func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func IsPathDenied(err error) bool {
	return errors.Is(err, ErrPathDenied)
}

// validatePathSegments 校验路径每一段（跳过空段与 "."），拦截控制字符、
// Windows 非法字符（<>:"|?*）、引号（'）以及末尾点号或空格，防止 NTFS ADS 与末尾点绕过。
func validatePathSegments(path string, allowParent bool) error {
	for _, part := range splitPathSegments(path) {
		if part == "" || part == "." || (allowParent && part == "..") {
			continue
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return fmt.Errorf("%w: invalid path segment", ErrPathDenied)
		}
		for i := 0; i < len(part); i++ {
			b := part[i]
			if b < 0x20 || strings.IndexByte(`<>:"|?*'`, b) >= 0 {
				return fmt.Errorf("%w: invalid path segment", ErrPathDenied)
			}
		}
	}
	return nil
}

// validateRawInputSegments 在调用 filepath.Abs（Windows 下 GetFullPathName 会剥离末尾点号）之前，
// 预先校验原始输入路径的每一段；允许共享只读回退场景中的 ".."，由后续边界检查负责约束。
func validateRawInputSegments(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	target := trimmed
	if len(target) >= 2 && target[1] == ':' {
		if !filepath.IsAbs(target) {
			return fmt.Errorf("%w: drive-relative path", ErrPathDenied)
		}
		target = target[2:]
	}
	return validatePathSegments(target, true)
}

func splitPathSegments(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool {
		return r == '/' || r == '\\'
	})
}

// normalizePathSegment 规范化路径段：剥离首尾引号、截断 ":" 及其后缀（如 NTFS ADS），
// 并移除末尾点号与空格后转为小写，用于识别受保护目录与凭据文件变体。
func normalizePathSegment(part string) string {
	s := strings.TrimSpace(part)
	s = strings.Trim(s, `"'`)
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimRight(s, ". ")
	return strings.ToLower(s)
}

func isProtectedPathSegment(part string) bool {
	lower := normalizePathSegment(part)
	return lower == "runtime" || lower == "artifacts" || lower == "tools" || lower == "secrets" || strings.HasPrefix(lower, "secrets.")
}

func firstProtectedSegment(rel string) (string, bool) {
	for _, part := range splitPathSegments(rel) {
		if part == "" || part == "." {
			continue
		}
		if isProtectedPathSegment(part) {
			return part, true
		}
	}
	return "", false
}
