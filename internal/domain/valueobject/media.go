package valueobject

import (
	"errors"
	"fmt"
	"strings"
)

// MediaKind identifies the binary media modality stored in MediaArtifactStore.
type MediaKind string

const (
	MediaKindVideo    MediaKind = "video"
	MediaKindAudio    MediaKind = "audio"
	MediaKindImage    MediaKind = "image"
	MediaKindSubtitle MediaKind = "subtitle"
)

func (k MediaKind) Valid() bool {
	switch k {
	case MediaKindVideo, MediaKindAudio, MediaKindImage, MediaKindSubtitle:
		return true
	default:
		return false
	}
}

// MaxMediaArtifactSize caps single binary media ingestion at 2 GiB.
const (
	MaxMediaArtifactSize   int64 = 2 * 1024 * 1024 * 1024
	MaxImportAudioBytes    int64 = 500 * 1024 * 1024
	MaxImportSubtitleBytes int64 = 2 * 1024 * 1024
)

var (
	ErrMediaKindInvalid = errors.New("MEDIA_KIND_INVALID")
	ErrMediaExtInvalid  = errors.New("MEDIA_EXTENSION_INVALID")
)

var mediaKindExtensions = map[MediaKind]map[string]struct{}{
	MediaKindVideo: {
		"mp4": {}, "mov": {}, "webm": {}, "mkv": {},
	},
	MediaKindAudio: {
		"mp3": {}, "wav": {}, "flac": {}, "m4a": {}, "aac": {}, "ogg": {},
	},
	MediaKindImage: {
		"png": {}, "jpg": {}, "jpeg": {}, "webp": {}, "bmp": {},
	},
	MediaKindSubtitle: {
		"srt": {},
	},
}

var mediaMIMETypes = map[string]string{
	"mp4":  "video/mp4",
	"mov":  "video/quicktime",
	"webm": "video/webm",
	"mkv":  "video/x-matroska",
	"mp3":  "audio/mpeg",
	"wav":  "audio/wav",
	"flac": "audio/flac",
	"m4a":  "audio/mp4",
	"aac":  "audio/aac",
	"ogg":  "audio/ogg",
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"webp": "image/webp",
	"bmp":  "image/bmp",
	"srt":  "application/x-subrip",
}

// NormalizeMediaExtension strips an optional single leading dot and enforces
// safe ASCII-alphanumeric extensions (no separators, traversal, or reserved names).
func NormalizeMediaExtension(ext string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(ext))
	trimmed = strings.TrimPrefix(trimmed, ".")
	if len(trimmed) == 0 || len(trimmed) > 10 {
		return "", fmt.Errorf("%w: %q", ErrMediaExtInvalid, ext)
	}
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		isDigit := ch >= '0' && ch <= '9'
		isLower := ch >= 'a' && ch <= 'z'
		if !isDigit && !isLower {
			return "", fmt.Errorf("%w: %q", ErrMediaExtInvalid, ext)
		}
	}
	switch strings.ToUpper(trimmed) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return "", fmt.Errorf("%w: reserved name %q", ErrMediaExtInvalid, ext)
	}
	return trimmed, nil
}

// ValidateMediaKindExtension verifies that ext is safe and permitted for kind.
func ValidateMediaKindExtension(kind MediaKind, ext string) (string, error) {
	if !kind.Valid() {
		return "", fmt.Errorf("%w: %q", ErrMediaKindInvalid, kind)
	}
	normalized, err := NormalizeMediaExtension(ext)
	if err != nil {
		return "", err
	}
	allowed := mediaKindExtensions[kind]
	if _, ok := allowed[normalized]; !ok {
		return "", fmt.Errorf("%w: extension %q is incompatible with %s", ErrMediaExtInvalid, normalized, kind)
	}
	return normalized, nil
}

// DefaultMediaMIMEType returns the canonical MIME type for a normalized extension.
func DefaultMediaMIMEType(ext string) string {
	normalized, err := NormalizeMediaExtension(ext)
	if err != nil {
		return ""
	}
	return mediaMIMETypes[normalized]
}

// VideoStreamInfo describes the primary video stream probed from a media file.
type VideoStreamInfo struct {
	Codec        string  `json:"codec"`
	Profile      string  `json:"profile,omitempty"`
	PixFmt       string  `json:"pixFmt,omitempty"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	FrameRateNum int     `json:"frameRateNum,omitempty"`
	FrameRateDen int     `json:"frameRateDen,omitempty"`
	FPS          float64 `json:"fps,omitempty"`
	DurationMs   int64   `json:"durationMs"`
}

// AudioStreamInfo describes the primary audio stream probed from a media file.
type AudioStreamInfo struct {
	Codec      string `json:"codec"`
	SampleRate int    `json:"sampleRate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// MediaStreamInfo summarizes container and elementary streams returned by ffprobe.
type MediaStreamInfo struct {
	FormatName string           `json:"formatName"`
	DurationMs int64            `json:"durationMs"`
	SizeBytes  int64            `json:"sizeBytes"`
	BitRate    int64            `json:"bitRate,omitempty"`
	Video      *VideoStreamInfo `json:"video,omitempty"`
	Audio      *AudioStreamInfo `json:"audio,omitempty"`
}

// FrameExtractMode selects whether frame extraction targets a timestamp or tail frame.
type FrameExtractMode string

const (
	FrameExtractAtMs FrameExtractMode = "at_ms"
	FrameExtractLast FrameExtractMode = "last"
)

func (m FrameExtractMode) Valid() bool {
	return m == FrameExtractAtMs || m == FrameExtractLast
}

// FrameImageFormat restricts extracted frame image encodings.
type FrameImageFormat string

const (
	FrameFormatPNG  FrameImageFormat = "png"
	FrameFormatJPEG FrameImageFormat = "jpg"
	FrameFormatWebP FrameImageFormat = "webp"
)

func (f FrameImageFormat) Normalize() FrameImageFormat {
	trimmed := FrameImageFormat(strings.ToLower(strings.TrimSpace(string(f))))
	if trimmed == "" {
		return FrameFormatPNG
	}
	if trimmed == "jpeg" {
		return FrameFormatJPEG
	}
	return trimmed
}

func (f FrameImageFormat) Valid() bool {
	switch f {
	case FrameFormatPNG, FrameFormatJPEG, FrameFormatWebP:
		return true
	default:
		return false
	}
}
