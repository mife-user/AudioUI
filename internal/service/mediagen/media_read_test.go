package mediagen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	projectsvc "audio-ui/internal/service/project"
	"audio-ui/internal/service/workflow"
)

func TestResolveNodeVersionMediaAuthorizationAndTargets(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	projStore := newMemProjectStore()
	cfgStore := &memConfigStore{}
	artStore := newMemArtifactStore()
	mediaStore := newMemMediaArtifactStore(tmpDir)

	project := entity.Project{
		Version: valueobject.MultimodalDAGProjectVersion,
		ID:      "p_media_read",
		Name:    "Media Read",
		Nodes: []entity.Node{
			{
				ID:       "n_img",
				Type:     valueobject.NodeTypeImage,
				Title:    "首帧",
				Position: entity.Position{X: 10, Y: 10},
				Size:     entity.DefaultNodeSize(valueobject.NodeTypeImage),
				Rounds:   []entity.Round{},
			},
			{
				ID:       "n_vid",
				Type:     valueobject.NodeTypeVideoGen,
				Title:    "镜头",
				Position: entity.Position{X: 300, Y: 10},
				Size:     entity.DefaultNodeSize(valueobject.NodeTypeVideoGen),
				Rounds:   []entity.Round{},
			},
		},
		Edges: []entity.Edge{},
	}
	if err := projStore.Create(ctx, project); err != nil {
		t.Fatal(err)
	}

	projSvc := projectsvc.New(projectsvc.Options{
		Layout:   valueobject.Layout{DataDir: tmpDir},
		Config:   cfgStore,
		Projects: projStore,
	})
	if err := projSvc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.Open(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	wfSvc := workflow.New(workflow.Options{
		Project:   projSvc,
		Artifacts: memArtifactProvider{store: artStore},
	})

	imgArt, err := mediaStore.Put(ctx, bytes.NewReader([]byte("png-bytes")), entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindImage,
		Extension: "png",
		MIMEType:  "image/png",
		NodeID:    "n_img",
		CreatedAt: nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	imgManifest, err := persistImageManifest(ctx, artStore, "n_img", valueobject.ImageAssetManifest{
		SchemaVersion:   1,
		Kind:            valueobject.OutputKindImageAsset,
		MediaArtifactID: imgArt.ID,
		SourceMode:      valueobject.ImageSourceLocalImport,
		Format:          valueobject.FrameFormatPNG,
		MIMEType:        "image/png",
		Width:           1280,
		Height:          720,
		SizeBytes:       imgArt.SizeBytes,
		CreatedAt:       nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wfSvc.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          project.ID,
		NodeID:             "n_img",
		TaskID:             "mt_img_1",
		ManifestArtifactID: imgManifest.ID,
	}); err != nil {
		t.Fatal(err)
	}

	vidArt, err := mediaStore.Put(ctx, bytes.NewReader([]byte("mp4-stream-payload")), entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindVideo,
		Extension: "mp4",
		MIMEType:  "video/mp4",
		NodeID:    "n_vid",
		CreatedAt: nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	firstThumbArt, err := mediaStore.Put(ctx, bytes.NewReader([]byte("first-thumb-bytes")), entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindImage,
		Extension: "png",
		MIMEType:  "image/png",
		NodeID:    "n_vid",
		CreatedAt: nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	lastThumbArt, err := mediaStore.Put(ctx, bytes.NewReader([]byte("last-thumb-bytes")), entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindImage,
		Extension: "png",
		MIMEType:  "image/png",
		NodeID:    "n_vid",
		CreatedAt: nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	rawVidManifest, err := json.Marshal(valueobject.VideoAssetManifest{
		SchemaVersion:        1,
		Kind:                 valueobject.OutputKindVideoAsset,
		MediaArtifactID:      vidArt.ID,
		Provider:             valueobject.ProviderSeedance,
		Model:                valueobject.DefaultSeedanceModel,
		ProviderTaskID:       "prov_1",
		TaskID:               "mt_vid_1",
		Prompt:               "test",
		Resolution:           valueobject.VideoResolution720p,
		AspectRatio:          valueobject.VideoRatio16x9,
		RequestedDurationSec: 5,
		Stream: valueobject.MediaStreamInfo{
			FormatName: "mp4",
			DurationMs: 5000,
			SizeBytes:  vidArt.SizeBytes,
			Video:      &valueobject.VideoStreamInfo{Codec: "h264", Width: 1280, Height: 720, DurationMs: 5000},
		},
		FirstFrameThumbArtifactID: firstThumbArt.ID,
		LastFrameThumbArtifactID:  lastThumbArt.ID,
		CreatedAt:                 nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	canonicalVid, err := valueobject.CanonicalJSON(rawVidManifest)
	if err != nil {
		t.Fatal(err)
	}
	vidManifest, err := artStore.Put(ctx, canonicalVid, entity.ArtifactMeta{
		Kind:      valueobject.OutputKindVideoAsset,
		NodeID:    "n_vid",
		CreatedAt: nowUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wfSvc.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          project.ID,
		NodeID:             "n_vid",
		TaskID:             "mt_vid_1",
		ManifestArtifactID: vidManifest.ID,
	}); err != nil {
		t.Fatal(err)
	}

	svc := New(Options{
		Layout:         valueobject.Layout{DataDir: tmpDir},
		Workflow:       wfSvc,
		MediaArtifacts: memMediaProvider{store: mediaStore},
	})
	defer svc.Close()

	// Primary image
	art, blobPath, err := svc.ResolveNodeVersionMedia(ctx, project.ID, "n_img", 1, "", imgManifest.ID)
	if err != nil {
		t.Fatalf("ResolveNodeVersionMedia image failed: %v", err)
	}
	if art.ID != imgArt.ID || filepath.Base(blobPath) != "blob.png" {
		t.Fatalf("unexpected image media: %+v %s", art, blobPath)
	}

	// Primary video + first/last thumbs
	for tcName, wantID := range map[string]string{
		MediaAssetPrimary:    vidArt.ID,
		MediaAssetFirstThumb: firstThumbArt.ID,
		MediaAssetLastThumb:  lastThumbArt.ID,
	} {
		gotArt, gotPath, err := svc.ResolveNodeVersionMedia(ctx, project.ID, "n_vid", 1, tcName, vidManifest.ID)
		if err != nil {
			t.Fatalf("ResolveNodeVersionMedia(%s) failed: %v", tcName, err)
		}
		if gotArt.ID != wantID {
			t.Fatalf("target %s got %s, want %s", tcName, gotArt.ID, wantID)
		}
		if _, statErr := os.Stat(gotPath); statErr != nil {
			t.Fatalf("blob missing for %s: %v", tcName, statErr)
		}
	}

	// Reject wrong project
	if _, _, err := svc.ResolveNodeVersionMedia(ctx, "p_other", "n_img", 1, MediaAssetPrimary, ""); !errors.Is(err, port.ErrProjectChanged) {
		t.Fatalf("expected ErrProjectChanged, got %v", err)
	}
	// Reject missing version
	if _, _, err := svc.ResolveNodeVersionMedia(ctx, project.ID, "n_img", 99, MediaAssetPrimary, ""); !errors.Is(err, port.ErrSourceVersionNotFound) {
		t.Fatalf("expected ErrSourceVersionNotFound, got %v", err)
	}
	// Reject mismatched manifest ID
	if _, _, err := svc.ResolveNodeVersionMedia(ctx, project.ID, "n_img", 1, MediaAssetPrimary, "sha256:deadbeef"); !errors.Is(err, port.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for manifest mismatch, got %v", err)
	}
	// Reject thumbnail request on image node and unknown asset target
	if _, _, err := svc.ResolveNodeVersionMedia(ctx, project.ID, "n_img", 1, MediaAssetFirstThumb, ""); !errors.Is(err, port.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for image first_thumb, got %v", err)
	}
	if _, _, err := svc.ResolveNodeVersionMedia(ctx, project.ID, "n_vid", 1, "unknown", ""); !errors.Is(err, port.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for unknown target, got %v", err)
	}
}
