package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/logging"

	"go.uber.org/zap"
)

type selfCheckReport struct {
	Version     string          `json:"version"`
	CheckedAt   string          `json:"checkedAt"`
	Root        string          `json:"root"`
	RootSource  string          `json:"rootSource"`
	Portable    bool            `json:"portable"`
	DataDir     string          `json:"dataDir"`
	LogsDir     string          `json:"logsDir"`
	LogFile     string          `json:"logFile"`
	WebView2Dir string          `json:"webview2Dir"`
	ToolsDir    string          `json:"toolsDir"`
	Directories map[string]bool `json:"directories"`
	CLI         cliReport       `json:"cli"`
	WebView2    webView2Report  `json:"webview2"`
	FFmpeg      ffmpegReport    `json:"ffmpeg"`
	Whisper     whisperReport   `json:"whisper"`
	OK          bool            `json:"ok"`
}

type cliReport struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Error     string `json:"error"`
}

type webView2Report struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Error     string `json:"error"`
}

type ffmpegReport struct {
	Installed   bool   `json:"installed"`
	Source      string `json:"source"`
	FFmpegPath  string `json:"ffmpegPath"`
	FFprobePath string `json:"ffprobePath"`
	Version     string `json:"version"`
	Error       string `json:"error"`
}

type whisperReport struct {
	Installed  bool   `json:"installed"`
	Source     string `json:"source"`
	BinaryPath string `json:"binaryPath"`
	ModelPath  string `json:"modelPath"`
	Version    string `json:"version"`
	Error      string `json:"error"`
}

func runSelfCheck(
	ctx context.Context,
	layout valueobject.Layout,
	version string,
	cliProbe port.CLIProbe,
	webviewProbe port.WebView2Probe,
	logger *logging.Logger,
	ffmpegProbe ...port.FFmpegProbe,
) int {
	var ff port.FFmpegProbe
	if len(ffmpegProbe) > 0 {
		ff = ffmpegProbe[0]
	}
	return runSelfCheckWithTools(ctx, layout, version, cliProbe, webviewProbe, ff, nil, logger)
}

func runSelfCheckWithTools(
	ctx context.Context,
	layout valueobject.Layout,
	version string,
	cliProbe port.CLIProbe,
	webviewProbe port.WebView2Probe,
	ffmpegProbe port.FFmpegProbe,
	whisperProbe port.WhisperProbe,
	logger *logging.Logger,
) int {
	cli := cliProbe.Detect(ctx)
	webview := webviewProbe.Detect(ctx)
	var ffmpegStatus valueobject.FFmpegStatus
	if ffmpegProbe != nil {
		ffmpegStatus = ffmpegProbe.Detect(ctx)
	}
	var whisperStatus valueobject.WhisperStatus
	if whisperProbe != nil {
		whisperStatus = whisperProbe.Detect(ctx)
	}

	directories := map[string]bool{
		"data":     isDir(layout.DataDir),
		"logs":     isDir(layout.LogsDir),
		"webview2": isDir(layout.WebView2Dir),
	}

	report := selfCheckReport{
		Version:     version,
		CheckedAt:   time.Now().Format(time.RFC3339),
		Root:        layout.Root,
		RootSource:  layout.RootSource,
		Portable:    layout.Portable,
		DataDir:     layout.DataDir,
		LogsDir:     layout.LogsDir,
		LogFile:     layout.LogFile,
		WebView2Dir: layout.WebView2Dir,
		ToolsDir:    layout.ToolsDir,
		Directories: directories,
		CLI: cliReport{
			Installed: cli.Installed,
			Path:      cli.Path,
			Version:   cli.Version,
			Error:     cli.Error,
		},
		WebView2: webView2Report{
			Installed: webview.Installed,
			Path:      webview.Path,
			Version:   webview.Version,
			Error:     webview.Error,
		},
		FFmpeg: ffmpegReport{
			Installed:   ffmpegStatus.Installed,
			Source:      ffmpegStatus.Source,
			FFmpegPath:  ffmpegStatus.FFmpegPath,
			FFprobePath: ffmpegStatus.FFprobePath,
			Version:     ffmpegStatus.Version,
			Error:       ffmpegStatus.Error,
		},
		Whisper: whisperReport{
			Installed:  whisperStatus.Installed,
			Source:     whisperStatus.Source,
			BinaryPath: whisperStatus.BinaryPath,
			ModelPath:  whisperStatus.ModelPath,
			Version:    whisperStatus.Version,
			Error:      whisperStatus.Error,
		},
	}
	report.OK = webview.Installed && directories["data"] && directories["logs"] && directories["webview2"]

	payload, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		logger.Zap.Error("self-check marshal failed", zap.Error(err))
		fmt.Fprintf(os.Stderr, "self-check 失败: %v\n", err)
		return 1
	}
	fmt.Println(string(payload))

	reportPath := filepath.Join(layout.LogsDir, "self-check.json")
	if err := os.WriteFile(reportPath, append(payload, '\n'), 0o644); err != nil {
		logger.Zap.Error("self-check report write failed", zap.Error(err))
		fmt.Fprintf(os.Stderr, "无法写入自检报告: %v\n", err)
		return 1
	}

	logger.Zap.Info("self-check completed",
		zap.Bool("ok", report.OK),
		zap.Bool("cli_installed", cli.Installed),
		zap.Bool("webview2_installed", webview.Installed),
		zap.Bool("ffmpeg_installed", ffmpegStatus.Installed),
		zap.String("ffmpeg_source", ffmpegStatus.Source),
		zap.String("report", reportPath),
	)

	if !report.OK {
		return 1
	}
	return 0
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
