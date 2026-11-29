package entity

import "audio-ui/internal/domain/valueobject"

// ArtifactMeta is persisted beside an immutable artifact payload.
type ArtifactMeta struct {
	Kind            valueobject.OutputKind `json:"kind"`
	NodeID          string                 `json:"nodeId"`
	CreatedAt       string                 `json:"createdAt"`
	SourceRunID     string                 `json:"sourceRunId,omitempty"`
	SourcePendingID string                 `json:"sourcePendingId,omitempty"`
}

// Artifact is an applied, content-addressed result.
type Artifact struct {
	ID        string                 `json:"id"`
	Kind      valueobject.OutputKind `json:"kind"`
	NodeID    string                 `json:"nodeId"`
	Path      string                 `json:"path"`
	CreatedAt string                 `json:"createdAt"`
}

// MediaArtifactStorageKind marks content-addressed binary media directories
// under artifacts/<sha256>/ so JSON ArtifactStore refuses direct text reads.
const MediaArtifactStorageKind = "media_blob"

// MediaArtifactMeta is persisted beside a streamed binary media blob in meta.json.
type MediaArtifactMeta struct {
	Storage      string                `json:"storage"`
	MediaKind    valueobject.MediaKind `json:"mediaKind"`
	Extension    string                `json:"extension"`
	BlobFile     string                `json:"blobFile"`
	MIMEType     string                `json:"mimeType,omitempty"`
	SizeBytes    int64                 `json:"sizeBytes"`
	NodeID       string                `json:"nodeId"`
	CreatedAt    string                `json:"createdAt"`
	SourceRunID  string                `json:"sourceRunId,omitempty"`
	SourceTaskID string                `json:"sourceTaskId,omitempty"`
}

// MediaArtifact describes one immutable binary media object in MediaArtifactStore.
type MediaArtifact struct {
	ID           string                `json:"id"`
	MediaKind    valueobject.MediaKind `json:"mediaKind"`
	Extension    string                `json:"extension"`
	BlobFile     string                `json:"blobFile"`
	MIMEType     string                `json:"mimeType,omitempty"`
	SizeBytes    int64                 `json:"sizeBytes"`
	NodeID       string                `json:"nodeId"`
	Path         string                `json:"path"`
	CreatedAt    string                `json:"createdAt"`
	SourceRunID  string                `json:"sourceRunId,omitempty"`
	SourceTaskID string                `json:"sourceTaskId,omitempty"`
}

// TopicCandidate is one output port from an applied topic artifact.
type TopicCandidate struct {
	NodeID string `json:"nodeId,omitempty"`
	Round  int    `json:"round,omitempty"`
	RunID  string `json:"runId,omitempty"`
	Index  int    `json:"index"`
	Title  string `json:"title"`
	Angle  string `json:"angle"`
	Hook   string `json:"hook"`
}
