package valueobject

import (
	"errors"
	"testing"
)

func TestResolveSeedanceModelSpec(t *testing.T) {
	models := ListSeedanceModels()
	if len(models) != 4 {
		t.Fatalf("ListSeedanceModels len = %d, want 4", len(models))
	}
	def, err := ResolveSeedanceModelSpec("")
	if err != nil {
		t.Fatalf("ResolveSeedanceModelSpec(\"\") error = %v", err)
	}
	if def.ID != DefaultSeedanceModel || def.DefaultResolution != VideoResolution720p || def.DefaultDuration != 5 {
		t.Fatalf("unexpected default spec: %+v", def)
	}

	ep, err := ResolveSeedanceModelSpec("ep-20261129-abc123")
	if err != nil || !ep.IsEndpoint || ep.Capabilities.MaxDurationSec != 30 {
		t.Fatalf("ResolveSeedanceModelSpec(ep-*) = %+v, err=%v", ep, err)
	}

	if _, err := ResolveSeedanceModelSpec("unknown-model"); !errors.Is(err, ErrVideoModelUnsupported) {
		t.Fatalf("unknown model err = %v, want VIDEO_MODEL_UNSUPPORTED", err)
	}
}

func TestNormalizeAndValidateVideoGenInput(t *testing.T) {
	t.Run("text_to_video_defaults", func(t *testing.T) {
		got, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Provider != ProviderSeedance || got.Model != DefaultSeedanceModel ||
			got.Resolution != VideoResolution720p || got.AspectRatio != VideoRatio16x9 || got.DurationSec != 5 {
			t.Fatalf("unexpected defaults: %+v", got)
		}
	})

	t.Run("frame_inputs_require_adaptive", func(t *testing.T) {
		got, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			HasFirstFrame: true,
			HasLastFrame:  true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.AspectRatio != VideoRatioAdaptive {
			t.Fatalf("aspectRatio = %q, want adaptive", got.AspectRatio)
		}

		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			HasFirstFrame: true,
			HasLastFrame:  true,
			AspectRatio:   VideoRatio16x9,
		}); !errors.Is(err, ErrVideoParamIncompatible) {
			t.Fatalf("expected VIDEO_PARAM_INCOMPATIBLE, got %v", err)
		}
	})

	t.Run("last_frame_without_first_frame_rejected", func(t *testing.T) {
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			HasLastFrame: true,
		}); !errors.Is(err, ErrVideoSlotIncompatible) {
			t.Fatalf("expected VIDEO_SLOT_INCOMPATIBLE, got %v", err)
		}
	})

	t.Run("1_5_pro_forbids_mixing_frame_and_reference_image", func(t *testing.T) {
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			Model:               "doubao-seedance-1-5-pro-251215",
			HasFirstFrame:       true,
			ReferenceImageCount: 1,
		}); !errors.Is(err, ErrVideoSlotIncompatible) {
			t.Fatalf("expected VIDEO_SLOT_INCOMPATIBLE, got %v", err)
		}

		// 2.5 permits combining frames and reference images.
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			Model:               "doubao-seedance-2-5-260628",
			HasFirstFrame:       true,
			ReferenceImageCount: 2,
		}); err != nil {
			t.Fatalf("seedance 2.5 unexpected error: %v", err)
		}
	})

	t.Run("reference_image_max_and_unsupported_v1_slots", func(t *testing.T) {
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			Model:               "doubao-seedance-1-5-pro-251215",
			ReferenceImageCount: 5,
		}); !errors.Is(err, ErrVideoSlotIncompatible) {
			t.Fatalf("expected VIDEO_SLOT_INCOMPATIBLE, got %v", err)
		}
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			ReferenceAudioCount: 1,
		}); !errors.Is(err, ErrVideoSlotIncompatible) {
			t.Fatalf("expected VIDEO_SLOT_INCOMPATIBLE for reference_audio, got %v", err)
		}
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			ReferenceVideoCount: 1,
		}); !errors.Is(err, ErrVideoSlotIncompatible) {
			t.Fatalf("expected VIDEO_SLOT_INCOMPATIBLE for reference_video, got %v", err)
		}
	})

	t.Run("duration_and_resolution_bounds", func(t *testing.T) {
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			Model:      "doubao-seedance-1-5-pro-251215",
			Resolution: VideoResolution4K,
		}); !errors.Is(err, ErrVideoParamInvalid) {
			t.Fatalf("expected VIDEO_PARAM_INVALID for 4k on 1.5 pro, got %v", err)
		}
		if _, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			Model:       "doubao-seedance-1-5-pro-251215",
			DurationSec: 20,
		}); !errors.Is(err, ErrVideoParamInvalid) {
			t.Fatalf("expected VIDEO_PARAM_INVALID for 20s on 1.5 pro, got %v", err)
		}
		got, err := NormalizeAndValidateVideoGenInput(VideoGenInputCheck{
			Model:       "doubao-seedance-2-5-260628",
			Resolution:  VideoResolution4K,
			DurationSec: -1,
		})
		if err != nil || got.DurationSec != -1 || got.Resolution != VideoResolution4K {
			t.Fatalf("expected valid 4k auto-duration on 2.5, got %+v err=%v", got, err)
		}
	})
}
