package ffmpeg

import (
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
	if err := rejectReparseAncestors(dirAbs); err != nil {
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

	entries, err := os.ReadDir(dirAbs)
	if err != nil {
		return Toolchain{}, false, fmt.Errorf("%w: read %s: %v", port.ErrFFmpegUnavailable, dirAbs, err)
	}
	if len(entries) == 0 {
		return Toolchain{}, false, nil
	}

	ffmpegPath := filepath.Join(dirAbs, binaryName("ffmpeg"))
	ffprobePath := filepath.Join(dirAbs, binaryName("ffprobe"))
	ffmpegErr := validateBinaryFile(ffmpegPath)
	ffprobeErr := validateBinaryFile(ffprobePath)
	if ffmpegErr == nil && ffprobeErr == nil {
		return Toolchain{
			Source:      "bundled",
			FFmpegPath:  ffmpegPath,
			FFprobePath: ffprobePath,
		}, true, nil
	}

	for _, entry := range entries {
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
	ffmpegRaw, err := l.lookPath("ffmpeg")
	if err != nil {
		return Toolchain{}, fmt.Errorf("%w: ffmpeg not found in tools/ffmpeg or PATH", port.ErrFFmpegUnavailable)
	}
	ffprobeRaw, err := l.lookPath("ffprobe")
	if err != nil {
		return Toolchain{}, fmt.Errorf("%w: ffprobe not found in tools/ffmpeg or PATH", port.ErrFFmpegUnavailable)
	}

	ffmpegAbs, err := filepath.Abs(ffmpegRaw)
	if err != nil {
		return Toolchain{}, fmt.Errorf("%w: invalid ffmpeg path: %v", port.ErrFFmpegUnavailable, err)
	}
	ffprobeAbs, err := filepath.Abs(ffprobeRaw)
	if err != nil {
		return Toolchain{}, fmt.Errorf("%w: invalid ffprobe path: %v", port.ErrFFmpegUnavailable, err)
	}
	if err := validateBinaryFile(ffmpegAbs); err != nil {
		return Toolchain{}, fmt.Errorf("%w: ffmpeg: %v", port.ErrFFmpegUnavailable, err)
	}
	if err := validateBinaryFile(ffprobeAbs); err != nil {
		return Toolchain{}, fmt.Errorf("%w: ffprobe: %v", port.ErrFFmpegUnavailable, err)
	}
	return Toolchain{
		Source:      "path",
		FFmpegPath:  ffmpegAbs,
		FFprobePath: ffprobeAbs,
	}, nil
}

func binaryName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func validateBinaryFile(path string) error {
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		return fmt.Errorf("expected native .exe executable, got %s", path)
	}
	if err := rejectReparseAncestors(path); err != nil {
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

func rejectReparseAncestors(target string) error {
	current := filepath.Clean(target)
	for {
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
