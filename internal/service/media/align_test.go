package media_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
	"audio-ui/internal/infra/persistence"
	"audio-ui/internal/service/media"
	"audio-ui/internal/service/project"
	"audio-ui/internal/service/workflow"
)

type fakeSpeechAligner struct {
	id        string
	available bool
	result    port.AudioAlignmentResult
	err       error
	calls     int
}

func (f *fakeSpeechAligner) AlignerID() string { return f.id }
func (f *fakeSpeechAligner) Available(context.Context) bool {
	return f.available
}
func (f *fakeSpeechAligner) Align(_ context.Context, _ port.AudioAlignmentRequest) (port.AudioAlignmentResult, error) {
	f.calls++
	if f.err != nil {
		return port.AudioAlignmentResult{}, f.err
	}
	return f.result, nil
}

type fakeSignalAnalyzer struct {
	analysis port.AudioSignalAnalysis
	err      error
	calls    int
}

func (f *fakeSignalAnalyzer) Analyze(_ context.Context, _ string, _ int64, _ string, _, _ bool) (port.AudioSignalAnalysis, error) {
	f.calls++
	if f.err != nil {
		return port.AudioSignalAnalysis{}, f.err
	}
	return f.analysis, nil
}

func setupAlignTestEnv(
	t *testing.T,
	whisper port.SpeechAligner,
	cloud port.SpeechAligner,
	signal port.AudioSignalAnalyzer,
	tts port.TTSProvider,
) (valueobject.Layout, *workflow.Service, *media.Service, entity.Project) {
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
	proj, err := projSvc.New(context.Background(), "对齐测试工程")
	if err != nil {
		t.Fatal(err)
	}
	providers := map[string]port.TTSProvider{}
	if tts != nil {
		providers[tts.ProviderID()] = tts
	}
	mediaSvc := media.New(media.Options{
		Layout:         layout,
		Workflow:       wfSvc,
		Artifacts:      artProvider,
		MediaArtifacts: mediaArtProvider,
		Secrets:        &fakeSecrets{keys: map[string]string{valueobject.TTSProviderOpenAI: "sk-tts", valueobject.ASRProviderOpenAI: "sk-asr"}},
		TTSProviders:   providers,
		Inspector:      &fakeAudioInspector{durationMs: 4000},
		WhisperAligner: whisper,
		CloudAligner:   cloud,
		SignalAnalyzer: signal,
	})
	t.Cleanup(mediaSvc.Close)
	return layout, wfSvc, mediaSvc, proj
}

func TestImportLocalAudioAutoPriorityAndRealignImmutability(t *testing.T) {
	ctx := context.Background()

	whisper := &fakeSpeechAligner{
		id:        string(valueobject.AudioAlignWhisperCLI),
		available: false,
	}
	cloud := &fakeSpeechAligner{
		id:        string(valueobject.AudioAlignCloudASR),
		available: true,
		result: port.AudioAlignmentResult{
			Source:      valueobject.TimingAlignCloudASR,
			Granularity: valueobject.TimingGranularityWord,
			Language:    "zh",
			Segments: []valueobject.TimingSegment{
				{
					Index:   0,
					Text:    "云端词级对齐",
					StartMs: 0,
					EndMs:   2000,
					Words: []valueobject.TimingWord{
						{Text: "云端", StartMs: 0, EndMs: 700},
						{Text: "词级对齐", StartMs: 700, EndMs: 2000},
					},
				},
			},
		},
	}
	signal := &fakeSignalAnalyzer{
		analysis: port.AudioSignalAnalysis{
			Segments: []valueobject.TimingSegment{
				{Index: 0, Text: "语音片段 1", StartMs: 100, EndMs: 1600},
				{Index: 1, Text: "语音片段 2", StartMs: 2200, EndMs: 3800},
			},
			Beats: []valueobject.TimingBeat{
				{AtMs: 500, Strength: 0.9},
				{AtMs: 1500, Strength: 0.75},
				{AtMs: 2500, Strength: 0.95},
			},
		},
	}

	_, wfSvc, mediaSvc, proj := setupAlignTestEnv(t, whisper, cloud, signal, nil)

	// Create audio node + downstream video_compose node to verify version binding stays immutable on realign.
	p1, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeAudio,
		Title:     "原声导入",
		Params: entity.NodeParams{
			Audio: &entity.AudioNodeParams{
				Mode:        valueobject.AudioSourceLocalImport,
				AlignMode:   valueobject.AudioAlignAuto,
				ExtractBeat: true,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioNode := p1.Nodes[len(p1.Nodes)-1]

	p2, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: proj.ID,
		Type:      valueobject.NodeTypeVideoCompose,
		Title:     "合成",
	})
	if err != nil {
		t.Fatal(err)
	}
	composeNode := p2.Nodes[len(p2.Nodes)-1]

	wavPath := filepath.Join(t.TempDir(), "track.wav")
	if err := os.WriteFile(wavPath, []byte("RIFF_TRACK"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Auto mode when Whisper CLI unavailable falls back to offline silence split (never silently calls paid Cloud ASR).
	_, v1, err := mediaSvc.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:  proj.ID,
		NodeID:     audioNode.ID,
		SourcePath: wavPath,
	})
	if err != nil {
		t.Fatalf("ImportLocalAudio(auto) error = %v", err)
	}
	if v1.N != 1 || cloud.calls != 0 {
		t.Fatalf("expected v1 and 0 cloud calls in auto mode, got v=%d cloudCalls=%d", v1.N, cloud.calls)
	}
	t1, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if t1.AlignSource != valueobject.TimingAlignSilenceSplit || len(t1.Segments) != 2 || len(t1.Beats) != 3 {
		t.Fatalf("unexpected auto silence+beat timing: %+v", t1)
	}

	// Connect audio -> video_compose; edge binds sourceVersion=1.
	pConn, err := wfSvc.ConnectSlot(ctx, workflow.ConnectInput{
		ProjectID:    proj.ID,
		SourceNodeID: audioNode.ID,
		TargetNodeID: composeNode.ID,
		EdgeRole:     valueobject.EdgeRoleAudioTrack,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pConn.Edges) != 1 || pConn.Edges[0].SourceVersion != 1 {
		t.Fatalf("expected edge bound to v1, got %+v", pConn.Edges)
	}

	// Switch to explicit whisper_cli while unavailable -> returns WHISPER_UNAVAILABLE.
	if _, err := wfSvc.UpdateNodeParams(ctx, audioNode.ID, audioNode.Title, entity.NodeParams{
		Audio: &entity.AudioNodeParams{
			Mode:      valueobject.AudioSourceLocalImport,
			AlignMode: valueobject.AudioAlignWhisperCLI,
		},
	}, proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mediaSvc.RealignAudio(ctx, media.RealignAudioInput{
		ProjectID:     proj.ID,
		NodeID:        audioNode.ID,
		SourceVersion: 1,
	}); !errors.Is(err, port.ErrWhisperUnavailable) {
		t.Fatalf("expected ErrWhisperUnavailable, got %v", err)
	}

	// Switch to explicit cloud_asr + extractBeat -> RealignAudio appends immutable v2 reusing same MediaArtifactID.
	if _, err := wfSvc.UpdateNodeParams(ctx, audioNode.ID, audioNode.Title, entity.NodeParams{
		Audio: &entity.AudioNodeParams{
			Mode:        valueobject.AudioSourceLocalImport,
			AlignMode:   valueobject.AudioAlignCloudASR,
			ExtractBeat: true,
			ASRModel:    "whisper-1",
		},
	}, proj.ID); err != nil {
		t.Fatal(err)
	}
	pRealigned, v2, err := mediaSvc.RealignAudio(ctx, media.RealignAudioInput{
		ProjectID:     proj.ID,
		NodeID:        audioNode.ID,
		SourceVersion: 1,
	})
	if err != nil {
		t.Fatalf("RealignAudio(cloud_asr) error = %v", err)
	}
	if v2.N != 2 || cloud.calls != 1 {
		t.Fatalf("expected v2 and 1 cloud call, got v=%d calls=%d", v2.N, cloud.calls)
	}
	// Downstream edge must still pin v1.
	if pRealigned.Edges[0].SourceVersion != 1 {
		t.Fatalf("downstream edge sourceVersion mutated to %d, want 1", pRealigned.Edges[0].SourceVersion)
	}

	// Verify v2 reuses the exact same audio CAS blob and has word-level timing + beats.
	d1, _ := wfSvc.GetNodeAssetVersion(ctx, audioNode.ID, 1, proj.ID)
	d2, _ := wfSvc.GetNodeAssetVersion(ctx, audioNode.ID, 2, proj.ID)
	var b1, b2 valueobject.AudioBundleManifest
	_ = json.Unmarshal([]byte(d1.Payload), &b1)
	_ = json.Unmarshal([]byte(d2.Payload), &b2)
	if b1.MediaArtifactID != b2.MediaArtifactID {
		t.Fatalf("realign should reuse audio CAS blob: v1=%s v2=%s", b1.MediaArtifactID, b2.MediaArtifactID)
	}
	t2, err := mediaSvc.GetNodeTiming(ctx, proj.ID, audioNode.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if t2.AlignSource != valueobject.TimingAlignCloudASR || t2.Granularity != valueobject.TimingGranularityWord || len(t2.Beats) != 3 {
		t.Fatalf("unexpected realigned v2 timing: %+v", t2)
	}
}
