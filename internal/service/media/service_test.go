package media_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
	"audio-ui/internal/infra/persistence"
	"audio-ui/internal/service/media"
	"audio-ui/internal/service/project"
	"audio-ui/internal/service/workflow"
)

type fakeAudioInspector struct {
	durationMs int64
	noAudio    bool
}

func (f *fakeAudioInspector) Probe(_ context.Context, inputPath string) (valueobject.MediaStreamInfo, error) {
	stat, err := os.Stat(inputPath)
	if err != nil {
		return valueobject.MediaStreamInfo{}, err
	}
	if f.noAudio {
		return valueobject.MediaStreamInfo{
			FormatName: "mp4",
			DurationMs: f.durationMs,
			SizeBytes:  stat.Size(),
			Video:      &valueobject.VideoStreamInfo{Codec: "h264", Width: 640, Height: 360, DurationMs: f.durationMs},
		}, nil
	}
	return valueobject.MediaStreamInfo{
		FormatName: strings.TrimPrefix(strings.ToLower(filepath.Ext(inputPath)), "."),
		DurationMs: f.durationMs,
		SizeBytes:  stat.Size(),
		Audio: &valueobject.AudioStreamInfo{
			Codec:      "mp3",
			SampleRate: 24000,
			Channels:   1,
			DurationMs: f.durationMs,
		},
	}, nil
}

func (f *fakeAudioInspector) ExtractFrame(_ context.Context, _ port.FrameExtractRequest) (port.FrameExtractResult, error) {
	return port.FrameExtractResult{}, errors.New("not implemented")
}

type fakeTTSProvider struct {
	id        string
	words     []port.TTSWordBoundary
	sentences []port.TTSSentenceBoundary
	payload   []byte
	lastReq   port.TTSSynthesisRequest
}

func (p *fakeTTSProvider) ProviderID() string { return p.id }

func (p *fakeTTSProvider) Synthesize(_ context.Context, req port.TTSSynthesisRequest) (port.TTSSynthesisResult, error) {
	p.lastReq = req
	body := p.payload
	if len(body) == 0 {
		body = []byte("FAKE_AUDIO_PAYLOAD")
	}
	if err := os.WriteFile(req.OutputPath, body, 0o600); err != nil {
		return port.TTSSynthesisResult{}, err
	}
	return port.TTSSynthesisResult{
		OutputPath: req.OutputPath,
		Format:     req.Format,
		Words:      p.words,
		Sentences:  p.sentences,
	}, nil
}

type fakeSecrets struct {
	keys map[string]string
}

func (s *fakeSecrets) GetProviderKey(_ context.Context, provider string) (string, error) {
	if k := s.keys[provider]; k != "" {
		return k, nil
	}
	return "", port.ErrSecretNotConfigured
}

func (s *fakeSecrets) SetProviderKey(_ context.Context, provider, apiKey string) (valueobject.ProviderCredentialStatus, error) {
	s.keys[provider] = apiKey
	return valueobject.ProviderCredentialStatus{Provider: provider, Configured: true, MaskedHint: "****"}, nil
}

func (s *fakeSecrets) DeleteProviderKey(_ context.Context, provider string) error {
	delete(s.keys, provider)
	return nil
}

func (s *fakeSecrets) ProviderStatus(_ context.Context, provider string) (valueobject.ProviderCredentialStatus, error) {
	_, ok := s.keys[provider]
	return valueobject.ProviderCredentialStatus{Provider: provider, Configured: ok}, nil
}

func setupMediaTestEnv(t *testing.T, inspector port.MediaInspector, edgeProvider, openAIProvider port.TTSProvider, sec *fakeSecrets) (valueobject.Layout, *project.Service, *workflow.Service, *media.Service, entity.Project) {
	t.Helper()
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
	projStore := persistence.NewProjectStore(layout)
	cfgStore := persistence.NewConfigStore(layout.ConfigFile)
	projSvc := project.New(project.Options{
		Layout:   layout,
		Config:   cfgStore,
		Projects: projStore,
	})
	artProvider := persistence.NewArtifactStoreProvider(layout)
	mediaArtProvider := persistence.NewMediaArtifactStoreProvider(layout)
	wfSvc := workflow.New(workflow.Options{
		Project:   projSvc,
		Artifacts: artProvider,
	})
	created, err := projSvc.New(context.Background(), "音频测试工程")
	if err != nil {
		t.Fatal(err)
	}
	providers := map[string]port.TTSProvider{}
	if edgeProvider != nil {
		providers[valueobject.TTSProviderEdge] = edgeProvider
	}
	if openAIProvider != nil {
		providers[valueobject.TTSProviderOpenAI] = openAIProvider
	}
	svc := media.New(media.Options{
		Layout:         layout,
		Workflow:       wfSvc,
		Artifacts:      artProvider,
		MediaArtifacts: mediaArtProvider,
		Secrets:        sec,
		TTSProviders:   providers,
		Inspector:      inspector,
	})
	return layout, projSvc, wfSvc, svc, created
}

func TestSynthesizeAudioEdgeTTSWordBoundariesAndVersionLocking(t *testing.T) {
	ctx := context.Background()
	edgeFake := &fakeTTSProvider{
		id: valueobject.TTSProviderEdge,
		words: []port.TTSWordBoundary{
			{Text: "欢迎", StartMs: 0, EndMs: 600},
			{Text: "来到", StartMs: 600, EndMs: 1200},
			{Text: "AudioUI。", StartMs: 1200, EndMs: 2550}, // slightly > durationMs=2500 to test clamping
		},
		sentences: []port.TTSSentenceBoundary{
			{Text: "欢迎来到AudioUI。", StartMs: 0, EndMs: 2550},
		},
	}
	_, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 2500}, edgeFake, nil, &fakeSecrets{keys: map[string]string{}})

	pAfterPrompt, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypePrompt,
		Title:     "旁白提示词",
		Params:    entity.NodeParams{Instruction: "欢迎来到AudioUI。"},
	})
	if err != nil {
		t.Fatal(err)
	}
	promptNode := pAfterPrompt.Nodes[len(pAfterPrompt.Nodes)-1]
	pAfterAudio, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "开场配音",
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAudio.Nodes[len(pAfterAudio.Nodes)-1]
	if _, err := wfSvc.Connect(ctx, promptNode.ID, audioNode.ID, proj.ID); err != nil {
		t.Fatal(err)
	}

	preview, err := mediaSvc.PreviewAudioSynthesis(ctx, proj.ID, audioNode.ID, nil)
	if err != nil {
		t.Fatalf("PreviewAudioSynthesis error = %v", err)
	}
	if preview.Provider != valueobject.TTSProviderEdge || preview.RequiresCredential || !preview.CredentialConfigured || preview.Text != "欢迎来到AudioUI。" {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	savedProj, v1, err := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	})
	if err != nil {
		t.Fatalf("SynthesizeAudio v1 error = %v", err)
	}
	if v1.N != 1 || v1.ArtifactID == "" || savedProj.Revision <= proj.Revision {
		t.Fatalf("unexpected v1: %+v", v1)
	}

	// Verify timing@1 clamped to durationMs=2500 with word granularity.
	timing, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, 1)
	if err != nil {
		t.Fatalf("GetNodeTiming error = %v", err)
	}
	if timing.Granularity != valueobject.TimingGranularityWord || timing.AlignSource != valueobject.TimingAlignEdgeTTSBoundary || timing.DurationMs != 2500 {
		t.Fatalf("unexpected timing: %+v", timing)
	}
	if len(timing.Segments) != 1 || timing.Segments[0].EndMs != 2500 || len(timing.Segments[0].Words) != 3 || timing.Segments[0].Words[2].EndMs != 2500 {
		t.Fatalf("unexpected clamped segments/words: %+v", timing.Segments)
	}

	// Connect audioNode -> video_compose on audio_track slot; verify edge locks v1 and v2 does not mutate edge!
	pAfterCompose, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeVideoCompose,
		Title:     "成片合成",
	})
	if err != nil {
		t.Fatal(err)
	}
	composeNode := pAfterCompose.Nodes[len(pAfterCompose.Nodes)-1]
	pAfterEdge, err := wfSvc.ConnectSlot(ctx, workflow.ConnectInput{
		ProjectID:    proj.ID,
		SourceNodeID: audioNode.ID,
		TargetNodeID: composeNode.ID,
		EdgeRole:     valueobject.EdgeRoleAudioTrack,
	})
	if err != nil {
		t.Fatalf("ConnectSlot error = %v", err)
	}
	edge := pAfterEdge.Edges[len(pAfterEdge.Edges)-1]
	if edge.SourceVersion != 1 {
		t.Fatalf("expected edge sourceVersion=1, got %d", edge.SourceVersion)
	}

	edgeFake.payload = []byte("SECOND_TAKE_AUDIO")
	savedProj2, v2, err := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	})
	if err != nil {
		t.Fatalf("SynthesizeAudio v2 error = %v", err)
	}
	if v2.N != 2 {
		t.Fatalf("expected v2.N=2, got %d", v2.N)
	}
	for _, e := range savedProj2.Edges {
		if e.ID == edge.ID && e.SourceVersion != 1 {
			t.Fatalf("downstream edge sourceVersion mutated to %d, want 1", e.SourceVersion)
		}
	}
}

func TestSynthesizeAudioOpenAICredentialGateAndProportionalTiming(t *testing.T) {
	ctx := context.Background()
	openAIFake := &fakeTTSProvider{id: valueobject.TTSProviderOpenAI, payload: []byte("OPENAI_WAV")}
	sec := &fakeSecrets{keys: map[string]string{}}
	_, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 4000}, nil, openAIFake, sec)

	pAfterAudio, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "云端配音",
		Params: entity.NodeParams{
			Instruction: "第一句旁白。第二句旁白。",
			Audio: &entity.AudioNodeParams{
				Provider: valueobject.TTSProviderOpenAI,
				Model:    "tts-1",
				Voice:    "alloy",
				Format:   valueobject.AudioFormatWAV,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAudio.Nodes[len(pAfterAudio.Nodes)-1]

	if _, _, err := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	}); !errors.Is(err, port.ErrSecretNotConfigured) {
		t.Fatalf("expected SECRET_NOT_CONFIGURED, got %v", err)
	}

	sec.keys[valueobject.TTSProviderOpenAI] = "sk-test-1234"
	_, v1, err := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	})
	if err != nil {
		t.Fatalf("SynthesizeAudio openai_tts error = %v", err)
	}
	if v1.N != 1 {
		t.Fatalf("expected v1.N=1, got %d", v1.N)
	}
	timing, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if timing.Granularity != valueobject.TimingGranularitySegment || timing.AlignSource != valueobject.TimingAlignEstimatedProportional || len(timing.Segments) != 2 {
		t.Fatalf("unexpected proportional timing: %+v", timing)
	}
}

func TestImportLocalAudioWithSRTDurationOnlyAndSecurityRejections(t *testing.T) {
	ctx := context.Background()
	layout, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 5000}, nil, nil, &fakeSecrets{keys: map[string]string{}})

	pAfterAudio, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "本地音频",
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAudio.Nodes[len(pAfterAudio.Nodes)-1]

	srcDir := t.TempDir()
	audioPath := filepath.Join(srcDir, "voice.wav")
	if err := os.WriteFile(audioPath, []byte("RIFF_WAV_DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	srtPath := filepath.Join(srcDir, "voice.srt")
	if err := os.WriteFile(srtPath, []byte("1\n00:00:00,000 --> 00:00:02,000\n第一段\n\n2\n00:00:02,000 --> 00:00:05,000\n第二段\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Import with SRT
	_, v1, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:    proj.ID,
		NodeID:       audioNode.ID,
		SourcePath:   audioPath,
		SubtitlePath: srtPath,
	})
	if err != nil {
		t.Fatalf("ImportLocalAudio with SRT error = %v", err)
	}
	timing1, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, v1.N)
	if err != nil {
		t.Fatal(err)
	}
	if timing1.AlignSource != valueobject.TimingAlignSRTImport || len(timing1.Segments) != 2 {
		t.Fatalf("unexpected srt timing: %+v", timing1)
	}

	// Import raw audio without SRT or text -> duration_only + valid fallback SRT in CAS
	_, v2, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     audioNode.ID,
		SourcePath: audioPath,
	})
	if err != nil {
		t.Fatalf("ImportLocalAudio raw error = %v", err)
	}
	timing2, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, v2.N)
	if err != nil {
		t.Fatal(err)
	}
	if timing2.Granularity != valueobject.TimingGranularityDurationOnly || len(timing2.Segments) != 0 {
		t.Fatalf("unexpected duration_only timing: %+v", timing2)
	}
	detail2, err := wfSvc.GetNodeAssetVersion(ctx, audioNode.ID, v2.N, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	var bundle valueobject.AudioBundleManifest
	if err := json.Unmarshal([]byte(detail2.Payload), &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.SRTArtifactID == "" || bundle.MediaArtifactID == "" || bundle.TimingArtifactID == "" {
		t.Fatalf("incomplete bundle manifest: %+v", bundle)
	}

	// Reject protected paths (tools/ and secrets.*)
	if err := os.MkdirAll(layout.ToolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toolsAudio := filepath.Join(layout.ToolsDir, "evil.mp3")
	if err := os.WriteFile(toolsAudio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     audioNode.ID,
		SourcePath: toolsAudio,
	}); !errors.Is(err, port.ErrInvalidInput) {
		t.Fatalf("tools path err = %v, want INVALID_INPUT", err)
	}

	secretsAudio := filepath.Join(srcDir, "secrets.mp3")
	if err := os.WriteFile(secretsAudio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     audioNode.ID,
		SourcePath: secretsAudio,
	}); !errors.Is(err, port.ErrInvalidInput) {
		t.Fatalf("secrets.* path err = %v, want INVALID_INPUT", err)
	}
}

func TestImportWAVThenSwitchBackToDefaultEdgeTTSSucceeds(t *testing.T) {
	ctx := context.Background()
	edgeFake := &fakeTTSProvider{
		id: valueobject.TTSProviderEdge,
		words: []port.TTSWordBoundary{
			{Text: "回到", StartMs: 0, EndMs: 500},
			{Text: "配音", StartMs: 500, EndMs: 1200},
		},
		sentences: []port.TTSSentenceBoundary{
			{Text: "回到配音", StartMs: 0, EndMs: 1200},
		},
	}
	_, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 1200}, edgeFake, nil, &fakeSecrets{keys: map[string]string{}})

	pAfterAudio, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "混合音频节点",
		Params:    entity.NodeParams{Instruction: "回到配音"},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAudio.Nodes[len(pAfterAudio.Nodes)-1]

	wavPath := filepath.Join(t.TempDir(), "voice.wav")
	if err := os.WriteFile(wavPath, []byte("RIFF_WAV_DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     audioNode.ID,
		SourcePath: wavPath,
	}); err != nil {
		t.Fatalf("ImportLocalAudio(wav) error = %v", err)
	}

	// Switching back to default edge_tts without resetting format must succeed.
	preview, err := mediaSvc.PreviewAudioSynthesis(ctx, proj.ID, audioNode.ID, nil)
	if err != nil {
		t.Fatalf("PreviewAudioSynthesis after wav import error = %v", err)
	}
	if preview.Provider != valueobject.TTSProviderEdge || preview.Format != valueobject.AudioFormatMP3 {
		t.Fatalf("unexpected preview after wav import: %+v", preview)
	}
	if _, v2, err := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	}); err != nil || v2.N != 2 {
		t.Fatalf("SynthesizeAudio after wav import failed: v=%+v err=%v", v2, err)
	}
}

func TestSynthesizeAudioPreservesTrailingWordsWithoutSentenceBoundary(t *testing.T) {
	ctx := context.Background()
	edgeFake := &fakeTTSProvider{
		id: valueobject.TTSProviderEdge,
		words: []port.TTSWordBoundary{
			{Text: "第一句", StartMs: 0, EndMs: 1000},
			{Text: "第二段", StartMs: 1200, EndMs: 2000},
			{Text: "无句边界。", StartMs: 2000, EndMs: 2800},
		},
		sentences: []port.TTSSentenceBoundary{
			{Text: "第一句", StartMs: 0, EndMs: 1000},
		},
	}
	_, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 3000}, edgeFake, nil, &fakeSecrets{keys: map[string]string{}})

	pAfterAudio, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "分块字幕测试",
		Params:    entity.NodeParams{Instruction: "第一句。第二段无句边界。"},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAudio.Nodes[len(pAfterAudio.Nodes)-1]

	if _, _, err := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID: proj.ID,
		NodeID:    audioNode.ID,
	}); err != nil {
		t.Fatalf("SynthesizeAudio error = %v", err)
	}
	timing, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(timing.Segments) != 2 {
		t.Fatalf("expected 2 segments (sentence + trailing words), got %d: %+v", len(timing.Segments), timing.Segments)
	}
	if timing.Segments[1].Index != 1 || !strings.Contains(timing.Segments[1].Text, "第二段") || len(timing.Segments[1].Words) != 2 {
		t.Fatalf("unexpected trailing segment: %+v", timing.Segments[1])
	}
}

func TestImportLocalAudioRespectsAlignModeNoneAndSRTOnly(t *testing.T) {
	ctx := context.Background()
	_, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 4000}, nil, nil, &fakeSecrets{keys: map[string]string{}})

	wavPath := filepath.Join(t.TempDir(), "bgm.wav")
	if err := os.WriteFile(wavPath, []byte("RIFF_BGM"), 0o644); err != nil {
		t.Fatal(err)
	}

	pAfterNone, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "纯音乐",
		Params: entity.NodeParams{
			Instruction: "这段说明不应被生成伪字幕。",
			Audio: &entity.AudioNodeParams{
				Mode:      valueobject.AudioSourceLocalImport,
				AlignMode: valueobject.AudioAlignNone,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	noneNode := pAfterNone.Nodes[len(pAfterNone.Nodes)-1]
	if _, _, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     noneNode.ID,
		SourcePath: wavPath,
	}); err != nil {
		t.Fatalf("ImportLocalAudio(align=none) error = %v", err)
	}
	timingNone, err := mediaSvc.GetNodeTiming(ctx, proj.ID, noneNode.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if timingNone.Granularity != valueobject.TimingGranularityDurationOnly || len(timingNone.Segments) != 0 {
		t.Fatalf("align=none expected duration_only empty segments, got %+v", timingNone)
	}

	pAfterSRTOnly, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "仅字幕导入",
		Params: entity.NodeParams{
			Instruction: "备用文案",
			Audio: &entity.AudioNodeParams{
				Mode:      valueobject.AudioSourceLocalImport,
				AlignMode: valueobject.AudioAlignSRTOnly,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srtOnlyNode := pAfterSRTOnly.Nodes[len(pAfterSRTOnly.Nodes)-1]
	if _, _, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     srtOnlyNode.ID,
		SourcePath: wavPath,
	}); !errors.Is(err, valueobject.ErrSubtitleInvalid) {
		t.Fatalf("align=srt_only without srt err = %v, want SUBTITLE_INVALID", err)
	}
}

type blockingTTSProvider struct {
	started chan struct{}
}

func (p *blockingTTSProvider) ProviderID() string { return valueobject.TTSProviderEdge }

func (p *blockingTTSProvider) Synthesize(ctx context.Context, _ port.TTSSynthesisRequest) (port.TTSSynthesisResult, error) {
	close(p.started)
	<-ctx.Done()
	return port.TTSSynthesisResult{}, ctx.Err()
}

func TestMediaServiceCloseCancelsInFlightSynthesisAndReleasesLock(t *testing.T) {
	ctx := context.Background()
	blocker := &blockingTTSProvider{started: make(chan struct{})}
	_, _, wfSvc, mediaSvc, proj := setupMediaTestEnv(t, &fakeAudioInspector{durationMs: 1000}, blocker, nil, &fakeSecrets{keys: map[string]string{}})

	pAfterAudio, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "退出取消测试",
		Params:    entity.NodeParams{Instruction: "正在合成"},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := pAfterAudio.Nodes[len(pAfterAudio.Nodes)-1]

	errCh := make(chan error, 1)
	go func() {
		_, _, synthErr := mediaSvc.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
			ProjectID: proj.ID,
			NodeID:    audioNode.ID,
		})
		errCh <- synthErr
	}()

	select {
	case <-blocker.started:
	case <-time.After(3 * time.Second):
		t.Fatal("synthesis did not start in time")
	}

	mediaSvc.Close()

	select {
	case synthErr := <-errCh:
		if !errors.Is(synthErr, context.Canceled) {
			t.Fatalf("SynthesizeAudio err after Close() = %v, want context.Canceled", synthErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SynthesizeAudio did not exit after Close()")
	}
	if mediaSvc.HasActiveTasks() {
		t.Fatal("expected HasActiveTasks() == false after Close()")
	}
	// Verify workflow lock was released by mutating node params.
	if _, err := wfSvc.UpdateNodeParams(ctx, audioNode.ID, audioNode.Title, entity.NodeParams{Instruction: "锁已释放"}, proj.ID); err != nil {
		t.Fatalf("node lock remained stuck after Close(): %v", err)
	}
}
