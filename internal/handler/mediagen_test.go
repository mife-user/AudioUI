package handler

import (
	"testing"

	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/service/mediagen"
)

func TestMediaGenHandlerValidationBoundaries(t *testing.T) {
	svc := mediagen.New(mediagen.Options{})
	defer svc.Close()
	h := NewMediaGenService(svc)

	models := h.ListVideoModels()
	if len(models) != 4 {
		t.Fatalf("ListVideoModels len = %d, want 4", len(models))
	}

	if _, err := h.PreviewVideoGen(PreviewVideoGenRequest{ProjectID: "BAD-ID", NodeID: "n_1"}); err == nil {
		t.Fatal("expected invalid projectId error")
	}
	if _, err := h.PreviewVideoGen(PreviewVideoGenRequest{ProjectID: "p_1", NodeID: " "}); err == nil {
		t.Fatal("expected empty nodeId error")
	}
	if _, err := h.StartVideoGen(StartVideoGenRequest{ProjectID: "", NodeID: "n_1"}); err == nil {
		t.Fatal("expected empty projectId error")
	}
	if _, err := h.CancelVideoTask("", "p_1"); err == nil {
		t.Fatal("expected empty taskId error")
	}
	if _, err := h.GetMediaTask(" ", "p_1"); err == nil {
		t.Fatal("expected empty taskId error")
	}
	if _, err := h.ImportLocalImage(ImportLocalImageRequest{ProjectID: "p_1", NodeID: ""}); err == nil {
		t.Fatal("expected empty nodeId error")
	}
	if _, err := h.ExtractVideoFrame(ExtractVideoFrameRequest{ProjectID: "p_1", ImageNodeID: ""}); err == nil {
		t.Fatal("expected empty imageNodeId error")
	}
	if _, err := h.ChainTailFrameToVideoGen(ChainTailFrameRequest{ProjectID: "p_1", VideoNodeID: ""}); err == nil {
		t.Fatal("expected empty videoNodeId error")
	}
	if _, err := h.GetProviderCredentialStatus(valueobject.ProviderSeedance); err == nil {
		t.Fatal("expected error when secret store is nil")
	}
}
