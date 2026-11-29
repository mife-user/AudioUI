package ffmpeg

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/persistence"
)

func TestLocatorPrefersBundledRejectsHalfInstalledAndFallsBackToPATH(t *testing.T) {
	root := t.TempDir()
	toolsDir := filepath.Join(root, "tools", "ffmpeg")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	bundledFFmpeg := filepath.Join(toolsDir, binaryName("ffmpeg"))
	bundledFFprobe := filepath.Join(toolsDir, binaryName("ffprobe"))
	if err := os.WriteFile(bundledFFmpeg, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Half-installed bundled directory must error rather than mixing with PATH.
	pathStubDir := t.TempDir()
	pathFFmpeg := filepath.Join(pathStubDir, binaryName("ffmpeg"))
	pathFFprobe := filepath.Join(pathStubDir, binaryName("ffprobe"))
	for _, p := range []string{pathFFmpeg, pathFFprobe} {
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lookPath := func(name string) (string, error) {
		if name == "ffmpeg" {
			return pathFFmpeg, nil
		}
		if name == "ffprobe" {
			return pathFFprobe, nil
		}
		return "", exec.ErrNotFound
	}
	locator := NewLocatorWith(toolsDir, lookPath)
	if _, err := locator.Locate(); !errors.Is(err, port.ErrFFmpegUnavailable) {
		t.Fatalf("half-installed bundled error = %v, want FFMPEG_UNAVAILABLE", err)
	}

	// Complete bundled toolchain takes precedence over PATH.
	if err := os.WriteFile(bundledFFprobe, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	tc, err := locator.Locate()
	if err != nil {
		t.Fatalf("Locate bundled error = %v", err)
	}
	if tc.Source != "bundled" || tc.FFmpegPath != bundledFFmpeg || tc.FFprobePath != bundledFFprobe {
		t.Fatalf("unexpected bundled toolchain: %+v", tc)
	}

	// Missing bundled dir falls back to PATH.
	fallbackLocator := NewLocatorWith(filepath.Join(root, "missing-tools", "ffmpeg"), lookPath)
	tc, err = fallbackLocator.Locate()
	if err != nil {
		t.Fatalf("Locate PATH fallback error = %v", err)
	}
	if tc.Source != "path" || tc.FFmpegPath != pathFFmpeg || tc.FFprobePath != pathFFprobe {
		t.Fatalf("unexpected PATH toolchain: %+v", tc)
	}

	if runtime.GOOS == "windows" {
		cmdLocator := NewLocatorWith(filepath.Join(root, "missing-tools", "ffmpeg"), func(name string) (string, error) {
			return filepath.Join(pathStubDir, name+".cmd"), nil
		})
		if _, err := cmdLocator.Locate(); !errors.Is(err, port.ErrFFmpegUnavailable) {
			t.Fatalf("expected .cmd shim rejection, got %v", err)
		}
	}
}

func TestProbeDetectParsesVersionAndHandlesFailures(t *testing.T) {
	dir := t.TempDir()
	ffmpegBin := filepath.Join(dir, binaryName("ffmpeg"))
	ffprobeBin := filepath.Join(dir, binaryName("ffprobe"))
	for _, p := range []string{ffmpegBin, ffprobeBin} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	probe := NewProbeWith(dir, nil, func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin == ffmpegBin {
			return []byte("ffmpeg version 8.1.1-essentials_build Copyright (c) 2000-2026\nbuilt with gcc\n"), nil
		}
		return []byte("ffprobe version 8.1.1-essentials_build\n"), nil
	})
	status := probe.Detect(context.Background())
	if !status.Installed || status.Source != "bundled" || status.Version != "8.1.1-essentials_build" {
		t.Fatalf("unexpected status: %+v", status)
	}

	failingProbe := NewProbeWith(dir, nil, func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin == ffprobeBin {
			return nil, errors.New("exit status 1")
		}
		return []byte("ffmpeg version 8.1.1\n"), nil
	})
	failed := failingProbe.Detect(context.Background())
	if failed.Installed || failed.Error == "" {
		t.Fatalf("expected failure when ffprobe fails, got %+v", failed)
	}
}

func TestParseFFprobeOutput(t *testing.T) {
	raw := []byte(`{
		"streams": [
			{"codec_type":"video","codec_name":"h264","profile":"High","pix_fmt":"yuv420p","width":1920,"height":1080,"r_frame_rate":"30000/1001","avg_frame_rate":"30000/1001","duration":"4.500"},
			{"codec_type":"audio","codec_name":"aac","sample_rate":"48000","channels":2,"duration":"4.512"}
		],
		"format": {"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"4.512","size":"123456","bit_rate":"218900"}
	}`)
	info, err := parseFFprobeOutput(raw)
	if err != nil {
		t.Fatalf("parseFFprobeOutput() error = %v", err)
	}
	if info.DurationMs != 4512 || info.SizeBytes != 123456 || info.BitRate != 218900 {
		t.Fatalf("unexpected container info: %+v", info)
	}
	if info.Video == nil || info.Video.Width != 1920 || info.Video.Height != 1080 || info.Video.FrameRateNum != 30000 || info.Video.FrameRateDen != 1001 {
		t.Fatalf("unexpected video info: %+v", info.Video)
	}
	if info.Audio == nil || info.Audio.SampleRate != 48000 || info.Audio.Channels != 2 || info.Audio.Codec != "aac" {
		t.Fatalf("unexpected audio info: %+v", info.Audio)
	}
	if _, err := parseFFprobeOutput([]byte(`{"streams":[],"format":{}}`)); !errors.Is(err, port.ErrMediaProbeFailed) {
		t.Fatalf("empty streams error = %v, want MEDIA_PROBE_FAILED", err)
	}

	audioWithCover := []byte(`{
		"streams": [
			{"codec_type":"audio","codec_name":"mp3","sample_rate":"44100","channels":2,"duration":"3.000"},
			{"codec_type":"video","codec_name":"mjpeg","width":500,"height":500,"disposition":{"attached_pic":1}}
		],
		"format": {"format_name":"mp3","duration":"3.000","size":"48000"}
	}`)
	audioInfo, err := parseFFprobeOutput(audioWithCover)
	if err != nil {
		t.Fatalf("parseFFprobeOutput(audioWithCover) error = %v", err)
	}
	if audioInfo.Video != nil || audioInfo.Audio == nil || audioInfo.Audio.Codec != "mp3" {
		t.Fatalf("attached_pic cover stream should be ignored, got %+v", audioInfo)
	}
}

func TestInspectorRejectsUnsafePathsAndProtocols(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "allowed")
	outside := filepath.Join(root, "outside.mp4")
	if err := os.MkdirAll(allowed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubDir := t.TempDir()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(stubDir, binaryName(name)), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	inspector := NewInspector(stubDir, allowed)

	for _, bad := range []string{
		"",
		"-i",
		"https://example.com/a.mp4",
		"file:///C:/a.mp4",
		"concat:a.mp4|b.mp4",
		outside,
	} {
		if _, err := inspector.Probe(context.Background(), bad); !errors.Is(err, port.ErrMediaProbeFailed) {
			t.Fatalf("Probe(%q) error = %v, want MEDIA_PROBE_FAILED", bad, err)
		}
	}
}

func TestFFmpegRealProbeExtractFrameAndMediaArtifactStoreFlow(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed on PATH")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed on PATH")
	}

	workDir := t.TempDir()
	rawMP4 := filepath.Join(workDir, "sample.mp4")
	genCmd := exec.CommandContext(
		context.Background(),
		ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=1.2:size=320x180:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1.2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "aac",
		rawMP4,
	)
	configureCommand(genCmd)
	if out, genErr := genCmd.CombinedOutput(); genErr != nil {
		t.Fatalf("generate sample mp4 failed: %v (%s)", genErr, strings.TrimSpace(string(out)))
	}

	projectDir := filepath.Join(workDir, "project")
	mediaStore := persistence.NewMediaArtifactStore(projectDir)
	rawFile, err := os.Open(rawMP4)
	if err != nil {
		t.Fatal(err)
	}
	videoArtifact, err := mediaStore.Put(context.Background(), rawFile, entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindVideo,
		Extension: "mp4",
		NodeID:    "n_vgen",
		CreatedAt: "2026-11-29T10:00:00Z",
	})
	_ = rawFile.Close()
	if err != nil {
		t.Fatalf("MediaArtifactStore.Put(video) error = %v", err)
	}

	_, storedVideoPath, err := mediaStore.ResolveBlobPath(context.Background(), videoArtifact.ID)
	if err != nil {
		t.Fatalf("ResolveBlobPath(video) error = %v", err)
	}

	inspector := NewInspector("", workDir)
	info, err := inspector.Probe(context.Background(), storedVideoPath)
	if err != nil {
		t.Fatalf("Inspector.Probe() error = %v", err)
	}
	if info.Video == nil || info.Video.Width != 320 || info.Video.Height != 180 || info.Video.Codec != "h264" {
		t.Fatalf("unexpected probed video: %+v", info.Video)
	}
	if info.Audio == nil || info.Audio.Codec != "aac" {
		t.Fatalf("unexpected probed audio: %+v", info.Audio)
	}
	if info.DurationMs < 1000 || info.DurationMs > 1500 {
		t.Fatalf("unexpected durationMs = %d", info.DurationMs)
	}

	atFrameOut := filepath.Join(workDir, "frames", "mid.png")
	midResult, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  storedVideoPath,
		OutputPath: atFrameOut,
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       500,
		Format:     valueobject.FrameFormatPNG,
	})
	if err != nil {
		t.Fatalf("ExtractFrame(at_ms=500) error = %v", err)
	}
	if midResult.Width != 320 || midResult.Height != 180 || midResult.SizeBytes <= 0 {
		t.Fatalf("unexpected midResult: %+v", midResult)
	}

	lastFrameOut := filepath.Join(workDir, "frames", "tail.jpg")
	lastResult, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  storedVideoPath,
		OutputPath: lastFrameOut,
		Mode:       valueobject.FrameExtractLast,
		Format:     valueobject.FrameFormatJPEG,
	})
	if err != nil {
		t.Fatalf("ExtractFrame(last) error = %v", err)
	}
	if lastResult.Width != 320 || lastResult.Height != 180 || lastResult.Format != valueobject.FrameFormatJPEG {
		t.Fatalf("unexpected lastResult: %+v", lastResult)
	}

	if _, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  storedVideoPath,
		OutputPath: filepath.Join(workDir, "frames", "oob.png"),
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       5000,
		Format:     valueobject.FrameFormatPNG,
	}); !errors.Is(err, port.ErrFrameExtractFailed) {
		t.Fatalf("out-of-bounds ExtractFrame error = %v, want FRAME_EXTRACT_FAILED", err)
	}

	// Persist extracted tail frame back into MediaArtifactStore and verify CAS integrity.
	frameReader, err := os.Open(lastResult.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	imageArtifact, err := mediaStore.Put(context.Background(), frameReader, entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindImage,
		Extension: "jpg",
		NodeID:    "n_image_extract",
		CreatedAt: "2026-11-29T10:00:01Z",
	})
	_ = frameReader.Close()
	if err != nil {
		t.Fatalf("MediaArtifactStore.Put(image) error = %v", err)
	}
	if _, err := mediaStore.Verify(context.Background(), imageArtifact.ID); err != nil {
		t.Fatalf("MediaArtifactStore.Verify(image) error = %v", err)
	}
}
