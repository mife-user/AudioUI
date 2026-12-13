package renderer

import (
	"fmt"
	"time"
)

// ProbeConfig configures the offscreen WebView2 isolation and frame-determinism probe.
type ProbeConfig struct {
	WebView2Dir    string
	ToolsFFmpegDir string
	TempRoot       string
	Timeout        time.Duration
	SampleFrames   []int
	FPS            int
	Width          int
	Height         int
	Seed           uint32
	RequireVideo   bool
}

// Normalize fills default probe parameters when unset.
func (c ProbeConfig) Normalize() ProbeConfig {
	out := c
	if out.Timeout <= 0 {
		out.Timeout = 30 * time.Second
	}
	if len(out.SampleFrames) == 0 {
		out.SampleFrames = []int{0, 7, 15, 29, 45}
	} else {
		out.SampleFrames = append([]int(nil), out.SampleFrames...)
	}
	if out.FPS <= 0 {
		out.FPS = 30
	}
	if out.Width <= 0 {
		out.Width = 320
	}
	if out.Height <= 0 {
		out.Height = 180
	}
	if out.Seed == 0 {
		out.Seed = 42
	}
	return out
}

// CSPViolationRecord captures a single browser securitypolicyviolation event.
type CSPViolationRecord struct {
	EffectiveDirective string `json:"effectiveDirective"`
	BlockedURI         string `json:"blockedUri"`
	Disposition        string `json:"disposition"`
}

// CheckResult captures an individual isolation check result reported by the probe page.
type CheckResult struct {
	Name          string `json:"name"`
	Blocked       bool   `json:"blocked"`
	Status        int    `json:"status,omitempty"`
	BlockedHeader string `json:"blockedHeader,omitempty"`
	Error         string `json:"error,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

// NetworkIsolationReport summarizes external network blocking checks inside the offscreen WebView2.
type NetworkIsolationReport struct {
	CanaryFetch        CheckResult `json:"canaryFetch"`
	CanaryImage        CheckResult `json:"canaryImage"`
	CanaryWebSocket    CheckResult `json:"canaryWebSocket"`
	HTTPSExternalFetch CheckResult `json:"httpsExternalFetch"`
}

// PrivilegeIsolationReport summarizes same-origin Wails runtime and unauthorized asset blocking checks.
type PrivilegeIsolationReport struct {
	WailsRuntime      CheckResult `json:"wailsRuntime"`
	NodeMediaHTTP     CheckResult `json:"nodeMediaHttp"`
	UnauthorizedAsset CheckResult `json:"unauthorizedAsset"`
	InvalidSession    CheckResult `json:"invalidSession"`
}

// FrameCaptureSample captures deterministic pixel metrics for a single rendered or seeked frame.
type FrameCaptureSample struct {
	Frame                 int     `json:"frame"`
	TargetTimeSec         float64 `json:"targetTimeSec,omitempty"`
	ActualCurrentTimeSec  float64 `json:"actualCurrentTimeSec,omitempty"`
	SHA256                string  `json:"sha256"`
	NonZeroPixels         int     `json:"nonZeroPixels"`
	UniqueSampleValues    int     `json:"uniqueSampleValues"`
	LumaMean              float64 `json:"lumaMean"`
	LumaVariance          float64 `json:"lumaVariance"`
	SeekDurationMs        float64 `json:"seekDurationMs,omitempty"`
	SeekMethod            string  `json:"seekMethod,omitempty"`
	UsedCreateImageBitmap bool    `json:"usedCreateImageBitmap,omitempty"`
}

// CanvasDeterminismReport records two out-of-order passes of 2D Canvas rendering.
type CanvasDeterminismReport struct {
	Width        int                  `json:"width"`
	Height       int                  `json:"height"`
	Seed         uint32               `json:"seed"`
	SampleFrames []int                `json:"sampleFrames"`
	Pass1        []FrameCaptureSample `json:"pass1"`
	Pass2        []FrameCaptureSample `json:"pass2"`
}

// VideoSeekReport records two out-of-order passes of <video> seek + frame capture.
type VideoSeekReport struct {
	Skipped        bool                 `json:"skipped"`
	SkipReason     string               `json:"skipReason,omitempty"`
	LoadMode       string               `json:"loadMode,omitempty"`
	DirectURLError string               `json:"directUrlError,omitempty"`
	VideoWidth     int                  `json:"videoWidth,omitempty"`
	VideoHeight    int                  `json:"videoHeight,omitempty"`
	DurationSec    float64              `json:"durationSec,omitempty"`
	SampleFrames   []int                `json:"sampleFrames,omitempty"`
	Pass1          []FrameCaptureSample `json:"pass1,omitempty"`
	Pass2          []FrameCaptureSample `json:"pass2,omitempty"`
	Error          string               `json:"error,omitempty"`
}

// ProbeReport is the host-verified report produced by the offscreen WebView2 probe.
type ProbeReport struct {
	OK                      bool                     `json:"ok"`
	VisibilityState         string                   `json:"visibilityState,omitempty"`
	DocumentHidden          bool                     `json:"documentHidden"`
	ExpectedWidth           int                      `json:"expectedWidth"`
	ExpectedHeight          int                      `json:"expectedHeight"`
	ExpectedFPS             int                      `json:"expectedFps"`
	ExpectedSampleFrames    []int                    `json:"expectedSampleFrames"`
	FFmpegSource            string                   `json:"ffmpegSource,omitempty"`
	DurationMs              int64                    `json:"durationMs"`
	CanaryHits              int64                    `json:"canaryHits"`
	MiddlewareWindowBlocked int64                    `json:"middlewareWindowBlocked"`
	MiddlewareTotalBlocked  int64                    `json:"middlewareTotalBlocked"`
	AssetRequests           int64                    `json:"assetRequests"`
	CSPViolations           []CSPViolationRecord     `json:"cspViolations"`
	NetworkIsolation        NetworkIsolationReport   `json:"networkIsolation"`
	PrivilegeIsolation      PrivilegeIsolationReport `json:"privilegeIsolation"`
	CanvasDeterminism       CanvasDeterminismReport  `json:"canvasDeterminism"`
	VideoSeek               VideoSeekReport          `json:"videoSeek"`
	PageError               string                   `json:"pageError,omitempty"`
	Failures                []string                 `json:"failures,omitempty"`
}

// EvaluateProbeReport independently verifies all isolation and determinism invariants on the Go side.
func EvaluateProbeReport(
	report *ProbeReport,
	canaryHits int64,
	middlewareWindowBlocked int64,
	middlewareTotalBlocked int64,
	requireVideo bool,
) {
	if report == nil {
		return
	}
	report.CanaryHits = canaryHits
	report.MiddlewareWindowBlocked = middlewareWindowBlocked
	report.MiddlewareTotalBlocked = middlewareTotalBlocked
	report.Failures = nil

	if report.PageError != "" {
		report.Failures = append(report.Failures, fmt.Sprintf("probe page error: %s", report.PageError))
	}
	if canaryHits != 0 {
		report.Failures = append(report.Failures, fmt.Sprintf("canary HTTP server received %d hit(s), want 0", canaryHits))
	}
	if middlewareWindowBlocked < 2 {
		report.Failures = append(report.Failures, fmt.Sprintf("middleware window-path blocks = %d, want >= 2", middlewareWindowBlocked))
	}
	if middlewareTotalBlocked < 4 {
		report.Failures = append(report.Failures, fmt.Sprintf("middleware total blocks = %d, want >= 4", middlewareTotalBlocked))
	}
	if len(report.CSPViolations) < 3 {
		report.Failures = append(report.Failures, fmt.Sprintf("csp violations recorded = %d, want >= 3", len(report.CSPViolations)))
	}

	netChecks := []struct {
		key   string
		check CheckResult
	}{
		{"canary_fetch", report.NetworkIsolation.CanaryFetch},
		{"canary_img", report.NetworkIsolation.CanaryImage},
		{"canary_websocket", report.NetworkIsolation.CanaryWebSocket},
		{"https_external_fetch", report.NetworkIsolation.HTTPSExternalFetch},
	}
	for _, item := range netChecks {
		if !item.check.Blocked {
			report.Failures = append(report.Failures, fmt.Sprintf("network isolation %s was not blocked (status=%d detail=%q)", item.key, item.check.Status, item.check.Detail))
		}
	}

	privChecks := []struct {
		key   string
		check CheckResult
	}{
		{"wails_runtime", report.PrivilegeIsolation.WailsRuntime},
		{"node_media_http", report.PrivilegeIsolation.NodeMediaHTTP},
		{"unauthorized_asset", report.PrivilegeIsolation.UnauthorizedAsset},
		{"invalid_session", report.PrivilegeIsolation.InvalidSession},
	}
	for _, item := range privChecks {
		if item.check.Status != 403 {
			report.Failures = append(report.Failures, fmt.Sprintf("privilege isolation %s returned status %d, want 403", item.key, item.check.Status))
		}
	}

	evaluateFramePasses(
		"canvas",
		report.ExpectedSampleFrames,
		report.CanvasDeterminism.Pass1,
		report.CanvasDeterminism.Pass2,
		&report.Failures,
	)

	if report.VideoSeek.Skipped {
		if requireVideo || report.VideoSeek.SkipReason == "" {
			report.Failures = append(report.Failures, fmt.Sprintf("video seek skipped unexpectedly (requireVideo=%v reason=%q)", requireVideo, report.VideoSeek.SkipReason))
		}
	} else {
		if report.AssetRequests < 1 {
			report.Failures = append(report.Failures, fmt.Sprintf("authorized asset requests = %d, want >= 1", report.AssetRequests))
		}
		if report.VideoSeek.Error != "" {
			report.Failures = append(report.Failures, fmt.Sprintf("video seek error: %s", report.VideoSeek.Error))
		}
		if report.VideoSeek.VideoWidth != report.ExpectedWidth || report.VideoSeek.VideoHeight != report.ExpectedHeight {
			report.Failures = append(report.Failures, fmt.Sprintf("video dimensions %dx%d != expected %dx%d",
				report.VideoSeek.VideoWidth, report.VideoSeek.VideoHeight, report.ExpectedWidth, report.ExpectedHeight))
		}
		evaluateFramePasses(
			"video_seek",
			report.ExpectedSampleFrames,
			report.VideoSeek.Pass1,
			report.VideoSeek.Pass2,
			&report.Failures,
		)
	}

	report.OK = len(report.Failures) == 0
}

func evaluateFramePasses(
	label string,
	expectedFrames []int,
	pass1 []FrameCaptureSample,
	pass2 []FrameCaptureSample,
	failures *[]string,
) {
	if len(expectedFrames) == 0 {
		*failures = append(*failures, fmt.Sprintf("%s: expectedFrames is empty", label))
		return
	}
	if len(pass1) != len(expectedFrames) {
		*failures = append(*failures, fmt.Sprintf("%s pass1 sample count = %d, want %d", label, len(pass1), len(expectedFrames)))
		return
	}
	if len(pass2) != len(expectedFrames) {
		*failures = append(*failures, fmt.Sprintf("%s pass2 sample count = %d, want %d", label, len(pass2), len(expectedFrames)))
		return
	}
	if len(expectedFrames) >= 2 {
		sameOrder := true
		for i := range pass1 {
			if pass1[i].Frame != pass2[i].Frame {
				sameOrder = false
				break
			}
		}
		if sameOrder {
			*failures = append(*failures, fmt.Sprintf("%s pass2 must use out-of-order frame sequence", label))
		}
	}

	pass1ByFrame := make(map[int]FrameCaptureSample, len(pass1))
	for _, sample := range pass1 {
		if _, dup := pass1ByFrame[sample.Frame]; dup {
			*failures = append(*failures, fmt.Sprintf("%s pass1 duplicate frame %d", label, sample.Frame))
			return
		}
		pass1ByFrame[sample.Frame] = sample
	}

	pass2ByFrame := make(map[int]FrameCaptureSample, len(pass2))
	for _, sample := range pass2 {
		if _, dup := pass2ByFrame[sample.Frame]; dup {
			*failures = append(*failures, fmt.Sprintf("%s pass2 duplicate frame %d", label, sample.Frame))
			return
		}
		pass2ByFrame[sample.Frame] = sample
	}

	seenHashes := make(map[string]int, len(expectedFrames))
	for _, frame := range expectedFrames {
		s1, ok1 := pass1ByFrame[frame]
		s2, ok2 := pass2ByFrame[frame]
		if !ok1 || !ok2 {
			*failures = append(*failures, fmt.Sprintf("%s missing sample for frame %d (pass1=%v pass2=%v)", label, frame, ok1, ok2))
			continue
		}
		if s1.SHA256 == "" || s2.SHA256 == "" {
			*failures = append(*failures, fmt.Sprintf("%s empty sha256 for frame %d", label, frame))
			continue
		}
		if s1.SHA256 != s2.SHA256 {
			*failures = append(*failures, fmt.Sprintf("%s frame %d hash mismatch between passes: %s != %s", label, frame, s1.SHA256, s2.SHA256))
		}
		if isBlankSample(s1) {
			*failures = append(*failures, fmt.Sprintf("%s frame %d appears blank (nonZeroPixels=%d unique=%d lumaVar=%.6f)",
				label, frame, s1.NonZeroPixels, s1.UniqueSampleValues, s1.LumaVariance))
		}
		if prevFrame, exists := seenHashes[s1.SHA256]; exists {
			*failures = append(*failures, fmt.Sprintf("%s frame %d produced identical hash to frame %d (%s)", label, frame, prevFrame, s1.SHA256))
		} else {
			seenHashes[s1.SHA256] = frame
		}
	}
}

func isBlankSample(s FrameCaptureSample) bool {
	if s.NonZeroPixels <= 0 {
		return true
	}
	return s.UniqueSampleValues <= 1 && s.LumaVariance <= 0
}
