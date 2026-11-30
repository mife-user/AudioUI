package ffmpeg

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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

func TestLocatorBundledBinSubdir(t *testing.T) {
	root := t.TempDir()
	toolsDir := filepath.Join(root, "tools", "ffmpeg")
	binDir := filepath.Join(toolsDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpegBin := filepath.Join(binDir, binaryName("ffmpeg"))
	ffprobeBin := filepath.Join(binDir, binaryName("ffprobe"))
	if err := os.WriteFile(ffmpegBin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	locator := NewLocatorWith(toolsDir, func(string) (string, error) {
		return "", exec.ErrNotFound
	})
	// Half-installed bundled/bin must error rather than falling back.
	if _, err := locator.Locate(); !errors.Is(err, port.ErrFFmpegUnavailable) {
		t.Fatalf("half-installed bundled/bin error = %v, want FFMPEG_UNAVAILABLE", err)
	}

	if err := os.WriteFile(ffprobeBin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	tc, err := locator.Locate()
	if err != nil {
		t.Fatalf("Locate(bundled/bin) error = %v", err)
	}
	if tc.Source != "bundled" || tc.FFmpegPath != ffmpegBin || tc.FFprobePath != ffprobeBin {
		t.Fatalf("unexpected bundled/bin toolchain: %+v", tc)
	}
}

func createDirLinkOrSkip(t *testing.T, targetDir, linkDir string) {
	t.Helper()
	if err := os.Symlink(targetDir, linkDir); err == nil {
		return
	} else if runtime.GOOS != "windows" {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	// Windows NTFS directory junctions do not require elevated privileges.
	cmd := exec.Command("cmd", "/c", "mklink", "/J", linkDir, targetDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("directory junction creation unavailable: %v (%s)", err, strings.TrimSpace(string(out)))
	}
}

func TestLocatorPATHHandlesErrDot(t *testing.T) {
	realDir := t.TempDir()
	realFFmpeg := filepath.Join(realDir, binaryName("ffmpeg"))
	realFFprobe := filepath.Join(realDir, binaryName("ffprobe"))
	for _, p := range []string{realFFmpeg, realFFprobe} {
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", strings.Join([]string{"", ".", "relative/dir", realDir}, string(os.PathListSeparator)))
	errDotLocator := NewLocatorWith("", func(string) (string, error) {
		return "", exec.ErrDot
	})
	tc, err := errDotLocator.Locate()
	if err != nil {
		t.Fatalf("Locate(exec.ErrDot fallback) error = %v", err)
	}
	if tc.Source != "path" || tc.FFmpegPath != realFFmpeg || tc.FFprobePath != realFFprobe {
		t.Fatalf("unexpected ErrDot fallback toolchain: %+v", tc)
	}

	t.Setenv("PATH", strings.Join([]string{".", "relative/dir"}, string(os.PathListSeparator)))
	if _, err := errDotLocator.Locate(); !errors.Is(err, port.ErrFFmpegUnavailable) {
		t.Fatalf("expected FFMPEG_UNAVAILABLE when PATH has only relative entries, got %v", err)
	}
}

func TestLocatorPATHAllowsReparseAndSymlinks(t *testing.T) {
	realDir := t.TempDir()
	realFFmpeg := filepath.Join(realDir, binaryName("ffmpeg"))
	realFFprobe := filepath.Join(realDir, binaryName("ffprobe"))
	for _, p := range []string{realFFmpeg, realFFprobe} {
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Junction/symlink directory in PATH (e.g. scoop "current" or winget links) must be allowed.
	shimParent := t.TempDir()
	shimDir := filepath.Join(shimParent, "current")
	createDirLinkOrSkip(t, realDir, shimDir)

	shimFFmpeg := filepath.Join(shimDir, binaryName("ffmpeg"))
	shimFFprobe := filepath.Join(shimDir, binaryName("ffprobe"))
	pathLocator := NewLocatorWith("", func(name string) (string, error) {
		if name == "ffmpeg" {
			return shimFFmpeg, nil
		}
		if name == "ffprobe" {
			return shimFFprobe, nil
		}
		return "", exec.ErrNotFound
	})
	tc, err := pathLocator.Locate()
	if err != nil {
		t.Fatalf("Locate(PATH reparse/symlink dir) error = %v", err)
	}
	wantFFmpeg, _ := filepath.EvalSymlinks(shimFFmpeg)
	wantFFprobe, _ := filepath.EvalSymlinks(shimFFprobe)
	if tc.Source != "path" || tc.FFmpegPath != wantFFmpeg || tc.FFprobePath != wantFFprobe {
		t.Fatalf("unexpected PATH toolchain: %+v (want %s, %s)", tc, wantFFmpeg, wantFFprobe)
	}

	// Bundled toolchain must still reject reparse points inside tools/ffmpeg.
	bundledParent := t.TempDir()
	bundledToolsDir := filepath.Join(bundledParent, "tools", "ffmpeg")
	if err := os.MkdirAll(filepath.Dir(bundledToolsDir), 0o755); err != nil {
		t.Fatal(err)
	}
	createDirLinkOrSkip(t, realDir, bundledToolsDir)
	bundledLocator := NewLocatorWith(bundledToolsDir, func(string) (string, error) {
		return "", exec.ErrNotFound
	})
	if _, err := bundledLocator.Locate(); !errors.Is(err, port.ErrFFmpegUnavailable) {
		t.Fatalf("bundled reparse directory should be rejected, got %v", err)
	}

	// File-level symlink check (runs when file symlink privilege is available).
	t.Run("FileSymlink", func(t *testing.T) {
		fileShimDir := t.TempDir()
		fileShimFFmpeg := filepath.Join(fileShimDir, binaryName("ffmpeg"))
		fileShimFFprobe := filepath.Join(fileShimDir, binaryName("ffprobe"))
		if err := os.Symlink(realFFmpeg, fileShimFFmpeg); err != nil {
			t.Skipf("file symlink creation unavailable in this environment: %v", err)
		}
		if err := os.Symlink(realFFprobe, fileShimFFprobe); err != nil {
			t.Skipf("file symlink creation unavailable in this environment: %v", err)
		}
		fileSymLocator := NewLocatorWith("", func(name string) (string, error) {
			if name == "ffmpeg" {
				return fileShimFFmpeg, nil
			}
			if name == "ffprobe" {
				return fileShimFFprobe, nil
			}
			return "", exec.ErrNotFound
		})
		tc, err := fileSymLocator.Locate()
		if err != nil {
			t.Fatalf("Locate(PATH file symlink) error = %v", err)
		}
		if tc.Source != "path" || tc.FFmpegPath != realFFmpeg || tc.FFprobePath != realFFprobe {
			t.Fatalf("unexpected PATH file symlink toolchain: %+v", tc)
		}
	})
}

func TestLocatorBundledAllowsMountPointAncestor(t *testing.T) {
	realRoot := t.TempDir()
	mountParent := t.TempDir()
	mountPoint := filepath.Join(mountParent, "mount")
	createDirLinkOrSkip(t, realRoot, mountPoint)
	toolsDir := filepath.Join(mountPoint, "tools", "ffmpeg")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpegBin := filepath.Join(toolsDir, binaryName("ffmpeg"))
	ffprobeBin := filepath.Join(toolsDir, binaryName("ffprobe"))
	for _, p := range []string{ffmpegBin, ffprobeBin} {
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	locator := NewLocatorWith(toolsDir, func(string) (string, error) {
		return "", exec.ErrNotFound
	})
	tc, err := locator.Locate()
	if err != nil {
		t.Fatalf("Locate under mount point appRoot failed: %v", err)
	}
	if tc.Source != "bundled" || tc.FFmpegPath != ffmpegBin || tc.FFprobePath != ffprobeBin {
		t.Fatalf("unexpected toolchain: %+v", tc)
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

	// NaN / Inf frame rates must be sanitized to zero rather than propagating NaN/Inf.
	nanFPS := []byte(`{
		"streams": [
			{"codec_type":"video","codec_name":"h264","width":640,"height":480,"r_frame_rate":"NaN","avg_frame_rate":"Inf","duration":"2.000"}
		],
		"format": {"format_name":"mp4","duration":"2.000"}
	}`)
	nanInfo, err := parseFFprobeOutput(nanFPS)
	if err != nil {
		t.Fatalf("parseFFprobeOutput(nanFPS) error = %v", err)
	}
	if nanInfo.Video == nil || nanInfo.Video.FPS != 0 || math.IsNaN(nanInfo.Video.FPS) || math.IsInf(nanInfo.Video.FPS, 0) {
		t.Fatalf("expected sanitized FPS=0, got %+v", nanInfo.Video)
	}

	// 90/-90/270 degree rotation swaps width and height; side_data_list takes priority over tags.rotate.
	rotatedSideData := []byte(`{
		"streams": [
			{
				"codec_type":"video","codec_name":"h264","width":1920,"height":1080,
				"r_frame_rate":"30/1","avg_frame_rate":"30/1","duration":"2.000",
				"tags":{"rotate":"0"},
				"side_data_list":[{"rotation":-90}]
			}
		],
		"format": {"format_name":"mp4","duration":"2.000"}
	}`)
	rotInfo, err := parseFFprobeOutput(rotatedSideData)
	if err != nil {
		t.Fatalf("parseFFprobeOutput(rotatedSideData) error = %v", err)
	}
	if rotInfo.Video.Width != 1080 || rotInfo.Video.Height != 1920 {
		t.Fatalf("expected swapped dimensions 1080x1920 for -90 rotation, got %dx%d", rotInfo.Video.Width, rotInfo.Video.Height)
	}

	rotatedTag := []byte(`{
		"streams": [
			{
				"codec_type":"video","codec_name":"h264","width":1280,"height":720,
				"r_frame_rate":"30/1","avg_frame_rate":"30/1","duration":"2.000",
				"tags":{"rotate":"270"}
			}
		],
		"format": {"format_name":"mp4","duration":"2.000"}
	}`)
	rotTagInfo, err := parseFFprobeOutput(rotatedTag)
	if err != nil {
		t.Fatalf("parseFFprobeOutput(rotatedTag) error = %v", err)
	}
	if rotTagInfo.Video.Width != 720 || rotTagInfo.Video.Height != 1280 {
		t.Fatalf("expected swapped dimensions 720x1280 for 270 rotation, got %dx%d", rotTagInfo.Video.Width, rotTagInfo.Video.Height)
	}

	rotated180 := []byte(`{
		"streams": [
			{
				"codec_type":"video","codec_name":"h264","width":1280,"height":720,
				"r_frame_rate":"30/1","avg_frame_rate":"30/1","duration":"2.000",
				"tags":{"rotate":"180"}
			}
		],
		"format": {"format_name":"mp4","duration":"2.000"}
	}`)
	rot180Info, err := parseFFprobeOutput(rotated180)
	if err != nil {
		t.Fatalf("parseFFprobeOutput(rotated180) error = %v", err)
	}
	if rot180Info.Video.Width != 1280 || rot180Info.Video.Height != 720 {
		t.Fatalf("180 rotation should keep 1280x720, got %dx%d", rot180Info.Video.Width, rot180Info.Video.Height)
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

	badPaths := []string{
		"",
		"-i",
		"https://example.com/a.mp4",
		"file:///C:/a.mp4",
		"concat:a.mp4|b.mp4",
		`\\server\share\a.mp4`,
		"//server/share/a.mp4",
		`\root_relative.mp4`,
		"D:",
		"D:relative.mp4",
		filepath.Join(allowed, "a.mp4") + ":Zone.Identifier",
		filepath.Join(allowed, "..", "outside.mp4"),
		"sub/../a.mp4",
		outside,
	}
	if runtime.GOOS == "windows" {
		badPaths = append(badPaths, "/root_relative.mp4")
	}
	for _, bad := range badPaths {
		if _, err := inspector.Probe(context.Background(), bad); !errors.Is(err, port.ErrMediaProbeFailed) {
			t.Fatalf("Probe(%q) error = %v, want MEDIA_PROBE_FAILED", bad, err)
		}
	}

	// Standard forward-slash and backslash drive paths inside allowed root remain accepted.
	validSample := filepath.Join(allowed, "ok.mp4")
	if err := os.WriteFile(validSample, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{validSample, filepath.ToSlash(validSample)} {
		gotAbs, err := inspector.validateInputPath(good)
		if err != nil || gotAbs != validSample {
			t.Fatalf("validateInputPath(%q) = (%q, %v), want (%q, nil)", good, gotAbs, err, validSample)
		}
	}
}

func TestInspectorExtractFrameAtEndFallbackAndTieredLastSeek(t *testing.T) {
	root := t.TempDir()
	stubDir := filepath.Join(root, "tools")
	if err := os.MkdirAll(stubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpegBin := filepath.Join(stubDir, binaryName("ffmpeg"))
	ffprobeBin := filepath.Join(stubDir, binaryName("ffprobe"))
	for _, p := range []string{ffmpegBin, ffprobeBin} {
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	inputPath := filepath.Join(root, "video.mp4")
	if err := os.WriteFile(inputPath, []byte("stub-video"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Case 1: at_ms == Video.DurationMs (with container duration=0) produces 0 bytes first,
	// then falls back to tiered -sseof last-frame extraction and succeeds at -sseof -20.
	var sseofSeen []string
	inspector := NewInspectorWith(NewLocatorWith(stubDir, nil), root)
	inspector.runCommand = func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin == ffprobeBin {
			target := args[len(args)-1]
			if target == inputPath {
				return []byte(`{"streams":[{"codec_type":"video","codec_name":"h264","width":640,"height":360,"duration":"5.000"}],"format":{"format_name":"mp4"}}`), nil
			}
			return []byte(`{"streams":[{"codec_type":"video","codec_name":"png","width":640,"height":360}],"format":{"format_name":"png_pipe"}}`), nil
		}
		outPath := args[len(args)-1]
		if idx := slices.Index(args, "-sseof"); idx >= 0 && idx+1 < len(args) {
			seek := args[idx+1]
			sseofSeen = append(sseofSeen, seek)
			if seek == "-20" {
				if err := os.WriteFile(outPath, []byte("PNGDATA"), 0o644); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}
		// Simulate at_ms=5000 producing an empty 0-byte output due to exceeding last PTS.
		return nil, nil
	}

	outAtEnd := filepath.Join(root, "out", "end.png")
	res, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  inputPath,
		OutputPath: outAtEnd,
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       5000,
		Format:     valueobject.FrameFormatPNG,
	})
	if err != nil {
		t.Fatalf("ExtractFrame(at_ms == Video.DurationMs) error = %v", err)
	}
	if res.Width != 640 || res.Height != 360 || res.SizeBytes != int64(len("PNGDATA")) {
		t.Fatalf("unexpected ExtractFrame result: %+v", res)
	}
	wantSeeks := []string{"-1", "-5", "-20"}
	if !slices.Equal(sseofSeen, wantSeeks) {
		t.Fatalf("tiered -sseof sequence = %v, want %v", sseofSeen, wantSeeks)
	}

	// Exceeding Video.DurationMs must still fail bounds check.
	if _, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  inputPath,
		OutputPath: filepath.Join(root, "out", "oob.png"),
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       5001,
		Format:     valueobject.FrameFormatPNG,
	}); !errors.Is(err, port.ErrFrameExtractFailed) {
		t.Fatalf("expected FRAME_EXTRACT_FAILED for AtMs > Video.DurationMs, got %v", err)
	}

	// Case 2: short clip <= 1500ms skips -sseof and directly uses full decode fallback.
	var shortUsedSSEOF bool
	shortInspector := NewInspectorWith(NewLocatorWith(stubDir, nil), root)
	shortInspector.runCommand = func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin == ffprobeBin {
			target := args[len(args)-1]
			if target == inputPath {
				return []byte(`{"streams":[{"codec_type":"video","codec_name":"h264","width":320,"height":180,"duration":"1.200"}],"format":{"format_name":"mp4","duration":"1.200"}}`), nil
			}
			return []byte(`{"streams":[{"codec_type":"video","codec_name":"png","width":320,"height":180}],"format":{"format_name":"png_pipe"}}`), nil
		}
		if slices.Contains(args, "-sseof") {
			shortUsedSSEOF = true
		}
		outPath := args[len(args)-1]
		if err := os.WriteFile(outPath, []byte("SHORTPNG"), 0o644); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if _, err := shortInspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  inputPath,
		OutputPath: filepath.Join(root, "out", "short.png"),
		Mode:       valueobject.FrameExtractLast,
		Format:     valueobject.FrameFormatPNG,
	}); err != nil {
		t.Fatalf("short ExtractFrame(last) error = %v", err)
	}
	if shortUsedSSEOF {
		t.Fatal("short clip <= 1500ms should not use -sseof")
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

	atEndFrameOut := filepath.Join(workDir, "frames", "at-end.png")
	atEndResult, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  storedVideoPath,
		OutputPath: atEndFrameOut,
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       info.DurationMs,
		Format:     valueobject.FrameFormatPNG,
	})
	if err != nil {
		t.Fatalf("ExtractFrame(at_ms == DurationMs=%d) error = %v", info.DurationMs, err)
	}
	if atEndResult.Width != 320 || atEndResult.Height != 180 || atEndResult.SizeBytes <= 0 {
		t.Fatalf("unexpected atEndResult: %+v", atEndResult)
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
