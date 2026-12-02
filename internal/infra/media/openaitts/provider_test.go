package openaitts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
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

func TestOpenAITTSBlocksRedirectsDisallowedDialIPsAndParamLimits(t *testing.T) {
	calls := 0
	redirectClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				hdr := make(http.Header)
				hdr.Set("Location", "http://127.0.0.1:8080/steal")
				return &http.Response{
					StatusCode: http.StatusTemporaryRedirect,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("redirect")),
					Request:    r,
				}, nil
			}
			t.Fatalf("redirect target was unexpectedly followed: %s", r.URL.String())
			return nil, errors.New("unexpected follow")
		}),
	}
	provider := NewProvider(Options{
		HTTPClient: redirectClient,
		Secrets:    &fakeSecretStore{keys: map[string]string{valueobject.TTSProviderOpenAI: "sk-secret-redirect-test"}},
	})
	if _, err := provider.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       "redirect guard test",
		Format:     valueobject.AudioFormatMP3,
		BaseURL:    "https://gateway.example.com/v1",
		OutputPath: filepath.Join(t.TempDir(), "redir.mp3"),
	}); !errors.Is(err, port.ErrTTSSynthesisFailed) {
		t.Fatalf("redirect err = %v, want TTS_SYNTHESIS_FAILED", err)
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 HTTP request before blocking redirect, got %d", calls)
	}

	// Verify input length > 4096 and non-zero pitchHz are rejected before any HTTP call.
	if _, err := provider.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       strings.Repeat("字", valueobject.MaxOpenAITTSInputRunes+1),
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "too_long.mp3"),
	}); !errors.Is(err, valueobject.ErrAudioParamInvalid) {
		t.Fatalf("too long input err = %v, want AUDIO_PARAM_INVALID", err)
	}
	if _, err := provider.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       "hello",
		PitchHz:    10,
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "pitch.mp3"),
	}); !errors.Is(err, valueobject.ErrAudioParamInvalid) {
		t.Fatalf("non-zero pitch err = %v, want AUDIO_PARAM_INVALID", err)
	}

	// Verify safe dialer rejects domains resolving to loopback, private, or CGNAT IPs.
	for _, resolvedIP := range []string{"127.0.0.1", "192.168.1.20", "100.64.2.3"} {
		dialed := false
		safeDial := newSafeDialContext(
			func(_ context.Context, _ string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP(resolvedIP)}}, nil
			},
			func(_ context.Context, _, _ string) (net.Conn, error) {
				dialed = true
				return nil, nil
			},
		)
		if _, err := safeDial(context.Background(), "tcp", "rebind.example.com:443"); !errors.Is(err, valueobject.ErrAudioParamInvalid) {
			t.Fatalf("safeDial(%s) err = %v, want AUDIO_PARAM_INVALID", resolvedIP, err)
		}
		if dialed {
			t.Fatalf("safeDial(%s) unexpectedly dialed disallowed IP", resolvedIP)
		}
	}
}
