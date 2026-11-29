package port

import (
	"context"
	"errors"
	"io"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
)

var (
	ErrMediaTooLarge      = errors.New("MEDIA_ARTIFACT_TOO_LARGE")
	ErrFFmpegUnavailable  = errors.New("FFMPEG_UNAVAILABLE")
	ErrMediaProbeFailed   = errors.New("MEDIA_PROBE_FAILED")
	ErrFrameExtractFailed = errors.New("FRAME_EXTRACT_FAILED")
)

// MediaArtifactStore persists immutable binary media blobs under artifacts/<sha256>/
// using streaming hashing and metadata indexing without buffering payloads in memory.
type MediaArtifactStore interface {
	Put(ctx context.Context, reader io.Reader, meta entity.MediaArtifactMeta) (entity.MediaArtifact, error)
	Stat(ctx context.Context, id string) (entity.MediaArtifact, error)
	Open(ctx context.Context, id string) (entity.MediaArtifact, io.ReadCloser, error)
	ResolveBlobPath(ctx context.Context, id string) (entity.MediaArtifact, string, error)
	Verify(ctx context.Context, id string) (entity.MediaArtifact, error)
	Exists(ctx context.Context, id string) (bool, error)
}

// MediaArtifactStoreProvider returns the per-project streaming media store.
type MediaArtifactStoreProvider interface {
	ForProject(ctx context.Context, projectID string) (MediaArtifactStore, error)
}

// FrameExtractRequest specifies a deterministic single-frame extraction from a local video file.
type FrameExtractRequest struct {
	InputPath  string
	OutputPath string
	Mode       valueobject.FrameExtractMode
	AtMs       int64
	Format     valueobject.FrameImageFormat
}

// FrameExtractResult describes the extracted frame image written atomically to disk.
type FrameExtractResult struct {
	OutputPath string
	Format     valueobject.FrameImageFormat
	Width      int
	Height     int
	SizeBytes  int64
}

// MediaInspector probes media container/stream metadata and extracts frames via local FFmpeg tools.
type MediaInspector interface {
	Probe(ctx context.Context, inputPath string) (valueobject.MediaStreamInfo, error)
	ExtractFrame(ctx context.Context, req FrameExtractRequest) (FrameExtractResult, error)
}
