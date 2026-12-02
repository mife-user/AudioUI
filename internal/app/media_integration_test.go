package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/handler"
	"audio-ui/internal/infra/ffmpeg"
	"audio-ui/internal/infra/media/edgetts"
	"audio-ui/internal/infra/media/openaitts"
	"audio-ui/internal/infra/paths"
	"audio-ui/internal/infra/persistence"
	"audio-ui/internal/infra/secrets"
	"audio-ui/internal/service/media"
	"audio-ui/internal/service/mediagen"
	"audio-ui/internal/service/workflow"

	"go.uber.org/zap"
)

type replayEdgeConn struct {
	frames []struct {
		isBinary bool
		payload  []byte
	}
	idx int
}

func (c *replayEdgeConn) WriteText(_ context.Context, _ []byte) error { return nil }

func (c *replayEdgeConn) ReadFrame(_ context.Context) (bool, []byte, error) {
	if c.idx >= len(c.frames) {
		return false, nil, io.EOF
	}
	f := c.frames[c.idx]
	c.idx++
	return f.isBinary, f.payload, nil
}

func (c *replayEdgeConn) Close() error { return nil }

type openAIMockRT struct {
	wavBytes []byte
}

func (rt openAIMockRT) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/audio/speech") {
		return &http.Response{
			StatusCode:    http.StatusOK,
			ContentLength: int64(len(rt.wavBytes)),
			Body:          io.NopCloser(bytes.NewReader(rt.wavBytes)),
			Header:        make(http.Header),
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusNotFound,
		Body:       io.NopCloser(strings.NewReader("not found")),
		Header:     make(http.Header),
	}, nil
}

func TestMediaAudioRealFFmpegDPAPIAndRangeStreamEndToEnd(t *testing.T) {
	ctx := context.Background()
	tc, err := ffmpeg.NewLocator("").Locate()
	if err != nil {
		t.Skipf("ffmpeg unavailable for integration test: %v", err)
	}

	// Generate real 1.5s MP3 and WAV fixtures using local FFmpeg.
	fixtureDir := t.TempDir()
	sampleMP3 := filepath.Join(fixtureDir, "sample.mp3")
	sampleWAV := filepath.Join(fixtureDir, "sample.wav")
	if out, err := exec.CommandContext(ctx, tc.FFmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1.5",
		"-c:a", "libmp3lame", "-b:a", "64k", sampleMP3,
	).CombinedOutput(); err != nil {
		t.Fatalf("generate sample mp3: %v: %s", err, string(out))
	}
	if out, err := exec.CommandContext(ctx, tc.FFmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=523:duration=1.5",
		"-c:a", "pcm_s16le", sampleWAV,
	).CombinedOutput(); err != nil {
		t.Fatalf("generate sample wav: %v: %s", err, string(out))
	}
	mp3Bytes, err := os.ReadFile(sampleMP3)
	if err != nil {
		t.Fatal(err)
	}
	wavBytes, err := os.ReadFile(sampleWAV)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	layout, err := paths.NewResolverWith(
		func() (string, error) { return filepath.Join(root, "audio-ui.exe"), nil },
		func(string) string { return "" },
	).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(layout); err != nil {
		t.Fatal(err)
	}

	projSetup := newProjectSetup(layout, zap.NewNop(), nil)
	wfSetup := newWorkflowSetup(layout, projSetup.service, nil)
	secretStore := secrets.NewDPAPISecretStore(layout.SecretsFile)
	inspector := ffmpeg.NewInspector(layout.FFmpegDir, layout.DataDir)
	artProvider := persistence.NewArtifactStoreProvider(layout)
	mediaArtProvider := persistence.NewMediaArtifactStoreProvider(layout)

	// Build binary Edge audio frame from real FFmpeg MP3 bytes.
	hdr := []byte("Path:audio\r\nContent-Type:audio/mpeg\r\n")
	binFrame := make([]byte, 2+len(hdr)+len(mp3Bytes))
	binary.BigEndian.PutUint16(binFrame[:2], uint16(len(hdr)))
	copy(binFrame[2:], hdr)
	copy(binFrame[2+len(hdr):], mp3Bytes)

	edgeSynth := edgetts.NewSynthesizer(edgetts.Options{
		Dial: func(_ context.Context, _ string, _ http.Header) (edgetts.WSConn, error) {
			return &replayEdgeConn{
				frames: []struct {
					isBinary bool
					payload  []byte
				}{
					{
						isBinary: false,
						payload:  []byte("Path:audio.metadata\r\n\r\n{\"Metadata\":[{\"Type\":\"WordBoundary\",\"Data\":{\"Offset\":0,\"Duration\":7000000,\"text\":{\"Text\":\"音游\"}}},{\"Type\":\"WordBoundary\",\"Data\":{\"Offset\":7000000,\"Duration\":8000000,\"text\":{\"Text\":\"解析\"}}},{\"Type\":\"SentenceBoundary\",\"Data\":{\"Offset\":0,\"Duration\":15000000,\"text\":{\"Text\":\"音游解析\"}}}]}"),
					},
					{isBinary: true, payload: binFrame},
					{isBinary: false, payload: []byte("Path:turn.end\r\n\r\n")},
				},
			}, nil
		},
	})
	openAIProvider := openaitts.NewProvider(openaitts.Options{
		HTTPClient: &http.Client{Transport: openAIMockRT{wavBytes: wavBytes}},
		Secrets:    secretStore,
	})

	mediaSvc := media.New(media.Options{
		Layout:         layout,
		Workflow:       wfSetup.service,
		Artifacts:      artProvider,
		MediaArtifacts: mediaArtProvider,
		Secrets:        secretStore,
		TTSProviders: map[string]port.TTSProvider{
			valueobject.TTSProviderEdge:   edgeSynth,
			valueobject.TTSProviderOpenAI: openAIProvider,
		},
		Inspector: inspector,
	})
	mediaHandler := handler.NewMediaService(mediaSvc)

	mediaGenSvc := mediagen.New(mediagen.Options{
		Layout:         layout,
		Workflow:       wfSetup.service,
		Projects:       projSetup.service,
		Artifacts:      artProvider,
		MediaArtifacts: mediaArtProvider,
		Secrets:        secretStore,
		Inspector:      inspector,
	})

	proj, err := projSetup.service.New(ctx, "V2-1 音频闭环工程")
	if err != nil {
		t.Fatal(err)
	}
	pAfterAdd, err := wfSetup.service.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "主旁白",
		Params: entity.NodeParams{
			Instruction: "音游解析",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAdd.Nodes[len(pAfterAdd.Nodes)-1]

	// 1. Edge TTS synthesis -> real FFprobe -> CAS audio + timing@1 + .srt + audio_bundle@1
	receipt1, err := mediaHandler.SynthesizeAudio(handler.SynthesizeAudioRequest{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	})
	if err != nil {
		t.Fatalf("SynthesizeAudio(edge_tts) error = %v", err)
	}
	if receipt1.NodeID != audioNode.ID {
		t.Fatalf("unexpected receipt: %+v", receipt1)
	}

	detail1, err := wfSetup.service.GetNodeAssetVersion(ctx, audioNode.ID, 1, proj.ID)
	if err != nil {
		t.Fatalf("GetNodeAssetVersion(v1) error = %v", err)
	}
	var bundle1 valueobject.AudioBundleManifest
	if err := json.Unmarshal([]byte(detail1.Payload), &bundle1); err != nil {
		t.Fatal(err)
	}
	if bundle1.DurationMs < 1400 || bundle1.DurationMs > 1700 {
		t.Fatalf("expected ~1500ms probed mp3 duration, got %d", bundle1.DurationMs)
	}

	timing1, err := mediaHandler.GetNodeTiming(handler.GetNodeTimingRequest{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
		Version:   1,
	})
	if err != nil {
		t.Fatalf("GetNodeTiming(v1) error = %v", err)
	}
	if timing1.Granularity != valueobject.TimingGranularityWord || len(timing1.Segments) != 1 || len(timing1.Segments[0].Words) != 2 {
		t.Fatalf("unexpected timing1: %+v", timing1)
	}

	// Verify /__audioui__/media serves audio Range (206) and .srt (200)
	mw := handler.NewNodeMediaMiddleware(func() *mediagen.Service { return mediaGenSvc })(http.NotFoundHandler())
	reqAudio := httptest.NewRequest(http.MethodGet, handler.NodeMediaHTTPPath+"?projectId="+proj.ID+"&nodeId="+audioNode.ID+"&version=1&asset=primary", nil)
	reqAudio.Header.Set("Range", "bytes=0-127")
	recAudio := httptest.NewRecorder()
	mw.ServeHTTP(recAudio, reqAudio)
	if recAudio.Code != http.StatusPartialContent || recAudio.Header().Get("Content-Type") != "audio/mpeg" || recAudio.Body.Len() != 128 {
		t.Fatalf("audio Range response: status=%d ct=%q len=%d", recAudio.Code, recAudio.Header().Get("Content-Type"), recAudio.Body.Len())
	}

	reqSRT := httptest.NewRequest(http.MethodGet, handler.NodeMediaHTTPPath+"?projectId="+proj.ID+"&nodeId="+audioNode.ID+"&version=1&asset=srt", nil)
	recSRT := httptest.NewRecorder()
	mw.ServeHTTP(recSRT, reqSRT)
	if recSRT.Code != http.StatusOK || recSRT.Header().Get("Content-Type") != "application/x-subrip" || !strings.Contains(recSRT.Body.String(), "音游解析") {
		t.Fatalf("srt response: status=%d ct=%q body=%q", recSRT.Code, recSRT.Header().Get("Content-Type"), recSRT.Body.String())
	}

	// 2. OpenAI TTS with real Windows DPAPI secret storage -> v2
	if _, err := secretStore.SetProviderKey(ctx, valueobject.TTSProviderOpenAI, "sk-dpapi-test-openai-5678"); err != nil {
		t.Fatalf("SetProviderKey(openai_tts) error = %v", err)
	}
	if _, err := wfSetup.service.UpdateNodeParams(ctx, audioNode.ID, audioNode.Title, entity.NodeParams{
		Instruction: "第一段云端配音。第二段云端配音。",
		Audio: &entity.AudioNodeParams{
			Provider: valueobject.TTSProviderOpenAI,
			Model:    "tts-1",
			Voice:    "alloy",
			Format:   valueobject.AudioFormatWAV,
		},
	}, proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mediaHandler.SynthesizeAudio(handler.SynthesizeAudioRequest{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	}); err != nil {
		t.Fatalf("SynthesizeAudio(openai_tts) error = %v", err)
	}
	timing2, err := mediaHandler.GetNodeTiming(handler.GetNodeTimingRequest{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
		Version:   2,
	})
	if err != nil || len(timing2.Segments) != 2 {
		t.Fatalf("timing2 = %+v, err=%v", timing2, err)
	}

	// 3. Local WAV + SRT import -> v3
	sampleSRT := filepath.Join(fixtureDir, "sample.srt")
	if err := os.WriteFile(sampleSRT, []byte("1\n00:00:00,000 --> 00:00:01,500\n本地导入字幕\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mediaHandler.ImportLocalAudio(handler.ImportLocalAudioRequest{
		ProjectID:    proj.ID,
		NodeID:       audioNode.ID,
		SourcePath:   sampleWAV,
		SubtitlePath: sampleSRT,
	}); err != nil {
		t.Fatalf("ImportLocalAudio error = %v", err)
	}
	timing3, err := mediaHandler.GetNodeTiming(handler.GetNodeTimingRequest{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
		Version:   3,
	})
	if err != nil || timing3.AlignSource != valueobject.TimingAlignSRTImport || len(timing3.Segments) != 1 {
		t.Fatalf("timing3 = %+v, err=%v", timing3, err)
	}
}
