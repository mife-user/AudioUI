package openaitts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultHTTPTimeout    = 90 * time.Second
	maxErrorBodyBytes     = 64 * 1024
	maxErrorSnippetRunes  = 240
	maxAudioResponseBytes = valueobject.MaxImportAudioBytes
)

type Options struct {
	BaseURL    string
	HTTPClient *http.Client
	Secrets    port.SecretStore
}

// Provider implements port.TTSProvider for OpenAI-compatible /audio/speech endpoints.
type Provider struct {
	defaultBaseURL string
	httpClient     *http.Client
	secrets        port.SecretStore
}

func NewProvider(opts Options) *Provider {
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = valueobject.DefaultOpenAITTSBaseURL
	}
	client := opts.HTTPClient
	if client == nil {
		baseTransport, ok := http.DefaultTransport.(*http.Transport)
		var transport *http.Transport
		if ok {
			transport = baseTransport.Clone()
		} else {
			transport = &http.Transport{}
		}
		dialer := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		transport.DialContext = newSafeDialContext(net.DefaultResolver.LookupIPAddr, dialer.DialContext)
		client = &http.Client{
			Timeout:   defaultHTTPTimeout,
			Transport: transport,
		}
	}
	// Clone client config so CheckRedirect never mutates caller-supplied http.Client.
	cloned := *client
	cloned.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirects are forbidden for openai_tts")
	}
	return &Provider{
		defaultBaseURL: baseURL,
		httpClient:     &cloned,
		secrets:        opts.Secrets,
	}
}

func newSafeDialContext(
	lookup func(ctx context.Context, host string) ([]net.IPAddr, error),
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid target address %q: %v", valueobject.ErrAudioParamInvalid, address, err)
		}
		if ip := net.ParseIP(host); ip != nil {
			if valueobject.IsDisallowedAudioEndpointIP(ip) {
				return nil, fmt.Errorf("%w: disallowed target IP %s", valueobject.ErrAudioParamInvalid, ip.String())
			}
			return dial(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		ips, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%w: host %q resolved to no IP addresses", valueobject.ErrAudioParamInvalid, host)
		}
		for _, addr := range ips {
			if valueobject.IsDisallowedAudioEndpointIP(addr.IP) {
				return nil, fmt.Errorf("%w: host %q resolved to disallowed IP %s", valueobject.ErrAudioParamInvalid, host, addr.IP.String())
			}
		}
		var lastErr error
		for _, addr := range ips {
			conn, dialErr := dial(ctx, network, net.JoinHostPort(addr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

func (p *Provider) ProviderID() string {
	return valueobject.TTSProviderOpenAI
}

type speechRequest struct {
	Model          string  `json:"model"`
	Input          string  `json:"input"`
	Voice          string  `json:"voice"`
	ResponseFormat string  `json:"response_format"`
	Speed          float64 `json:"speed,omitempty"`
}

func (p *Provider) Synthesize(ctx context.Context, req port.TTSSynthesisRequest) (port.TTSSynthesisResult, error) {
	if err := ctx.Err(); err != nil {
		return port.TTSSynthesisResult{}, err
	}
	if p.secrets == nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: openai_tts secret store unavailable", port.ErrSecretNotConfigured)
	}
	apiKey, err := p.secrets.GetProviderKey(ctx, valueobject.TTSProviderOpenAI)
	if err != nil {
		return port.TTSSynthesisResult{}, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: narration text is empty", port.ErrAudioTextEmpty)
	}
	if runeCount := utf8.RuneCountInString(text); runeCount > valueobject.MaxOpenAITTSInputRunes {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: openai_tts input exceeds %d characters (got %d)", valueobject.ErrAudioParamInvalid, valueobject.MaxOpenAITTSInputRunes, runeCount)
	}
	if req.PitchHz != 0 || req.VolumePct != 0 {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: openai_tts does not support pitchHz or volumePct adjustments", valueobject.ErrAudioParamInvalid)
	}
	if strings.TrimSpace(req.OutputPath) == "" {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: outputPath is required", port.ErrInvalidInput)
	}
	format := req.Format.Normalize()
	switch format {
	case valueobject.AudioFormatMP3, valueobject.AudioFormatWAV, valueobject.AudioFormatFLAC, valueobject.AudioFormatAAC:
	default:
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: unsupported openai_tts format %q", valueobject.ErrAudioParamInvalid, req.Format)
	}

	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		baseURL = p.defaultBaseURL
	}
	validatedBaseURL, err := valueobject.ValidateAudioBaseURL(baseURL)
	if err != nil {
		return port.TTSSynthesisResult{}, err
	}
	baseURL = validatedBaseURL

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = valueobject.DefaultOpenAITTSModel
	}
	voice := strings.TrimSpace(req.Voice)
	if voice == "" {
		voice = valueobject.DefaultOpenAITTSVoice
	}
	speed := req.Speed
	if speed <= 0 {
		speed = valueobject.DefaultAudioSpeed
	}

	payload, err := json.Marshal(speechRequest{
		Model:          model,
		Input:          text,
		Voice:          voice,
		ResponseFormat: string(format),
		Speed:          speed,
	})
	if err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: encode request: %v", port.ErrTTSSynthesisFailed, err)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/audio/speech"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: build request: %v", port.ErrTTSSynthesisFailed, err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", valueobject.DefaultMediaMIMEType(string(format)))

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: %s", port.ErrTTSSynthesisFailed, redactKey(err.Error(), apiKey))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		msg := truncateRunes(redactKey(strings.TrimSpace(string(body)), apiKey), maxErrorSnippetRunes)
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: http %d: %s", port.ErrTTSSynthesisFailed, resp.StatusCode, msg)
	}

	outDir := filepath.Dir(req.OutputPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: create output dir: %v", port.ErrTTSSynthesisFailed, err)
	}
	tmpFile, err := os.CreateTemp(outDir, ".openaitts-*."+string(format))
	if err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: create temp output: %v", port.ErrTTSSynthesisFailed, err)
	}
	tmpPath := tmpFile.Name()
	closed := false
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		_ = os.Remove(tmpPath)
	}()

	written, err := io.Copy(tmpFile, io.LimitReader(resp.Body, maxAudioResponseBytes+1))
	if err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: stream response: %s", port.ErrTTSSynthesisFailed, redactKey(err.Error(), apiKey))
	}
	if written == 0 {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: empty audio response", port.ErrTTSSynthesisFailed)
	}
	if written > maxAudioResponseBytes {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: response exceeds %d bytes", port.ErrMediaTooLarge, maxAudioResponseBytes)
	}
	if err := tmpFile.Sync(); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: sync output: %v", port.ErrTTSSynthesisFailed, err)
	}
	if err := tmpFile.Close(); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: close output: %v", port.ErrTTSSynthesisFailed, err)
	}
	closed = true

	if err := os.Rename(tmpPath, req.OutputPath); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: finalize output: %v", port.ErrTTSSynthesisFailed, err)
	}
	return port.TTSSynthesisResult{
		OutputPath: req.OutputPath,
		Format:     format,
	}, nil
}

func redactKey(text, apiKey string) string {
	if apiKey == "" {
		return text
	}
	return strings.ReplaceAll(text, apiKey, "[REDACTED]")
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}
