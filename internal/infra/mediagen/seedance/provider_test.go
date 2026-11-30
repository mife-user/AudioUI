package seedance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type stubSecretStore struct {
	key string
	err error
}

func (s stubSecretStore) GetProviderKey(context.Context, string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	if s.key == "" {
		return "", port.ErrSecretNotConfigured
	}
	return s.key, nil
}

func (s stubSecretStore) SetProviderKey(context.Context, string, string) (valueobject.ProviderCredentialStatus, error) {
	return valueobject.ProviderCredentialStatus{}, nil
}

func (s stubSecretStore) DeleteProviderKey(context.Context, string) error {
	return nil
}

func (s stubSecretStore) ProviderStatus(context.Context, string) (valueobject.ProviderCredentialStatus, error) {
	return valueobject.ProviderCredentialStatus{}, nil
}

func TestProviderSubmitPollCancelAndKeyRedaction(t *testing.T) {
	ctx := context.Background()
	imgPath := filepath.Join(t.TempDir(), "first.png")
	if err := os.WriteFile(imgPath, []byte("fake-png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	const apiKey = "super-secret-ark-token-12345"
	var capturedSubmit submitRequest
	var capturedAuth string

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedAuth = r.Header.Get("Authorization")
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/contents/generations/tasks"):
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &capturedSubmit)
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"id":"cgt-20261129-001"}`)),
					Header:     make(http.Header),
				}, nil
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/contents/generations/tasks/cgt-20261129-001"):
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"id":"cgt-20261129-001","status":"succeeded","content":{"video_url":"https://cdn.example.com/out.mp4"}}`)),
					Header:     make(http.Header),
				}, nil
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/contents/generations/tasks/cgt-20261129-001"):
				return &http.Response{
					StatusCode: http.StatusNoContent,
					Body:       io.NopCloser(strings.NewReader("")),
					Header:     make(http.Header),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"BAD","message":"failed with ` + apiKey + `"}}`)),
					Header:     make(http.Header),
				}, nil
			}
		}),
	}

	provider := NewProvider(Options{
		BaseURL:    "https://ark.mock.local/api/v3",
		HTTPClient: client,
		Secrets:    stubSecretStore{key: apiKey},
	})

	seed := int64(42)
	handle, err := provider.Submit(ctx, port.VideoGenRequest{
		TaskID:        "mt_1",
		Model:         valueobject.DefaultSeedanceModel,
		Prompt:        "镜头推进",
		Resolution:    valueobject.VideoResolution720p,
		AspectRatio:   valueobject.VideoRatioAdaptive,
		DurationSec:   5,
		Seed:          &seed,
		GenerateAudio: true,
		Watermark:     false,
		Images: []port.VideoInputImage{
			{Role: valueobject.EdgeRoleFirstFrame, BlobPath: imgPath, MIMEType: "image/png"},
		},
	})
	if err != nil {
		t.Fatalf("Submit error = %v", err)
	}
	if handle.ProviderTaskID != "cgt-20261129-001" {
		t.Fatalf("ProviderTaskID = %q", handle.ProviderTaskID)
	}
	if capturedAuth != "Bearer "+apiKey {
		t.Fatalf("Authorization = %q", capturedAuth)
	}
	if capturedSubmit.Model != valueobject.DefaultSeedanceModel || capturedSubmit.Ratio != "adaptive" || len(capturedSubmit.Content) != 2 {
		t.Fatalf("unexpected submit payload: %+v", capturedSubmit)
	}
	if capturedSubmit.Content[1].Role != "first_frame" || !strings.HasPrefix(capturedSubmit.Content[1].ImageURL.URL, "data:image/png;base64,") {
		t.Fatalf("unexpected image content item: %+v", capturedSubmit.Content[1])
	}

	status, err := provider.Poll(ctx, handle.ProviderTaskID)
	if err != nil || status.Status != valueobject.MediaTaskSucceeded || status.VideoURL != "https://cdn.example.com/out.mp4" {
		t.Fatalf("Poll = %+v, err=%v", status, err)
	}

	if err := provider.Cancel(ctx, handle.ProviderTaskID); err != nil {
		t.Fatalf("Cancel error = %v", err)
	}

	// Secret redaction on error responses.
	_, pollErr := provider.Poll(ctx, "bad-id")
	if pollErr == nil || !errors.Is(pollErr, port.ErrVideoPollFailed) {
		t.Fatalf("expected VIDEO_POLL_FAILED, got %v", pollErr)
	}
	if strings.Contains(pollErr.Error(), apiKey) {
		t.Fatalf("error leaked raw api key: %s", pollErr.Error())
	}
	if !strings.Contains(pollErr.Error(), "[REDACTED]") {
		t.Fatalf("expected redacted marker in error: %s", pollErr.Error())
	}
}

func TestProviderMissingSecretRejected(t *testing.T) {
	provider := NewProvider(Options{Secrets: stubSecretStore{}})
	_, err := provider.Submit(context.Background(), port.VideoGenRequest{
		Model:  valueobject.DefaultSeedanceModel,
		Prompt: "test",
	})
	if !errors.Is(err, port.ErrSecretNotConfigured) {
		t.Fatalf("err = %v, want SECRET_NOT_CONFIGURED", err)
	}
}

func TestDownloaderEnforcesHTTPSAndStreams(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 11,
				Body:          io.NopCloser(strings.NewReader("video-bytes")),
				Header:        make(http.Header),
			}, nil
		}),
	}
	dl := NewDownloader(DownloaderOptions{HTTPClient: client})

	if err := dl.Download(context.Background(), "http://insecure.example.com/v.mp4", func(io.Reader) error {
		return nil
	}); !errors.Is(err, port.ErrVideoDownloadFailed) {
		t.Fatalf("expected https enforcement error, got %v", err)
	}

	var buf bytes.Buffer
	if err := dl.Download(context.Background(), "https://cdn.example.com/v.mp4", func(r io.Reader) error {
		_, err := io.Copy(&buf, r)
		return err
	}); err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if buf.String() != "video-bytes" {
		t.Fatalf("downloaded = %q", buf.String())
	}
}

func TestFormatHTTPErrorRedactsAcrossBoundaryAndPreservesUTF8(t *testing.T) {
	const apiKey = "sk-boundary-secret-token-99887766"
	body := strings.Repeat("中文", 85) + apiKey + "尾部说明"
	formatted := formatHTTPError(http.StatusBadRequest, []byte(body), apiKey)
	if strings.Contains(formatted, "sk-boundary") || strings.Contains(formatted, apiKey) {
		t.Fatalf("formatted error leaked api key prefix: %s", formatted)
	}
	if !strings.Contains(formatted, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in %s", formatted)
	}
	if !utf8.ValidString(formatted) {
		t.Fatalf("formatted error has invalid utf8: %q", formatted)
	}
}

func TestProviderPollTransientVsPermanentAndChunkedLimit(t *testing.T) {
	ctx := context.Background()
	const apiKey = "test-key"

	statusSeq := []int{http.StatusBadGateway, http.StatusTooManyRequests, http.StatusBadRequest}
	idx := 0
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Host == "cdn.example.com" {
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: -1,
					Body:          io.NopCloser(strings.NewReader("0123456789ABCDEF")),
					Header:        make(http.Header),
				}, nil
			}
			code := statusSeq[idx]
			idx++
			return &http.Response{
				StatusCode: code,
				Body:       io.NopCloser(strings.NewReader("err")),
				Header:     make(http.Header),
			}, nil
		}),
	}
	provider := NewProvider(Options{
		BaseURL:    "https://ark.mock.local/api/v3",
		HTTPClient: client,
		Secrets:    stubSecretStore{key: apiKey},
	})

	if _, err := provider.Poll(ctx, "cgt-1"); !errors.Is(err, port.ErrVideoTransient) || !errors.Is(err, port.ErrVideoPollFailed) {
		t.Fatalf("expected ErrVideoTransient + ErrVideoPollFailed for 502, got %v", err)
	}
	if _, err := provider.Poll(ctx, "cgt-1"); !errors.Is(err, port.ErrVideoTransient) {
		t.Fatalf("expected ErrVideoTransient for 429, got %v", err)
	}
	if _, err := provider.Poll(ctx, "cgt-1"); errors.Is(err, port.ErrVideoTransient) {
		t.Fatalf("expected non-transient error for 400, got %v", err)
	}

	dl := NewDownloader(DownloaderOptions{HTTPClient: client, MaxBytes: 8})
	err := dl.Download(ctx, "https://cdn.example.com/chunked.mp4", func(r io.Reader) error {
		_, copyErr := io.Copy(io.Discard, r)
		return copyErr
	})
	if !errors.Is(err, port.ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge for chunked overflow, got %v", err)
	}
}
