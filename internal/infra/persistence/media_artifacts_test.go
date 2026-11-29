package persistence

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

func sampleMediaMeta() entity.MediaArtifactMeta {
	return entity.MediaArtifactMeta{
		MediaKind:    valueobject.MediaKindVideo,
		Extension:    ".MP4",
		NodeID:       "n_vgen",
		CreatedAt:    "2026-11-29T10:00:00Z",
		SourceRunID:  "r_media",
		SourceTaskID: "t_seedance",
	}
}

func TestMediaArtifactStorePutStatOpenVerifyAndDeduplicate(t *testing.T) {
	dir := t.TempDir()
	store := NewMediaArtifactStore(dir)
	payload := bytes.Repeat([]byte("video-frame-bytes-"), 4096)

	first, err := store.Put(context.Background(), bytes.NewReader(payload), sampleMediaMeta())
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if !strings.HasPrefix(first.ID, "sha256:") || first.Extension != "mp4" || first.BlobFile != "blob.mp4" {
		t.Fatalf("unexpected artifact: %+v", first)
	}
	if first.MIMEType != "video/mp4" || first.SizeBytes != int64(len(payload)) {
		t.Fatalf("unexpected mime/size: %+v", first)
	}
	if first.Path != "artifacts/"+strings.TrimPrefix(first.ID, "sha256:")+"/blob.mp4" {
		t.Fatalf("unexpected path: %q", first.Path)
	}

	stat, err := store.Stat(context.Background(), first.ID)
	if err != nil || stat != first {
		t.Fatalf("Stat() = %+v, err=%v", stat, err)
	}
	exists, err := store.Exists(context.Background(), first.ID)
	if err != nil || !exists {
		t.Fatalf("Exists() = %v, err=%v", exists, err)
	}
	verified, err := store.Verify(context.Background(), first.ID)
	if err != nil || verified != first {
		t.Fatalf("Verify() = %+v, err=%v", verified, err)
	}

	openedMeta, reader, err := store.Open(context.Background(), first.ID)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	gotBytes, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil || openedMeta != first || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("Open read mismatch: meta=%+v len=%d err=%v", openedMeta, len(gotBytes), readErr)
	}

	_, blobPath, err := store.ResolveBlobPath(context.Background(), first.ID)
	if err != nil || !filepath.IsAbs(blobPath) {
		t.Fatalf("ResolveBlobPath() = %q, err=%v", blobPath, err)
	}

	// Second Put with identical content keeps original metadata.
	secondMeta := sampleMediaMeta()
	secondMeta.NodeID = "n_other"
	secondMeta.CreatedAt = "2026-11-30T00:00:00Z"
	second, err := store.Put(context.Background(), bytes.NewReader(payload), secondMeta)
	if err != nil {
		t.Fatalf("second Put() error = %v", err)
	}
	if second != first {
		t.Fatalf("second Put altered original metadata: %+v vs %+v", second, first)
	}

	// JSON ArtifactStore must refuse direct text reads of media_blob artifacts.
	jsonStore := NewArtifactStore(dir)
	if _, _, err := jsonStore.Get(context.Background(), first.ID); !errors.Is(err, ErrArtifactBinaryNotReadable) {
		t.Fatalf("ArtifactStore.Get(media) error = %v, want ARTIFACT_BINARY_NOT_READABLE", err)
	}
	if _, err := jsonStore.Put(context.Background(), []byte(`{"x":1}`), sampleArtifactMeta()); err != nil {
		t.Fatalf("unrelated json Put failed: %v", err)
	}
}

func TestMediaArtifactStoreRejectsInvalidSizeLimitTamperingAndCancel(t *testing.T) {
	dir := t.TempDir()
	limited := NewMediaArtifactStoreWithLimit(dir, 1024)

	if _, err := limited.Put(context.Background(), bytes.NewReader(nil), sampleMediaMeta()); !errors.Is(err, ErrArtifactInvalid) {
		t.Fatalf("empty stream error = %v, want ARTIFACT_INVALID", err)
	}
	if _, err := limited.Put(context.Background(), bytes.NewReader(bytes.Repeat([]byte("a"), 2048)), sampleMediaMeta()); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("oversized stream error = %v, want MEDIA_ARTIFACT_TOO_LARGE", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "artifacts"))
	if err != nil {
		t.Fatalf("ReadDir(artifacts) error = %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no staging leftovers after failed Put, found %v", entries)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := limited.Put(canceled, strings.NewReader("abc"), sampleMediaMeta()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Put error = %v, want context.Canceled", err)
	}

	artifact, err := limited.Put(context.Background(), strings.NewReader("hello-media"), sampleMediaMeta())
	if err != nil {
		t.Fatalf("Put error = %v", err)
	}
	_, blobPath, err := limited.ResolveBlobPath(context.Background(), artifact.ID)
	if err != nil {
		t.Fatalf("ResolveBlobPath error = %v", err)
	}
	if err := os.WriteFile(blobPath, []byte("HELLO-MEDIA"), 0o644); err != nil {
		t.Fatalf("tamper blob failed: %v", err)
	}
	if _, err := limited.Verify(context.Background(), artifact.ID); !errors.Is(err, ErrArtifactCorrupt) {
		t.Fatalf("Verify tampered error = %v, want ARTIFACT_CORRUPT", err)
	}
	if _, err := limited.Put(context.Background(), strings.NewReader("hello-media"), sampleMediaMeta()); !errors.Is(err, ErrArtifactCorrupt) {
		t.Fatalf("Put over tampered error = %v, want ARTIFACT_CORRUPT", err)
	}
}

func TestMediaArtifactStoreMediaKindConflictAndExistsSymmetry(t *testing.T) {
	dir := t.TempDir()
	mediaStore := NewMediaArtifactStore(dir)
	jsonStore := NewArtifactStore(dir)

	payload := []byte("same-binary-bytes")
	videoMeta := sampleMediaMeta()
	first, err := mediaStore.Put(context.Background(), bytes.NewReader(payload), videoMeta)
	if err != nil {
		t.Fatalf("Put(video) error = %v", err)
	}

	// Same hash with a different MediaKind must be rejected with ErrArtifactInvalid.
	imageMeta := entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindImage,
		Extension: "png",
		NodeID:    "n_img",
		CreatedAt: "2026-11-29T10:05:00Z",
	}
	if _, err := mediaStore.Put(context.Background(), bytes.NewReader(payload), imageMeta); !errors.Is(err, ErrArtifactInvalid) {
		t.Fatalf("Put(conflicting mediaKind) error = %v, want ARTIFACT_INVALID", err)
	}

	// Symmetry: ArtifactStore.Exists returns false for a media_blob artifact.
	jsonExistsMedia, err := jsonStore.Exists(context.Background(), first.ID)
	if err != nil || jsonExistsMedia {
		t.Fatalf("ArtifactStore.Exists(media) = (%v, %v), want (false, nil)", jsonExistsMedia, err)
	}

	// Symmetry: MediaArtifactStore.Exists returns false for a structured JSON artifact.
	jsonArt, err := jsonStore.Put(context.Background(), []byte(`{"ok":true}`), sampleArtifactMeta())
	if err != nil {
		t.Fatalf("ArtifactStore.Put() error = %v", err)
	}
	mediaExistsJSON, err := mediaStore.Exists(context.Background(), jsonArt.ID)
	if err != nil || mediaExistsJSON {
		t.Fatalf("MediaArtifactStore.Exists(json) = (%v, %v), want (false, nil)", mediaExistsJSON, err)
	}
	// Stat on a structured JSON artifact still reports ErrArtifactCorrupt.
	if _, err := mediaStore.Stat(context.Background(), jsonArt.ID); !errors.Is(err, ErrArtifactCorrupt) {
		t.Fatalf("MediaArtifactStore.Stat(json) error = %v, want ARTIFACT_CORRUPT", err)
	}
}

func TestMediaArtifactStoreProviderCachesPerProject(t *testing.T) {
	layout := testLayout(t.TempDir())
	for _, id := range []string{"p_one", "p_two"} {
		projectPaths, err := paths.ResolveProject(layout, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(projectPaths.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	provider := NewMediaArtifactStoreProvider(layout)
	s1a, err := provider.ForProject(context.Background(), "p_one")
	if err != nil {
		t.Fatal(err)
	}
	s1b, err := provider.ForProject(context.Background(), "p_one")
	if err != nil {
		t.Fatal(err)
	}
	if s1a != s1b {
		t.Fatal("expected ForProject to reuse cached *MediaArtifactStore instance for same project")
	}

	s2, err := provider.ForProject(context.Background(), "p_two")
	if err != nil {
		t.Fatal(err)
	}
	if s1a == s2 {
		t.Fatal("expected distinct *MediaArtifactStore instances for different projects")
	}
}
