package port

import (
	"context"
	"errors"
	"io"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
)

var (
	ErrInvalidInput           = errors.New("INVALID_INPUT")
	ErrNodeNotFound           = errors.New("NODE_NOT_FOUND")
	ErrNodeKindMismatch       = errors.New("NODE_KIND_MISMATCH")
	ErrProjectChanged         = errors.New("PROJECT_CHANGED")
	ErrSourceVersionNotFound  = errors.New("SOURCE_VERSION_NOT_FOUND")
	ErrCandidateInvalid       = errors.New("CANDIDATE_INVALID")
	ErrScriptVersionCorrupt   = errors.New("SCRIPT_VERSION_CORRUPT")
	ErrRunningChainLocked     = errors.New("RUNNING_CHAIN_LOCKED")
	ErrSecretNotConfigured    = errors.New("SECRET_NOT_CONFIGURED")
	ErrSecretInvalid          = errors.New("SECRET_INVALID")
	ErrSecretStoreCorrupt     = errors.New("SECRET_STORE_CORRUPT")
	ErrMediaTaskNotFound      = errors.New("MEDIA_TASK_NOT_FOUND")
	ErrMediaTaskNotCancelable = errors.New("MEDIA_TASK_NOT_CANCELABLE")
	ErrVideoSubmitFailed      = errors.New("VIDEO_SUBMIT_FAILED")
	ErrVideoPollFailed        = errors.New("VIDEO_POLL_FAILED")
	ErrVideoCancelFailed      = errors.New("VIDEO_CANCEL_FAILED")
	ErrVideoDownloadFailed    = errors.New("VIDEO_DOWNLOAD_FAILED")
	ErrVideoTransient         = errors.New("VIDEO_TRANSIENT_ERROR")
)

// CommitAssetVersionInput records a verified immutable manifest artifact as a new node version.
type CommitAssetVersionInput struct {
	ProjectID          string
	NodeID             string
	TaskID             string
	ManifestArtifactID string
	UpdateImageParams  *entity.ImageNodeParams
	UpdateAudioParams  *entity.AudioNodeParams
}

// CommitFrameChainInput creates an extracted-frame image node and an optional
// downstream video_gen node wired to its first_frame slot in one project transaction.
type CommitFrameChainInput struct {
	ProjectID          string
	VideoNodeID        string
	ImageNodeID        string
	SourceVideoVersion int
	TaskID             string
	ManifestArtifactID string
	ImageTitle         string
	ImageParams        entity.ImageNodeParams
	ImagePosition      *entity.Position
	CreateNextVideoGen bool
	NextVideoTitle     string
	NextVideoPosition  *entity.Position
	NextVideoParams    entity.NodeParams
}

// MultimodalWorkflow defines the workflow command operations required by mediagen.
type MultimodalWorkflow interface {
	ReadMultimodalSnapshot(ctx context.Context, nodeID string, selectedEdgeIDs []string, expectedProjectID ...string) (entity.Project, entity.MultimodalInputSnapshot, error)
	BeginMultimodalTask(ctx context.Context, taskID string, nodeID string, selectedEdgeIDs []string, expectedProjectID ...string) (entity.Project, entity.MultimodalInputSnapshot, error)
	AcquireRecoveredTaskLock(ctx context.Context, projectID string, taskID string, nodeID string, memberNodeIDs []string) error
	ReleaseTaskLock(ctx context.Context, taskID string) error
	CommitNodeAssetVersion(ctx context.Context, input CommitAssetVersionInput) (entity.Project, entity.AssetVersion, error)
	CommitExtractedFrameChain(ctx context.Context, input CommitFrameChainInput) (entity.Project, entity.Node, *entity.Node, error)
	GetNodeAssetVersion(ctx context.Context, nodeID string, version int, expectedProjectID string) (entity.AssetVersionDetail, error)
}

// SecretStore manages encrypted local provider API credentials (DPAPI on Windows).
type SecretStore interface {
	GetProviderKey(ctx context.Context, provider string) (string, error)
	SetProviderKey(ctx context.Context, provider, apiKey string) (valueobject.ProviderCredentialStatus, error)
	DeleteProviderKey(ctx context.Context, provider string) error
	ProviderStatus(ctx context.Context, provider string) (valueobject.ProviderCredentialStatus, error)
}

// VideoInputImage references a verified local CAS image bound to a Seedance slot.
type VideoInputImage struct {
	Role     valueobject.EdgeRole
	BlobPath string
	MIMEType string
}

// VideoGenRequest carries normalized generation inputs to a VideoProvider.
type VideoGenRequest struct {
	TaskID        string
	Model         string
	Prompt        string
	Resolution    valueobject.VideoResolution
	AspectRatio   valueobject.VideoAspectRatio
	DurationSec   int
	Seed          *int64
	GenerateAudio bool
	Watermark     bool
	Images        []VideoInputImage
}

// ProviderTaskHandle identifies a submitted asynchronous remote generation job.
type ProviderTaskHandle struct {
	ProviderTaskID string
}

// ProviderTaskStatus reports the latest remote job state from Poll.
type ProviderTaskStatus struct {
	ProviderTaskID string
	Status         valueobject.MediaTaskStatus
	VideoURL       string
	ErrorCode      string
	ErrorMessage   string
}

// VideoProvider abstracts asynchronous remote video generation vendors (e.g., Seedance).
type VideoProvider interface {
	ProviderID() string
	Capabilities(model string) (valueobject.VideoProviderCapabilities, error)
	Submit(ctx context.Context, req VideoGenRequest) (ProviderTaskHandle, error)
	Poll(ctx context.Context, providerTaskID string) (ProviderTaskStatus, error)
	Cancel(ctx context.Context, providerTaskID string) error
}

// MediaTaskStore persists media_tasks.json and media_tasks/<taskId>.json for one project.
type MediaTaskStore interface {
	List(ctx context.Context) ([]entity.MediaTaskSummary, error)
	Load(ctx context.Context, id string) (entity.MediaTask, error)
	Save(ctx context.Context, task entity.MediaTask) error
}

// MediaTaskStoreProvider returns per-project MediaTaskStore instances and lists project IDs.
type MediaTaskStoreProvider interface {
	ForProject(ctx context.Context, projectID string) (MediaTaskStore, error)
	ListProjectIDs(ctx context.Context) ([]string, error)
}

// MediaDownloader streams a verified remote media URL without buffering the full payload in memory.
type MediaDownloader interface {
	Download(ctx context.Context, rawURL string, writeFn func(io.Reader) error) error
}

// MediaTaskEventPublisher emits asynchronous media task status updates to the UI.
type MediaTaskEventPublisher interface {
	PublishMediaTask(event valueobject.MediaTaskEvent)
}
