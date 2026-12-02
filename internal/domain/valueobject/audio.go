package valueobject

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"strings"
)

const (
	TTSProviderEdge         = "edge_tts"
	TTSProviderOpenAI       = "openai_tts"
	ASRProviderOpenAI       = "openai_asr"
	DefaultEdgeTTSVoice     = "zh-CN-XiaoxiaoNeural"
	DefaultOpenAITTSBaseURL = "https://api.openai.com/v1"
	DefaultOpenAITTSModel   = "tts-1"
	DefaultOpenAITTSVoice   = "alloy"
	DefaultOpenAIASRModel   = "whisper-1"
	MaxCloudASRBytes        = 25 * 1024 * 1024
	DefaultAudioSpeed       = 1.0
	MinAudioSpeed           = 0.5
	MaxAudioSpeed           = 2.0
	MinAudioPitchHz         = -50
	MaxAudioPitchHz         = 50
	MinAudioVolumePct       = -50
	MaxAudioVolumePct       = 50
	MaxTTSInputRunes        = 20000
	MaxOpenAITTSInputRunes  = 4096
)

var (
	ErrAudioModelUnsupported = errors.New("AUDIO_MODEL_UNSUPPORTED")
	ErrAudioParamInvalid     = errors.New("AUDIO_PARAM_INVALID")
	ErrSubtitleInvalid       = errors.New("SUBTITLE_INVALID")
)

var (
	edgeVoicePattern   = regexp.MustCompile(`^[a-z]{2,3}-[A-Z]{2,4}-[A-Za-z0-9]+Neural$`)
	openAIModelPattern = regexp.MustCompile(`^[a-zA-Z0-9._:-]{2,128}$`)
	openAIVoicePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	audioLangPattern   = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)
)

// AudioSourceMode distinguishes synthesized TTS audio from locally imported audio files.
type AudioSourceMode string

const (
	AudioSourceTTS         AudioSourceMode = "tts"
	AudioSourceLocalImport AudioSourceMode = "local_import"
)

func (m AudioSourceMode) Valid() bool {
	return m == AudioSourceTTS || m == AudioSourceLocalImport
}

// AudioOutputFormat identifies supported audio container extensions.
type AudioOutputFormat string

const (
	AudioFormatMP3  AudioOutputFormat = "mp3"
	AudioFormatWAV  AudioOutputFormat = "wav"
	AudioFormatFLAC AudioOutputFormat = "flac"
	AudioFormatM4A  AudioOutputFormat = "m4a"
	AudioFormatAAC  AudioOutputFormat = "aac"
	AudioFormatOGG  AudioOutputFormat = "ogg"
)

func (f AudioOutputFormat) Normalize() AudioOutputFormat {
	trimmed := AudioOutputFormat(strings.ToLower(strings.TrimSpace(string(f))))
	trimmed = AudioOutputFormat(strings.TrimPrefix(string(trimmed), "."))
	if trimmed == "" {
		return AudioFormatMP3
	}
	return trimmed
}

func (f AudioOutputFormat) Valid() bool {
	switch f {
	case AudioFormatMP3, AudioFormatWAV, AudioFormatFLAC, AudioFormatM4A, AudioFormatAAC, AudioFormatOGG:
		return true
	default:
		return false
	}
}

// AudioAlignMode records the user's preferred speech alignment strategy for V2-2.
type AudioAlignMode string

const (
	AudioAlignAuto       AudioAlignMode = "auto"
	AudioAlignWhisperCLI AudioAlignMode = "whisper_cli"
	AudioAlignCloudASR   AudioAlignMode = "cloud_asr"
	AudioAlignSRTOnly    AudioAlignMode = "srt_only"
	AudioAlignNone       AudioAlignMode = "none"
)

func (m AudioAlignMode) Valid() bool {
	switch m {
	case AudioAlignAuto, AudioAlignWhisperCLI, AudioAlignCloudASR, AudioAlignSRTOnly, AudioAlignNone:
		return true
	default:
		return false
	}
}

// TimingGranularity describes the finest timestamp resolution available in timing@1.
type TimingGranularity string

const (
	TimingGranularityWord         TimingGranularity = "word"
	TimingGranularitySegment      TimingGranularity = "segment"
	TimingGranularityDurationOnly TimingGranularity = "duration_only"
)

func (g TimingGranularity) Valid() bool {
	switch g {
	case TimingGranularityWord, TimingGranularitySegment, TimingGranularityDurationOnly:
		return true
	default:
		return false
	}
}

// TimingAlignSource records how timing@1 timestamps were produced.
type TimingAlignSource string

const (
	TimingAlignEdgeTTSBoundary       TimingAlignSource = "edge_tts_boundary"
	TimingAlignWhisperCLI            TimingAlignSource = "whisper_cli"
	TimingAlignCloudASR              TimingAlignSource = "cloud_asr"
	TimingAlignSRTImport             TimingAlignSource = "srt_import"
	TimingAlignSilenceSplit          TimingAlignSource = "silence_split"
	TimingAlignEstimatedProportional TimingAlignSource = "estimated_proportional"
)

func (s TimingAlignSource) Valid() bool {
	switch s {
	case TimingAlignEdgeTTSBoundary, TimingAlignWhisperCLI, TimingAlignCloudASR,
		TimingAlignSRTImport, TimingAlignSilenceSplit, TimingAlignEstimatedProportional:
		return true
	default:
		return false
	}
}

// EdgeTTSVoiceSpec describes a curated built-in Edge Neural TTS voice.
type EdgeTTSVoiceSpec struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Locale      string `json:"locale"`
	Gender      string `json:"gender"`
}

var builtinEdgeTTSVoices = []EdgeTTSVoiceSpec{
	{ID: "zh-CN-XiaoxiaoNeural", DisplayName: "晓晓（中文女声·默认）", Locale: "zh-CN", Gender: "Female"},
	{ID: "zh-CN-YunxiNeural", DisplayName: "云希（中文男声）", Locale: "zh-CN", Gender: "Male"},
	{ID: "zh-CN-YunjianNeural", DisplayName: "云健（中文解说男声）", Locale: "zh-CN", Gender: "Male"},
	{ID: "zh-CN-XiaoyiNeural", DisplayName: "晓伊（中文活力女声）", Locale: "zh-CN", Gender: "Female"},
	{ID: "zh-TW-HsiaoChenNeural", DisplayName: "晓臻（繁体中文女声）", Locale: "zh-TW", Gender: "Female"},
	{ID: "ja-JP-NanamiNeural", DisplayName: "七海（日语女声）", Locale: "ja-JP", Gender: "Female"},
	{ID: "en-US-AriaNeural", DisplayName: "Aria（英语女声）", Locale: "en-US", Gender: "Female"},
	{ID: "en-US-GuyNeural", DisplayName: "Guy（英语男声）", Locale: "en-US", Gender: "Male"},
}

// ListEdgeTTSVoices returns copies of the curated built-in Edge TTS voice list.
func ListEdgeTTSVoices() []EdgeTTSVoiceSpec {
	out := make([]EdgeTTSVoiceSpec, len(builtinEdgeTTSVoices))
	copy(out, builtinEdgeTTSVoices)
	return out
}

// AudioTTSInputCheck captures raw audio node parameters prior to TTS validation.
type AudioTTSInputCheck struct {
	Provider  string
	Model     string
	Voice     string
	Speed     float64
	PitchHz   int
	VolumePct int
	Format    AudioOutputFormat
	Language  string
	BaseURL   string
	RuneCount int
}

// NormalizedAudioTTSParams contains validated defaults ready for a TTSProvider.
type NormalizedAudioTTSParams struct {
	Provider  string
	Model     string
	Voice     string
	Speed     float64
	PitchHz   int
	VolumePct int
	Format    AudioOutputFormat
	Language  string
	BaseURL   string
}

// IsDisallowedAudioEndpointIP reports whether ip belongs to loopback, private,
// link-local, multicast, unspecified, CGNAT, or benchmarking ranges unsuitable
// for outbound TTS endpoints.
func IsDisallowedAudioEndpointIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if len(ip) == net.IPv4len {
		if ip[0] == 0 {
			return true
		}
		// 100.64.0.0/10 (RFC 6598 CGNAT)
		if ip[0] == 100 && ip[1]&0xC0 == 64 {
			return true
		}
		// 198.18.0.0/15 (RFC 2544 benchmarking)
		if ip[0] == 198 && (ip[1] == 18 || ip[1] == 19) {
			return true
		}
	}
	return false
}

// ValidateAudioBaseURL enforces HTTPS and rejects embedded credentials, fragments,
// and literal loopback/private IPs to prevent SSRF via persisted node parameters.
func ValidateAudioBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: invalid baseUrl: %v", ErrAudioParamInvalid, err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return "", fmt.Errorf("%w: baseUrl must use https scheme", ErrAudioParamInvalid)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("%w: baseUrl must not contain userinfo", ErrAudioParamInvalid)
	}
	if parsed.Fragment != "" || parsed.RawQuery != "" {
		return "", fmt.Errorf("%w: baseUrl must not contain query or fragment", ErrAudioParamInvalid)
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("%w: baseUrl host is empty", ErrAudioParamInvalid)
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") || strings.HasSuffix(lowerHost, ".local") {
		return "", fmt.Errorf("%w: baseUrl must not target localhost", ErrAudioParamInvalid)
	}
	if ip := net.ParseIP(host); ip != nil {
		if IsDisallowedAudioEndpointIP(ip) {
			return "", fmt.Errorf("%w: baseUrl must not target private or loopback IP", ErrAudioParamInvalid)
		}
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// ValidateAudioNodeParams validates persisted audio node parameters against bounds.
func ValidateAudioNodeParams(
	mode AudioSourceMode,
	provider string,
	model string,
	voice string,
	speed float64,
	pitchHz int,
	volumePct int,
	format AudioOutputFormat,
	language string,
	baseURL string,
	alignMode AudioAlignMode,
) error {
	if mode != "" && !mode.Valid() {
		return fmt.Errorf("%w: invalid audio mode %q", ErrAudioParamInvalid, mode)
	}
	trimmedProvider := strings.ToLower(strings.TrimSpace(provider))
	if trimmedProvider != "" && trimmedProvider != TTSProviderEdge && trimmedProvider != TTSProviderOpenAI {
		return fmt.Errorf("%w: unsupported audio provider %q", ErrAudioModelUnsupported, provider)
	}
	if math.IsNaN(speed) || math.IsInf(speed, 0) {
		return fmt.Errorf("%w: speed must be finite", ErrAudioParamInvalid)
	}
	if speed != 0 && (speed < MinAudioSpeed || speed > MaxAudioSpeed) {
		return fmt.Errorf("%w: speed %.2f out of range [%.1f, %.1f]", ErrAudioParamInvalid, speed, MinAudioSpeed, MaxAudioSpeed)
	}
	if pitchHz < MinAudioPitchHz || pitchHz > MaxAudioPitchHz {
		return fmt.Errorf("%w: pitchHz %d out of range [%d, %d]", ErrAudioParamInvalid, pitchHz, MinAudioPitchHz, MaxAudioPitchHz)
	}
	if volumePct < MinAudioVolumePct || volumePct > MaxAudioVolumePct {
		return fmt.Errorf("%w: volumePct %d out of range [%d, %d]", ErrAudioParamInvalid, volumePct, MinAudioVolumePct, MaxAudioVolumePct)
	}
	if format != "" {
		normFmt := format.Normalize()
		if !normFmt.Valid() {
			return fmt.Errorf("%w: unsupported audio format %q", ErrAudioParamInvalid, format)
		}
	}
	if trimmedLang := strings.TrimSpace(language); trimmedLang != "" && !audioLangPattern.MatchString(trimmedLang) {
		return fmt.Errorf("%w: invalid language tag %q", ErrAudioParamInvalid, language)
	}
	if _, err := ValidateAudioBaseURL(baseURL); err != nil {
		return err
	}
	if alignMode != "" && !alignMode.Valid() {
		return fmt.Errorf("%w: invalid alignMode %q", ErrAudioParamInvalid, alignMode)
	}

	effectiveProvider := trimmedProvider
	if effectiveProvider == "" && (mode == "" || mode == AudioSourceTTS) {
		effectiveProvider = TTSProviderEdge
	}
	trimmedModel := strings.TrimSpace(model)
	trimmedVoice := strings.TrimSpace(voice)
	isTTSMode := mode == "" || mode == AudioSourceTTS
	if effectiveProvider == TTSProviderEdge {
		if trimmedVoice != "" && !edgeVoicePattern.MatchString(trimmedVoice) {
			return fmt.Errorf("%w: invalid edge_tts voice %q", ErrAudioParamInvalid, voice)
		}
		if isTTSMode && format != "" && format.Normalize() != AudioFormatMP3 {
			return fmt.Errorf("%w: edge_tts only supports mp3 output (got %q)", ErrAudioParamInvalid, format)
		}
	} else if effectiveProvider == TTSProviderOpenAI {
		if trimmedModel != "" && !openAIModelPattern.MatchString(trimmedModel) {
			return fmt.Errorf("%w: invalid openai_tts model %q", ErrAudioModelUnsupported, model)
		}
		if trimmedVoice != "" && !openAIVoicePattern.MatchString(trimmedVoice) {
			return fmt.Errorf("%w: invalid openai_tts voice %q", ErrAudioParamInvalid, voice)
		}
		if isTTSMode {
			if format != "" {
				switch format.Normalize() {
				case AudioFormatMP3, AudioFormatWAV, AudioFormatFLAC, AudioFormatAAC:
				default:
					return fmt.Errorf("%w: openai_tts supports mp3/wav/flac/aac (got %q)", ErrAudioParamInvalid, format)
				}
			}
			if pitchHz != 0 || volumePct != 0 {
				return fmt.Errorf("%w: openai_tts does not support pitchHz or volumePct adjustments", ErrAudioParamInvalid)
			}
		}
	}
	return nil
}

// ValidateAudioNodeExtraParams validates optional V2-2 cloud ASR overrides on an audio node.
func ValidateAudioNodeExtraParams(asrModel, asrBaseURL string) error {
	if trimmedModel := strings.TrimSpace(asrModel); trimmedModel != "" && !openAIModelPattern.MatchString(trimmedModel) {
		return fmt.Errorf("%w: invalid openai_asr model %q", ErrAudioModelUnsupported, asrModel)
	}
	if _, err := ValidateAudioBaseURL(asrBaseURL); err != nil {
		return err
	}
	return nil
}

// NormalizeAndValidateAudioTTSInput resolves defaults and enforces provider compatibility.
func NormalizeAndValidateAudioTTSInput(in AudioTTSInputCheck) (NormalizedAudioTTSParams, error) {
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider == "" {
		provider = TTSProviderEdge
	}
	if provider != TTSProviderEdge && provider != TTSProviderOpenAI {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: unsupported audio provider %q", ErrAudioModelUnsupported, in.Provider)
	}
	if math.IsNaN(in.Speed) || math.IsInf(in.Speed, 0) {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: speed must be finite", ErrAudioParamInvalid)
	}
	speed := in.Speed
	if speed == 0 {
		speed = DefaultAudioSpeed
	}
	if speed < MinAudioSpeed || speed > MaxAudioSpeed {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: speed %.2f out of range [%.1f, %.1f]", ErrAudioParamInvalid, speed, MinAudioSpeed, MaxAudioSpeed)
	}
	if in.PitchHz < MinAudioPitchHz || in.PitchHz > MaxAudioPitchHz {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: pitchHz %d out of range [%d, %d]", ErrAudioParamInvalid, in.PitchHz, MinAudioPitchHz, MaxAudioPitchHz)
	}
	if in.VolumePct < MinAudioVolumePct || in.VolumePct > MaxAudioVolumePct {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: volumePct %d out of range [%d, %d]", ErrAudioParamInvalid, in.VolumePct, MinAudioVolumePct, MaxAudioVolumePct)
	}
	if in.RuneCount > MaxTTSInputRunes {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: narration text exceeds %d characters (got %d)", ErrAudioParamInvalid, MaxTTSInputRunes, in.RuneCount)
	}

	format := in.Format.Normalize()
	if !format.Valid() {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: unsupported audio format %q", ErrAudioParamInvalid, in.Format)
	}

	lang := strings.TrimSpace(in.Language)
	if lang != "" && !audioLangPattern.MatchString(lang) {
		return NormalizedAudioTTSParams{}, fmt.Errorf("%w: invalid language tag %q", ErrAudioParamInvalid, in.Language)
	}

	model := strings.TrimSpace(in.Model)
	voice := strings.TrimSpace(in.Voice)
	baseURL := ""

	switch provider {
	case TTSProviderEdge:
		if voice == "" {
			voice = DefaultEdgeTTSVoice
		}
		if !edgeVoicePattern.MatchString(voice) {
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: invalid edge_tts voice %q", ErrAudioParamInvalid, voice)
		}
		if format != AudioFormatMP3 {
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: edge_tts only supports mp3 output (got %q)", ErrAudioParamInvalid, format)
		}
		if lang == "" {
			lang = localeFromEdgeVoice(voice)
		}
		if model == "" {
			model = "edge-neural"
		}
	case TTSProviderOpenAI:
		if in.PitchHz != 0 || in.VolumePct != 0 {
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: openai_tts does not support pitchHz or volumePct adjustments", ErrAudioParamInvalid)
		}
		if in.RuneCount > MaxOpenAITTSInputRunes {
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: openai_tts input exceeds %d characters (got %d)", ErrAudioParamInvalid, MaxOpenAITTSInputRunes, in.RuneCount)
		}
		if model == "" {
			model = DefaultOpenAITTSModel
		}
		if !openAIModelPattern.MatchString(model) {
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: invalid openai_tts model %q", ErrAudioModelUnsupported, model)
		}
		if voice == "" {
			voice = DefaultOpenAITTSVoice
		}
		if !openAIVoicePattern.MatchString(voice) {
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: invalid openai_tts voice %q", ErrAudioParamInvalid, voice)
		}
		switch format {
		case AudioFormatMP3, AudioFormatWAV, AudioFormatFLAC, AudioFormatAAC:
		default:
			return NormalizedAudioTTSParams{}, fmt.Errorf("%w: openai_tts supports mp3/wav/flac/aac (got %q)", ErrAudioParamInvalid, format)
		}
		var err error
		baseURL, err = ValidateAudioBaseURL(in.BaseURL)
		if err != nil {
			return NormalizedAudioTTSParams{}, err
		}
		if baseURL == "" {
			baseURL = DefaultOpenAITTSBaseURL
		}
	}

	return NormalizedAudioTTSParams{
		Provider:  provider,
		Model:     model,
		Voice:     voice,
		Speed:     speed,
		PitchHz:   in.PitchHz,
		VolumePct: in.VolumePct,
		Format:    format,
		Language:  lang,
		BaseURL:   baseURL,
	}, nil
}

func localeFromEdgeVoice(voice string) string {
	parts := strings.Split(voice, "-")
	if len(parts) >= 2 {
		return parts[0] + "-" + parts[1]
	}
	return "zh-CN"
}

// TimingWord records a single word-level timestamp within a timing segment.
type TimingWord struct {
	Text    string `json:"text"`
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
}

// TimingSegment records a sentence/cue interval and optional word timestamps.
type TimingSegment struct {
	Index   int          `json:"index"`
	Text    string       `json:"text"`
	StartMs int64        `json:"startMs"`
	EndMs   int64        `json:"endMs"`
	Words   []TimingWord `json:"words,omitempty"`
}

// TimingBeat records an optional music beat timestamp anchor in milliseconds.
type TimingBeat struct {
	AtMs     int64   `json:"atMs"`
	Strength float64 `json:"strength,omitempty"`
}

// TimingManifest is the canonical JSON document stored as a timing@1 artifact.
type TimingManifest struct {
	SchemaVersion   int               `json:"schemaVersion"`
	Kind            OutputKind        `json:"kind"`
	AudioArtifactID string            `json:"audioArtifactId"`
	DurationMs      int64             `json:"durationMs"`
	Granularity     TimingGranularity `json:"granularity"`
	AlignSource     TimingAlignSource `json:"alignSource"`
	Language        string            `json:"language,omitempty"`
	Segments        []TimingSegment   `json:"segments"`
	Beats           []TimingBeat      `json:"beats,omitempty"`
	CreatedAt       string            `json:"createdAt"`
}

// AudioBundleManifest is the canonical JSON manifest stored as an audio_bundle@1 artifact.
type AudioBundleManifest struct {
	SchemaVersion    int               `json:"schemaVersion"`
	Kind             OutputKind        `json:"kind"`
	MediaArtifactID  string            `json:"mediaArtifactId"`
	TimingArtifactID string            `json:"timingArtifactId"`
	SRTArtifactID    string            `json:"srtArtifactId"`
	SourceMode       AudioSourceMode   `json:"sourceMode"`
	Provider         string            `json:"provider,omitempty"`
	Model            string            `json:"model,omitempty"`
	Voice            string            `json:"voice,omitempty"`
	Speed            float64           `json:"speed,omitempty"`
	Text             string            `json:"text,omitempty"`
	OriginalFilename string            `json:"originalFilename,omitempty"`
	Format           AudioOutputFormat `json:"format"`
	MIMEType         string            `json:"mimeType"`
	DurationMs       int64             `json:"durationMs"`
	SizeBytes        int64             `json:"sizeBytes"`
	Stream           MediaStreamInfo   `json:"stream"`
	CreatedAt        string            `json:"createdAt"`
}
