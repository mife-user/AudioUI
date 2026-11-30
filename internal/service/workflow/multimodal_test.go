package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type memoryArtifactStore struct {
	items map[string][]byte
	metas map[string]entity.ArtifactMeta
}

func newMemoryArtifactStore() *memoryArtifactStore {
	return &memoryArtifactStore{
		items: make(map[string][]byte),
		metas: make(map[string]entity.ArtifactMeta),
	}
}

func (m *memoryArtifactStore) Put(_ context.Context, payload []byte, meta entity.ArtifactMeta) (entity.Artifact, error) {
	sum := sha256.Sum256(payload)
	id := "sha256:" + hex.EncodeToString(sum[:])
	m.items[id] = append([]byte(nil), payload...)
	m.metas[id] = meta
	return entity.Artifact{
		ID:        id,
		Kind:      meta.Kind,
		NodeID:    meta.NodeID,
		CreatedAt: meta.CreatedAt,
	}, nil
}

func (m *memoryArtifactStore) Get(_ context.Context, id string) (entity.Artifact, []byte, error) {
	payload, ok := m.items[id]
	if !ok {
		return entity.Artifact{}, nil, port.ErrArtifactNotFound
	}
	meta := m.metas[id]
	return entity.Artifact{
		ID:        id,
		Kind:      meta.Kind,
		NodeID:    meta.NodeID,
		CreatedAt: meta.CreatedAt,
	}, append([]byte(nil), payload...), nil
}

func (m *memoryArtifactStore) Exists(_ context.Context, id string) (bool, error) {
	_, ok := m.items[id]
	return ok, nil
}

type memoryArtifactProvider struct {
	store *memoryArtifactStore
}

func (p memoryArtifactProvider) ForProject(context.Context, string) (port.ArtifactStore, error) {
	return p.store, nil
}

func TestMultimodalTaskLockCommitAndVersionPreservation(t *testing.T) {
	ctx := context.Background()
	p0 := asProjectV6(baseProject())
	session := &fakeSession{project: p0}
	store := newMemoryArtifactStore()
	changes := &[]changeCall{}
	service := New(Options{
		Project:   session,
		Artifacts: memoryArtifactProvider{store: store},
		OnChange: func(projectID string, revision int64, reason string) {
			*changes = append(*changes, changeCall{projectID: projectID, revision: revision, reason: reason})
		},
	})

	p1, err := service.AddNode(ctx, AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypePrompt,
		Title:     "提示词",
		Position:  entity.Position{X: 100, Y: 100},
		Params:    entity.NodeParams{Instruction: "生成一只在草地上奔跑的猫"},
	})
	if err != nil {
		t.Fatal(err)
	}
	promptID := p1.Nodes[len(p1.Nodes)-1].ID

	p2, err := service.AddNode(ctx, AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "视频生成",
		Parent:    promptID,
		Position:  entity.Position{X: 420, Y: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	videoID := p2.Nodes[len(p2.Nodes)-1].ID

	task1 := "mt_0001"
	_, snap1, err := service.BeginMultimodalTask(ctx, task1, videoID, nil, p0.ID)
	if err != nil {
		t.Fatalf("BeginMultimodalTask error = %v", err)
	}
	if len(snap1.Bindings) != 1 || snap1.Bindings[0].Instruction != "生成一只在草地上奔跑的猫" {
		t.Fatalf("unexpected snapshot bindings: %+v", snap1.Bindings)
	}
	// Concurrent task on the same node or its locked input must be rejected.
	if _, _, err := service.BeginMultimodalTask(ctx, "mt_0002", videoID, nil, p0.ID); !errors.Is(err, ErrRunningChainLocked) {
		t.Fatalf("expected ErrRunningChainLocked, got %v", err)
	}

	v1Payload := []byte(`{"schemaVersion":1,"kind":"video_asset","mediaArtifactId":"sha256:vid1","provider":"seedance","model":"doubao-seedance-1-5-pro-251215","providerTaskId":"cgt-1","taskId":"mt_0001","prompt":"cat","resolution":"720p","aspectRatio":"16:9","requestedDurationSec":5,"stream":{"formatName":"mp4","durationMs":5000,"sizeBytes":1024,"video":{"codec":"h264","width":1280,"height":720,"durationMs":5000}},"createdAt":"2026-11-29T00:00:00Z"}`)
	v1Art, err := store.Put(ctx, v1Payload, entity.ArtifactMeta{
		Kind: valueobject.OutputKindVideoAsset, NodeID: videoID, CreatedAt: "2026-11-29T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, av1, err := service.CommitNodeAssetVersion(ctx, CommitAssetVersionInput{
		ProjectID: p0.ID, NodeID: videoID, TaskID: task1, ManifestArtifactID: v1Art.ID,
	})
	if err != nil || av1.N != 1 {
		t.Fatalf("CommitNodeAssetVersion v1 = %+v, err=%v", av1, err)
	}

	imgPayload := []byte(`{"schemaVersion":1,"kind":"image_asset","mediaArtifactId":"sha256:img1","sourceMode":"extract_frame","format":"png","mimeType":"image/png","width":1280,"height":720,"sizeBytes":512,"sourceNodeId":"` + videoID + `","sourceVideoVersion":1,"sourceVideoAssetId":"sha256:vid1","extractMode":"last","createdAt":"2026-11-29T00:00:01Z"}`)
	imgArt, err := store.Put(ctx, imgPayload, entity.ArtifactMeta{
		Kind: valueobject.OutputKindImageAsset, NodeID: videoID, CreatedAt: "2026-11-29T00:00:01Z",
	})
	if err != nil {
		t.Fatal(err)
	}

	pChain, imgNode, nextVideoNode, err := service.CommitExtractedFrameChain(ctx, CommitFrameChainInput{
		ProjectID:          p0.ID,
		VideoNodeID:        videoID,
		SourceVideoVersion: 1,
		TaskID:             "mt_frame_01",
		ManifestArtifactID: imgArt.ID,
		ImageParams:        entity.ImageNodeParams{Mode: valueobject.ImageSourceExtractFrame, ExtractMode: valueobject.FrameExtractLast, Format: valueobject.FrameFormatPNG},
		CreateNextVideoGen: true,
	})
	if err != nil || nextVideoNode == nil {
		t.Fatalf("CommitExtractedFrameChain error = %v", err)
	}
	if nextVideoNode.Params.VideoGen == nil || nextVideoNode.Params.VideoGen.AspectRatio != valueobject.VideoRatioAdaptive {
		t.Fatalf("next video node should force adaptive ratio, got %+v", nextVideoNode.Params.VideoGen)
	}

	// Re-roll video_gen to v2; existing video->image edge must remain pinned to sourceVersion=1.
	task2 := "mt_0002"
	if _, _, err := service.BeginMultimodalTask(ctx, task2, videoID, nil, p0.ID); err != nil {
		t.Fatal(err)
	}
	v2Payload := []byte(`{"schemaVersion":1,"kind":"video_asset","mediaArtifactId":"sha256:vid2","provider":"seedance","model":"doubao-seedance-1-5-pro-251215","providerTaskId":"cgt-2","taskId":"mt_0002","prompt":"cat","resolution":"720p","aspectRatio":"16:9","requestedDurationSec":5,"stream":{"formatName":"mp4","durationMs":5000,"sizeBytes":2048,"video":{"codec":"h264","width":1280,"height":720,"durationMs":5000}},"createdAt":"2026-11-29T00:00:02Z"}`)
	v2Art, err := store.Put(ctx, v2Payload, entity.ArtifactMeta{
		Kind: valueobject.OutputKindVideoAsset, NodeID: videoID, CreatedAt: "2026-11-29T00:00:02Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	pAfterV2, av2, err := service.CommitNodeAssetVersion(ctx, CommitAssetVersionInput{
		ProjectID: p0.ID, NodeID: videoID, TaskID: task2, ManifestArtifactID: v2Art.ID,
	})
	if err != nil || av2.N != 2 {
		t.Fatalf("CommitNodeAssetVersion v2 = %+v, err=%v", av2, err)
	}
	for _, edge := range pAfterV2.Edges {
		if edge.SourceNodeID == videoID && edge.TargetNodeID == imgNode.ID && edge.SourceVersion != 1 {
			t.Fatalf("existing edge sourceVersion mutated to %d, want 1", edge.SourceVersion)
		}
	}
	if pChain.Revision >= pAfterV2.Revision {
		t.Fatalf("revision did not advance")
	}

	detail, err := service.GetNodeAssetVersion(ctx, videoID, 2, p0.ID)
	if err != nil || detail.Kind != valueobject.OutputKindVideoAsset || detail.Version.ArtifactID != v2Art.ID {
		t.Fatalf("GetNodeAssetVersion error = %v detail=%+v", err, detail)
	}
}

func TestRecoveredLockValidationChainCollisionAvoidanceAndParamsValidation(t *testing.T) {
	ctx := context.Background()
	p0 := asProjectV6(baseProject())
	session := &fakeSession{project: p0}
	store := newMemoryArtifactStore()
	service := New(Options{
		Project:   session,
		Artifacts: memoryArtifactProvider{store: store},
	})

	if err := service.AcquireRecoveredTaskLock(ctx, p0.ID, "mt_missing", "n_missing", nil); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("expected ErrNodeNotFound for missing node lock recovery, got %v", err)
	}

	if _, err := service.AddNode(ctx, AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "非法模型",
		Position:  entity.Position{X: 100, Y: 100},
		Params: entity.NodeParams{
			VideoGen: &entity.VideoGenParams{Model: "not-in-whitelist"},
		},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid videoGen model on AddNode, got %v", err)
	}

	p1, err := service.AddNode(ctx, AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "视频源",
		Position:  entity.Position{X: 100, Y: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	videoID := p1.Nodes[len(p1.Nodes)-1].ID

	if _, err := service.UpdateNodeParams(ctx, videoID, "视频源", entity.NodeParams{
		VideoGen: &entity.VideoGenParams{
			Model:       "doubao-seedance-1-5-pro-251215",
			DurationSec: 30,
		},
	}, p0.ID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for 30s on 1.5 pro, got %v", err)
	}

	vArt, err := store.Put(ctx, []byte(`{"schemaVersion":1,"kind":"video_asset","mediaArtifactId":"sha256:vid1","provider":"seedance","model":"doubao-seedance-1-5-pro-251215","providerTaskId":"cgt-1","taskId":"mt_v1","prompt":"cat","resolution":"720p","aspectRatio":"16:9","requestedDurationSec":5,"stream":{"formatName":"mp4","durationMs":5000,"sizeBytes":1024,"video":{"codec":"h264","width":1280,"height":720,"durationMs":5000}},"createdAt":"2026-11-29T00:00:00Z"}`), entity.ArtifactMeta{
		Kind: valueobject.OutputKindVideoAsset, NodeID: videoID, CreatedAt: "2026-11-29T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CommitNodeAssetVersion(ctx, CommitAssetVersionInput{
		ProjectID: p0.ID, NodeID: videoID, TaskID: "mt_v1", ManifestArtifactID: vArt.ID,
	}); err != nil {
		t.Fatal(err)
	}

	imgArt, err := store.Put(ctx, []byte(`{"schemaVersion":1,"kind":"image_asset","mediaArtifactId":"sha256:img1","sourceMode":"extract_frame","format":"png","mimeType":"image/png","width":1280,"height":720,"sizeBytes":512,"sourceNodeId":"`+videoID+`","sourceVideoVersion":1,"sourceVideoAssetId":"sha256:vid1","extractMode":"last","createdAt":"2026-11-29T00:00:01Z"}`), entity.ArtifactMeta{
		Kind: valueobject.OutputKindImageAsset, NodeID: videoID, CreatedAt: "2026-11-29T00:00:01Z",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, img1, next1, err := service.CommitExtractedFrameChain(ctx, CommitFrameChainInput{
		ProjectID: p0.ID, VideoNodeID: videoID, SourceVideoVersion: 1, TaskID: "mt_f1", ManifestArtifactID: imgArt.ID, CreateNextVideoGen: true,
	})
	if err != nil || next1 == nil {
		t.Fatal(err)
	}
	_, img2, next2, err := service.CommitExtractedFrameChain(ctx, CommitFrameChainInput{
		ProjectID: p0.ID, VideoNodeID: videoID, SourceVideoVersion: 1, TaskID: "mt_f2", ManifestArtifactID: imgArt.ID, CreateNextVideoGen: true,
	})
	if err != nil || next2 == nil {
		t.Fatal(err)
	}
	if img1.Position == img2.Position || next1.Position == next2.Position {
		t.Fatalf("expected non-overlapping positions on repeated frame chain: img1=%+v img2=%+v next1=%+v next2=%+v", img1.Position, img2.Position, next1.Position, next2.Position)
	}
}
