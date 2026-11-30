package valueobject

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	ProviderSeedance       = "seedance"
	DefaultSeedanceModel   = "doubao-seedance-1-5-pro-251215"
	DefaultSeedanceBaseURL = "https://ark.cn-beijing.volces.com/api/v3"

	MaxVideoReferenceUploadBytes int64 = 20 * 1024 * 1024
	MaxImportImageBytes          int64 = 50 * 1024 * 1024
)

var (
	ErrVideoModelUnsupported  = errors.New("VIDEO_MODEL_UNSUPPORTED")
	ErrVideoParamInvalid      = errors.New("VIDEO_PARAM_INVALID")
	ErrVideoParamIncompatible = errors.New("VIDEO_PARAM_INCOMPATIBLE")
	ErrVideoSlotIncompatible  = errors.New("VIDEO_SLOT_INCOMPATIBLE")
)

var seedanceEndpointPattern = regexp.MustCompile(`^ep-[a-zA-Z0-9_-]{4,64}$`)

// MediaTaskStatus tracks the asynchronous lifecycle of a remote media generation task.
type MediaTaskStatus string

const (
	MediaTaskSubmitting  MediaTaskStatus = "submitting"
	MediaTaskQueued      MediaTaskStatus = "queued"
	MediaTaskRunning     MediaTaskStatus = "running"
	MediaTaskDownloading MediaTaskStatus = "downloading"
	MediaTaskVerifying   MediaTaskStatus = "verifying"
	MediaTaskSucceeded   MediaTaskStatus = "succeeded"
	MediaTaskFailed      MediaTaskStatus = "failed"
	MediaTaskCanceled    MediaTaskStatus = "canceled"
)

func (s MediaTaskStatus) Valid() bool {
	switch s {
	case MediaTaskSubmitting, MediaTaskQueued, MediaTaskRunning,
		MediaTaskDownloading, MediaTaskVerifying,
		MediaTaskSucceeded, MediaTaskFailed, MediaTaskCanceled:
		return true
	default:
		return false
	}
}

func (s MediaTaskStatus) IsTerminal() bool {
	return s == MediaTaskSucceeded || s == MediaTaskFailed || s == MediaTaskCanceled
}

func (s MediaTaskStatus) IsActive() bool {
	return s.Valid() && !s.IsTerminal()
}

// VideoResolution enumerates supported Seedance output resolutions.
type VideoResolution string

const (
	VideoResolution480p  VideoResolution = "480p"
	VideoResolution720p  VideoResolution = "720p"
	VideoResolution1080p VideoResolution = "1080p"
	VideoResolution4K    VideoResolution = "4k"
)

func (r VideoResolution) Valid() bool {
	switch r {
	case VideoResolution480p, VideoResolution720p, VideoResolution1080p, VideoResolution4K:
		return true
	default:
		return false
	}
}

// VideoAspectRatio enumerates supported Seedance output aspect ratios.
type VideoAspectRatio string

const (
	VideoRatio16x9     VideoAspectRatio = "16:9"
	VideoRatio9x16     VideoAspectRatio = "9:16"
	VideoRatio1x1      VideoAspectRatio = "1:1"
	VideoRatio4x3      VideoAspectRatio = "4:3"
	VideoRatio3x4      VideoAspectRatio = "3:4"
	VideoRatio21x9     VideoAspectRatio = "21:9"
	VideoRatioAdaptive VideoAspectRatio = "adaptive"
)

func (r VideoAspectRatio) Valid() bool {
	switch r {
	case VideoRatio16x9, VideoRatio9x16, VideoRatio1x1, VideoRatio4x3, VideoRatio3x4, VideoRatio21x9, VideoRatioAdaptive:
		return true
	default:
		return false
	}
}

// VideoProviderCapabilities declares model-level multimodal capabilities.
type VideoProviderCapabilities struct {
	TextToVideo                   bool               `json:"textToVideo"`
	FirstFrame                    bool               `json:"firstFrame"`
	FirstLastFrame                bool               `json:"firstLastFrame"`
	MultiReferenceImages          bool               `json:"multiReferenceImages"`
	MaxReferenceImages            int                `json:"maxReferenceImages"`
	AllowFrameWithReferenceImages bool               `json:"allowFrameWithReferenceImages"`
	ReferenceAudio                bool               `json:"referenceAudio"`
	ReferenceVideo                bool               `json:"referenceVideo"`
	SupportedResolutions          []VideoResolution  `json:"supportedResolutions"`
	SupportedAspectRatios         []VideoAspectRatio `json:"supportedAspectRatios"`
	MinDurationSec                int                `json:"minDurationSec"`
	MaxDurationSec                int                `json:"maxDurationSec"`
	SupportsAutoDuration          bool               `json:"supportsAutoDuration"`
	SupportsGenerateAudio         bool               `json:"supportsGenerateAudio"`
}

// SeedanceModelSpec describes a whitelisted Seedance model or custom Ark endpoint.
type SeedanceModelSpec struct {
	ID                string                    `json:"id"`
	DisplayName       string                    `json:"displayName"`
	DefaultResolution VideoResolution           `json:"defaultResolution"`
	DefaultDuration   int                       `json:"defaultDurationSec"`
	IsEndpoint        bool                      `json:"isEndpoint,omitempty"`
	Capabilities      VideoProviderCapabilities `json:"capabilities"`
}

var builtinSeedanceModels = []SeedanceModelSpec{
	{
		ID:                "doubao-seedance-1-5-pro-251215",
		DisplayName:       "Seedance 1.5 Pro",
		DefaultResolution: VideoResolution720p,
		DefaultDuration:   5,
		Capabilities: VideoProviderCapabilities{
			TextToVideo:                   true,
			FirstFrame:                    true,
			FirstLastFrame:                true,
			MultiReferenceImages:          true,
			MaxReferenceImages:            4,
			AllowFrameWithReferenceImages: false,
			ReferenceAudio:                false,
			ReferenceVideo:                false,
			SupportedResolutions:          []VideoResolution{VideoResolution480p, VideoResolution720p, VideoResolution1080p},
			SupportedAspectRatios:         []VideoAspectRatio{VideoRatio16x9, VideoRatio9x16, VideoRatio1x1, VideoRatio4x3, VideoRatio3x4, VideoRatio21x9, VideoRatioAdaptive},
			MinDurationSec:                4,
			MaxDurationSec:                12,
			SupportsAutoDuration:          true,
			SupportsGenerateAudio:         true,
		},
	},
	{
		ID:                "doubao-seedance-2-0",
		DisplayName:       "Seedance 2.0",
		DefaultResolution: VideoResolution720p,
		DefaultDuration:   5,
		Capabilities: VideoProviderCapabilities{
			TextToVideo:                   true,
			FirstFrame:                    true,
			FirstLastFrame:                true,
			MultiReferenceImages:          true,
			MaxReferenceImages:            10,
			AllowFrameWithReferenceImages: true,
			ReferenceAudio:                false,
			ReferenceVideo:                false,
			SupportedResolutions:          []VideoResolution{VideoResolution480p, VideoResolution720p, VideoResolution1080p, VideoResolution4K},
			SupportedAspectRatios:         []VideoAspectRatio{VideoRatio16x9, VideoRatio9x16, VideoRatio1x1, VideoRatio4x3, VideoRatio3x4, VideoRatio21x9, VideoRatioAdaptive},
			MinDurationSec:                4,
			MaxDurationSec:                12,
			SupportsAutoDuration:          true,
			SupportsGenerateAudio:         true,
		},
	},
	{
		ID:                "doubao-seedance-2-5-260628",
		DisplayName:       "Seedance 2.5",
		DefaultResolution: VideoResolution720p,
		DefaultDuration:   5,
		Capabilities: VideoProviderCapabilities{
			TextToVideo:                   true,
			FirstFrame:                    true,
			FirstLastFrame:                true,
			MultiReferenceImages:          true,
			MaxReferenceImages:            30,
			AllowFrameWithReferenceImages: true,
			ReferenceAudio:                false,
			ReferenceVideo:                false,
			SupportedResolutions:          []VideoResolution{VideoResolution480p, VideoResolution720p, VideoResolution1080p, VideoResolution4K},
			SupportedAspectRatios:         []VideoAspectRatio{VideoRatio16x9, VideoRatio9x16, VideoRatio1x1, VideoRatio4x3, VideoRatio3x4, VideoRatio21x9, VideoRatioAdaptive},
			MinDurationSec:                4,
			MaxDurationSec:                30,
			SupportsAutoDuration:          true,
			SupportsGenerateAudio:         true,
		},
	},
	{
		ID:                "doubao-seedance-2-5-flash",
		DisplayName:       "Seedance 2.5 Flash",
		DefaultResolution: VideoResolution720p,
		DefaultDuration:   5,
		Capabilities: VideoProviderCapabilities{
			TextToVideo:                   true,
			FirstFrame:                    true,
			FirstLastFrame:                true,
			MultiReferenceImages:          true,
			MaxReferenceImages:            10,
			AllowFrameWithReferenceImages: true,
			ReferenceAudio:                false,
			ReferenceVideo:                false,
			SupportedResolutions:          []VideoResolution{VideoResolution480p, VideoResolution720p, VideoResolution1080p, VideoResolution4K},
			SupportedAspectRatios:         []VideoAspectRatio{VideoRatio16x9, VideoRatio9x16, VideoRatio1x1, VideoRatio4x3, VideoRatio3x4, VideoRatio21x9, VideoRatioAdaptive},
			MinDurationSec:                4,
			MaxDurationSec:                30,
			SupportsAutoDuration:          true,
			SupportsGenerateAudio:         true,
		},
	},
}

// ListSeedanceModels returns copies of all built-in whitelisted Seedance model specs.
func ListSeedanceModels() []SeedanceModelSpec {
	out := make([]SeedanceModelSpec, len(builtinSeedanceModels))
	for i, spec := range builtinSeedanceModels {
		out[i] = cloneSeedanceModelSpec(spec)
	}
	return out
}

// ResolveSeedanceModelSpec resolves a built-in Seedance model ID or Ark ep-* endpoint ID.
func ResolveSeedanceModelSpec(model string) (SeedanceModelSpec, error) {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		trimmed = DefaultSeedanceModel
	}
	for _, spec := range builtinSeedanceModels {
		if spec.ID == trimmed {
			return cloneSeedanceModelSpec(spec), nil
		}
	}
	if seedanceEndpointPattern.MatchString(trimmed) {
		return SeedanceModelSpec{
			ID:                trimmed,
			DisplayName:       "Ark Endpoint (" + trimmed + ")",
			DefaultResolution: VideoResolution720p,
			DefaultDuration:   5,
			IsEndpoint:        true,
			Capabilities: VideoProviderCapabilities{
				TextToVideo:                   true,
				FirstFrame:                    true,
				FirstLastFrame:                true,
				MultiReferenceImages:          true,
				MaxReferenceImages:            30,
				AllowFrameWithReferenceImages: true,
				ReferenceAudio:                false,
				ReferenceVideo:                false,
				SupportedResolutions:          []VideoResolution{VideoResolution480p, VideoResolution720p, VideoResolution1080p, VideoResolution4K},
				SupportedAspectRatios:         []VideoAspectRatio{VideoRatio16x9, VideoRatio9x16, VideoRatio1x1, VideoRatio4x3, VideoRatio3x4, VideoRatio21x9, VideoRatioAdaptive},
				MinDurationSec:                4,
				MaxDurationSec:                30,
				SupportsAutoDuration:          true,
				SupportsGenerateAudio:         true,
			},
		}, nil
	}
	return SeedanceModelSpec{}, fmt.Errorf("%w: %q is not in Seedance model whitelist or ep-* endpoint format", ErrVideoModelUnsupported, model)
}

func cloneSeedanceModelSpec(spec SeedanceModelSpec) SeedanceModelSpec {
	spec.Capabilities.SupportedResolutions = append([]VideoResolution(nil), spec.Capabilities.SupportedResolutions...)
	spec.Capabilities.SupportedAspectRatios = append([]VideoAspectRatio(nil), spec.Capabilities.SupportedAspectRatios...)
	return spec
}

// VideoGenInputCheck captures user parameters and connected slot counts prior to validation.
type VideoGenInputCheck struct {
	Provider            string
	Model               string
	Resolution          VideoResolution
	AspectRatio         VideoAspectRatio
	DurationSec         int
	Seed                *int64
	HasFirstFrame       bool
	HasLastFrame        bool
	ReferenceImageCount int
	ReferenceAudioCount int
	ReferenceVideoCount int
}

// NormalizedVideoGenParams holds resolved defaults after passing whitelist and compatibility checks.
type NormalizedVideoGenParams struct {
	Provider    string
	Model       string
	Spec        SeedanceModelSpec
	Resolution  VideoResolution
	AspectRatio VideoAspectRatio
	DurationSec int
}

// NormalizeAndValidateVideoGenInput enforces model whitelist, slot rules, and ratio/duration bounds.
func NormalizeAndValidateVideoGenInput(in VideoGenInputCheck) (NormalizedVideoGenParams, error) {
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = ProviderSeedance
	}
	if provider != ProviderSeedance {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: unsupported video provider %q", ErrVideoModelUnsupported, provider)
	}
	spec, err := ResolveSeedanceModelSpec(in.Model)
	if err != nil {
		return NormalizedVideoGenParams{}, err
	}
	caps := spec.Capabilities

	if in.ReferenceAudioCount > 0 && !caps.ReferenceAudio {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s does not support reference_audio in V1", ErrVideoSlotIncompatible, spec.ID)
	}
	if in.ReferenceVideoCount > 0 && !caps.ReferenceVideo {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s does not support reference_video in V1", ErrVideoSlotIncompatible, spec.ID)
	}
	if in.HasLastFrame && !in.HasFirstFrame {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: last_frame requires first_frame", ErrVideoSlotIncompatible)
	}
	if in.HasLastFrame && !caps.FirstLastFrame {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s does not support first+last frame", ErrVideoSlotIncompatible, spec.ID)
	}
	if in.HasFirstFrame && !caps.FirstFrame {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s does not support first_frame", ErrVideoSlotIncompatible, spec.ID)
	}
	if (in.HasFirstFrame || in.HasLastFrame) && in.ReferenceImageCount > 0 && !caps.AllowFrameWithReferenceImages {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s cannot combine first/last frame with reference_image", ErrVideoSlotIncompatible, spec.ID)
	}
	if in.ReferenceImageCount > 0 {
		if !caps.MultiReferenceImages || in.ReferenceImageCount > caps.MaxReferenceImages {
			return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s accepts at most %d reference_image inputs (got %d)", ErrVideoSlotIncompatible, spec.ID, caps.MaxReferenceImages, in.ReferenceImageCount)
		}
	}

	res := VideoResolution(strings.TrimSpace(string(in.Resolution)))
	if res == "" {
		res = spec.DefaultResolution
	}
	if !res.Valid() || !containsResolution(caps.SupportedResolutions, res) {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: resolution %q is not supported by %s", ErrVideoParamInvalid, res, spec.ID)
	}

	ratio := VideoAspectRatio(strings.TrimSpace(string(in.AspectRatio)))
	if in.HasFirstFrame || in.HasLastFrame {
		if ratio == "" {
			ratio = VideoRatioAdaptive
		} else if ratio != VideoRatioAdaptive {
			return NormalizedVideoGenParams{}, fmt.Errorf("%w: first_frame/last_frame requires aspectRatio=adaptive (got %q)", ErrVideoParamIncompatible, ratio)
		}
	} else {
		if ratio == "" {
			ratio = VideoRatio16x9
		} else if ratio == VideoRatioAdaptive && in.ReferenceImageCount == 0 {
			return NormalizedVideoGenParams{}, fmt.Errorf("%w: text-to-video without input images cannot use aspectRatio=adaptive", ErrVideoParamIncompatible)
		}
	}
	if !ratio.Valid() || !containsAspectRatio(caps.SupportedAspectRatios, ratio) {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: aspectRatio %q is not supported by %s", ErrVideoParamInvalid, ratio, spec.ID)
	}

	duration := in.DurationSec
	if duration == 0 {
		duration = spec.DefaultDuration
	}
	if duration == -1 {
		if !caps.SupportsAutoDuration {
			return NormalizedVideoGenParams{}, fmt.Errorf("%w: model %s does not support auto duration (-1)", ErrVideoParamInvalid, spec.ID)
		}
	} else if duration < caps.MinDurationSec || duration > caps.MaxDurationSec {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: durationSec %d out of range [%d, %d] for %s", ErrVideoParamInvalid, duration, caps.MinDurationSec, caps.MaxDurationSec, spec.ID)
	}

	if in.Seed != nil && (*in.Seed < -1 || *in.Seed > 4294967295) {
		return NormalizedVideoGenParams{}, fmt.Errorf("%w: seed %d out of range [-1, 4294967295]", ErrVideoParamInvalid, *in.Seed)
	}

	return NormalizedVideoGenParams{
		Provider:    provider,
		Model:       spec.ID,
		Spec:        spec,
		Resolution:  res,
		AspectRatio: ratio,
		DurationSec: duration,
	}, nil
}

// ValidateVideoGenParams validates persisted video_gen node parameters against
// the provider whitelist, model capability bounds, and seed range.
func ValidateVideoGenParams(
	provider string,
	model string,
	resolution VideoResolution,
	aspectRatio VideoAspectRatio,
	durationSec int,
	seed *int64,
) error {
	trimmedProvider := strings.TrimSpace(provider)
	if trimmedProvider != "" && trimmedProvider != ProviderSeedance {
		return fmt.Errorf("%w: unsupported video provider %q", ErrVideoModelUnsupported, trimmedProvider)
	}
	spec, err := ResolveSeedanceModelSpec(model)
	if err != nil {
		return err
	}
	caps := spec.Capabilities
	if resolution != "" {
		if !resolution.Valid() || !containsResolution(caps.SupportedResolutions, resolution) {
			return fmt.Errorf("%w: resolution %q is not supported by %s", ErrVideoParamInvalid, resolution, spec.ID)
		}
	}
	if aspectRatio != "" {
		if !aspectRatio.Valid() || !containsAspectRatio(caps.SupportedAspectRatios, aspectRatio) {
			return fmt.Errorf("%w: aspectRatio %q is not supported by %s", ErrVideoParamInvalid, aspectRatio, spec.ID)
		}
	}
	if durationSec != 0 {
		if durationSec == -1 {
			if !caps.SupportsAutoDuration {
				return fmt.Errorf("%w: model %s does not support auto duration (-1)", ErrVideoParamInvalid, spec.ID)
			}
		} else if durationSec < caps.MinDurationSec || durationSec > caps.MaxDurationSec {
			return fmt.Errorf("%w: durationSec %d out of range [%d, %d] for %s", ErrVideoParamInvalid, durationSec, caps.MinDurationSec, caps.MaxDurationSec, spec.ID)
		}
	}
	if seed != nil && (*seed < -1 || *seed > 4294967295) {
		return fmt.Errorf("%w: seed %d out of range [-1, 4294967295]", ErrVideoParamInvalid, *seed)
	}
	return nil
}

// ValidateImageNodeParams validates persisted image node parameters.
func ValidateImageNodeParams(mode ImageSourceMode, extractMode FrameExtractMode, atMs int64, format FrameImageFormat) error {
	if mode != "" && !mode.Valid() {
		return fmt.Errorf("invalid image mode %q", mode)
	}
	if extractMode != "" && !extractMode.Valid() {
		return fmt.Errorf("invalid image extractMode %q", extractMode)
	}
	if atMs < 0 {
		return fmt.Errorf("image atMs must not be negative")
	}
	if format != "" && !format.Normalize().Valid() {
		return fmt.Errorf("invalid image format %q", format)
	}
	return nil
}

func containsResolution(list []VideoResolution, target VideoResolution) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func containsAspectRatio(list []VideoAspectRatio, target VideoAspectRatio) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

// ImageSourceMode distinguishes local image imports from extracted video frames.
type ImageSourceMode string

const (
	ImageSourceLocalImport  ImageSourceMode = "local_import"
	ImageSourceExtractFrame ImageSourceMode = "extract_frame"
)

func (m ImageSourceMode) Valid() bool {
	return m == ImageSourceLocalImport || m == ImageSourceExtractFrame
}

// ImageAssetManifest is the canonical JSON manifest stored as an image_asset@1 artifact.
type ImageAssetManifest struct {
	SchemaVersion      int              `json:"schemaVersion"`
	Kind               OutputKind       `json:"kind"`
	MediaArtifactID    string           `json:"mediaArtifactId"`
	SourceMode         ImageSourceMode  `json:"sourceMode"`
	Format             FrameImageFormat `json:"format"`
	MIMEType           string           `json:"mimeType"`
	Width              int              `json:"width"`
	Height             int              `json:"height"`
	SizeBytes          int64            `json:"sizeBytes"`
	OriginalFilename   string           `json:"originalFilename,omitempty"`
	SourceNodeID       string           `json:"sourceNodeId,omitempty"`
	SourceVideoVersion int              `json:"sourceVideoVersion,omitempty"`
	SourceVideoAssetID string           `json:"sourceVideoAssetId,omitempty"`
	ExtractMode        FrameExtractMode `json:"extractMode,omitempty"`
	ExtractAtMs        int64            `json:"extractAtMs,omitempty"`
	CreatedAt          string           `json:"createdAt"`
}

// VideoAssetManifest is the canonical JSON manifest stored as a video_asset@1 artifact.
type VideoAssetManifest struct {
	SchemaVersion             int              `json:"schemaVersion"`
	Kind                      OutputKind       `json:"kind"`
	MediaArtifactID           string           `json:"mediaArtifactId"`
	Provider                  string           `json:"provider"`
	Model                     string           `json:"model"`
	ProviderTaskID            string           `json:"providerTaskId"`
	TaskID                    string           `json:"taskId"`
	Prompt                    string           `json:"prompt"`
	Resolution                VideoResolution  `json:"resolution"`
	AspectRatio               VideoAspectRatio `json:"aspectRatio"`
	RequestedDurationSec      int              `json:"requestedDurationSec"`
	Seed                      *int64           `json:"seed,omitempty"`
	GenerateAudio             bool             `json:"generateAudio"`
	Watermark                 bool             `json:"watermark"`
	Stream                    MediaStreamInfo  `json:"stream"`
	FirstFrameThumbArtifactID string           `json:"firstFrameThumbArtifactId,omitempty"`
	LastFrameThumbArtifactID  string           `json:"lastFrameThumbArtifactId,omitempty"`
	CreatedAt                 string           `json:"createdAt"`
}

// ProviderCredentialStatus exposes masked credential presence without ever leaking raw keys.
type ProviderCredentialStatus struct {
	Provider   string `json:"provider"`
	Configured bool   `json:"configured"`
	MaskedHint string `json:"maskedHint,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

// MediaTaskEvent notifies the UI of asynchronous media task state changes.
type MediaTaskEvent struct {
	ProjectID      string          `json:"projectId"`
	TaskID         string          `json:"taskId"`
	NodeID         string          `json:"nodeId"`
	Status         MediaTaskStatus `json:"status"`
	ProviderTaskID string          `json:"providerTaskId,omitempty"`
	AssetVersion   int             `json:"assetVersion,omitempty"`
	ErrorCode      string          `json:"errorCode,omitempty"`
	Error          string          `json:"error,omitempty"`
	UpdatedAt      string          `json:"updatedAt"`
}
