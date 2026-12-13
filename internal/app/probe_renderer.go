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
	"audio-ui/internal/infra/renderer"

	"go.uber.org/zap"
)

type rendererProbeArtifact struct {
	Version         string                `json:"version"`
	CheckedAt       string                `json:"checkedAt"`
	Root            string                `json:"root"`
	Portable        bool                  `json:"portable"`
	WebView2Dir     string                `json:"webview2Dir"`
	WebView2Version string                `json:"webview2Version,omitempty"`
	FFmpegSource    string                `json:"ffmpegSource,omitempty"`
	Error           string                `json:"error,omitempty"`
	Probe           *renderer.ProbeReport `json:"probe,omitempty"`
	OK              bool                  `json:"ok"`
}

type rendererProbeRunner func(ctx context.Context, cfg renderer.ProbeConfig) (renderer.ProbeReport, error)

func runRendererProbe(
	ctx context.Context,
	layout valueobject.Layout,
	version string,
	webviewProbe port.WebView2Probe,
	logger *logging.Logger,
) int {
	return runRendererProbeWith(ctx, layout, version, webviewProbe, logger, renderer.RunOffscreenProbe)
}

func runRendererProbeWith(
	ctx context.Context,
	layout valueobject.Layout,
	version string,
	webviewProbe port.WebView2Probe,
	logger *logging.Logger,
	runner rendererProbeRunner,
) int {
	artifact := rendererProbeArtifact{
		Version:     version,
		CheckedAt:   time.Now().Format(time.RFC3339),
		Root:        layout.Root,
		Portable:    layout.Portable,
		WebView2Dir: layout.WebView2Dir,
	}

	webviewStatus := webviewProbe.Detect(ctx)
	artifact.WebView2Version = webviewStatus.Version

	if !webviewStatus.Installed {
		artifact.Error = "webview2 runtime missing: " + webviewStatus.Error
		artifact.OK = false
		writeRendererProbeArtifact(layout, artifact, logger)
		return 1
	}

	probeCfg := renderer.ProbeConfig{
		WebView2Dir:    layout.WebView2Dir,
		ToolsFFmpegDir: layout.FFmpegDir,
		TempRoot:       filepath.Join(layout.DataDir, "cache"),
		Timeout:        30 * time.Second,
	}
	report, err := runner(ctx, probeCfg)
	if err != nil {
		artifact.Error = err.Error()
		artifact.Probe = &report
		artifact.OK = false
		writeRendererProbeArtifact(layout, artifact, logger)
		return 1
	}

	artifact.FFmpegSource = report.FFmpegSource
	artifact.Probe = &report
	artifact.OK = report.OK
	if !writeRendererProbeArtifact(layout, artifact, logger) {
		return 1
	}

	if logger != nil {
		logger.Zap.Info("renderer probe completed",
			zap.Bool("ok", artifact.OK),
			zap.Int64("canary_hits", report.CanaryHits),
			zap.Int64("middleware_window_blocked", report.MiddlewareWindowBlocked),
			zap.Int64("middleware_total_blocked", report.MiddlewareTotalBlocked),
			zap.Bool("video_skipped", report.VideoSeek.Skipped),
		)
	}

	if !artifact.OK {
		return 1
	}
	return 0
}

func writeRendererProbeArtifact(layout valueobject.Layout, artifact rendererProbeArtifact, logger *logging.Logger) bool {
	payload, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		if logger != nil {
			logger.Zap.Error("renderer probe marshal failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "renderer-probe 序列化失败: %v\n", err)
		return false
	}
	fmt.Println(string(payload))

	reportPath := filepath.Join(layout.LogsDir, "renderer-probe.json")
	if err := os.MkdirAll(layout.LogsDir, 0o755); err != nil {
		if logger != nil {
			logger.Zap.Error("renderer probe logs dir failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "无法创建日志目录: %v\n", err)
		return false
	}
	tmpFile, err := os.CreateTemp(layout.LogsDir, "renderer-probe-*.json.tmp")
	if err != nil {
		if logger != nil {
			logger.Zap.Error("renderer probe temp file failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "无法创建探针临时报告: %v\n", err)
		return false
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(append(payload, '\n')); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		if logger != nil {
			logger.Zap.Error("renderer probe report write failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "无法写入探针报告: %v\n", err)
		return false
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		if logger != nil {
			logger.Zap.Error("renderer probe report close failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "无法关闭探针报告: %v\n", err)
		return false
	}
	if err := os.Rename(tmpPath, reportPath); err != nil {
		_ = os.Remove(tmpPath)
		if logger != nil {
			logger.Zap.Error("renderer probe report rename failed", zap.Error(err))
		}
		fmt.Fprintf(os.Stderr, "无法保存探针报告: %v\n", err)
		return false
	}
	return true
}
