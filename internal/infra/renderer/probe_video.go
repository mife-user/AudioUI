package renderer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/infra/ffmpeg"
)

const defaultSynthTimeout = 20 * time.Second

// SynthesizeProbeVideo generates a deterministic H.264 MP4 test clip with visually unique frames
// and real inter-frame GOPs using the located FFmpeg executable.
func SynthesizeProbeVideo(
	ctx context.Context,
	toolsFFmpegDir string,
	outPath string,
	width int,
	height int,
	fps int,
	durationSec int,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if width <= 0 || height <= 0 || fps <= 0 || durationSec <= 0 {
		return "", fmt.Errorf("invalid probe video dimensions/fps/duration: %dx%d@%d (%ds)", width, height, fps, durationSec)
	}
	absOut, err := filepath.Abs(strings.TrimSpace(outPath))
	if err != nil {
		return "", fmt.Errorf("resolve output video path: %w", err)
	}

	toolchain, err := ffmpeg.NewLocator(toolsFFmpegDir).Locate()
	if err != nil {
		return "", err
	}

	runCtx, cancel := context.WithTimeout(ctx, defaultSynthTimeout)
	defer cancel()

	filterSpec := fmt.Sprintf("testsrc2=size=%dx%d:rate=%d:duration=%d", width, height, fps, durationSec)
	cmd := exec.CommandContext(
		runCtx,
		toolchain.FFmpegPath,
		"-y",
		"-v", "error",
		"-f", "lavfi",
		"-i", filterSpec,
		"-c:v", "libx264",
		"-pix_fmt", "yuv420p",
		"-g", fmt.Sprintf("%d", fps),
		"-movflags", "+faststart",
		absOut,
	)
	configureHiddenCommand(cmd)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%w: ffmpeg synthesize timed out", port.ErrMediaProbeFailed)
		}
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return "", fmt.Errorf("ffmpeg synthesize probe video failed: %s (%w)", detail, err)
		}
		return "", fmt.Errorf("ffmpeg synthesize probe video failed: %w", err)
	}
	return toolchain.Source, nil
}
