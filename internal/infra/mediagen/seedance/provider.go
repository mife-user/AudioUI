package seedance

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultHTTPTimeout       = 30 * time.Second
	defaultSubmitHTTPTimeout = 3 * time.Minute
	maxResponseBodyBytes     = 1 * 1024 * 1024
	maxProviderTaskIDSize    = 128
)

type Options struct {
	BaseURL    string
	HTTPClient *http.Client
	Secrets    port.SecretStore
}

// Provider implements port.VideoProvider for Volcengine Ark Seedance API.
type Provider struct {
	baseURL      string
	httpClient   *http.Client
	submitClient *http.Client
	secrets      port.SecretStore
}

func NewProvider(opts Options) *Provider {
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = valueobject.DefaultSeedanceBaseURL
	}
	client := opts.HTTPClient
	submitClient := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
		submitClient = &http.Client{Timeout: defaultSubmitHTTPTimeout}
	}
	return &Provider{
		baseURL:      baseURL,
		httpClient:   client,
		submitClient: submitClient,
		secrets:      opts.Secrets,
	}
}

func (p *Provider) ProviderID() string {
	return valueobject.ProviderSeedance
}

func (p *Provider) Capabilities(model string) (valueobject.VideoProviderCapabilities, error) {
	spec, err := valueobject.ResolveSeedanceModelSpec(model)
	if err != nil {
		return valueobject.VideoProviderCapabilities{}, err
	}
	return spec.Capabilities, nil
}

type submitContentItem struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Role     string          `json:"role,omitempty"`
	ImageURL *submitMediaURL `json:"image_url,omitempty"`
}

type submitMediaURL struct {
	URL string `json:"url"`
}

type submitRequest struct {
	Model         string              `json:"model"`
	Content       []submitContentItem `json:"content"`
	Resolution    string              `json:"resolution,omitempty"`
	Ratio         string              `json:"ratio,omitempty"`
	Duration      int                 `json:"duration,omitempty"`
	Seed          *int64              `json:"seed,omitempty"`
	GenerateAudio *bool               `json:"generate_audio,omitempty"`
	Watermark     *bool               `json:"watermark,omitempty"`
}

type submitResponse struct {
	ID    string    `json:"id"`
	Error *apiError `json:"error,omitempty"`
}

type pollResponse struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Content *struct {
		VideoURL string `json:"video_url"`
	} `json:"content,omitempty"`
	Error *apiError `json:"error,omitempty"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *Provider) Submit(ctx context.Context, req port.VideoGenRequest) (port.ProviderTaskHandle, error) {
	if err := ctx.Err(); err != nil {
		return port.ProviderTaskHandle{}, err
	}
	if _, err := valueobject.ResolveSeedanceModelSpec(req.Model); err != nil {
		return port.ProviderTaskHandle{}, err
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: prompt is empty", port.ErrVideoSubmitFailed)
	}
	apiKey, err := p.requireKey(ctx)
	if err != nil {
		return port.ProviderTaskHandle{}, err
	}

	content := make([]submitContentItem, 0, 1+len(req.Images))
	content = append(content, submitContentItem{
		Type: "text",
		Text: req.Prompt,
	})
	for _, img := range req.Images {
		dataURL, err := encodeLocalImageDataURL(img)
		if err != nil {
			return port.ProviderTaskHandle{}, fmt.Errorf("%w: %v", port.ErrVideoSubmitFailed, err)
		}
		content = append(content, submitContentItem{
			Type:     "image_url",
			Role:     string(img.Role),
			ImageURL: &submitMediaURL{URL: dataURL},
		})
	}

	genAudio := req.GenerateAudio
	watermark := req.Watermark
	payload := submitRequest{
		Model:         req.Model,
		Content:       content,
		Resolution:    string(req.Resolution),
		Ratio:         string(req.AspectRatio),
		Duration:      req.DurationSec,
		Seed:          req.Seed,
		GenerateAudio: &genAudio,
		Watermark:     &watermark,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: marshal request: %v", port.ErrVideoSubmitFailed, err)
	}

	endpoint := p.baseURL + "/contents/generations/tasks"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: %v", port.ErrVideoSubmitFailed, redactSecret(err.Error(), apiKey))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	respBody, statusCode, err := p.doRequest(p.submitClient, httpReq, apiKey)
	if err != nil {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: %v", port.ErrVideoSubmitFailed, err)
	}
	if statusCode < 200 || statusCode >= 300 {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: %s", port.ErrVideoSubmitFailed, formatHTTPError(statusCode, respBody, apiKey))
	}

	var parsed submitResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: invalid response json: %v", port.ErrVideoSubmitFailed, err)
	}
	id := strings.TrimSpace(parsed.ID)
	if id == "" || len(id) > maxProviderTaskIDSize {
		return port.ProviderTaskHandle{}, fmt.Errorf("%w: invalid provider task id", port.ErrVideoSubmitFailed)
	}
	return port.ProviderTaskHandle{ProviderTaskID: id}, nil
}

func (p *Provider) Poll(ctx context.Context, providerTaskID string) (port.ProviderTaskStatus, error) {
	if err := ctx.Err(); err != nil {
		return port.ProviderTaskStatus{}, err
	}
	id := strings.TrimSpace(providerTaskID)
	if id == "" {
		return port.ProviderTaskStatus{}, fmt.Errorf("%w: providerTaskId is empty", port.ErrVideoPollFailed)
	}
	apiKey, err := p.requireKey(ctx)
	if err != nil {
		return port.ProviderTaskStatus{}, err
	}

	endpoint := p.baseURL + "/contents/generations/tasks/" + url.PathEscape(id)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return port.ProviderTaskStatus{}, fmt.Errorf("%w: %v", port.ErrVideoPollFailed, redactSecret(err.Error(), apiKey))
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	respBody, statusCode, err := p.doRequest(p.httpClient, httpReq, apiKey)
	if err != nil {
		if ctx.Err() == nil {
			return port.ProviderTaskStatus{}, fmt.Errorf("%w: %w: %v", port.ErrVideoPollFailed, port.ErrVideoTransient, err)
		}
		return port.ProviderTaskStatus{}, fmt.Errorf("%w: %v", port.ErrVideoPollFailed, err)
	}
	if statusCode < 200 || statusCode >= 300 {
		if isTransientHTTPStatus(statusCode) {
			return port.ProviderTaskStatus{}, fmt.Errorf("%w: %w: %s", port.ErrVideoPollFailed, port.ErrVideoTransient, formatHTTPError(statusCode, respBody, apiKey))
		}
		return port.ProviderTaskStatus{}, fmt.Errorf("%w: %s", port.ErrVideoPollFailed, formatHTTPError(statusCode, respBody, apiKey))
	}

	var parsed pollResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return port.ProviderTaskStatus{}, fmt.Errorf("%w: invalid poll json: %v", port.ErrVideoPollFailed, err)
	}

	result := port.ProviderTaskStatus{
		ProviderTaskID: id,
	}
	if parsed.ID != "" {
		result.ProviderTaskID = parsed.ID
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Status)) {
	case "queued":
		result.Status = valueobject.MediaTaskQueued
	case "running":
		result.Status = valueobject.MediaTaskRunning
	case "succeeded":
		result.Status = valueobject.MediaTaskSucceeded
		if parsed.Content != nil {
			result.VideoURL = strings.TrimSpace(parsed.Content.VideoURL)
		}
		if result.VideoURL == "" {
			return port.ProviderTaskStatus{}, fmt.Errorf("%w: succeeded task missing content.video_url", port.ErrVideoPollFailed)
		}
	case "failed":
		result.Status = valueobject.MediaTaskFailed
		if parsed.Error != nil {
			result.ErrorCode = strings.TrimSpace(parsed.Error.Code)
			result.ErrorMessage = redactSecret(strings.TrimSpace(parsed.Error.Message), apiKey)
		}
		if result.ErrorMessage == "" {
			result.ErrorMessage = "remote task failed"
		}
	case "cancelled", "canceled":
		result.Status = valueobject.MediaTaskCanceled
	default:
		return port.ProviderTaskStatus{}, fmt.Errorf("%w: unknown remote status %q", port.ErrVideoPollFailed, parsed.Status)
	}
	return result, nil
}

func (p *Provider) Cancel(ctx context.Context, providerTaskID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := strings.TrimSpace(providerTaskID)
	if id == "" {
		return fmt.Errorf("%w: providerTaskId is empty", port.ErrVideoCancelFailed)
	}
	apiKey, err := p.requireKey(ctx)
	if err != nil {
		return err
	}

	endpoint := p.baseURL + "/contents/generations/tasks/" + url.PathEscape(id)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", port.ErrVideoCancelFailed, redactSecret(err.Error(), apiKey))
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	respBody, statusCode, err := p.doRequest(p.httpClient, httpReq, apiKey)
	if err != nil {
		return fmt.Errorf("%w: %v", port.ErrVideoCancelFailed, err)
	}
	if statusCode < 200 || statusCode >= 300 {
		return fmt.Errorf("%w: %s", port.ErrVideoCancelFailed, formatHTTPError(statusCode, respBody, apiKey))
	}
	return nil
}

func (p *Provider) requireKey(ctx context.Context) (string, error) {
	if p.secrets == nil {
		return "", port.ErrSecretNotConfigured
	}
	key, err := p.secrets.GetProviderKey(ctx, valueobject.ProviderSeedance)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(key) == "" {
		return "", port.ErrSecretNotConfigured
	}
	return key, nil
}

func (p *Provider) doRequest(client *http.Client, req *http.Request, apiKey string) ([]byte, int, error) {
	if client == nil {
		client = p.httpClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, errors.New(redactSecret(err.Error(), apiKey))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, errors.New(redactSecret(err.Error(), apiKey))
	}
	return body, resp.StatusCode, nil
}

func isTransientHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusRequestTimeout ||
		statusCode == http.StatusTooManyRequests ||
		statusCode >= http.StatusInternalServerError
}

func encodeLocalImageDataURL(img port.VideoInputImage) (string, error) {
	if img.Role != valueobject.EdgeRoleFirstFrame &&
		img.Role != valueobject.EdgeRoleLastFrame &&
		img.Role != valueobject.EdgeRoleReferenceImage {
		return "", fmt.Errorf("unsupported image slot role %q", img.Role)
	}
	info, err := os.Lstat(img.BlobPath)
	if err != nil {
		return "", fmt.Errorf("stat image blob: %v", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("image blob is not a regular file")
	}
	if info.Size() <= 0 || info.Size() > valueobject.MaxVideoReferenceUploadBytes {
		return "", fmt.Errorf("image size %d exceeds %d byte limit", info.Size(), valueobject.MaxVideoReferenceUploadBytes)
	}
	raw, err := os.ReadFile(img.BlobPath)
	if err != nil {
		return "", fmt.Errorf("read image blob: %v", err)
	}
	mimeType := strings.TrimSpace(img.MIMEType)
	if mimeType == "" {
		mimeType = "image/png"
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

func formatHTTPError(statusCode int, body []byte, apiKey string) string {
	var parsed struct {
		Error *apiError `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.Error != nil {
		code := strings.TrimSpace(parsed.Error.Code)
		msg := truncateRunes(redactSecret(strings.TrimSpace(parsed.Error.Message), apiKey), 512)
		if code != "" && msg != "" {
			return fmt.Sprintf("http %d (%s): %s", statusCode, code, msg)
		}
		if msg != "" {
			return fmt.Sprintf("http %d: %s", statusCode, msg)
		}
	}
	snippet := redactSecret(strings.TrimSpace(string(body)), apiKey)
	snippet = truncateRunes(snippet, 256)
	if snippet == "" {
		return fmt.Sprintf("http %d", statusCode)
	}
	return fmt.Sprintf("http %d: %s", statusCode, snippet)
}

func truncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

func redactSecret(text, apiKey string) string {
	if text == "" || apiKey == "" {
		return text
	}
	return strings.ReplaceAll(text, apiKey, "[REDACTED]")
}
