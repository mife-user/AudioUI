package renderer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"audio-ui/internal/domain/port"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// RunOffscreenProbe launches an isolated offscreen WebView2 window alongside a hidden main anchor window
// sharing WebviewUserDataPath, verifies external network blocking and same-origin privilege isolation,
// and tests two-pass out-of-order frame determinism for both 2D Canvas and <video> seek capture.
func RunOffscreenProbe(ctx context.Context, cfg ProbeConfig) (ProbeReport, error) {
	cfg = cfg.Normalize()
	start := time.Now()

	report := ProbeReport{
		ExpectedWidth:        cfg.Width,
		ExpectedHeight:       cfg.Height,
		ExpectedFPS:          cfg.FPS,
		ExpectedSampleFrames: append([]int(nil), cfg.SampleFrames...),
	}

	// Start a local loopback canary HTTP server to verify zero external/non-wails requests escape WebView2.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return report, fmt.Errorf("start canary listener: %w", err)
	}
	var canaryHits atomic.Int64
	canarySrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			canaryHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("canary-hit"))
		}),
		ReadHeaderTimeout: 3 * time.Second,
	}
	go func() {
		_ = canarySrv.Serve(ln)
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = canarySrv.Shutdown(shutdownCtx)
	}()

	canaryURL := "http://" + ln.Addr().String()
	wsCanaryURL := "ws://" + ln.Addr().String() + "/ws"

	tempBase := strings.TrimSpace(cfg.TempRoot)
	if tempBase != "" {
		if err := os.MkdirAll(tempBase, 0o755); err != nil {
			return report, fmt.Errorf("create probe temp root: %w", err)
		}
	}
	tempDir, err := os.MkdirTemp(tempBase, "audioui-v3-0-probe-*")
	if err != nil {
		return report, fmt.Errorf("create probe temp dir: %w", err)
	}
	defer os.RemoveAll(tempDir)

	var assets []AuthorizedAsset
	hasVideo := false
	videoSkipped := false
	videoSkipReason := ""
	ffmpegSource := ""

	videoPath := filepath.Join(tempDir, "probe.mp4")
	src, err := SynthesizeProbeVideo(ctx, cfg.ToolsFFmpegDir, videoPath, cfg.Width, cfg.Height, cfg.FPS, 2)
	if err != nil {
		if errors.Is(err, port.ErrFFmpegUnavailable) && !cfg.RequireVideo {
			videoSkipped = true
			videoSkipReason = "FFMPEG_UNAVAILABLE"
		} else {
			return report, err
		}
	} else {
		hasVideo = true
		ffmpegSource = src
		assets = append(assets, AuthorizedAsset{
			ID:       "probe-video",
			FilePath: videoPath,
			FileName: "probe.mp4",
			MIMEType: "video/mp4",
		})
	}
	report.FFmpegSource = ffmpegSource

	registry := NewSessionRegistry()
	reportCh := make(chan []byte, 1)
	var reportOnce sync.Once

	var session *Session
	sessionCfg := SessionConfig{
		Assets:       assets,
		AllowedRoots: []string{tempDir},
		ScriptJS:     ProbeJSBytes(),
		OnReport: func(body []byte) error {
			var probeCheck ProbeReport
			if err := json.Unmarshal(body, &probeCheck); err != nil {
				return fmt.Errorf("invalid probe report json: %w", err)
			}
			copied := append([]byte(nil), body...)
			reportOnce.Do(func() {
				reportCh <- copied
			})
			return nil
		},
	}
	session, err = registry.Register(sessionCfg)
	if err != nil {
		return report, fmt.Errorf("register probe session: %w", err)
	}
	session.PageHTML = BuildProbeHTML(session.Token)
	defer registry.Unregister(session.Token)

	query := url.Values{}
	query.Set("session", session.Token)
	query.Set("canaryUrl", canaryURL)
	query.Set("wsCanaryUrl", wsCanaryURL)
	if hasVideo {
		query.Set("hasVideo", "1")
	} else {
		query.Set("hasVideo", "0")
	}
	query.Set("fps", strconv.Itoa(cfg.FPS))
	query.Set("width", strconv.Itoa(cfg.Width))
	query.Set("height", strconv.Itoa(cfg.Height))
	query.Set("seed", strconv.FormatUint(uint64(cfg.Seed), 10))
	query.Set("frames", joinInts(cfg.SampleFrames))
	probeURL := RendererHTTPPrefix + "probe.html?" + query.Encode()

	probeApp := application.New(application.Options{
		Name:        "AudioUI-Renderer-Probe",
		Description: "Offscreen WebView2 isolation and determinism probe",
		Assets: application.AssetOptions{
			Handler:    http.NotFoundHandler(),
			Middleware: NewSandboxMiddleware(registry),
		},
		Windows: application.WindowsOptions{
			WebviewUserDataPath:           cfg.WebView2Dir,
			DisableQuitOnLastWindowClosed: true,
		},
		ErrorHandler: func(err error) {
			if err == nil {
				return
			}
			reportOnce.Do(func() {
				fallback, _ := json.Marshal(ProbeReport{PageError: "wails error: " + err.Error()})
				reportCh <- fallback
			})
		},
	})

	// Hidden anchor window shares the exact same WebviewUserDataPath as the offscreen renderer window.
	probeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:   "main",
		Title:  "AudioUI Probe Anchor",
		Width:  320,
		Height: 180,
		Hidden: true,
		HTML:   "<!doctype html><html><body>anchor</body></html>",
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true,
			DisableMenu:     true,
			DisableIcon:     true,
		},
	})

	// Dedicated offscreen sandboxed renderer window positioned off-screen and non-activating
	// so WebView2 keeps visibilityState=visible without stealing focus or appearing on the taskbar.
	probeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                 OffscreenWindowName,
		Title:                "AudioUI Offscreen Renderer Probe",
		Width:                cfg.Width,
		Height:               cfg.Height,
		InitialPosition:      application.WindowXY,
		X:                    -32000,
		Y:                    -32000,
		Hidden:               false,
		Frameless:            true,
		DisableResize:        true,
		AllowSimpleEventEmit: false,
		EnableFileDrop:       false,
		URL:                  probeURL,
		Permissions: map[application.PermissionType]application.Permission{
			application.PermissionMicrophone:    application.PermissionDeny,
			application.PermissionCamera:        application.PermissionDeny,
			application.PermissionGeolocation:   application.PermissionDeny,
			application.PermissionNotifications: application.PermissionDeny,
			application.PermissionClipboardRead: application.PermissionDeny,
		},
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true,
			DisableMenu:     true,
			DisableIcon:     true,
			ExStyle:         offscreenWindowExStyle(),
		},
	})

	doneCh := make(chan struct{})
	runDone := make(chan struct{})
	var rawReport []byte
	var timedOut atomic.Bool
	var canceled atomic.Bool

	go func() {
		defer close(doneCh)
		timer := time.NewTimer(cfg.Timeout)
		defer timer.Stop()
		select {
		case data := <-reportCh:
			rawReport = data
		case <-timer.C:
			timedOut.Store(true)
		case <-ctx.Done():
			canceled.Store(true)
		case <-runDone:
			return
		}
		probeApp.Quit()
	}()

	runErr := probeApp.Run()
	close(runDone)
	if runErr != nil {
		report.PageError = "probe application run failed: " + runErr.Error()
	}
	<-doneCh

	if len(rawReport) > 0 {
		if err := json.Unmarshal(rawReport, &report); err != nil {
			report.PageError = "decode probe report failed: " + err.Error()
		}
	} else if report.PageError == "" {
		if canceled.Load() {
			report.PageError = fmt.Sprintf("renderer probe canceled: %v", ctx.Err())
		} else if timedOut.Load() {
			report.PageError = fmt.Sprintf("renderer probe timed out after %s without submitting report", cfg.Timeout)
		} else {
			report.PageError = "renderer probe exited without submitting report"
		}
	}

	report.ExpectedWidth = cfg.Width
	report.ExpectedHeight = cfg.Height
	report.ExpectedFPS = cfg.FPS
	report.ExpectedSampleFrames = append([]int(nil), cfg.SampleFrames...)
	report.FFmpegSource = ffmpegSource
	report.AssetRequests = session.AssetRequests()
	report.DurationMs = time.Since(start).Milliseconds()

	if videoSkipped {
		report.VideoSeek.Skipped = true
		report.VideoSeek.SkipReason = videoSkipReason
	}

	EvaluateProbeReport(
		&report,
		canaryHits.Load(),
		registry.BlockedWindowRequests(),
		registry.TotalBlockedRequests(),
		cfg.RequireVideo,
	)
	return report, nil
}

func joinInts(values []int) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ",")
}
