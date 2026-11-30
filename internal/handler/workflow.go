package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/service/workflow"
)

type WorkflowService struct {
	service *workflow.Service
}

func NewWorkflowService(service *workflow.Service) *WorkflowService {
	return &WorkflowService{service: service}
}

type AddNodeRequest struct {
	ProjectID       string            `json:"projectId"`
	Type            string            `json:"type"`
	Title           string            `json:"title"`
	Parent          string            `json:"parent"`
	ParentCandidate *int              `json:"parentCandidate"`
	Position        entity.Position   `json:"position"`
	Params          entity.NodeParams `json:"params"`
}

type ConnectRequest struct {
	ProjectID    string               `json:"projectId"`
	SourceNodeID string               `json:"sourceNodeId"`
	SourcePort   string               `json:"sourcePort"`
	TargetNodeID string               `json:"targetNodeId"`
	EdgeRole     valueobject.EdgeRole `json:"edgeRole"`
}

type ReconnectTargetRequest struct {
	ProjectID    string               `json:"projectId"`
	ExpectedEdge entity.Edge          `json:"expectedEdge"`
	TargetNodeID string               `json:"targetNodeId"`
	SourcePort   string               `json:"sourcePort,omitempty"`
	EdgeRole     valueobject.EdgeRole `json:"edgeRole,omitempty"`
}

func (h *WorkflowService) AddNode(request AddNodeRequest) (entity.GraphMutationReceipt, error) {
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.AddNode(ctx, workflow.AddNodeInput{
		ProjectID:       projectID,
		Type:            valueobject.NodeType(strings.TrimSpace(request.Type)),
		Title:           strings.TrimSpace(request.Title),
		Parent:          strings.TrimSpace(request.Parent),
		ParentCandidate: request.ParentCandidate,
		Position:        request.Position,
		Params:          request.Params,
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	if len(projectValue.Nodes) == 0 {
		return entity.GraphMutationReceipt{}, errors.New("ADD_NODE_RECEIPT_MISSING_NODE")
	}
	return mutationReceipt(projectValue, projectValue.Nodes[len(projectValue.Nodes)-1].ID), nil
}

func (h *WorkflowService) Connect(sourceID, targetID, projectID string) (entity.GraphMutationReceipt, error) {
	sourceID = strings.TrimSpace(sourceID)
	targetID = strings.TrimSpace(targetID)
	if sourceID == "" || targetID == "" {
		return entity.GraphMutationReceipt{}, errors.New("连接起点与目标节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.Connect(ctx, sourceID, targetID, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, targetID), nil
}

func (h *WorkflowService) ConnectSlot(request ConnectRequest) (entity.GraphMutationReceipt, error) {
	sourceID := strings.TrimSpace(request.SourceNodeID)
	targetID := strings.TrimSpace(request.TargetNodeID)
	if sourceID == "" || targetID == "" {
		return entity.GraphMutationReceipt{}, errors.New("连接起点与目标节点 ID 不能为空")
	}
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.ConnectSlot(ctx, workflow.ConnectInput{
		ProjectID:    projectID,
		SourceNodeID: sourceID,
		SourcePort:   strings.TrimSpace(request.SourcePort),
		TargetNodeID: targetID,
		EdgeRole:     valueobject.EdgeRole(strings.TrimSpace(string(request.EdgeRole))),
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, targetID), nil
}

func (h *WorkflowService) Disconnect(edgeID, projectID string) (entity.GraphMutationReceipt, error) {
	edgeID = strings.TrimSpace(edgeID)
	trimmedProjectID := strings.TrimSpace(projectID)
	if edgeID == "" || trimmedProjectID == "" {
		return entity.GraphMutationReceipt{}, errors.New("连接 ID 与工程 ID 不能为空")
	}
	projectID, err := requireProjectID(trimmedProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, targetID, err := h.service.Disconnect(ctx, edgeID, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, targetID), nil
}

func (h *WorkflowService) ReconnectTarget(request ReconnectTargetRequest) (entity.GraphMutationReceipt, error) {
	request.ProjectID = strings.TrimSpace(request.ProjectID)
	request.TargetNodeID = strings.TrimSpace(request.TargetNodeID)
	request.ExpectedEdge.ID = strings.TrimSpace(request.ExpectedEdge.ID)
	request.ExpectedEdge.SourceNodeID = strings.TrimSpace(request.ExpectedEdge.SourceNodeID)
	request.ExpectedEdge.SourcePort = strings.TrimSpace(request.ExpectedEdge.SourcePort)
	request.ExpectedEdge.TargetNodeID = strings.TrimSpace(request.ExpectedEdge.TargetNodeID)
	request.ExpectedEdge.Kind = strings.TrimSpace(request.ExpectedEdge.Kind)
	request.ExpectedEdge.EdgeRole = valueobject.EdgeRole(strings.TrimSpace(string(request.ExpectedEdge.EdgeRole)))
	if request.ProjectID == "" || request.TargetNodeID == "" || request.ExpectedEdge.ID == "" ||
		request.ExpectedEdge.SourceNodeID == "" || request.ExpectedEdge.TargetNodeID == "" ||
		request.ExpectedEdge.Kind == "" {
		return entity.GraphMutationReceipt{}, errors.New("连接身份、目标与工程 ID 不能为空")
	}
	request.ExpectedEdge = request.ExpectedEdge.WithDefaults()
	projectID, err := requireProjectID(request.ProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.ReconnectTargetSlot(ctx, workflow.ReconnectTargetInput{
		ProjectID:    projectID,
		ExpectedEdge: request.ExpectedEdge,
		TargetNodeID: request.TargetNodeID,
		SourcePort:   strings.TrimSpace(request.SourcePort),
		EdgeRole:     valueobject.EdgeRole(strings.TrimSpace(string(request.EdgeRole))),
	})
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, request.TargetNodeID), nil
}

func (h *WorkflowService) SetEdgeScriptVersion(edgeID string, version int, projectID string) (entity.GraphMutationReceipt, error) {
	edgeID = strings.TrimSpace(edgeID)
	trimmedProjectID := strings.TrimSpace(projectID)
	if edgeID == "" || trimmedProjectID == "" {
		return entity.GraphMutationReceipt{}, errors.New("连接 ID 与工程 ID 不能为空")
	}
	projectID, err := requireProjectID(trimmedProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.SetEdgeScriptVersion(ctx, edgeID, version, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	for _, edge := range projectValue.Edges {
		if edge.ID == edgeID {
			return mutationReceipt(projectValue, edge.TargetNodeID), nil
		}
	}
	return entity.GraphMutationReceipt{}, errors.New("EDGE_RECEIPT_MISSING_EDGE")
}

func (h *WorkflowService) SetEdgeSourceVersion(edgeID string, version int, projectID string) (entity.GraphMutationReceipt, error) {
	edgeID = strings.TrimSpace(edgeID)
	trimmedProjectID := strings.TrimSpace(projectID)
	if edgeID == "" || trimmedProjectID == "" {
		return entity.GraphMutationReceipt{}, errors.New("连接 ID 与工程 ID 不能为空")
	}
	projectID, err := requireProjectID(trimmedProjectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.SetEdgeSourceVersion(ctx, edgeID, version, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	for _, edge := range projectValue.Edges {
		if edge.ID == edgeID {
			return mutationReceipt(projectValue, edge.TargetNodeID), nil
		}
	}
	return entity.GraphMutationReceipt{}, errors.New("EDGE_RECEIPT_MISSING_EDGE")
}

func (h *WorkflowService) MoveNode(id string, x, y float64, projectID string) (entity.GraphMutationReceipt, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.MoveNode(ctx, id, x, y, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, id), nil
}

func (h *WorkflowService) SetNodeLayout(id string, x, y, width, height float64, projectID string) (entity.GraphMutationReceipt, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.SetNodeLayout(ctx, id, x, y, width, height, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, id), nil
}

func (h *WorkflowService) SetNodeCollapsed(id string, collapsed bool, projectID string) (entity.GraphMutationReceipt, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.SetNodeCollapsed(ctx, id, collapsed, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, id), nil
}

func (h *WorkflowService) UpdateNodeParams(id, title string, params entity.NodeParams, projectID string) (entity.GraphMutationReceipt, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	projectValue, err := h.service.UpdateNodeParams(ctx, id, strings.TrimSpace(title), params, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, id), nil
}

func (h *WorkflowService) SelectNode(id, projectID string) (entity.GraphMutationReceipt, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.GraphMutationReceipt{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	projectValue, err := h.service.SelectNode(ctx, id, projectID)
	if err != nil {
		return entity.GraphMutationReceipt{}, err
	}
	return mutationReceipt(projectValue, id), nil
}

func requireProjectID(projectID string) (string, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return "", errors.New("工程 ID 不能为空")
	}
	if err := valueobject.ValidateID(projectID); err != nil {
		return "", err
	}
	return projectID, nil
}

func mutationReceipt(projectValue entity.Project, nodeID string) entity.GraphMutationReceipt {
	return entity.GraphMutationReceipt{
		ProjectID: projectValue.ID, ProjectRevision: projectValue.Revision, NodeID: nodeID,
	}
}

func (h *WorkflowService) ListPending(projectID string) ([]entity.Pending, error) {
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.ListPending(ctx, projectID)
}

func (h *WorkflowService) GetPending(id, projectID string) (entity.PendingDetail, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.PendingDetail{}, errors.New("待应用 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.PendingDetail{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.GetPending(ctx, id, projectID)
}

func (h *WorkflowService) ApplyPending(id string, force bool, projectID string) (entity.Project, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.Project{}, errors.New("待应用 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.Project{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.ApplyPending(ctx, id, force, projectID)
}

func (h *WorkflowService) DiscardPending(id, projectID string) (entity.Project, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return entity.Project{}, errors.New("待应用 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.Project{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.DiscardPending(ctx, id, projectID)
}

func (h *WorkflowService) GetTopicCandidates(nodeID, projectID string) ([]entity.TopicCandidate, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return nil, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.GetTopicCandidates(ctx, nodeID, projectID)
}

func (h *WorkflowService) GetScriptVersion(nodeID string, version int, projectID string) (entity.ScriptVersionDetail, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return entity.ScriptVersionDetail{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.ScriptVersionDetail{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.GetScriptVersion(ctx, nodeID, version, projectID)
}

func (h *WorkflowService) GetNodeAssetVersion(nodeID string, version int, projectID string) (entity.AssetVersionDetail, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return entity.AssetVersionDetail{}, errors.New("节点 ID 不能为空")
	}
	projectID, err := requireProjectID(projectID)
	if err != nil {
		return entity.AssetVersionDetail{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.service.GetNodeAssetVersion(ctx, nodeID, version, projectID)
}
