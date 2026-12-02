package entity

import (
	"math"

	"audio-ui/internal/domain/valueobject"
)

const (
	MinNodeWidth  = 200
	MinNodeHeight = 140
	MaxNodeWidth  = 1200
	MaxNodeHeight = 900
)

type NodeSize struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (s NodeSize) Valid() bool {
	return !math.IsNaN(s.Width) && !math.IsInf(s.Width, 0) &&
		!math.IsNaN(s.Height) && !math.IsInf(s.Height, 0) &&
		s.Width >= MinNodeWidth && s.Width <= MaxNodeWidth &&
		s.Height >= MinNodeHeight && s.Height <= MaxNodeHeight
}

func DefaultNodeSize(nodeType valueobject.NodeType) NodeSize {
	switch nodeType {
	case valueobject.NodeTypeTopic:
		return NodeSize{Width: 280, Height: 250}
	case valueobject.NodeTypeCandidate:
		return NodeSize{Width: 235, Height: 160}
	case valueobject.NodeTypePrompt:
		return NodeSize{Width: 280, Height: 230}
	case valueobject.NodeTypeAgent:
		return NodeSize{Width: 235, Height: 165}
	case valueobject.NodeTypeScript:
		return NodeSize{Width: 270, Height: 205}
	case valueobject.NodeTypeStoryboard:
		return NodeSize{Width: 300, Height: 240}
	case valueobject.NodeTypeImage:
		return NodeSize{Width: 260, Height: 210}
	case valueobject.NodeTypeImageGen:
		return NodeSize{Width: 280, Height: 230}
	case valueobject.NodeTypeAudio:
		return NodeSize{Width: 280, Height: 210}
	case valueobject.NodeTypeVideoGen:
		return NodeSize{Width: 300, Height: 250}
	case valueobject.NodeTypeVideoCompose:
		return NodeSize{Width: 320, Height: 260}
	default:
		return NodeSize{}
	}
}

// Position is the persisted canvas position of a node.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// NodeConstraints holds the prompt constraints used by v1 nodes.
type NodeConstraints struct {
	Scenes   int `json:"scenes,omitempty"`
	Duration int `json:"duration,omitempty"`
}

// NodeParams is the type-specific parameter bag persisted with a node.
// Topic nodes use Idea/Direction/CandidateCount; prompt nodes use
// Instruction/OutputKind/Constraints.
type NodeParams struct {
	Idea           string                 `json:"idea,omitempty"`
	Direction      string                 `json:"direction,omitempty"`
	CandidateCount int                    `json:"candidateCount,omitempty"`
	Instruction    string                 `json:"instruction,omitempty"`
	OutputKind     valueobject.OutputKind `json:"outputKind,omitempty"`
	Constraints    *NodeConstraints       `json:"constraints,omitempty"`
	VideoGen       *VideoGenParams        `json:"videoGen,omitempty"`
	Image          *ImageNodeParams       `json:"image,omitempty"`
	Audio          *AudioNodeParams       `json:"audio,omitempty"`
}

// VideoGenParams holds user-configured generation parameters for a video_gen node.
type VideoGenParams struct {
	Provider      string                       `json:"provider,omitempty"`
	Model         string                       `json:"model,omitempty"`
	Resolution    valueobject.VideoResolution  `json:"resolution,omitempty"`
	AspectRatio   valueobject.VideoAspectRatio `json:"aspectRatio,omitempty"`
	DurationSec   int                          `json:"durationSec,omitempty"`
	Seed          *int64                       `json:"seed,omitempty"`
	GenerateAudio bool                         `json:"generateAudio,omitempty"`
	Watermark     bool                         `json:"watermark,omitempty"`
}

// ImageNodeParams holds deterministic configuration for an image node.
type ImageNodeParams struct {
	Mode        valueobject.ImageSourceMode  `json:"mode,omitempty"`
	ExtractMode valueobject.FrameExtractMode `json:"extractMode,omitempty"`
	AtMs        int64                        `json:"atMs,omitempty"`
	Format      valueobject.FrameImageFormat `json:"format,omitempty"`
}

// AudioNodeParams holds TTS and local import configuration for an audio node.
type AudioNodeParams struct {
	Mode        valueobject.AudioSourceMode   `json:"mode,omitempty"`
	Provider    string                        `json:"provider,omitempty"`
	Model       string                        `json:"model,omitempty"`
	Voice       string                        `json:"voice,omitempty"`
	Speed       float64                       `json:"speed,omitempty"`
	PitchHz     int                           `json:"pitchHz,omitempty"`
	VolumePct   int                           `json:"volumePct,omitempty"`
	Format      valueobject.AudioOutputFormat `json:"format,omitempty"`
	Language    string                        `json:"language,omitempty"`
	BaseURL     string                        `json:"baseUrl,omitempty"`
	AlignMode   valueobject.AudioAlignMode    `json:"alignMode,omitempty"`
	ExtractBeat bool                          `json:"extractBeat,omitempty"`
	ASRModel    string                        `json:"asrModel,omitempty"`
	ASRBaseURL  string                        `json:"asrBaseUrl,omitempty"`
}

// Round is one applied output of a node. Rounds reference immutable
// content-addressed artifacts and the pending record that produced them.
type Round struct {
	N          int                    `json:"n"`
	Kind       valueobject.OutputKind `json:"kind"`
	ArtifactID string                 `json:"artifactId"`
	PendingID  string                 `json:"pendingId"`
	RunID      string                 `json:"runId"`
}

type CandidateSource struct {
	TopicNodeID string `json:"topicNodeId"`
	Round       int    `json:"round"`
	ArtifactID  string `json:"artifactId"`
	Index       int    `json:"index"`
	RunID       string `json:"runId"`
}

type ScriptVersion struct {
	N          int    `json:"n"`
	ArtifactID string `json:"artifactId"`
	RunID      string `json:"runId"`
}

// AssetVersion records one immutable Manifest artifact version for a
// multimodal node (storyboard, image, image_gen, audio, video_gen, video_compose).
type AssetVersion struct {
	N          int    `json:"n"`
	ArtifactID string `json:"artifactId"`
	RunID      string `json:"runId,omitempty"`
	TaskID     string `json:"taskId,omitempty"`
}

type ScriptVersionDetail struct {
	NodeID  string        `json:"nodeId"`
	Version ScriptVersion `json:"version"`
	Payload string        `json:"payload"`
}

type Edge struct {
	ID            string               `json:"id"`
	SourceNodeID  string               `json:"sourceNodeId"`
	SourcePort    string               `json:"sourcePort"`
	TargetNodeID  string               `json:"targetNodeId"`
	Kind          string               `json:"kind"`
	EdgeRole      valueobject.EdgeRole `json:"edgeRole"`
	SourceVersion int                  `json:"sourceVersion"`
}

func (e Edge) NormalizedSourcePort() string {
	if e.SourcePort == "" {
		return valueobject.DefaultEdgePort
	}
	return e.SourcePort
}

func (e Edge) NormalizedRole() valueobject.EdgeRole {
	if e.EdgeRole == "" {
		return valueobject.EdgeRoleDefault
	}
	return e.EdgeRole
}

func (e Edge) WithDefaults() Edge {
	e.SourcePort = e.NormalizedSourcePort()
	e.EdgeRole = e.NormalizedRole()
	return e
}

const (
	EdgeKindConnection      = "connection"
	EdgeKindCandidateSource = "candidate_source"
)

type Node struct {
	ID              string               `json:"id"`
	Type            valueobject.NodeType `json:"type"`
	Title           string               `json:"title"`
	Parent          string               `json:"parent,omitempty"`
	ParentCandidate *int                 `json:"parentCandidate,omitempty"`
	WorkspaceRootID string               `json:"workspaceRootId,omitempty"`
	CandidateSource *CandidateSource     `json:"candidateSource,omitempty"`
	ScriptVersions  []ScriptVersion      `json:"scriptVersions,omitempty"`
	AssetVersions   []AssetVersion       `json:"assetVersions,omitempty"`
	Position        Position             `json:"position"`
	Size            NodeSize             `json:"size"`
	Collapsed       bool                 `json:"collapsed,omitempty"`
	Params          NodeParams           `json:"params"`
	Rounds          []Round              `json:"rounds"`
	Locked          bool                 `json:"locked"`
	Stale           bool                 `json:"stale"`
}

// OutputVersionCount reports how many immutable output versions the node has
// and whether the node supports per-edge SourceVersion binding.
func (n Node) OutputVersionCount() (int, bool) {
	if n.Type == valueobject.NodeTypeScript {
		return len(n.ScriptVersions), true
	}
	if n.Type.IsMultimodal() {
		return len(n.AssetVersions), true
	}
	return 0, false
}

// OutputVersionArtifactID returns the artifact ID for a 1-based version number.
func (n Node) OutputVersionArtifactID(version int) (string, bool) {
	if version <= 0 {
		return "", false
	}
	if n.Type == valueobject.NodeTypeScript {
		if version > len(n.ScriptVersions) {
			return "", false
		}
		return n.ScriptVersions[version-1].ArtifactID, true
	}
	if n.Type.IsMultimodal() {
		if version > len(n.AssetVersions) {
			return "", false
		}
		return n.AssetVersions[version-1].ArtifactID, true
	}
	return "", false
}

// Project is the persisted project.json document. Chains are derived views
// and are intentionally absent.
type Project struct {
	Version      int    `json:"version"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Revision     int64  `json:"revision"`
	ActiveNodeID string `json:"activeNodeId"`
	Nodes        []Node `json:"nodes"`
	Edges        []Edge `json:"edges"`
}

// ProjectSummary is the lightweight project list entry.
type ProjectSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Revision  int64  `json:"revision"`
	Version   int    `json:"version,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
}

// Clone returns a deep copy safe to hand to callers outside the service lock.
func (p Project) Clone() Project {
	clone := p
	clone.Edges = append([]Edge(nil), p.Edges...)
	clone.Nodes = make([]Node, len(p.Nodes))
	for i, node := range p.Nodes {
		clone.Nodes[i] = node.Clone()
	}
	return clone
}

// Clone returns a deep copy of a node.
func (n Node) Clone() Node {
	clone := n
	if n.ParentCandidate != nil {
		value := *n.ParentCandidate
		clone.ParentCandidate = &value
	}
	if n.CandidateSource != nil {
		source := *n.CandidateSource
		clone.CandidateSource = &source
	}
	clone.ScriptVersions = append([]ScriptVersion(nil), n.ScriptVersions...)
	clone.AssetVersions = append([]AssetVersion(nil), n.AssetVersions...)
	if n.Params.Constraints != nil {
		constraints := *n.Params.Constraints
		clone.Params.Constraints = &constraints
	}
	if n.Params.VideoGen != nil {
		vg := *n.Params.VideoGen
		if n.Params.VideoGen.Seed != nil {
			seed := *n.Params.VideoGen.Seed
			vg.Seed = &seed
		}
		clone.Params.VideoGen = &vg
	}
	if n.Params.Image != nil {
		img := *n.Params.Image
		clone.Params.Image = &img
	}
	if n.Params.Audio != nil {
		aud := *n.Params.Audio
		clone.Params.Audio = &aud
	}
	clone.Rounds = append([]Round(nil), n.Rounds...)
	return clone
}
