package aligner

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/infra/paths"
)

// WhisperToolchain identifies the resolved local whisper CLI executable and ggml model file.
type WhisperToolchain struct {
	Source     string
	BinaryPath string
	ModelPath  string
}

// WhisperLocator resolves bundled whisper.cpp CLI executables and ggml model files
// strictly under <exe>/tools/whisper (and bin/ / models/ subdirectories).
type WhisperLocator struct {
	toolsWhisperDir string
}

func NewWhisperLocator(toolsWhisperDir string) *WhisperLocator {
	return &WhisperLocator{
		toolsWhisperDir: strings.TrimSpace(toolsWhisperDir),
	}
}

func (l *WhisperLocator) Locate() (WhisperToolchain, error) {
	if l == nil || l.toolsWhisperDir == "" {
		return WhisperToolchain{}, fmt.Errorf("%w: tools/whisper directory not configured", port.ErrWhisperUnavailable)
	}
	dirAbs, err := filepath.Abs(l.toolsWhisperDir)
	if err != nil {
		return WhisperToolchain{}, fmt.Errorf("%w: invalid tools/whisper directory: %v", port.ErrWhisperUnavailable, err)
	}
	appRoot := filepath.Dir(filepath.Dir(dirAbs))
	if err := rejectReparseAncestors(dirAbs, appRoot); err != nil {
		return WhisperToolchain{}, fmt.Errorf("%w: %v", port.ErrWhisperUnavailable, err)
	}
	info, err := os.Lstat(dirAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return WhisperToolchain{}, fmt.Errorf("%w: tools/whisper not found", port.ErrWhisperUnavailable)
		}
		return WhisperToolchain{}, fmt.Errorf("%w: inspect %s: %v", port.ErrWhisperUnavailable, dirAbs, err)
	}
	if !info.IsDir() {
		return WhisperToolchain{}, fmt.Errorf("%w: %s is not a directory", port.ErrWhisperUnavailable, dirAbs)
	}

	binaryPath, binErr := locateWhisperBinary(dirAbs, appRoot)
	if binErr != nil {
		return WhisperToolchain{}, binErr
	}
	modelPath, modelErr := locateWhisperModel(dirAbs, appRoot)
	if modelErr != nil {
		return WhisperToolchain{
			Source:     "bundled",
			BinaryPath: binaryPath,
		}, modelErr
	}
	return WhisperToolchain{
		Source:     "bundled",
		BinaryPath: binaryPath,
		ModelPath:  modelPath,
	}, nil
}

func locateWhisperBinary(dirAbs, appRoot string) (string, error) {
	candidateDirs := []string{dirAbs, filepath.Join(dirAbs, "bin")}
	names := []string{"whisper-cli", "whisper-cpp", "whisper"}
	for _, dir := range candidateDirs {
		if err := rejectReparseAncestors(dir, appRoot); err != nil {
			return "", fmt.Errorf("%w: %v", port.ErrWhisperUnavailable, err)
		}
		dirInfo, err := os.Lstat(dir)
		if err != nil || !dirInfo.IsDir() {
			continue
		}
		for _, base := range names {
			candidate := filepath.Join(dir, binaryName(base))
			if err := validateRegularFile(candidate, appRoot, true); err == nil {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("%w: whisper-cli executable not found in %s", port.ErrWhisperUnavailable, dirAbs)
}

func locateWhisperModel(dirAbs, appRoot string) (string, error) {
	candidateDirs := []string{dirAbs, filepath.Join(dirAbs, "models")}
	var models []string
	for _, dir := range candidateDirs {
		if err := rejectReparseAncestors(dir, appRoot); err != nil {
			return "", fmt.Errorf("%w: %v", port.ErrWhisperUnavailable, err)
		}
		dirInfo, err := os.Lstat(dir)
		if err != nil || !dirInfo.IsDir() {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if !strings.EqualFold(filepath.Ext(entry.Name()), ".bin") {
				continue
			}
			full := filepath.Join(dir, entry.Name())
			if err := validateRegularFile(full, appRoot, false); err != nil {
				continue
			}
			stat, statErr := os.Lstat(full)
			if statErr != nil || stat.Size() <= 0 {
				continue
			}
			models = append(models, full)
		}
	}
	if len(models) == 0 {
		return "", fmt.Errorf("%w: missing ggml model (.bin) in tools/whisper", port.ErrWhisperUnavailable)
	}
	sort.Slice(models, func(i, j int) bool {
		pi := modelPriority(filepath.Base(models[i]))
		pj := modelPriority(filepath.Base(models[j]))
		if pi != pj {
			return pi < pj
		}
		return strings.ToLower(models[i]) < strings.ToLower(models[j])
	})
	return models[0], nil
}

func modelPriority(base string) int {
	lower := strings.ToLower(base)
	switch {
	case strings.HasPrefix(lower, "ggml-large"):
		return 0
	case strings.HasPrefix(lower, "ggml-medium"):
		return 1
	case strings.HasPrefix(lower, "ggml-small"):
		return 2
	case strings.HasPrefix(lower, "ggml-base"):
		return 3
	case strings.HasPrefix(lower, "ggml-tiny"):
		return 4
	case strings.HasPrefix(lower, "ggml-"):
		return 5
	default:
		return 6
	}
}

func binaryName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func validateRegularFile(path, appRoot string, requireExe bool) error {
	if requireExe && runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		return fmt.Errorf("expected native .exe executable, got %s", path)
	}
	if err := rejectReparseAncestors(path, appRoot); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

func rejectReparseAncestors(target string, stopAt string) error {
	stop := strings.TrimSpace(stopAt)
	if stop != "" {
		stop = filepath.Clean(stop)
	}
	current := filepath.Clean(target)
	for {
		if stop != "" && current == stop {
			return nil
		}
		if _, err := os.Lstat(current); err == nil {
			reparse, repErr := paths.IsReparsePoint(current)
			if repErr != nil {
				return fmt.Errorf("inspect reparse point %s: %w", current, repErr)
			}
			if reparse {
				return fmt.Errorf("reparse point not allowed: %s", current)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect %s: %w", current, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}
