package ffmpeg

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"audio-ui/internal/domain/valueobject"
)

const (
	probeTimeout        = 5 * time.Second
	maxProbeOutputBytes = 64 * 1024
)

// Probe detects bundled or PATH ffmpeg/ffprobe binaries and verifies both execute -version.
type Probe struct {
	locator    *Locator
	runCommand func(ctx context.Context, bin string, args ...string) ([]byte, error)
}

func NewProbe(toolsFFmpegDir string) *Probe {
	return &Probe{
		locator:    NewLocator(toolsFFmpegDir),
		runCommand: defaultRunCommand,
	}
}

func NewProbeWith(
	toolsFFmpegDir string,
	lookPath func(string) (string, error),
	runCommand func(ctx context.Context, bin string, args ...string) ([]byte, error),
) *Probe {
	if runCommand == nil {
		runCommand = defaultRunCommand
	}
	return &Probe{
		locator:    NewLocatorWith(toolsFFmpegDir, lookPath),
		runCommand: runCommand,
	}
}

func (p *Probe) Detect(ctx context.Context) valueobject.FFmpegStatus {
	toolchain, err := p.locator.Locate()
	if err != nil {
		return valueobject.FFmpegStatus{Error: err.Error()}
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	ffmpegOut, err := p.runCommand(probeCtx, toolchain.FFmpegPath, "-version")
	if err != nil {
		return valueobject.FFmpegStatus{
			Source:      toolchain.Source,
			FFmpegPath:  toolchain.FFmpegPath,
			FFprobePath: toolchain.FFprobePath,
			Error:       fmt.Sprintf("ffmpeg -version 失败: %v", err),
		}
	}
	if _, err := p.runCommand(probeCtx, toolchain.FFprobePath, "-version"); err != nil {
		return valueobject.FFmpegStatus{
			Source:      toolchain.Source,
			FFmpegPath:  toolchain.FFmpegPath,
			FFprobePath: toolchain.FFprobePath,
			Error:       fmt.Sprintf("ffprobe -version 失败: %v", err),
		}
	}

	version := parseFFmpegVersion(string(ffmpegOut))
	return valueobject.FFmpegStatus{
		Installed:   true,
		Source:      toolchain.Source,
		FFmpegPath:  toolchain.FFmpegPath,
		FFprobePath: toolchain.FFprobePath,
		Version:     version,
	}
}

func parseFFmpegVersion(output string) string {
	firstLine := strings.TrimSpace(strings.Split(output, "\n")[0])
	if !strings.HasPrefix(strings.ToLower(firstLine), "ffmpeg version ") {
		return firstLine
	}
	rest := strings.TrimSpace(firstLine[len("ffmpeg version "):])
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func defaultRunCommand(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	configureCommand(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: maxProbeOutputBytes}
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: maxProbeOutputBytes}
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, detail)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = w.buf.Write(p[:remaining])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}

var _ io.Writer = (*limitedWriter)(nil)
