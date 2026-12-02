package aligner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type fakeSecretStore struct {
	keys map[string]string
}

func (f *fakeSecretStore) SetProviderKey(_ context.Context, provider, apiKey string) (valueobject.ProviderCredentialStatus, error) {
	if f.keys == nil {
		f.keys = map[string]string{}
	}
	f.keys[provider] = apiKey
	return valueobject.ProviderCredentialStatus{Provider: provider, Configured: true}, nil
}

func (f *fakeSecretStore) GetProviderKey(_ context.Context, provider string) (string, error) {
	v, ok := f.keys[provider]
	if !ok || v == "" {
		return "", port.ErrSecretNotConfigured
	}
	return v, nil
}

func (f *fakeSecretStore) DeleteProviderKey(_ context.Context, provider string) error {
	delete(f.keys, provider)
	return nil
}

func (f *fakeSecretStore) ProviderStatus(_ context.Context, provider string) (valueobject.ProviderCredentialStatus, error) {
	v := f.keys[provider]
	return valueobject.ProviderCredentialStatus{Provider: provider, Configured: v != ""}, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type fakeSignalProcessor struct {
	transcodeCalled bool
	samples         []int16
}

func (f *fakeSignalProcessor) TranscodeWAV16kMono(_ context.Context, inputPath, outputPath string) error {
	f.transcodeCalled = true
	data, err := os.ReadFile(inputPath)
	if err != nil {
		return err
	}
	return os.WriteFile(outputPath, data, 0o600)
}

func (f *fakeSignalProcessor) StreamMonoPCM16(_ context.Context, _ string, _ int, consume func([]int16) error) error {
	const chunk = 512
	for i := 0; i < len(f.samples); i += chunk {
		end := i + chunk
		if end > len(f.samples) {
			end = len(f.samples)
		}
		if err := consume(f.samples[i:end]); err != nil {
			return err
		}
	}
	return nil
}

func whisperBinName() string {
	if runtime.GOOS == "windows" {
		return "whisper-cli.exe"
	}
	return "whisper-cli"
}

func TestWhisperLocatorAndProbe(t *testing.T) {
	root := t.TempDir()
	whisperDir := filepath.Join(root, "tools", "whisper")

	// Missing directory
	probeMissing := NewWhisperProbeWith(NewWhisperLocator(whisperDir), nil)
	st := probeMissing.Detect(context.Background())
	if st.Installed || !strings.Contains(st.Error, "WHISPER_UNAVAILABLE") {
		t.Fatalf("expected unavailable status when dir missing, got %+v", st)
	}

	// Binary without model
	if err := os.MkdirAll(filepath.Join(whisperDir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(whisperDir, whisperBinName())
	if err := os.WriteFile(binPath, []byte("fake-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	stNoModel := probeMissing.Detect(context.Background())
	if stNoModel.Installed || stNoModel.BinaryPath != binPath || !strings.Contains(stNoModel.Error, "missing ggml model") {
		t.Fatalf("expected missing model status, got %+v", stNoModel)
	}

	// Multiple models -> prefers medium over tiny
	tinyModel := filepath.Join(whisperDir, "models", "ggml-tiny.bin")
	mediumModel := filepath.Join(whisperDir, "models", "ggml-medium.bin")
	if err := os.WriteFile(tinyModel, []byte("tiny"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mediumModel, []byte("medium"), 0o600); err != nil {
		t.Fatal(err)
	}

	probeOK := NewWhisperProbeWith(NewWhisperLocator(whisperDir), func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin != binPath {
			t.Fatalf("unexpected binary %s", bin)
		}
		return []byte("whisper.cpp v1.7.4 usage..."), nil
	})
	stOK := probeOK.Detect(context.Background())
	if !stOK.Installed || stOK.Source != "bundled" || stOK.ModelPath != mediumModel || !strings.Contains(stOK.Version, "v1.7.4") {
		t.Fatalf("unexpected ok whisper status: %+v", stOK)
	}
}

func TestWhisperCLIAlignerJSONAndSRTFallback(t *testing.T) {
	root := t.TempDir()
	whisperDir := filepath.Join(root, "tools", "whisper")
	if err := os.MkdirAll(whisperDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(whisperDir, whisperBinName())
	modelPath := filepath.Join(whisperDir, "ggml-base.bin")
	if err := os.WriteFile(binPath, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelPath, []byte("model"), 0o600); err != nil {
		t.Fatal(err)
	}
	audioPath := filepath.Join(root, "voice.mp3")
	if err := os.WriteFile(audioPath, []byte("mp3-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	proc := &fakeSignalProcessor{}
	aligner := NewWhisperCLIAligner(WhisperCLIOptions{
		Locator:   NewWhisperLocator(whisperDir),
		Processor: proc,
		TempRoot:  root,
		RunCommand: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			var outPrefix string
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "-of" {
					outPrefix = args[i+1]
				}
			}
			if outPrefix == "" {
				t.Fatalf("missing -of flag in args: %v", args)
			}
			payload := `{
				"result": {"language": "zh"},
				"transcription": [
					{
						"offsets": {"from": 0, "to": 1400},
						"text": " 你好世界 ",
						"tokens": [
							{"text": "[_BEG_]", "offsets": {"from": 0, "to": 0}},
							{"text": "你好", "offsets": {"from": 0, "to": 650}},
							{"text": "世界", "offsets": {"from": 650, "to": 1450}}
						]
					},
					{
						"offsets": {"from": 1500, "to": 3200},
						"text": "第二句",
						"tokens": [
							{"text": "第二句", "offsets": {"from": 1500, "to": 3200}}
						]
					}
				]
			}`
			if err := os.WriteFile(outPrefix+".json", []byte(payload), 0o600); err != nil {
				return nil, err
			}
			return []byte("ok"), nil
		},
	})

	if !aligner.Available(context.Background()) {
		t.Fatalf("expected WhisperCLIAligner to be available")
	}
	res, err := aligner.Align(context.Background(), port.AudioAlignmentRequest{
		AudioPath:  audioPath,
		DurationMs: 3000,
		Language:   "zh-CN",
		PromptText: "你好世界",
	})
	if err != nil {
		t.Fatalf("Align() error = %v", err)
	}
	if !proc.transcodeCalled {
		t.Fatalf("expected mp3 input to be transcoded to wav16k")
	}
	if res.Source != valueobject.TimingAlignWhisperCLI || res.Granularity != valueobject.TimingGranularityWord {
		t.Fatalf("unexpected align result metadata: %+v", res)
	}
	if len(res.Segments) != 2 || len(res.Segments[0].Words) != 2 || res.Segments[1].EndMs != 3000 {
		t.Fatalf("unexpected segments: %+v", res.Segments)
	}
	// Verify schema validity
	manifest := valueobject.TimingManifest{
		SchemaVersion:   1,
		Kind:            valueobject.OutputKindTiming,
		AudioArtifactID: "sha256:abc",
		DurationMs:      3000,
		Granularity:     res.Granularity,
		AlignSource:     res.Source,
		Language:        res.Language,
		Segments:        res.Segments,
		CreatedAt:       "2026-12-02T00:00:00Z",
	}
	raw, _ := json.Marshal(manifest)
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindTiming, raw); err != nil {
		t.Fatalf("timing@1 schema validation failed: %v", err)
	}

	// SRT fallback when JSON is absent
	srtAligner := NewWhisperCLIAligner(WhisperCLIOptions{
		Locator:   NewWhisperLocator(whisperDir),
		Processor: proc,
		TempRoot:  root,
		RunCommand: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "-of" {
					_ = os.WriteFile(args[i+1]+".srt", []byte("1\n00:00:00,000 --> 00:00:02,000\n回退字幕\n"), 0o600)
				}
			}
			return nil, nil
		},
	})
	srtRes, err := srtAligner.Align(context.Background(), port.AudioAlignmentRequest{
		AudioPath:  audioPath,
		DurationMs: 2500,
	})
	if err != nil {
		t.Fatalf("SRT fallback Align() error = %v", err)
	}
	if srtRes.Granularity != valueobject.TimingGranularitySegment || len(srtRes.Segments) != 1 || srtRes.Segments[0].Text != "回退字幕" {
		t.Fatalf("unexpected SRT fallback result: %+v", srtRes)
	}
}

func TestCloudASRAlignerMultipartAndRedaction(t *testing.T) {
	root := t.TempDir()
	audioPath := filepath.Join(root, "sample.mp3")
	if err := os.WriteFile(audioPath, []byte("fake-mp3-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	secretKey := "sk-asr-super-secret-9999"
	secrets := &fakeSecretStore{keys: map[string]string{valueobject.ASRProviderOpenAI: secretKey}}

	var capturedAuth string
	var capturedModel string
	var capturedRespFmt string
	var capturedLang string

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedAuth = r.Header.Get("Authorization")
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
				t.Fatalf("unexpected content-type: %s", r.Header.Get("Content-Type"))
			}
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("multipart read error: %v", err)
				}
				val, _ := io.ReadAll(p)
				switch p.FormName() {
				case "model":
					capturedModel = string(val)
				case "response_format":
					capturedRespFmt = string(val)
				case "language":
					capturedLang = string(val)
				}
			}
			body := `{
				"language": "zh",
				"duration": 2.4,
				"segments": [
					{"text": "音游作曲解析", "start": 0.0, "end": 2.4}
				],
				"words": [
					{"word": "音游", "start": 0.0, "end": 0.8},
					{"word": "作曲", "start": 0.8, "end": 1.6},
					{"word": "解析", "start": 1.6, "end": 2.5}
				]
			}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	aligner := NewCloudASRAligner(CloudASROptions{
		HTTPClient: client,
		Secrets:    secrets,
	})
	if !aligner.Available(context.Background()) {
		t.Fatalf("expected CloudASRAligner available when key configured")
	}
	res, err := aligner.Align(context.Background(), port.AudioAlignmentRequest{
		AudioPath:  audioPath,
		DurationMs: 2400,
		Language:   "zh-CN",
		BaseURL:    "https://api.example.com/v1",
	})
	if err != nil {
		t.Fatalf("CloudASR Align() error = %v", err)
	}
	if capturedAuth != "Bearer "+secretKey || capturedModel != "whisper-1" || capturedRespFmt != "verbose_json" || capturedLang != "zh" {
		t.Fatalf("unexpected multipart/auth fields: auth=%q model=%q fmt=%q lang=%q", capturedAuth, capturedModel, capturedRespFmt, capturedLang)
	}
	if res.Source != valueobject.TimingAlignCloudASR || res.Granularity != valueobject.TimingGranularityWord || len(res.Segments) != 1 || len(res.Segments[0].Words) != 3 {
		t.Fatalf("unexpected cloud ASR result: %+v", res)
	}

	// Secret redaction on HTTP 401
	errClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Body:       io.NopCloser(bytes.NewBufferString("invalid api key: " + secretKey)),
			}, nil
		}),
	}
	redactedAligner := NewCloudASRAligner(CloudASROptions{HTTPClient: errClient, Secrets: secrets})
	_, err = redactedAligner.Align(context.Background(), port.AudioAlignmentRequest{
		AudioPath:  audioPath,
		DurationMs: 2400,
	})
	if err == nil || strings.Contains(err.Error(), secretKey) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redacted error, got %v", err)
	}

	// Missing secret returns ErrSecretNotConfigured
	noKeyAligner := NewCloudASRAligner(CloudASROptions{HTTPClient: client, Secrets: &fakeSecretStore{}})
	if _, err := noKeyAligner.Align(context.Background(), port.AudioAlignmentRequest{AudioPath: audioPath, DurationMs: 2400}); !errors.Is(err, port.ErrSecretNotConfigured) {
		t.Fatalf("expected ErrSecretNotConfigured, got %v", err)
	}

	// Reject non-HTTPS / loopback BaseURL
	if _, err := aligner.Align(context.Background(), port.AudioAlignmentRequest{
		AudioPath:  audioPath,
		DurationMs: 2400,
		BaseURL:    "http://127.0.0.1:8000/v1",
	}); !errors.Is(err, valueobject.ErrAudioParamInvalid) {
		t.Fatalf("expected ErrAudioParamInvalid for loopback BaseURL, got %v", err)
	}

	// Reject HTTP 302 redirects without following or leaking Authorization header.
	redirectHits := 0
	redirectClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			redirectHits++
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"http://127.0.0.1:9000/leak"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		}),
	}
	redirectAligner := NewCloudASRAligner(CloudASROptions{HTTPClient: redirectClient, Secrets: secrets})
	_, err = redirectAligner.Align(context.Background(), port.AudioAlignmentRequest{
		AudioPath:  audioPath,
		DurationMs: 2400,
		BaseURL:    "https://api.example.com/v1",
	})
	if err == nil || !errors.Is(err, port.ErrAudioAlignFailed) || !strings.Contains(err.Error(), "redirects are forbidden") {
		t.Fatalf("expected redirect rejection error, got %v", err)
	}
	if redirectHits != 1 {
		t.Fatalf("expected redirect not to be followed, got %d requests", redirectHits)
	}
}

func TestSafeCloudASRDialContextBlocksPrivateAndCGNATIPs(t *testing.T) {
	dialCalled := false
	fakeDial := func(_ context.Context, _, addr string) (net.Conn, error) {
		dialCalled = true
		return nil, errors.New("dialed " + addr)
	}

	// Loopback DNS resolution blocked
	dialLoopback := newSafeCloudASRDialContext(
		func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		},
		fakeDial,
	)
	if _, err := dialLoopback(context.Background(), "tcp", "evil.example.com:443"); !errors.Is(err, valueobject.ErrAudioParamInvalid) {
		t.Fatalf("expected loopback IP rejection, got %v", err)
	}
	if dialCalled {
		t.Fatalf("dial must not be called for loopback IP")
	}

	// CGNAT 100.64.0.10 DNS resolution blocked
	dialCGNAT := newSafeCloudASRDialContext(
		func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("100.64.0.10")}}, nil
		},
		fakeDial,
	)
	if _, err := dialCGNAT(context.Background(), "tcp", "cgnat.example.com:443"); !errors.Is(err, valueobject.ErrAudioParamInvalid) {
		t.Fatalf("expected CGNAT IP rejection, got %v", err)
	}
	if dialCalled {
		t.Fatalf("dial must not be called for CGNAT IP")
	}

	// Public IP allowed to reach dialer
	dialPublic := newSafeCloudASRDialContext(
		func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("203.0.113.10")}}, nil
		},
		fakeDial,
	)
	_, err := dialPublic(context.Background(), "tcp", "api.example.com:443")
	if !dialCalled || err == nil || !strings.Contains(err.Error(), "203.0.113.10:443") {
		t.Fatalf("expected public IP to reach dialer, dialCalled=%v err=%v", dialCalled, err)
	}
}

func TestAnalyzeAudioSignalSilenceSplitAndBeats(t *testing.T) {
	// Construct 4 seconds @ 8000 Hz mono PCM16:
	// [0.2s..1.4s]: strong sine burst 1
	// [1.4s..2.2s]: silence (800ms pause)
	// [2.2s..3.6s]: strong sine burst 2 with rhythmic beat pulses at 2.2s, 2.7s, 3.2s
	const totalSec = 4
	samples := make([]int16, signalSampleRate*totalSec)
	addTone := func(startSec, endSec, amp float64) {
		lo := int(startSec * signalSampleRate)
		hi := int(endSec * signalSampleRate)
		for i := lo; i < hi && i < len(samples); i++ {
			v := amp * math.Sin(2*math.Pi*440*float64(i)/signalSampleRate)
			samples[i] = int16(v * 30000)
		}
	}
	addTone(0.2, 1.4, 0.7)
	addTone(2.2, 2.35, 0.95)
	addTone(2.35, 2.65, 0.25)
	addTone(2.7, 2.85, 0.95)
	addTone(2.85, 3.15, 0.25)
	addTone(3.2, 3.35, 0.95)
	addTone(3.35, 3.6, 0.25)

	proc := &fakeSignalProcessor{samples: samples}
	analysis, err := AnalyzeAudioSignal(context.Background(), proc, "dummy.wav", 4000, true, true)
	if err != nil {
		t.Fatalf("AnalyzeAudioSignal() error = %v", err)
	}
	if len(analysis.Intervals) != 2 {
		t.Fatalf("expected 2 speech intervals separated by silence, got %+v", analysis.Intervals)
	}
	if analysis.Intervals[0].EndMs >= 1600 || analysis.Intervals[1].StartMs <= 2000 {
		t.Fatalf("expected silence gap around [1400..2200], got %+v", analysis.Intervals)
	}
	if len(analysis.Beats) < 3 {
		t.Fatalf("expected at least 3 beat anchors, got %+v", analysis.Beats)
	}
	for i := 1; i < len(analysis.Beats); i++ {
		if analysis.Beats[i].AtMs <= analysis.Beats[i-1].AtMs {
			t.Fatalf("beats must strictly increase: %+v", analysis.Beats)
		}
	}

	// Narration mapped across speech islands skips the silent middle gap.
	narrationSegs := BuildSegmentsFromSpeechIntervals(analysis.Intervals, "第一句旁白。第二句旁白。", 4000)
	if len(narrationSegs) != 2 {
		t.Fatalf("expected 2 aligned narration segments, got %+v", narrationSegs)
	}
	if narrationSegs[0].EndMs >= narrationSegs[1].StartMs {
		t.Fatalf("expected second clause to start after silence gap, got %+v", narrationSegs)
	}

	// Validate full TimingManifest including beats against canonical timing@1 schema.
	manifest := valueobject.TimingManifest{
		SchemaVersion:   1,
		Kind:            valueobject.OutputKindTiming,
		AudioArtifactID: "sha256:testaudio",
		DurationMs:      4000,
		Granularity:     valueobject.TimingGranularitySegment,
		AlignSource:     valueobject.TimingAlignSilenceSplit,
		Segments:        narrationSegs,
		Beats:           analysis.Beats,
		CreatedAt:       "2026-12-02T00:00:00Z",
	}
	raw, _ := json.Marshal(manifest)
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindTiming, raw); err != nil {
		t.Fatalf("ValidateStructuredPayload(timing@1) failed: %v", err)
	}

	// Without narration text, produces labeled non-silent segments.
	rawSegs := BuildSegmentsFromSpeechIntervals(analysis.Intervals, "", 4000)
	if len(rawSegs) != 2 || rawSegs[0].Text != "语音片段 1" || rawSegs[1].Text != "语音片段 2" {
		t.Fatalf("unexpected unlabeled silence-split segments: %+v", rawSegs)
	}
}
