package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/logging"
	"audio-ui/internal/infra/paths"
	"audio-ui/internal/infra/renderer"
)

func TestRunRendererProbeWritesArtifactOnSuccessAndFailure(t *testing.T) {
	root := t.TempDir()
	layout := valueobject.Layout{
		Root:        root,
		DataDir:     filepath.Join(root, "data"),
		LogsDir:     filepath.Join(root, "logs"),
		WebView2Dir: filepath.Join(root, "webview2"),
		LogFile:     filepath.Join(root, "logs", "app.log"),
		ToolsDir:    filepath.Join(root, "tools"),
		FFmpegDir:   filepath.Join(root, "tools", "ffmpeg"),
		RootSource:  "exe",
		Portable:    true,
	}
	if err := paths.Ensure(layout); err != nil {
		t.Fatal(err)
	}
	logger, err := logging.New(layout.LogFile)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	// 1. Missing WebView2 writes ok=false and returns exit code 1.
	codeMissing := runRendererProbeWith(
		context.Background(),
		layout,
		"0.2.0",
		selfCheckWebView2{value: valueobject.WebView2Status{Installed: false, Error: "missing webview2"}},
		logger,
		func(context.Context, renderer.ProbeConfig) (renderer.ProbeReport, error) {
			t.Fatal("runner should not be called when WebView2 is missing")
			return renderer.ProbeReport{}, nil
		},
	)
	if codeMissing != 1 {
		t.Fatalf("codeMissing = %d, want 1", codeMissing)
	}

	// 2. Passing probe writes logs/renderer-probe.json with ok=true and returns 0.
	codePass := runRendererProbeWith(
		context.Background(),
		layout,
		"0.2.0",
		selfCheckWebView2{value: valueobject.WebView2Status{Installed: true, Version: "158.0"}},
		logger,
		func(context.Context, renderer.ProbeConfig) (renderer.ProbeReport, error) {
			return renderer.ProbeReport{
				OK:                      true,
				FFmpegSource:            "path",
				CanaryHits:              0,
				MiddlewareWindowBlocked: 2,
				MiddlewareTotalBlocked:  4,
			}, nil
		},
	)
	if codePass != 0 {
		t.Fatalf("codePass = %d, want 0", codePass)
	}

	raw, err := os.ReadFile(filepath.Join(layout.LogsDir, "renderer-probe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var artifact rendererProbeArtifact
	if err := json.Unmarshal(raw, &artifact); err != nil {
		t.Fatal(err)
	}
	if !artifact.OK || artifact.WebView2Version != "158.0" || artifact.FFmpegSource != "path" || artifact.Probe == nil || !artifact.Probe.OK {
		t.Fatalf("unexpected artifact: %+v", artifact)
	}

	// 3. Failing probe returns exit code 1.
	codeFail := runRendererProbeWith(
		context.Background(),
		layout,
		"0.2.0",
		selfCheckWebView2{value: valueobject.WebView2Status{Installed: true, Version: "158.0"}},
		logger,
		func(context.Context, renderer.ProbeConfig) (renderer.ProbeReport, error) {
			return renderer.ProbeReport{
				OK:       false,
				Failures: []string{"canary hit"},
			}, nil
		},
	)
	if codeFail != 1 {
		t.Fatalf("codeFail = %d, want 1", codeFail)
	}
}
