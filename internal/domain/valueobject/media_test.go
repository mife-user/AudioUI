package valueobject

import (
	"errors"
	"testing"
)

func TestValidateMediaKindExtension(t *testing.T) {
	validCases := []struct {
		kind MediaKind
		ext  string
		want string
		mime string
	}{
		{MediaKindVideo, ".MP4", "mp4", "video/mp4"},
		{MediaKindVideo, " mov ", "mov", "video/quicktime"},
		{MediaKindAudio, "wav", "wav", "audio/wav"},
		{MediaKindAudio, ".FLAC", "flac", "audio/flac"},
		{MediaKindImage, ".PNG", "png", "image/png"},
		{MediaKindImage, "jpeg", "jpeg", "image/jpeg"},
		{MediaKindSubtitle, ".SRT", "srt", "application/x-subrip"},
	}
	for _, tc := range validCases {
		got, err := ValidateMediaKindExtension(tc.kind, tc.ext)
		if err != nil {
			t.Fatalf("ValidateMediaKindExtension(%q, %q) unexpected error = %v", tc.kind, tc.ext, err)
		}
		if got != tc.want {
			t.Fatalf("ValidateMediaKindExtension(%q, %q) = %q, want %q", tc.kind, tc.ext, got, tc.want)
		}
		if mime := DefaultMediaMIMEType(got); mime != tc.mime {
			t.Fatalf("DefaultMediaMIMEType(%q) = %q, want %q", got, mime, tc.mime)
		}
	}

	invalidCases := []struct {
		kind MediaKind
		ext  string
		want error
	}{
		{"binary", "mp4", ErrMediaKindInvalid},
		{MediaKindVideo, "", ErrMediaExtInvalid},
		{MediaKindVideo, "..mp4", ErrMediaExtInvalid},
		{MediaKindVideo, "mp4/../../x", ErrMediaExtInvalid},
		{MediaKindVideo, "nul", ErrMediaExtInvalid},
		{MediaKindVideo, "png", ErrMediaExtInvalid},
		{MediaKindImage, "mp4", ErrMediaExtInvalid},
		{MediaKindAudio, "exe", ErrMediaExtInvalid},
		{MediaKindSubtitle, "mp3", ErrMediaExtInvalid},
	}
	for _, tc := range invalidCases {
		if _, err := ValidateMediaKindExtension(tc.kind, tc.ext); !errors.Is(err, tc.want) {
			t.Fatalf("ValidateMediaKindExtension(%q, %q) error = %v, want %v", tc.kind, tc.ext, err, tc.want)
		}
	}
}

func TestFrameExtractAndImageFormatValidation(t *testing.T) {
	if !FrameExtractAtMs.Valid() || !FrameExtractLast.Valid() {
		t.Fatal("expected valid frame extract modes")
	}
	if FrameExtractMode("first").Valid() {
		t.Fatal("unexpected valid mode")
	}
	if got := FrameImageFormat("").Normalize(); got != FrameFormatPNG {
		t.Fatalf("empty format normalized to %q, want png", got)
	}
	if got := FrameImageFormat(" JPEG ").Normalize(); got != FrameFormatJPEG {
		t.Fatalf("jpeg normalized to %q, want jpg", got)
	}
	if !FrameFormatWebP.Valid() || FrameImageFormat("gif").Valid() {
		t.Fatal("unexpected format validity")
	}
}
