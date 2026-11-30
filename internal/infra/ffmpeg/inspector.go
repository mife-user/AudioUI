package ffmpeg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultInspectTimeout  = 30 * time.Second
	maxFFprobeJSONBytes    = 2 * 1024 * 1024
	lastFrameTailSeekMinMs = int64(1500)
)

// Inspector executes ffprobe and ffmpeg subprocesses with strict local path
// validation, protocol whitelisting, and atomic temporary output handling.
type Inspector struct {
	locator      *Locator
	allowedRoots []string
	runCommand   func(ctx context.Context, bin string, args ...string) ([]byte, error)
}

func NewInspector(toolsFFmpegDir string, allowedRoots ...string) *Inspector {
	return NewInspectorWith(NewLocator(toolsFFmpegDir), allowedRoots...)
}

func NewInspectorWith(locator *Locator, allowedRoots ...string) *Inspector {
	cleaned := make([]string, 0, len(allowedRoots))
	for _, root := range allowedRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		if abs, err := filepath.Abs(root); err == nil {
			cleaned = append(cleaned, abs)
		}
	}
	return &Inspector{
		locator:      locator,
		allowedRoots: cleaned,
		runCommand:   defaultInspectRunCommand,
	}
}

func (i *Inspector) Probe(ctx context.Context, inputPath string) (valueobject.MediaStreamInfo, error) {
	if err := ctx.Err(); err != nil {
		return valueobject.MediaStreamInfo{}, err
	}
	toolchain, err := i.locator.Locate()
	if err != nil {
		return valueobject.MediaStreamInfo{}, err
	}
	absInput, err := i.validateInputPath(inputPath)
	if err != nil {
		return valueobject.MediaStreamInfo{}, fmt.Errorf("%w: %v", port.ErrMediaProbeFailed, err)
	}

	runCtx, cancel := withDefaultTimeout(ctx, defaultInspectTimeout)
	defer cancel()

	out, err := i.runCommand(
		runCtx,
		toolchain.FFprobePath,
		"-v", "error",
		"-protocol_whitelist", "file",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-i", absInput,
	)
	if err != nil {
		return valueobject.MediaStreamInfo{}, fmt.Errorf("%w: %v", port.ErrMediaProbeFailed, err)
	}
	return parseFFprobeOutput(out)
}

func (i *Inspector) ExtractFrame(ctx context.Context, req port.FrameExtractRequest) (port.FrameExtractResult, error) {
	if err := ctx.Err(); err != nil {
		return port.FrameExtractResult{}, err
	}
	if !req.Mode.Valid() {
		return port.FrameExtractResult{}, fmt.Errorf("%w: invalid mode %q", port.ErrFrameExtractFailed, req.Mode)
	}
	if req.Mode == valueobject.FrameExtractAtMs && req.AtMs < 0 {
		return port.FrameExtractResult{}, fmt.Errorf("%w: atMs must be non-negative", port.ErrFrameExtractFailed)
	}
	format := req.Format.Normalize()
	if !format.Valid() {
		return port.FrameExtractResult{}, fmt.Errorf("%w: unsupported format %q", port.ErrFrameExtractFailed, req.Format)
	}

	toolchain, err := i.locator.Locate()
	if err != nil {
		return port.FrameExtractResult{}, err
	}
	absInput, err := i.validateInputPath(req.InputPath)
	if err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: %v", port.ErrFrameExtractFailed, err)
	}
	absOutput, err := i.validateOutputPath(req.OutputPath, format)
	if err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: %v", port.ErrFrameExtractFailed, err)
	}

	info, err := i.Probe(ctx, absInput)
	if err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: %v", port.ErrFrameExtractFailed, err)
	}
	if info.Video == nil || info.Video.Width <= 0 || info.Video.Height <= 0 {
		return port.FrameExtractResult{}, fmt.Errorf("%w: media has no valid video stream", port.ErrFrameExtractFailed)
	}
	limitMs := info.DurationMs
	if info.Video.DurationMs > limitMs {
		limitMs = info.Video.DurationMs
	}
	if req.Mode == valueobject.FrameExtractAtMs && limitMs > 0 && req.AtMs > limitMs {
		return port.FrameExtractResult{}, fmt.Errorf("%w: timestamp %dms exceeds duration %dms", port.ErrFrameExtractFailed, req.AtMs, limitMs)
	}

	outDir := filepath.Dir(absOutput)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: create output directory: %v", port.ErrFrameExtractFailed, err)
	}
	if err := rejectReparseAncestors(outDir); err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: %v", port.ErrFrameExtractFailed, err)
	}

	tmpFile, err := os.CreateTemp(outDir, ".frame-*."+string(format))
	if err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: create temp output: %v", port.ErrFrameExtractFailed, err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	runCtx, cancel := withDefaultTimeout(ctx, defaultInspectTimeout)
	defer cancel()

	if err := i.runExtract(runCtx, toolchain.FFmpegPath, absInput, tmpPath, req.Mode, req.AtMs, limitMs, format); err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: %v", port.ErrFrameExtractFailed, err)
	}

	stat, err := os.Stat(tmpPath)
	if err != nil || stat.Size() == 0 {
		return port.FrameExtractResult{}, fmt.Errorf("%w: extracted frame file is empty", port.ErrFrameExtractFailed)
	}
	probedFrame, err := i.Probe(runCtx, tmpPath)
	if err != nil || probedFrame.Video == nil || probedFrame.Video.Width <= 0 || probedFrame.Video.Height <= 0 {
		return port.FrameExtractResult{}, fmt.Errorf("%w: extracted output is not a valid image: %v", port.ErrFrameExtractFailed, err)
	}

	if err := os.Rename(tmpPath, absOutput); err != nil {
		return port.FrameExtractResult{}, fmt.Errorf("%w: finalize frame output: %v", port.ErrFrameExtractFailed, err)
	}
	return port.FrameExtractResult{
		OutputPath: absOutput,
		Format:     format,
		Width:      probedFrame.Video.Width,
		Height:     probedFrame.Video.Height,
		SizeBytes:  stat.Size(),
	}, nil
}

func (i *Inspector) runExtract(
	ctx context.Context,
	ffmpegBin string,
	absInput string,
	tmpOutput string,
	mode valueobject.FrameExtractMode,
	atMs int64,
	durationMs int64,
	format valueobject.FrameImageFormat,
) error {
	if mode == valueobject.FrameExtractAtMs {
		_ = os.Truncate(tmpOutput, 0)
		args := buildAtMsArgs(absInput, tmpOutput, atMs, format)
		_, err := i.runCommand(ctx, ffmpegBin, args...)
		if err == nil && fileNonEmpty(tmpOutput) {
			return nil
		}
		// Seeking to at_ms near or equal to container duration can land past the
		// final frame PTS and yield an empty output; fall back to tail extraction.
		if (durationMs == 0 || atMs <= durationMs) && !fileNonEmpty(tmpOutput) &&
			(err == nil || (durationMs > 0 && durationMs-atMs <= 2000)) {
			return i.runLastFrameExtract(ctx, ffmpegBin, absInput, tmpOutput, durationMs, format)
		}
		return err
	}
	return i.runLastFrameExtract(ctx, ffmpegBin, absInput, tmpOutput, durationMs, format)
}

func (i *Inspector) runLastFrameExtract(
	ctx context.Context,
	ffmpegBin string,
	absInput string,
	tmpOutput string,
	durationMs int64,
	format valueobject.FrameImageFormat,
) error {
	if durationMs == 0 || durationMs > lastFrameTailSeekMinMs {
		for _, sseof := range []string{"-1", "-5", "-20"} {
			_ = os.Truncate(tmpOutput, 0)
			args := buildLastFrameArgs(absInput, tmpOutput, format, sseof)
			if _, err := i.runCommand(ctx, ffmpegBin, args...); err == nil && fileNonEmpty(tmpOutput) {
				return nil
			}
		}
	}
	_ = os.Truncate(tmpOutput, 0)
	fullArgs := buildLastFrameArgs(absInput, tmpOutput, format, "")
	_, err := i.runCommand(ctx, ffmpegBin, fullArgs...)
	return err
}

func fileNonEmpty(path string) bool {
	stat, err := os.Stat(path)
	return err == nil && stat.Size() > 0
}

func buildAtMsArgs(absInput, tmpOutput string, atMs int64, format valueobject.FrameImageFormat) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-protocol_whitelist", "file",
		"-ss", formatMillisAsSeconds(atMs),
		"-i", absInput,
		"-frames:v", "1",
	}
	args = append(args, imageCodecArgs(format)...)
	return append(args, tmpOutput)
}

func buildLastFrameArgs(absInput, tmpOutput string, format valueobject.FrameImageFormat, sseof string) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-protocol_whitelist", "file",
	}
	if sseof != "" {
		args = append(args, "-sseof", sseof)
	}
	args = append(args, "-i", absInput, "-update", "1")
	args = append(args, imageCodecArgs(format)...)
	return append(args, tmpOutput)
}

func imageCodecArgs(format valueobject.FrameImageFormat) []string {
	switch format {
	case valueobject.FrameFormatJPEG:
		return []string{"-f", "image2", "-c:v", "mjpeg", "-q:v", "2"}
	case valueobject.FrameFormatWebP:
		return []string{"-f", "image2", "-c:v", "libwebp", "-lossless", "0", "-quality", "90"}
	default:
		return []string{"-f", "image2", "-c:v", "png"}
	}
}

func formatMillisAsSeconds(ms int64) string {
	return fmt.Sprintf("%d.%03d", ms/1000, ms%1000)
}

func (i *Inspector) validateInputPath(raw string) (string, error) {
	abs, err := validateSafeLocalPath(raw)
	if err != nil {
		return "", err
	}
	if err := i.checkAllowedRoot(abs); err != nil {
		return "", err
	}
	if err := rejectReparseAncestors(abs); err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", abs)
	}
	return abs, nil
}

func (i *Inspector) validateOutputPath(raw string, format valueobject.FrameImageFormat) (string, error) {
	abs, err := validateSafeLocalPath(raw)
	if err != nil {
		return "", err
	}
	if err := i.checkAllowedRoot(abs); err != nil {
		return "", err
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(abs)), ".")
	if ext == "jpeg" {
		ext = "jpg"
	}
	if ext != string(format) {
		return "", fmt.Errorf("output extension %q does not match frame format %q", filepath.Ext(abs), format)
	}
	if err := rejectReparseAncestors(filepath.Dir(abs)); err != nil {
		return "", err
	}
	if info, statErr := os.Lstat(abs); statErr == nil && info.IsDir() {
		return "", fmt.Errorf("output path %s is a directory", abs)
	}
	return abs, nil
}

func (i *Inspector) checkAllowedRoot(abs string) error {
	if len(i.allowedRoots) == 0 {
		return nil
	}
	for _, root := range i.allowedRoots {
		rel, err := filepath.Rel(root, abs)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return nil
		}
	}
	return fmt.Errorf("path %s is outside allowed roots", abs)
}

func validateSafeLocalPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("path is empty")
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", errors.New("path cannot start with '-'")
	}
	for _, r := range trimmed {
		if r < 0x20 {
			return "", errors.New("path contains control characters")
		}
	}
	if strings.Contains(trimmed, "://") {
		return "", errors.New("URI schemes are not allowed")
	}
	if strings.HasPrefix(trimmed, `\`) || strings.HasPrefix(trimmed, "//") || (runtime.GOOS == "windows" && strings.HasPrefix(trimmed, "/")) {
		return "", errors.New("UNC and root-relative paths are not allowed")
	}
	for _, seg := range strings.Split(filepath.ToSlash(trimmed), "/") {
		if seg == ".." {
			return "", errors.New("path traversal segments are not allowed")
		}
	}
	if colon := strings.IndexByte(trimmed, ':'); colon >= 0 {
		// Permit only a Windows drive prefix like "C:\..." or "D:/..." with no trailing ADS colon.
		validDrive := colon == 1 &&
			isASCIIAlpha(trimmed[0]) &&
			len(trimmed) >= 3 &&
			(trimmed[2] == '\\' || trimmed[2] == '/') &&
			strings.IndexByte(trimmed[2:], ':') < 0
		if !validDrive {
			return "", errors.New("protocol prefixes and alternate data streams are not allowed")
		}
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	return abs, nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

type ffprobeJSON struct {
	Streams []ffprobeStream `json:"streams"`
	Format  ffprobeFormat   `json:"format"`
}

type ffprobeStream struct {
	CodecType    string            `json:"codec_type"`
	CodecName    string            `json:"codec_name"`
	Profile      string            `json:"profile"`
	PixFmt       string            `json:"pix_fmt"`
	Width        int               `json:"width"`
	Height       int               `json:"height"`
	RFrameRate   string            `json:"r_frame_rate"`
	AvgFrameRate string            `json:"avg_frame_rate"`
	Duration     string            `json:"duration"`
	SampleRate   string            `json:"sample_rate"`
	Channels     int               `json:"channels"`
	Tags         map[string]string `json:"tags"`
	SideDataList []struct {
		Rotation float64 `json:"rotation"`
	} `json:"side_data_list"`
	Disposition struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
}

type ffprobeFormat struct {
	FormatName string `json:"format_name"`
	Duration   string `json:"duration"`
	Size       string `json:"size"`
	BitRate    string `json:"bit_rate"`
}

func parseFFprobeOutput(raw []byte) (valueobject.MediaStreamInfo, error) {
	var parsed ffprobeJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return valueobject.MediaStreamInfo{}, fmt.Errorf("%w: invalid ffprobe json: %v", port.ErrMediaProbeFailed, err)
	}
	info := valueobject.MediaStreamInfo{
		FormatName: strings.TrimSpace(parsed.Format.FormatName),
		DurationMs: parseDurationMs(parsed.Format.Duration),
		SizeBytes:  parseInt64String(parsed.Format.Size),
		BitRate:    parseInt64String(parsed.Format.BitRate),
	}
	for _, stream := range parsed.Streams {
		switch stream.CodecType {
		case "video":
			if stream.Disposition.AttachedPic != 0 || info.Video != nil {
				continue
			}
			num, den, fps := parseFrameRate(stream.AvgFrameRate)
			if fps == 0 {
				num, den, fps = parseFrameRate(stream.RFrameRate)
			}
			streamDur := parseDurationMs(stream.Duration)
			if streamDur == 0 {
				streamDur = info.DurationMs
			}
			width, height := stream.Width, stream.Height
			if rot := extractStreamRotation(stream); int(math.Round(math.Abs(rot)))%180 == 90 {
				width, height = height, width
			}
			info.Video = &valueobject.VideoStreamInfo{
				Codec:        stream.CodecName,
				Profile:      stream.Profile,
				PixFmt:       stream.PixFmt,
				Width:        width,
				Height:       height,
				FrameRateNum: num,
				FrameRateDen: den,
				FPS:          fps,
				DurationMs:   streamDur,
			}
		case "audio":
			if info.Audio != nil {
				continue
			}
			streamDur := parseDurationMs(stream.Duration)
			if streamDur == 0 {
				streamDur = info.DurationMs
			}
			info.Audio = &valueobject.AudioStreamInfo{
				Codec:      stream.CodecName,
				SampleRate: int(parseInt64String(stream.SampleRate)),
				Channels:   stream.Channels,
				DurationMs: streamDur,
			}
		}
	}
	if info.Video == nil && info.Audio == nil {
		return valueobject.MediaStreamInfo{}, fmt.Errorf("%w: no video or audio stream found", port.ErrMediaProbeFailed)
	}
	if info.DurationMs == 0 {
		if info.Video != nil && info.Video.DurationMs > 0 {
			info.DurationMs = info.Video.DurationMs
		} else if info.Audio != nil && info.Audio.DurationMs > 0 {
			info.DurationMs = info.Audio.DurationMs
		}
	}
	return info, nil
}

func parseDurationMs(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "N/A") {
		return 0
	}
	secs, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || secs <= 0 || math.IsNaN(secs) || math.IsInf(secs, 0) {
		return 0
	}
	return int64(math.Round(secs * 1000))
}

func parseInt64String(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "N/A") {
		return 0
	}
	v, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func extractStreamRotation(stream ffprobeStream) float64 {
	for _, sd := range stream.SideDataList {
		if sd.Rotation != 0 && !math.IsNaN(sd.Rotation) && !math.IsInf(sd.Rotation, 0) {
			return sd.Rotation
		}
	}
	if raw, ok := stream.Tags["rotate"]; ok {
		rot, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err == nil && !math.IsNaN(rot) && !math.IsInf(rot, 0) {
			return rot
		}
	}
	return 0
}

func parseFrameRate(raw string) (int, int, float64) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "0/0" || strings.EqualFold(trimmed, "N/A") {
		return 0, 0, 0
	}
	if numStr, denStr, ok := strings.Cut(trimmed, "/"); ok {
		num, err1 := strconv.Atoi(numStr)
		den, err2 := strconv.Atoi(denStr)
		if err1 != nil || err2 != nil || num <= 0 || den <= 0 {
			return 0, 0, 0
		}
		return num, den, float64(num) / float64(den)
	}
	fps, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || fps <= 0 || math.IsNaN(fps) || math.IsInf(fps, 0) {
		return 0, 0, 0
	}
	return 0, 0, fps
}

func withDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d)
}

func defaultInspectRunCommand(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	configureCommand(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: maxFFprobeJSONBytes}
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
