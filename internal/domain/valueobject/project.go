package valueobject

// NodeType is the set of node types supported by the workflow graph.
type NodeType string

const (
	NodeTypeTopic        NodeType = "topic"
	NodeTypeCandidate    NodeType = "candidate"
	NodeTypePrompt       NodeType = "prompt"
	NodeTypeAgent        NodeType = "agent"
	NodeTypeScript       NodeType = "script"
	NodeTypeStoryboard   NodeType = "storyboard"
	NodeTypeImage        NodeType = "image"
	NodeTypeImageGen     NodeType = "image_gen"
	NodeTypeAudio        NodeType = "audio"
	NodeTypeVideoGen     NodeType = "video_gen"
	NodeTypeVideoCompose NodeType = "video_compose"
)

func (t NodeType) Valid() bool {
	switch t {
	case NodeTypeTopic, NodeTypeCandidate, NodeTypePrompt, NodeTypeAgent, NodeTypeScript,
		NodeTypeStoryboard, NodeTypeImage, NodeTypeImageGen, NodeTypeAudio, NodeTypeVideoGen, NodeTypeVideoCompose:
		return true
	default:
		return false
	}
}

func (t NodeType) IsMultimodal() bool {
	switch t {
	case NodeTypeStoryboard, NodeTypeImage, NodeTypeImageGen, NodeTypeAudio, NodeTypeVideoGen, NodeTypeVideoCompose:
		return true
	default:
		return false
	}
}

const DefaultEdgePort = "default"

// EdgeRole identifies the target input slot role on a graph edge.
type EdgeRole string

const (
	EdgeRoleDefault        EdgeRole = "default"
	EdgeRolePrompt         EdgeRole = "prompt"
	EdgeRoleFirstFrame     EdgeRole = "first_frame"
	EdgeRoleLastFrame      EdgeRole = "last_frame"
	EdgeRoleReferenceImage EdgeRole = "reference_image"
	EdgeRoleReferenceAudio EdgeRole = "reference_audio"
	EdgeRoleReferenceVideo EdgeRole = "reference_video"
	EdgeRoleTimelineClip   EdgeRole = "timeline_clip"
	EdgeRoleAudioTrack     EdgeRole = "audio_track"
)

func (r EdgeRole) Valid() bool {
	switch r {
	case EdgeRoleDefault, EdgeRolePrompt, EdgeRoleFirstFrame, EdgeRoleLastFrame,
		EdgeRoleReferenceImage, EdgeRoleReferenceAudio, EdgeRoleReferenceVideo,
		EdgeRoleTimelineClip, EdgeRoleAudioTrack:
		return true
	default:
		return false
	}
}

// OutputKind identifies the structured output produced by a node.
type OutputKind string

const (
	OutputKindTopics      OutputKind = "topics"
	OutputKindScript      OutputKind = "script"
	OutputKindSceneDSL    OutputKind = "scene_dsl"
	OutputKindImageAsset  OutputKind = "image_asset"
	OutputKindVideoAsset  OutputKind = "video_asset"
	OutputKindAudioBundle OutputKind = "audio_bundle"
	OutputKindTiming      OutputKind = "timing"
)

func (k OutputKind) Valid() bool {
	switch k {
	case OutputKindTopics, OutputKindScript, OutputKindSceneDSL,
		OutputKindImageAsset, OutputKindVideoAsset,
		OutputKindAudioBundle, OutputKindTiming:
		return true
	default:
		return false
	}
}

// RunStatus follows the run lifecycle in agent-protocol.md.
type RunStatus string

const (
	RunStarting    RunStatus = "starting"
	RunRunning     RunStatus = "running"
	RunSucceeded   RunStatus = "succeeded"
	RunFailed      RunStatus = "failed"
	RunInterrupted RunStatus = "interrupted"
	RunImported    RunStatus = "imported"
)

func (s RunStatus) Valid() bool {
	switch s {
	case RunStarting, RunRunning, RunSucceeded, RunFailed, RunInterrupted, RunImported:
		return true
	default:
		return false
	}
}

// PendingStatus is the lifecycle state of a pending artifact.
type PendingStatus string

const (
	PendingPending   PendingStatus = "pending"
	PendingInvalid   PendingStatus = "invalid"
	PendingApplied   PendingStatus = "applied"
	PendingDiscarded PendingStatus = "discarded"
)

func (s PendingStatus) Valid() bool {
	switch s {
	case PendingPending, PendingInvalid, PendingApplied, PendingDiscarded:
		return true
	default:
		return false
	}
}

const (
	DAGProjectVersion             = 4
	VersionedDAGProjectVersion    = 5
	MultimodalDAGProjectVersion   = 6
	ProjectFileVersion            = MultimodalDAGProjectVersion
	RunsFileVersion               = 1
	PendingFileVersion            = 1
	PendingTransactionFileVersion = 1

	DefaultContextTokenBudget = 1_000_000
	DefaultContextVersion     = 1

	MaxRunTranscriptItems     = 500
	MaxProjectNameLength      = 120
	MaxNodeTitleLength        = 200
	MaxPendingPayloadSize     = 256 * 1024
	MaxPendingPerTree         = 50
	MaxPendingRequestIDLength = 128
)
