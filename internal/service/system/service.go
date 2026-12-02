package system

import (
	"context"
	"sync"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

// Service aggregates the M0 environment probes and the recent-log view.
type Service struct {
	layout  valueobject.Layout
	version string
	cli     port.CLIProbe
	webview port.WebView2Probe
	ffmpeg  port.FFmpegProbe
	whisper port.WhisperProbe
	logs    port.LogTailer

	mu     sync.Mutex
	cached *valueobject.EnvironmentInfo
}

func New(
	layout valueobject.Layout,
	version string,
	cli port.CLIProbe,
	webview port.WebView2Probe,
	logs port.LogTailer,
	ffmpeg ...port.FFmpegProbe,
) *Service {
	var ffmpegProbe port.FFmpegProbe
	if len(ffmpeg) > 0 {
		ffmpegProbe = ffmpeg[0]
	}
	return &Service{
		layout:  layout,
		version: version,
		cli:     cli,
		webview: webview,
		ffmpeg:  ffmpegProbe,
		logs:    logs,
	}
}

func (s *Service) WithWhisperProbe(probe port.WhisperProbe) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.whisper = probe
	s.cached = nil
	return s
}

func (s *Service) Environment(ctx context.Context) valueobject.EnvironmentInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != nil {
		return *s.cached
	}
	return s.probeLocked(ctx)
}

func (s *Service) Refresh(ctx context.Context) valueobject.EnvironmentInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.probeLocked(ctx)
}

func (s *Service) probeLocked(ctx context.Context) valueobject.EnvironmentInfo {
	var ffmpegStatus valueobject.FFmpegStatus
	if s.ffmpeg != nil {
		ffmpegStatus = s.ffmpeg.Detect(ctx)
	}
	var whisperStatus valueobject.WhisperStatus
	if s.whisper != nil {
		whisperStatus = s.whisper.Detect(ctx)
	}
	info := valueobject.EnvironmentInfo{
		Version:   s.version,
		Layout:    s.layout,
		CLI:       s.cli.Detect(ctx),
		WebView2:  s.webview.Detect(ctx),
		FFmpeg:    ffmpegStatus,
		Whisper:   whisperStatus,
		CheckedAt: time.Now(),
	}
	s.cached = &info
	return info
}

func (s *Service) RecentLogs(ctx context.Context, limit int) ([]valueobject.LogEntry, error) {
	return s.logs.Tail(ctx, limit)
}
