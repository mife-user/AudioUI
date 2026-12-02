package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/service/media"
)

type MediaService struct {
	service *media.Service
}

func NewMediaService(service *media.Service) *MediaService {
	return &MediaService{service: service}
}

type PreviewAudioSynthesisRequest struct {
	ProjectID       string   `json:"projectId"`
	NodeID          string   `json:"nodeId"`
	SelectedEdgeIDs []string `json:"selectedEdgeIds,omitempty"`
}

type SynthesizeAudioRequest struct {
	ProjectID       string   `json:"projectId"`
	NodeID          string   `json:"nodeId"`
	SelectedEdgeIDs []string `json:"selectedEdgeIds,omitempty"`
}

type ImportLocalAudioRequest struct {
	ProjectID    string `json:"projectId"`
	NodeID       string `json:"nodeId"`
	SourcePath   string `json:"sourcePath"`
	SubtitlePath string `json:"subtitlePath,omitempty"`
}

type GetNodeTimingRequest struct {
	ProjectID string `json:"projectId"`
	NodeID    string `json:"nodeId"`
	Version   int    `json:"version"`
}

type RealignAudioRequest struct {
	ProjectID     string `json:"projectId"`
	NodeID        string `json:"nodeId"`
	SourceVersion int    `json:"sourceVersion,omitempty"`
}

func (h *MediaService) ListEdgeTTSVoices() []valueobject.EdgeTTSVoiceSpec {
	return h.service.ListEdgeTTSVoices()
}

func (h *MediaService) PreviewAudioSynthesis(request PreviewAudioSynthesisRequest) (entity.AudioSynthesisPreview, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.AudioSynthesisPreview{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.AudioSynthesisPreview{}, errors.New("节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.service.PreviewAudioSynthesis(ctx, projectID, nodeID, request.SelectedEdgeIDs)
}

func (h *MediaService) SynthesizeAudio(request SynthesizeAudioRequest) (entity.GraphMutationReceipt, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	projectValue, _, err := h.service.SynthesizeAudio(ctx, media.SynthesizeAudioInput{
		ProjectID:       projectID,
		NodeID:          nodeID,
		SelectedEdgeIDs: request.SelectedEdgeIDs,
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, nodeID), nil
}

func (h *MediaService) ImportLocalAudio(request ImportLocalAudioRequest) (entity.GraphMutationReceipt, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	projectValue, _, err := h.service.ImportLocalAudio(ctx, media.ImportLocalAudioInput{
		ProjectID:    projectID,
		NodeID:       nodeID,
		SourcePath:   request.SourcePath,
		SubtitlePath: request.SubtitlePath,
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, nodeID), nil
}

func (h *MediaService) GetNodeTiming(request GetNodeTimingRequest) (valueobject.TimingManifest, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return valueobject.TimingManifest{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return valueobject.TimingManifest{}, errors.New("节点 ID 不能为空")
	}
	if request.Version < 1 {
		return valueobject.TimingManifest{}, errors.New("版本号必须为正整数")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.service.GetNodeTiming(ctx, projectID, nodeID, request.Version)
}

func (h *MediaService) RealignAudio(request RealignAudioRequest) (entity.GraphMutationReceipt, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	if request.SourceVersion < 0 {
		return entity.GraphMutationReceipt{}, errors.New("源版本号不能为负数")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	projectValue, _, err := h.service.RealignAudio(ctx, media.RealignAudioInput{
		ProjectID:     projectID,
		NodeID:        nodeID,
		SourceVersion: request.SourceVersion,
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, nodeID), nil
}
