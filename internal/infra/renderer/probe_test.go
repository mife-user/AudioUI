package renderer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/ffmpeg"
)

func makePassingProbeReport() ProbeReport {
	frames := []int{0, 7, 15, 29, 45}
	canvasPass1 := make([]FrameCaptureSample, 0, len(frames))
	canvasPass2 := make([]FrameCaptureSample, 0, len(frames))
	videoPass1 := make([]FrameCaptureSample, 0, len(frames))
	videoPass2 := make([]FrameCaptureSample, 0, len(frames))

	for _, f := range frames {
		canvasPass1 = append(canvasPass1, FrameCaptureSample{
			Frame:              f,
			SHA256:             fmt.Sprintf("canvas-hash-%02d", f),
			NonZeroPixels:      5000,
			UniqueSampleValues: 64,
			LumaMean:           100.5,
			LumaVariance:       350.2,
		})
		videoPass1 = append(videoPass1, FrameCaptureSample{
			Frame:              f,
			SHA256:             fmt.Sprintf("video-hash-%02d", f),
			NonZeroPixels:      5000,
			UniqueSampleValues: 64,
			LumaMean:           95.1,
			LumaVariance:       280.4,
		})
	}
	for _, f := range []int{45, 15, 0, 29, 7} {
		canvasPass2 = append(canvasPass2, FrameCaptureSample{
			Frame:              f,
			SHA256:             fmt.Sprintf("canvas-hash-%02d", f),
			NonZeroPixels:      5000,
			UniqueSampleValues: 64,
			LumaMean:           100.5,
			LumaVariance:       350.2,
		})
		videoPass2 = append(videoPass2, FrameCaptureSample{
			Frame:              f,
			SHA256:             fmt.Sprintf("video-hash-%02d", f),
			NonZeroPixels:      5000,
			UniqueSampleValues: 64,
			LumaMean:           95.1,
			LumaVariance:       280.4,
		})
	}

	return ProbeReport{
		ExpectedWidth:        320,
		ExpectedHeight:       180,
		ExpectedFPS:          30,
		ExpectedSampleFrames: frames,
		AssetRequests:        1,
		CSPViolations: []CSPViolationRecord{
			{EffectiveDirective: "connect-src", BlockedURI: "http://127.0.0.1:1/fetch", Disposition: "enforce"},
			{EffectiveDirective: "img-src", BlockedURI: "http://127.0.0.1:1/img.png", Disposition: "enforce"},
			{EffectiveDirective: "connect-src", BlockedURI: "ws://127.0.0.1:1/ws", Disposition: "enforce"},
		},
		NetworkIsolation: NetworkIsolationReport{
			CanaryFetch:        CheckResult{Name: "canary_fetch", Blocked: true},
			CanaryImage:        CheckResult{Name: "canary_img", Blocked: true},
			CanaryWebSocket:    CheckResult{Name: "canary_websocket", Blocked: true},
			HTTPSExternalFetch: CheckResult{Name: "https_external_fetch", Blocked: true},
		},
		PrivilegeIsolation: PrivilegeIsolationReport{
			WailsRuntime:      CheckResult{Name: "wails_runtime", Blocked: true, Status: 403},
			NodeMediaHTTP:     CheckResult{Name: "node_media_http", Blocked: true, Status: 403},
			UnauthorizedAsset: CheckResult{Name: "unauthorized_asset", Blocked: true, Status: 403},
			InvalidSession:    CheckResult{Name: "invalid_session", Blocked: true, Status: 403},
		},
		CanvasDeterminism: CanvasDeterminismReport{
			Width:        320,
			Height:       180,
			Seed:         42,
			SampleFrames: frames,
			Pass1:        canvasPass1,
			Pass2:        canvasPass2,
		},
		VideoSeek: VideoSeekReport{
			Skipped:      false,
			VideoWidth:   320,
			VideoHeight:  180,
			DurationSec:  2.0,
			SampleFrames: frames,
			Pass1:        videoPass1,
			Pass2:        videoPass2,
		},
	}
}

func TestEvaluateProbeReport(t *testing.T) {
	cases := []struct {
		name          string
		mutate        func(*ProbeReport)
		canaryHits    int64
		windowBlocked int64
		totalBlocked  int64
		requireVideo  bool
		wantOK        bool
	}{
		{
			name:          "valid full report",
			mutate:        func(_ *ProbeReport) {},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        true,
		},
		{
			name: "valid skipped video when not required",
			mutate: func(r *ProbeReport) {
				r.VideoSeek = VideoSeekReport{Skipped: true, SkipReason: "FFMPEG_UNAVAILABLE"}
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  false,
			wantOK:        true,
		},
		{
			name:          "canary hit detected by Go server",
			mutate:        func(_ *ProbeReport) {},
			canaryHits:    1,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name:          "insufficient middleware window blocks",
			mutate:        func(_ *ProbeReport) {},
			canaryHits:    0,
			windowBlocked: 1,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name:          "insufficient middleware total blocks",
			mutate:        func(_ *ProbeReport) {},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  3,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "network check unblocked",
			mutate: func(r *ProbeReport) {
				r.NetworkIsolation.CanaryWebSocket.Blocked = false
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "privilege check returned 200 instead of 403",
			mutate: func(r *ProbeReport) {
				r.PrivilegeIsolation.WailsRuntime.Status = 200
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "canvas hash mismatch between passes",
			mutate: func(r *ProbeReport) {
				r.CanvasDeterminism.Pass2[0].SHA256 = "different-hash"
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "video stuck on same frame hash",
			mutate: func(r *ProbeReport) {
				r.VideoSeek.Pass1[1].SHA256 = r.VideoSeek.Pass1[0].SHA256
				for i := range r.VideoSeek.Pass2 {
					if r.VideoSeek.Pass2[i].Frame == 7 {
						r.VideoSeek.Pass2[i].SHA256 = r.VideoSeek.Pass1[0].SHA256
					}
				}
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "blank video frame",
			mutate: func(r *ProbeReport) {
				r.VideoSeek.Pass1[0].NonZeroPixels = 0
				r.VideoSeek.Pass1[0].UniqueSampleValues = 1
				r.VideoSeek.Pass1[0].LumaVariance = 0
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "missing authorized asset request when video not skipped",
			mutate: func(r *ProbeReport) {
				r.AssetRequests = 0
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "insufficient csp violations recorded",
			mutate: func(r *ProbeReport) {
				r.CSPViolations = r.CSPViolations[:1]
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
		{
			name: "canvas pass2 not out of order",
			mutate: func(r *ProbeReport) {
				r.CanvasDeterminism.Pass2 = append([]FrameCaptureSample(nil), r.CanvasDeterminism.Pass1...)
			},
			canaryHits:    0,
			windowBlocked: 2,
			totalBlocked:  4,
			requireVideo:  true,
			wantOK:        false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := makePassingProbeReport()
			tc.mutate(&rep)
			EvaluateProbeReport(&rep, tc.canaryHits, tc.windowBlocked, tc.totalBlocked, tc.requireVideo)
			if rep.OK != tc.wantOK {
				t.Fatalf("rep.OK = %v, want %v (failures=%v)", rep.OK, tc.wantOK, rep.Failures)
			}
		})
	}
}

func TestSynthesizeProbeVideoWithLocalFFmpeg(t *testing.T) {
	tempDir := t.TempDir()
	outPath := filepath.Join(tempDir, "probe.mp4")

	src, err := SynthesizeProbeVideo(context.Background(), "", outPath, 320, 180, 30, 2)
	if errors.Is(err, port.ErrFFmpegUnavailable) {
		t.Skip("FFmpeg not available on this host")
	}
	if err != nil {
		t.Fatalf("SynthesizeProbeVideo failed: %v", err)
	}
	if src == "" {
		t.Fatal("expected non-empty ffmpeg source")
	}

	inspector := ffmpeg.NewInspector("", tempDir)
	info, err := inspector.Probe(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Probe failed: %v", err)
	}
	if info.Video == nil || info.Video.Width != 320 || info.Video.Height != 180 {
		t.Fatalf("unexpected stream info: %+v", info)
	}
	if info.DurationMs < 1800 || info.DurationMs > 2500 {
		t.Fatalf("unexpected durationMs = %d", info.DurationMs)
	}

	frameA := filepath.Join(tempDir, "frame_a.png")
	frameB := filepath.Join(tempDir, "frame_b.png")
	if _, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  outPath,
		OutputPath: frameA,
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       100,
		Format:     valueobject.FrameFormatPNG,
	}); err != nil {
		t.Fatalf("ExtractFrame A failed: %v", err)
	}
	if _, err := inspector.ExtractFrame(context.Background(), port.FrameExtractRequest{
		InputPath:  outPath,
		OutputPath: frameB,
		Mode:       valueobject.FrameExtractAtMs,
		AtMs:       1500,
		Format:     valueobject.FrameFormatPNG,
	}); err != nil {
		t.Fatalf("ExtractFrame B failed: %v", err)
	}

	bytesA, err := os.ReadFile(frameA)
	if err != nil {
		t.Fatal(err)
	}
	bytesB, err := os.ReadFile(frameB)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(bytesA, bytesB) {
		t.Fatal("expected distinct frames at 100ms and 1500ms")
	}
}
