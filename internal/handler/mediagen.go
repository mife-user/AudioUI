package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/service/mediagen"
)

type MediaGenService struct {
	service *mediagen.Service
}

func NewMediaGenService(service *mediagen.Service) *MediaGenService {
	return &MediaGenService{service: service}
}

type SetProviderAPIKeyRequest struct {
	Provider string `json:"provider"`
	APIKey   string `json:"apiKey"`
}

type PreviewVideoGenRequest struct {
	ProjectID       string   `json:"projectId"`
	NodeID          string   `json:"nodeId"`
	SelectedEdgeIDs []string `json:"selectedEdgeIds,omitempty"`
}

type StartVideoGenRequest struct {
	ProjectID       string   `json:"projectId"`
	NodeID          string   `json:"nodeId"`
	SelectedEdgeIDs []string `json:"selectedEdgeIds,omitempty"`
}

type ImportLocalImageRequest struct {
	ProjectID  string `json:"projectId"`
	NodeID     string `json:"nodeId"`
	SourcePath string `json:"sourcePath"`
}

type ExtractVideoFrameRequest struct {
	ProjectID   string                       `json:"projectId"`
	ImageNodeID string                       `json:"imageNodeId"`
	ExtractMode valueobject.FrameExtractMode `json:"extractMode"`
	AtMs        int64                        `json:"atMs"`
	Format      valueobject.FrameImageFormat `json:"format"`
}

type ChainTailFrameRequest struct {
	ProjectID          string                       `json:"projectId"`
	VideoNodeID        string                       `json:"videoNodeId"`
	SourceVideoVersion int                          `json:"sourceVideoVersion"`
	ExtractMode        valueobject.FrameExtractMode `json:"extractMode"`
	AtMs               int64                        `json:"atMs"`
	Format             valueobject.FrameImageFormat `json:"format"`
	ImageTitle         string                       `json:"imageTitle,omitempty"`
	CreateNextVideoGen bool                         `json:"createNextVideoGen"`
	NextVideoTitle     string                       `json:"nextVideoTitle,omitempty"`
	NextVideoParams    entity.NodeParams            `json:"nextVideoParams,omitempty"`
}

func (h *MediaGenService) ListVideoModels() []valueobject.SeedanceModelSpec {
	return h.service.ListVideoModels()
}

func (h *MediaGenService) GetProviderCredentialStatus(provider string) (valueobject.ProviderCredentialStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return h.service.ProviderCredentialStatus(ctx, strings.TrimSpace(provider))
}

func (h *MediaGenService) SetProviderAPIKey(request SetProviderAPIKeyRequest) (valueobject.ProviderCredentialStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return h.service.SetProviderAPIKey(ctx, strings.TrimSpace(request.Provider), request.APIKey)
}

func (h *MediaGenService) DeleteProviderAPIKey(provider string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return h.service.DeleteProviderAPIKey(ctx, strings.TrimSpace(provider))
}

func (h *MediaGenService) PreviewVideoGen(request PreviewVideoGenRequest) (entity.VideoGenPreview, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.VideoGenPreview{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.VideoGenPreview{}, errors.New("节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.service.PreviewVideoGen(ctx, projectID, nodeID, request.SelectedEdgeIDs)
}

func (h *MediaGenService) StartVideoGen(request StartVideoGenRequest) (entity.MediaTask, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.MediaTask{}, errors.New("节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.StartVideoGen(ctx, projectID, nodeID, request.SelectedEdgeIDs)
}

func (h *MediaGenService) CancelVideoTask(taskID, projectID string) (entity.MediaTask, error) {
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return entity.MediaTask{}, errors.New("任务 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.service.CancelVideoTask(ctx, projectID, taskID)
}

func (h *MediaGenService) ResumeProjectTasks(projectID string) error {
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.ResumeProjectTasks(ctx, projectID)
}

func (h *MediaGenService) ListMediaTasks(projectID string) ([]entity.MediaTaskSummary, error) {
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.service.ListMediaTasks(ctx, projectID)
}

func (h *MediaGenService) GetMediaTask(taskID, projectID string) (entity.MediaTask, error) {
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return entity.MediaTask{}, errors.New("任务 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.service.GetMediaTask(ctx, projectID, taskID)
}

func (h *MediaGenService) ImportLocalImage(request ImportLocalImageRequest) (entity.GraphMutationReceipt, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	nodeID := strings.TrimSpace(request.NodeID)
	if nodeID == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, _, err := h.service.ImportLocalImage(ctx, mediagen.ImportLocalImageInput{
		ProjectID:  projectID,
		NodeID:     nodeID,
		SourcePath: request.SourcePath,
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, nodeID), nil
}

func (h *MediaGenService) ExtractVideoFrame(request ExtractVideoFrameRequest) (entity.GraphMutationReceipt, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	nodeID := strings.TrimSpace(request.ImageNodeID)
	if nodeID == "" {
		return entity.GraphMutationReceipt{}, errors.New("图片节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, _, err := h.service.ExtractVideoFrame(ctx, mediagen.ExtractVideoFrameInput{
		ProjectID:   projectID,
		ImageNodeID: nodeID,
		ExtractMode: request.ExtractMode,
		AtMs:        request.AtMs,
		Format:      request.Format,
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, nodeID), nil
}

func (h *MediaGenService) ChainTailFrameToVideoGen(request ChainTailFrameRequest) (entity.ChainTailFrameResult, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	videoNodeID := strings.TrimSpace(request.VideoNodeID)
	if videoNodeID == "" {
		return entity.ChainTailFrameResult{}, errors.New("视频节点 ID 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.ChainTailFrameToVideoGen(ctx, mediagen.ChainTailFrameInput{
		ProjectID:          projectID,
		VideoNodeID:        videoNodeID,
		SourceVideoVersion: request.SourceVideoVersion,
		ExtractMode:        request.ExtractMode,
		AtMs:               request.AtMs,
		Format:             request.Format,
		ImageTitle:         strings.TrimSpace(request.ImageTitle),
		CreateNextVideoGen: request.CreateNextVideoGen,
		NextVideoTitle:     strings.TrimSpace(request.NextVideoTitle),
		NextVideoParams:    request.NextVideoParams,
	})
}
