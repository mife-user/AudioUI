package openaitts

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

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type fakeSecretStore struct {
	keys map[string]string
}

func (s *fakeSecretStore) GetProviderKey(_ context.Context, provider string) (string, error) {
	if k, ok := s.keys[provider]; ok && k != "" {
		return k, nil
	}
	return "", port.ErrSecretNotConfigured
}

func (s *fakeSecretStore) SetProviderKey(_ context.Context, _, _ string) (valueobject.ProviderCredentialStatus, error) {
	return valueobject.ProviderCredentialStatus{}, nil
}

func (s *fakeSecretStore) DeleteProviderKey(_ context.Context, _ string) error { return nil }

func (s *fakeSecretStore) ProviderStatus(_ context.Context, provider string) (valueobject.ProviderCredentialStatus, error) {
	_, ok := s.keys[provider]
	return valueobject.ProviderCredentialStatus{Provider: provider, Configured: ok}, nil
}

func TestOpenAITTSSynthesizeSuccessAndCustomBaseURL(t *testing.T) {
	var capturedURL, capturedAuth string
	var capturedBody speechRequest

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedURL = r.URL.String()
			capturedAuth = r.Header.Get("Authorization")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &capturedBody)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader([]byte("FAKE_WAV_BYTES"))),
				Header:     make(http.Header),
			}, nil
		}),
	}
	provider := NewProvider(Options{
		HTTPClient: client,
		Secrets:    &fakeSecretStore{keys: map[string]string{valueobject.TTSProviderOpenAI: "sk-secret-openai-9999"}},
	})

	outPath := filepath.Join(t.TempDir(), "speech.wav")
	res, err := provider.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Model:      "tts-1-hd",
		Voice:      "nova",
		Text:       "你好，测试云端语音合成。",
		Speed:      1.15,
		Format:     valueobject.AudioFormatWAV,
		BaseURL:    "https://gateway.example.com/v1/",
		OutputPath: outPath,
	})
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if capturedURL != "https://gateway.example.com/v1/audio/speech" {
		t.Fatalf("endpoint = %q", capturedURL)
	}
	if capturedAuth != "Bearer sk-secret-openai-9999" {
		t.Fatalf("auth = %q", capturedAuth)
	}
	if capturedBody.Model != "tts-1-hd" || capturedBody.Voice != "nova" || capturedBody.ResponseFormat != "wav" {
		t.Fatalf("body = %+v", capturedBody)
	}
	got, err := os.ReadFile(res.OutputPath)
	if err != nil || string(got) != "FAKE_WAV_BYTES" {
		t.Fatalf("output = %q, err=%v", string(got), err)
	}
}

func TestOpenAITTSErrorRedactsSecretAndRejectsMissingKey(t *testing.T) {
	secret := "sk-live-super-secret-value"
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Body:       io.NopCloser(strings.NewReader("invalid key " + secret + " rejected")),
				Header:     make(http.Header),
			}, nil
		}),
	}
	provider := NewProvider(Options{
		HTTPClient: client,
		Secrets:    &fakeSecretStore{keys: map[string]string{valueobject.TTSProviderOpenAI: secret}},
	})
	_, err := provider.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       "hello",
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "fail.mp3"),
	})
	if !errors.Is(err, port.ErrTTSSynthesisFailed) {
		t.Fatalf("err = %v, want TTS_SYNTHESIS_FAILED", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked api key: %s", err.Error())
	}

	noKeyProvider := NewProvider(Options{
		HTTPClient: client,
		Secrets:    &fakeSecretStore{keys: map[string]string{}},
	})
	_, err = noKeyProvider.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       "hello",
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "nokey.mp3"),
	})
	if !errors.Is(err, port.ErrSecretNotConfigured) {
		t.Fatalf("missing key err = %v, want SECRET_NOT_CONFIGURED", err)
	}
}
