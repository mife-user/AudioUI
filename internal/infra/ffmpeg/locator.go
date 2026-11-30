package ffmpeg

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/infra/paths"
)

// Toolchain identifies resolved ffmpeg and ffprobe executables and their source.
type Toolchain struct {
	Source      string
	FFmpegPath  string
	FFprobePath string
}

// Locator resolves ffmpeg and ffprobe from bundled <exe>/tools/ffmpeg first,
// falling back to system PATH only when no bundled toolchain is present.
type Locator struct {
	toolsFFmpegDir string
	lookPath       func(string) (string, error)
}

func NewLocator(toolsFFmpegDir string) *Locator {
	return &Locator{
		toolsFFmpegDir: strings.TrimSpace(toolsFFmpegDir),
		lookPath:       exec.LookPath,
	}
}

func NewLocatorWith(toolsFFmpegDir string, lookPath func(string) (string, error)) *Locator {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	return &Locator{
		toolsFFmpegDir: strings.TrimSpace(toolsFFmpegDir),
		lookPath:       lookPath,
	}
}

func (l *Locator) Locate() (Toolchain, error) {
	if l.toolsFFmpegDir != "" {
		bundled, handled, err := l.locateBundled()
		if err != nil {
			return Toolchain{}, err
		}
		if handled {
			return bundled, nil
		}
	}
	return l.locateFromPATH()
}

func (l *Locator) locateBundled() (Toolchain, bool, error) {
	dirAbs, err := filepath.Abs(l.toolsFFmpegDir)
	if err != nil {
		return Toolchain{}, false, fmt.Errorf("%w: invalid tools directory: %v", port.ErrFFmpegUnavailable, err)
	}
	// Stop ancestor reparse checks at <appRoot> so a portable build placed under
	// a Windows mounted volume is not rejected by its mount point ancestor.
	appRoot := filepath.Dir(filepath.Dir(dirAbs))
	if err := rejectReparseAncestors(dirAbs, appRoot); err != nil {
		return Toolchain{}, false, fmt.Errorf("%w: %v", port.ErrFFmpegUnavailable, err)
	}
	info, err := os.Lstat(dirAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return Toolchain{}, false, nil
		}
		return Toolchain{}, false, fmt.Errorf("%w: inspect %s: %v", port.ErrFFmpegUnavailable, dirAbs, err)
	}
	if !info.IsDir() {
		return Toolchain{}, false, fmt.Errorf("%w: %s is not a directory", port.ErrFFmpegUnavailable, dirAbs)
	}

	tc, handled, err := locateBundledDir(dirAbs, appRoot)
	if err != nil || handled {
		return tc, handled, err
	}

	// Support standard release archives extracted as <appRoot>/tools/ffmpeg/bin/*.exe.
	binDir := filepath.Join(dirAbs, "bin")
	if err := rejectReparseAncestors(binDir, appRoot); err != nil {
		return Toolchain{}, false, fmt.Errorf("%w: %v", port.ErrFFmpegUnavailable, err)
	}
	binInfo, err := os.Lstat(binDir)
	if err != nil {
		if os.IsNotExist(err) {
			return Toolchain{}, false, nil
		}
		return Toolchain{}, false, fmt.Errorf("%w: inspect %s: %v", port.ErrFFmpegUnavailable, binDir, err)
	}
	if !binInfo.IsDir() {
		return Toolchain{}, false, nil
	}
	return locateBundledDir(binDir, appRoot)
}

func locateBundledDir(dirAbs, appRoot string) (Toolchain, bool, error) {
	entries, err := os.ReadDir(dirAbs)
	if err != nil {
		return Toolchain{}, false, fmt.Errorf("%w: read %s: %v", port.ErrFFmpegUnavailable, dirAbs, err)
	}
	if len(entries) == 0 {
		return Toolchain{}, false, nil
	}

	ffmpegPath := filepath.Join(dirAbs, binaryName("ffmpeg"))
	ffprobePath := filepath.Join(dirAbs, binaryName("ffprobe"))
	ffmpegErr := validateBinaryFile(ffmpegPath, appRoot)
	ffprobeErr := validateBinaryFile(ffprobePath, appRoot)
	if ffmpegErr == nil && ffprobeErr == nil {
		return Toolchain{
			Source:      "bundled",
			FFmpegPath:  ffmpegPath,
			FFprobePath: ffprobePath,
		}, true, nil
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if strings.HasPrefix(lower, "ffmpeg") || strings.HasPrefix(lower, "ffprobe") {
			return Toolchain{}, false, fmt.Errorf(
				"%w: incomplete bundled toolchain in %s (ffmpeg=%v, ffprobe=%v)",
				port.ErrFFmpegUnavailable, dirAbs, ffmpegErr, ffprobeErr,
			)
		}
	}
	return Toolchain{}, false, nil
}

func (l *Locator) locateFromPATH() (Toolchain, error) {
	ffmpegPath, err := l.resolvePATHBinary("ffmpeg")
	if err != nil {
		return Toolchain{}, fmt.Errorf("%w: ffmpeg: %v", port.ErrFFmpegUnavailable, err)
	}
	ffprobePath, err := l.resolvePATHBinary("ffprobe")
	if err != nil {
		return Toolchain{}, fmt.Errorf("%w: ffprobe: %v", port.ErrFFmpegUnavailable, err)
	}
	return Toolchain{
		Source:      "path",
		FFmpegPath:  ffmpegPath,
		FFprobePath: ffprobePath,
	}, nil
}

func (l *Locator) resolvePATHBinary(name string) (string, error) {
	raw, err := l.lookPath(name)
	if err != nil {
		if errors.Is(err, exec.ErrDot) {
			for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
				dir := strings.TrimSpace(entry)
				if dir == "" || dir == "." || !filepath.IsAbs(dir) {
					continue
				}
				candidate := filepath.Join(dir, binaryName(name))
				if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
					raw = candidate
					err = nil
					break
				}
			}
		}
		if err != nil {
			return "", err
		}
	}

	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("invalid path %q: %w", raw, err)
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(abs), ".exe") {
		return "", fmt.Errorf("expected native .exe executable, got %s", abs)
	}
	// Package managers such as winget, scoop, and Homebrew expose binaries via symlinks/junctions.
	resolved := abs
	if eval, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		resolved = eval
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(resolved), ".exe") {
		return "", fmt.Errorf("expected native .exe executable target, got %s", resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", resolved)
	}
	return resolved, nil
}

func binaryName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func validateBinaryFile(path string, stopAt ...string) error {
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		return fmt.Errorf("expected native .exe executable, got %s", path)
	}
	if err := rejectReparseAncestors(path, stopAt...); err != nil {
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

func rejectReparseAncestors(target string, stopAt ...string) error {
	var stop string
	if len(stopAt) > 0 && strings.TrimSpace(stopAt[0]) != "" {
		stop = filepath.Clean(stopAt[0])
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
