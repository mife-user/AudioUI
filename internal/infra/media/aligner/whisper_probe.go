package aligner

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"audio-ui/internal/domain/valueobject"
)

const (
	whisperProbeTimeout  = 5 * time.Second
	maxWhisperProbeBytes = 128 * 1024
)

var whisperVersionPattern = regexp.MustCompile(`(?i)v?\d+\.\d+(?:\.\d+)?`)

// WhisperProbe implements port.WhisperProbe for bundled <exe>/tools/whisper detection.
type WhisperProbe struct {
	locator    *WhisperLocator
	runCommand func(ctx context.Context, bin string, args ...string) ([]byte, error)
}

func NewWhisperProbe(toolsWhisperDir string) *WhisperProbe {
	return NewWhisperProbeWith(NewWhisperLocator(toolsWhisperDir), defaultRunWhisperCommand)
}

func NewWhisperProbeWith(
	locator *WhisperLocator,
	runCommand func(ctx context.Context, bin string, args ...string) ([]byte, error),
) *WhisperProbe {
	if runCommand == nil {
		runCommand = defaultRunWhisperCommand
	}
	return &WhisperProbe{
		locator:    locator,
		runCommand: runCommand,
	}
}

func (p *WhisperProbe) Detect(ctx context.Context) valueobject.WhisperStatus {
	if p == nil || p.locator == nil {
		return valueobject.WhisperStatus{
			Installed: false,
			Error:     "WHISPER_UNAVAILABLE: whisper locator not configured",
		}
	}
	tc, err := p.locator.Locate()
	if err != nil {
		return valueobject.WhisperStatus{
			Installed:  false,
			Source:     tc.Source,
			BinaryPath: tc.BinaryPath,
			ModelPath:  tc.ModelPath,
			Error:      err.Error(),
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, whisperProbeTimeout)
	defer cancel()

	out, runErr := p.runCommand(probeCtx, tc.BinaryPath, "--help")
	if runErr != nil && len(bytes.TrimSpace(out)) == 0 {
		return valueobject.WhisperStatus{
			Installed:  false,
			Source:     tc.Source,
			BinaryPath: tc.BinaryPath,
			ModelPath:  tc.ModelPath,
			Error:      runErr.Error(),
		}
	}

	version := parseWhisperVersion(string(out), filepath.Base(tc.ModelPath))
	return valueobject.WhisperStatus{
		Installed:  true,
		Source:     tc.Source,
		BinaryPath: tc.BinaryPath,
		ModelPath:  tc.ModelPath,
		Version:    version,
	}
}

func parseWhisperVersion(output, modelBase string) string {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if match := whisperVersionPattern.FindString(trimmed); match != "" {
			if modelBase != "" {
				return match + " (" + modelBase + ")"
			}
			return match
		}
	}
	if modelBase != "" {
		return "bundled (" + modelBase + ")"
	}
	return "bundled"
}

type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.buf.Len() < w.limit {
		remain := w.limit - w.buf.Len()
		if len(p) > remain {
			w.buf.Write(p[:remain])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}

func defaultRunWhisperCommand(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	configureCommand(cmd)
	var combined bytes.Buffer
	lw := &limitedWriter{buf: &combined, limit: maxWhisperProbeBytes}
	cmd.Stdout = lw
	cmd.Stderr = lw
	err := cmd.Run()
	return combined.Bytes(), err
}
