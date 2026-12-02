package entity

import "audio-ui/internal/domain/valueobject"

// VideoGenSpec freezes the normalized generation request parameters for a task.
type VideoGenSpec struct {
	Provider      string                       `json:"provider"`
	Model         string                       `json:"model"`
	Prompt        string                       `json:"prompt"`
	Resolution    valueobject.VideoResolution  `json:"resolution"`
	AspectRatio   valueobject.VideoAspectRatio `json:"aspectRatio"`
	DurationSec   int                          `json:"durationSec"`
	Seed          *int64                       `json:"seed,omitempty"`
	GenerateAudio bool                         `json:"generateAudio,omitempty"`
	Watermark     bool                         `json:"watermark,omitempty"`
}

// MediaTaskSummary is the lightweight index entry stored in media_tasks.json.
type MediaTaskSummary struct {
	ID              string                      `json:"id"`
	ProjectID       string                      `json:"projectId"`
	NodeID          string                      `json:"nodeId"`
	NodeType        valueobject.NodeType        `json:"nodeType"`
	Provider        string                      `json:"provider"`
	Model           string                      `json:"model"`
	ProviderTaskID  string                      `json:"providerTaskId,omitempty"`
	Status          valueobject.MediaTaskStatus `json:"status"`
	AssetVersion    int                         `json:"assetVersion,omitempty"`
	ManifestID      string                      `json:"manifestId,omitempty"`
	MediaArtifactID string                      `json:"mediaArtifactId,omitempty"`
	ErrorCode       string                      `json:"errorCode,omitempty"`
	Error           string                      `json:"error,omitempty"`
	CreatedAt       string                      `json:"createdAt"`
	UpdatedAt       string                      `json:"updatedAt"`
	FinishedAt      string                      `json:"finishedAt,omitempty"`
}

// MediaTask is the persisted detail record under media_tasks/<taskId>.json.
type MediaTask struct {
	MediaTaskSummary
	InputSnapshot *MultimodalInputSnapshot `json:"inputSnapshot,omitempty"`
	Spec          VideoGenSpec             `json:"spec"`
	DownloadURL   string                   `json:"downloadUrl,omitempty"`
}

// MediaTasksFile is the persisted media_tasks.json index document.
type MediaTasksFile struct {
	Version int                `json:"version"`
	Tasks   []MediaTaskSummary `json:"tasks"`
}

// Clone returns a deep copy of VideoGenSpec.
func (s VideoGenSpec) Clone() VideoGenSpec {
	clone := s
	if s.Seed != nil {
		seed := *s.Seed
		clone.Seed = &seed
	}
	return clone
}

// Clone returns a deep copy of MediaTask safe to return outside service locks.
func (t MediaTask) Clone() MediaTask {
	clone := t
	clone.Spec = t.Spec.Clone()
	if t.InputSnapshot != nil {
		snap := t.InputSnapshot.Clone()
		clone.InputSnapshot = &snap
	}
	return clone
}

// VideoGenSlotPreview summarizes a single resolved input slot for pre-run UI confirmation.
type VideoGenSlotPreview struct {
	EdgeID        string               `json:"edgeId"`
	SourceNodeID  string               `json:"sourceNodeId"`
	SourceType    valueobject.NodeType `json:"sourceType"`
	EdgeRole      valueobject.EdgeRole `json:"edgeRole"`
	SourceVersion int                  `json:"sourceVersion,omitempty"`
	Summary       string               `json:"summary"`
}

// VideoGenPreview presents resolved model, parameters, credential presence, and
// slot bindings before committing a paid remote video generation task.
type VideoGenPreview struct {
	NodeID               string                                `json:"nodeId"`
	Provider             string                                `json:"provider"`
	Model                string                                `json:"model"`
	ModelDisplayName     string                                `json:"modelDisplayName"`
	CredentialConfigured bool                                  `json:"credentialConfigured"`
	Prompt               string                                `json:"prompt"`
	Resolution           valueobject.VideoResolution           `json:"resolution"`
	AspectRatio          valueobject.VideoAspectRatio          `json:"aspectRatio"`
	DurationSec          int                                   `json:"durationSec"`
	Seed                 *int64                                `json:"seed,omitempty"`
	GenerateAudio        bool                                  `json:"generateAudio"`
	Watermark            bool                                  `json:"watermark"`
	Slots                []VideoGenSlotPreview                 `json:"slots"`
	Capabilities         valueobject.VideoProviderCapabilities `json:"capabilities"`
}

// AssetVersionDetail returns the verified Manifest JSON for a multimodal node version.
type AssetVersionDetail struct {
	NodeID   string                 `json:"nodeId"`
	NodeType valueobject.NodeType   `json:"nodeType"`
	Version  AssetVersion           `json:"version"`
	Kind     valueobject.OutputKind `json:"kind"`
	Payload  string                 `json:"payload"`
}

// ChainTailFrameResult returns the updated project and newly created image/video_gen nodes.
type ChainTailFrameResult struct {
	Project       Project `json:"project"`
	ImageNode     Node    `json:"imageNode"`
	NextVideoNode *Node   `json:"nextVideoNode,omitempty"`
}

// AudioSynthesisPreview presents resolved narration text, TTS configuration, and
// credential presence before executing audio synthesis.
type AudioSynthesisPreview struct {
	NodeID               string                        `json:"nodeId"`
	Provider             string                        `json:"provider"`
	Model                string                        `json:"model"`
	Voice                string                        `json:"voice"`
	Speed                float64                       `json:"speed"`
	PitchHz              int                           `json:"pitchHz"`
	VolumePct            int                           `json:"volumePct"`
	Format               valueobject.AudioOutputFormat `json:"format"`
	Language             string                        `json:"language"`
	BaseURL              string                        `json:"baseUrl,omitempty"`
	Text                 string                        `json:"text"`
	RuneCount            int                           `json:"runeCount"`
	RequiresCredential   bool                          `json:"requiresCredential"`
	CredentialConfigured bool                          `json:"credentialConfigured"`
	Slots                []VideoGenSlotPreview         `json:"slots"`
}
