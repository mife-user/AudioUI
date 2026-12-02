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
	ErrAudioTextEmpty     = errors.New("AUDIO_TEXT_EMPTY")
	ErrTTSSynthesisFailed = errors.New("TTS_SYNTHESIS_FAILED")
	ErrWhisperUnavailable = errors.New("WHISPER_UNAVAILABLE")
	ErrAudioAlignFailed   = errors.New("AUDIO_ALIGN_FAILED")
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

// TTSWordBoundary records one word-level timing event emitted by a TTS backend.
type TTSWordBoundary struct {
	Text    string
	StartMs int64
	EndMs   int64
}

// TTSSentenceBoundary records one sentence-level timing event emitted by a TTS backend.
type TTSSentenceBoundary struct {
	Text    string
	StartMs int64
	EndMs   int64
}

// TTSSynthesisRequest carries validated synthesis inputs to a TTSProvider.
type TTSSynthesisRequest struct {
	TaskID     string
	Model      string
	Voice      string
	Text       string
	Language   string
	Speed      float64
	PitchHz    int
	VolumePct  int
	Format     valueobject.AudioOutputFormat
	BaseURL    string
	OutputPath string
}

// TTSSynthesisResult describes the synthesized audio file and optional timing boundaries.
type TTSSynthesisResult struct {
	OutputPath string
	Format     valueobject.AudioOutputFormat
	Words      []TTSWordBoundary
	Sentences  []TTSSentenceBoundary
}

// TTSProvider abstracts speech synthesis engines such as Edge TTS and OpenAI-compatible TTS.
type TTSProvider interface {
	ProviderID() string
	Synthesize(ctx context.Context, req TTSSynthesisRequest) (TTSSynthesisResult, error)
}

// AudioSignalProcessor transcodes audio for offline ASR tools and streams mono PCM16 frames for signal analysis.
type AudioSignalProcessor interface {
	TranscodeWAV16kMono(ctx context.Context, inputPath, outputPath string) error
	StreamMonoPCM16(ctx context.Context, inputPath string, sampleRate int, consume func(samples []int16) error) error
}

// AudioAlignmentRequest carries validated inputs for speech recognition or forced alignment.
type AudioAlignmentRequest struct {
	AudioPath  string
	DurationMs int64
	Language   string
	PromptText string
	Model      string
	BaseURL    string
}

// AudioAlignmentResult returns monotonically ordered segments and optional word timestamps.
type AudioAlignmentResult struct {
	Source      valueobject.TimingAlignSource
	Granularity valueobject.TimingGranularity
	Language    string
	Segments    []valueobject.TimingSegment
}

// SpeechAligner abstracts local Whisper CLI and cloud Whisper ASR alignment backends.
type SpeechAligner interface {
	AlignerID() string
	Available(ctx context.Context) bool
	Align(ctx context.Context, req AudioAlignmentRequest) (AudioAlignmentResult, error)
}

// AudioSignalAnalysis carries silence-guided segments and optional music beat anchors.
type AudioSignalAnalysis struct {
	Segments []valueobject.TimingSegment
	Beats    []valueobject.TimingBeat
}

// AudioSignalAnalyzer performs offline PCM silence splitting and optional beat extraction.
type AudioSignalAnalyzer interface {
	Analyze(ctx context.Context, audioPath string, durationMs int64, narration string, wantSilence bool, wantBeats bool) (AudioSignalAnalysis, error)
}
