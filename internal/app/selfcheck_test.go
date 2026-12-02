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
)

type selfCheckCLI struct{ value valueobject.CLIStatus }

func (s selfCheckCLI) Detect(context.Context) valueobject.CLIStatus { return s.value }

type selfCheckWebView2 struct{ value valueobject.WebView2Status }

func (s selfCheckWebView2) Detect(context.Context) valueobject.WebView2Status { return s.value }

type selfCheckFFmpeg struct{ value valueobject.FFmpegStatus }

func (s selfCheckFFmpeg) Detect(context.Context) valueobject.FFmpegStatus { return s.value }

type selfCheckWhisper struct{ value valueobject.WhisperStatus }

func (s selfCheckWhisper) Detect(context.Context) valueobject.WhisperStatus { return s.value }

func TestRunSelfCheckWritesReport(t *testing.T) {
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

	exitCode := runSelfCheck(
		context.Background(),
		layout,
		"0.1.0",
		selfCheckCLI{value: valueobject.CLIStatus{Installed: false, Error: "missing"}},
		selfCheckWebView2{value: valueobject.WebView2Status{Installed: true, Version: "156"}},
		logger,
		selfCheckFFmpeg{value: valueobject.FFmpegStatus{
			Installed:   true,
			Source:      "bundled",
			FFmpegPath:  filepath.Join(layout.FFmpegDir, "ffmpeg.exe"),
			FFprobePath: filepath.Join(layout.FFmpegDir, "ffprobe.exe"),
			Version:     "8.1.1",
		}},
	)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0 when only CLI is missing", exitCode)
	}

	reportBytes, err := os.ReadFile(filepath.Join(layout.LogsDir, "self-check.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		OK       bool   `json:"ok"`
		ToolsDir string `json:"toolsDir"`
		CLI      struct {
			Installed bool `json:"installed"`
		} `json:"cli"`
		WebView2 struct {
			Installed bool `json:"installed"`
		} `json:"webview2"`
		FFmpeg struct {
			Installed bool   `json:"installed"`
			Source    string `json:"source"`
			Version   string `json:"version"`
		} `json:"ffmpeg"`
	}
	if err := json.Unmarshal(reportBytes, &report); err != nil {
		t.Fatal(err)
	}
	if !report.OK || report.CLI.Installed || !report.WebView2.Installed || !report.FFmpeg.Installed || report.FFmpeg.Source != "bundled" || report.ToolsDir != layout.ToolsDir {
		t.Fatalf("unexpected report: %+v", report)
	}

	// Missing FFmpeg must still preserve OK=true and exit 0 when WebView2 and dirs are ready.
	exitCodeMissing := runSelfCheckWithTools(
		context.Background(),
		layout,
		"0.1.0",
		selfCheckCLI{value: valueobject.CLIStatus{Installed: true}},
		selfCheckWebView2{value: valueobject.WebView2Status{Installed: true, Version: "156"}},
		selfCheckFFmpeg{value: valueobject.FFmpegStatus{Installed: false, Error: "FFMPEG_UNAVAILABLE"}},
		selfCheckWhisper{value: valueobject.WhisperStatus{Installed: true, Source: "bundled", Version: "v1.7.4 (ggml-base.bin)"}},
		logger,
	)
	if exitCodeMissing != 0 {
		t.Fatalf("exitCode without ffmpeg = %d, want 0", exitCodeMissing)
	}
	reportBytes2, err := os.ReadFile(filepath.Join(layout.LogsDir, "self-check.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report2 struct {
		Whisper struct {
			Installed bool   `json:"installed"`
			Source    string `json:"source"`
			Version   string `json:"version"`
		} `json:"whisper"`
	}
	if err := json.Unmarshal(reportBytes2, &report2); err != nil {
		t.Fatal(err)
	}
	if !report2.Whisper.Installed || report2.Whisper.Source != "bundled" {
		t.Fatalf("unexpected whisper self-check report: %+v", report2.Whisper)
	}
}

func TestRunSelfCheckFailsWithoutWebView2(t *testing.T) {
	root := t.TempDir()
	layout := valueobject.Layout{
		Root:        root,
		DataDir:     filepath.Join(root, "data"),
		LogsDir:     filepath.Join(root, "logs"),
		WebView2Dir: filepath.Join(root, "webview2"),
		LogFile:     filepath.Join(root, "logs", "app.log"),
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

	exitCode := runSelfCheck(
		context.Background(),
		layout,
		"0.1.0",
		selfCheckCLI{value: valueobject.CLIStatus{Installed: true}},
		selfCheckWebView2{value: valueobject.WebView2Status{Installed: false, Error: "missing"}},
		logger,
	)
	if exitCode != 1 {
		t.Fatalf("exitCode = %d, want 1 without WebView2", exitCode)
	}
}
