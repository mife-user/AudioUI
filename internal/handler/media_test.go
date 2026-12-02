package handler

import (
	"testing"

	"audio-ui/internal/service/media"
)

func TestMediaServiceValidationGuards(t *testing.T) {
	h := NewMediaService(media.New(media.Options{}))

	if voices := h.ListEdgeTTSVoices(); len(voices) == 0 {
		t.Fatal("expected built-in edge voices")
	}
	if _, err := h.PreviewAudioSynthesis(PreviewAudioSynthesisRequest{}); err == nil {
		t.Fatal("expected error for missing projectId")
	}
	if _, err := h.PreviewAudioSynthesis(PreviewAudioSynthesisRequest{ProjectID: "p_1"}); err == nil {
		t.Fatal("expected error for missing nodeId")
	}
	if _, err := h.SynthesizeAudio(SynthesizeAudioRequest{ProjectID: "p_1"}); err == nil {
		t.Fatal("expected error for missing nodeId")
	}
	if _, err := h.ImportLocalAudio(ImportLocalAudioRequest{ProjectID: "p_1"}); err == nil {
		t.Fatal("expected error for missing nodeId")
	}
	if _, err := h.GetNodeTiming(GetNodeTimingRequest{ProjectID: "p_1", NodeID: "n_1", Version: 0}); err == nil {
		t.Fatal("expected error for non-positive version")
	}
	if _, err := h.RealignAudio(RealignAudioRequest{}); err == nil {
		t.Fatal("expected error for missing projectId")
	}
	if _, err := h.RealignAudio(RealignAudioRequest{ProjectID: "p_1"}); err == nil {
		t.Fatal("expected error for missing nodeId")
	}
	if _, err := h.RealignAudio(RealignAudioRequest{ProjectID: "p_1", NodeID: "n_1", SourceVersion: -1}); err == nil {
		t.Fatal("expected error for negative sourceVersion")
	}
}
