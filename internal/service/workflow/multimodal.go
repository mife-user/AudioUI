package workflow

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

// CommitAssetVersionInput aliases the domain port input for multimodal asset commits.
type CommitAssetVersionInput = port.CommitAssetVersionInput

// CommitFrameChainInput aliases the domain port input for extracted frame chaining.
type CommitFrameChainInput = port.CommitFrameChainInput

// ReadMultimodalSnapshot returns an immutable slot-resolved snapshot for read-only
// previewing without acquiring a node lock.
func (s *Service) ReadMultimodalSnapshot(
	ctx context.Context,
	nodeID string,
	selectedEdgeIDs []string,
	expectedProjectID ...string,
) (entity.Project, entity.MultimodalInputSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	snapshot, err := graph.SnapshotMultimodalInputs(nodeID, selectedEdgeIDs)
	if err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	return project.Clone(), snapshot.Clone(), nil
}

// BeginMultimodalTask freezes direct multimodal slot inputs and locks all
// participating nodes under taskID while holding the workflow command mutex.
func (s *Service) BeginMultimodalTask(
	ctx context.Context,
	taskID string,
	nodeID string,
	selectedEdgeIDs []string,
	expectedProjectID ...string,
) (entity.Project, entity.MultimodalInputSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	if err := valueobject.ValidateID(taskID); err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, fmt.Errorf("%w: taskId: %v", ErrInvalidInput, err)
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	node, err := requireNode(graph, nodeID, "node")
	if err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	if !node.Type.IsMultimodal() {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, fmt.Errorf("%w: %s", ErrRunEntryUnavailable, node.Type)
	}
	if node.Locked {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, fmt.Errorf("%w: %s", ErrNodeLocked, nodeID)
	}
	snapshot, err := graph.SnapshotMultimodalInputs(nodeID, selectedEdgeIDs)
	if err != nil {
		return entity.Project{}, entity.MultimodalInputSnapshot{}, err
	}
	members := make(map[string]struct{}, len(snapshot.InputNodes))
	inputIDs := make([]string, 0, len(snapshot.InputNodes))
	for _, inputNode := range snapshot.InputNodes {
		if s.isNodeLocked(inputNode.ID) {
			return entity.Project{}, entity.MultimodalInputSnapshot{}, fmt.Errorf("%w: %s", ErrRunningChainLocked, inputNode.ID)
		}
		members[inputNode.ID] = struct{}{}
		inputIDs = append(inputIDs, inputNode.ID)
	}
	s.recordRunLockState(runLock{
		RunID:           taskID,
		ProjectID:       project.ID,
		ProjectRevision: project.Revision,
		NodeID:          nodeID,
		InputNodes:      inputIDs,
		Members:         members,
	})
	s.changedWithReason(project.ID, project.Revision, ChangeReasonRunLock)
	return project.Clone(), snapshot.Clone(), nil
}

// AcquireRecoveredTaskLock re-establishes an in-flight task lock after app startup or project switch.
func (s *Service) AcquireRecoveredTaskLock(
	ctx context.Context,
	projectID string,
	taskID string,
	nodeID string,
	memberNodeIDs []string,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := valueobject.ValidateID(taskID); err != nil {
		return fmt.Errorf("%w: taskId: %v", ErrInvalidInput, err)
	}
	project, graph, err := s.loadCurrentForProject(ctx, projectID)
	if err != nil {
		return err
	}
	node, err := requireNode(graph, nodeID, "node")
	if err != nil {
		return err
	}
	if !node.Type.IsMultimodal() {
		return fmt.Errorf("%w: node %s (%s) is not multimodal", ErrNodeKindMismatch, node.ID, node.Type)
	}
	if existing, ok := s.locks[taskID]; ok && existing.ProjectID == project.ID && existing.NodeID == nodeID {
		return nil
	}
	members := make(map[string]struct{}, len(memberNodeIDs)+1)
	inputIDs := make([]string, 0, len(memberNodeIDs)+1)
	addMember := func(id string) error {
		if id == "" {
			return nil
		}
		if _, seen := members[id]; seen {
			return nil
		}
		if s.isNodeLockedByOtherRun(taskID, id) {
			return fmt.Errorf("%w: %s", ErrRunningChainLocked, id)
		}
		members[id] = struct{}{}
		inputIDs = append(inputIDs, id)
		return nil
	}
	for _, id := range memberNodeIDs {
		if err := addMember(id); err != nil {
			return err
		}
	}
	if err := addMember(nodeID); err != nil {
		return err
	}
	s.recordRunLockState(runLock{
		RunID:           taskID,
		ProjectID:       project.ID,
		ProjectRevision: project.Revision,
		NodeID:          nodeID,
		InputNodes:      inputIDs,
		Members:         members,
	})
	s.changedWithReason(project.ID, project.Revision, ChangeReasonRunLock)
	return nil
}

// ReleaseTaskLock releases a multimodal task lock by task ID.
func (s *Service) ReleaseTaskLock(ctx context.Context, taskID string) error {
	return s.ReleaseRunLock(ctx, taskID)
}

// CommitNodeAssetVersion appends an immutable AssetVersion to a multimodal node
// without modifying any existing downstream edge sourceVersion bindings.
func (s *Service) CommitNodeAssetVersion(ctx context.Context, input CommitAssetVersionInput) (entity.Project, entity.AssetVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if err := valueobject.ValidateID(input.TaskID); err != nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: taskId: %v", ErrInvalidInput, err)
	}
	if strings.TrimSpace(input.ManifestArtifactID) == "" {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: manifestArtifactId is required", ErrInvalidInput)
	}
	if input.UpdateImageParams != nil {
		if err := validateParams(entity.NodeParams{Image: input.UpdateImageParams}); err != nil {
			return entity.Project{}, entity.AssetVersion{}, err
		}
	}
	if input.UpdateAudioParams != nil {
		if err := validateParams(entity.NodeParams{Audio: input.UpdateAudioParams}); err != nil {
			return entity.Project{}, entity.AssetVersion{}, err
		}
	}

	var savedProject entity.Project
	var committed entity.AssetVersion
	var changed bool
	err := s.opts.Project.WithExclusive(ctx, func(access port.ProjectAccess) error {
		project, graph, err := loadProjectGraph(ctx, access)
		if err != nil {
			return err
		}
		if input.ProjectID != "" && project.ID != input.ProjectID {
			return fmt.Errorf("%w: expected %s, active %s", ErrProjectChanged, input.ProjectID, project.ID)
		}
		if project.Version < valueobject.MultimodalDAGProjectVersion {
			return fmt.Errorf("%w: multimodal commits require project v%d", ErrInvalidInput, valueobject.MultimodalDAGProjectVersion)
		}
		node, err := requireNode(graph, input.NodeID, "node")
		if err != nil {
			return err
		}
		if !node.Type.IsMultimodal() {
			return fmt.Errorf("%w: node %s (%s) is not multimodal", ErrNodeKindMismatch, node.ID, node.Type)
		}
		if s.isNodeLockedByOtherRun(input.TaskID, node.ID) {
			return fmt.Errorf("%w: %s", ErrRunningChainLocked, node.ID)
		}
		if s.opts.Artifacts == nil {
			return ErrArtifactStoreUnavailable
		}
		store, err := s.opts.Artifacts.ForProject(ctx, project.ID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrArtifactStoreUnavailable, err)
		}
		exists, err := store.Exists(ctx, input.ManifestArtifactID)
		if err != nil || !exists {
			return fmt.Errorf("%w: manifest %s not found", ErrArtifactStoreUnavailable, input.ManifestArtifactID)
		}

		for _, existing := range node.AssetVersions {
			if existing.TaskID == input.TaskID {
				if existing.ArtifactID == input.ManifestArtifactID {
					savedProject = project.Clone()
					committed = existing
					return nil
				}
				return fmt.Errorf("%w: task %s already committed different artifact", ErrRunResultConflict, input.TaskID)
			}
		}

		committed = entity.AssetVersion{
			N:          len(node.AssetVersions) + 1,
			ArtifactID: input.ManifestArtifactID,
			TaskID:     input.TaskID,
		}
		node.AssetVersions = append(node.AssetVersions, committed)
		node.Stale = false
		if input.UpdateImageParams != nil && node.Type == valueobject.NodeTypeImage {
			imgCopy := *input.UpdateImageParams
			node.Params.Image = &imgCopy
		}
		if input.UpdateAudioParams != nil && node.Type == valueobject.NodeTypeAudio {
			audCopy := *input.UpdateAudioParams
			node.Params.Audio = &audCopy
		}

		if err := validateFinalGraph(&project); err != nil {
			return fmt.Errorf("图校验失败: %w", err)
		}
		project.Revision++
		saved, err := access.Save(ctx, project)
		if err != nil {
			return err
		}
		savedProject = saved
		changed = true
		return nil
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	delete(s.locks, input.TaskID)
	if changed {
		s.changed(savedProject.ID, savedProject.Revision)
	} else {
		s.changedWithReason(savedProject.ID, savedProject.Revision, ChangeReasonRunLock)
	}
	return savedProject, committed, nil
}

// CommitExtractedFrameChain atomically creates an image node (with v1 asset) connected
// from an upstream video_gen node, and optionally creates a downstream video_gen node
// wired to its first_frame slot with aspectRatio=adaptive.
func (s *Service) CommitExtractedFrameChain(
	ctx context.Context,
	input CommitFrameChainInput,
) (entity.Project, entity.Node, *entity.Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.Node{}, nil, err
	}
	if err := valueobject.ValidateID(input.TaskID); err != nil {
		return entity.Project{}, entity.Node{}, nil, fmt.Errorf("%w: taskId: %v", ErrInvalidInput, err)
	}
	if strings.TrimSpace(input.ManifestArtifactID) == "" || input.SourceVideoVersion < 1 {
		return entity.Project{}, entity.Node{}, nil, fmt.Errorf("%w: manifestArtifactId and positive sourceVideoVersion are required", ErrInvalidInput)
	}
	if err := validateParams(entity.NodeParams{Image: &input.ImageParams}); err != nil {
		return entity.Project{}, entity.Node{}, nil, err
	}
	if input.CreateNextVideoGen {
		if err := validateParams(input.NextVideoParams); err != nil {
			return entity.Project{}, entity.Node{}, nil, err
		}
	}

	imageTitle, err := normalizeTitle(input.ImageTitle, valueobject.NodeTypeImage)
	if err != nil {
		return entity.Project{}, entity.Node{}, nil, err
	}
	var nextVideoTitle string
	if input.CreateNextVideoGen {
		nextVideoTitle, err = normalizeTitle(input.NextVideoTitle, valueobject.NodeTypeVideoGen)
		if err != nil {
			return entity.Project{}, entity.Node{}, nil, err
		}
	}

	var savedProject entity.Project
	var createdImage entity.Node
	var createdNextVideo *entity.Node
	err = s.opts.Project.WithExclusive(ctx, func(access port.ProjectAccess) error {
		project, graph, err := loadProjectGraph(ctx, access)
		if err != nil {
			return err
		}
		if input.ProjectID != "" && project.ID != input.ProjectID {
			return fmt.Errorf("%w: expected %s, active %s", ErrProjectChanged, input.ProjectID, project.ID)
		}
		if project.Version < valueobject.MultimodalDAGProjectVersion {
			return fmt.Errorf("%w: multimodal commits require project v%d", ErrInvalidInput, valueobject.MultimodalDAGProjectVersion)
		}
		videoNode, err := requireNode(graph, input.VideoNodeID, "videoNode")
		if err != nil {
			return err
		}
		if videoNode.Type != valueobject.NodeTypeVideoGen {
			return fmt.Errorf("%w: node %s (%s) is not video_gen", ErrNodeKindMismatch, videoNode.ID, videoNode.Type)
		}
		if s.isNodeLockedByOtherRun(input.TaskID, videoNode.ID) {
			return fmt.Errorf("%w: %s", ErrRunningChainLocked, videoNode.ID)
		}
		if input.SourceVideoVersion > len(videoNode.AssetVersions) {
			return fmt.Errorf("%w: %s does not have v%d", ErrSourceVersionNotFound, videoNode.ID, input.SourceVideoVersion)
		}
		if s.opts.Artifacts == nil {
			return ErrArtifactStoreUnavailable
		}
		store, err := s.opts.Artifacts.ForProject(ctx, project.ID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrArtifactStoreUnavailable, err)
		}
		exists, err := store.Exists(ctx, input.ManifestArtifactID)
		if err != nil || !exists {
			return fmt.Errorf("%w: manifest %s not found", ErrArtifactStoreUnavailable, input.ManifestArtifactID)
		}

		imgPos := generatedNodePosition(project.Nodes, entity.Position{
			X: videoNode.Position.X + videoNode.Size.Width + 80,
			Y: videoNode.Position.Y,
		}, valueobject.NodeTypeImage)
		if input.ImagePosition != nil {
			imgPos = *input.ImagePosition
		}
		if err := validatePosition(imgPos.X, imgPos.Y); err != nil {
			return err
		}

		imageNodeID := strings.TrimSpace(input.ImageNodeID)
		if imageNodeID != "" {
			if err := valueobject.ValidateID(imageNodeID); err != nil {
				return fmt.Errorf("%w: imageNodeId: %v", ErrInvalidInput, err)
			}
			if _, exists := graph.Node(imageNodeID); exists {
				return fmt.Errorf("%w: imageNodeId %s already exists", ErrInvalidInput, imageNodeID)
			}
		} else {
			imageNodeID, err = valueobject.NewID(valueobject.NodeIDPrefix)
			if err != nil {
				return err
			}
		}
		edge1ID, err := valueobject.NewID(valueobject.EdgeIDPrefix)
		if err != nil {
			return err
		}
		imgParams := input.ImageParams
		imgNode := entity.Node{
			ID:       imageNodeID,
			Type:     valueobject.NodeTypeImage,
			Title:    imageTitle,
			Position: imgPos,
			Size:     entity.DefaultNodeSize(valueobject.NodeTypeImage),
			Params:   entity.NodeParams{Image: &imgParams},
			Rounds:   []entity.Round{},
			AssetVersions: []entity.AssetVersion{
				{N: 1, ArtifactID: input.ManifestArtifactID, TaskID: input.TaskID},
			},
		}
		edge1 := entity.Edge{
			ID:            edge1ID,
			SourceNodeID:  videoNode.ID,
			SourcePort:    valueobject.DefaultEdgePort,
			TargetNodeID:  imgNode.ID,
			Kind:          entity.EdgeKindConnection,
			EdgeRole:      valueobject.EdgeRoleDefault,
			SourceVersion: input.SourceVideoVersion,
		}

		project.Nodes = append(project.Nodes, imgNode)
		project.Edges = append(project.Edges, edge1)
		createdImage = imgNode

		if input.CreateNextVideoGen {
			nextPos := generatedNodePosition(project.Nodes, entity.Position{
				X: imgPos.X + imgNode.Size.Width + 80,
				Y: imgPos.Y,
			}, valueobject.NodeTypeVideoGen)
			if input.NextVideoPosition != nil {
				nextPos = *input.NextVideoPosition
			}
			if err := validatePosition(nextPos.X, nextPos.Y); err != nil {
				return err
			}
			nextID, err := valueobject.NewID(valueobject.NodeIDPrefix)
			if err != nil {
				return err
			}
			edge2ID, err := valueobject.NewID(valueobject.EdgeIDPrefix)
			if err != nil {
				return err
			}
			nextParams := input.NextVideoParams
			if nextParams.VideoGen == nil {
				nextParams.VideoGen = &entity.VideoGenParams{}
			} else {
				vgCopy := *nextParams.VideoGen
				nextParams.VideoGen = &vgCopy
			}
			nextParams.VideoGen.AspectRatio = valueobject.VideoRatioAdaptive
			nextNode := entity.Node{
				ID:       nextID,
				Type:     valueobject.NodeTypeVideoGen,
				Title:    nextVideoTitle,
				Position: nextPos,
				Size:     entity.DefaultNodeSize(valueobject.NodeTypeVideoGen),
				Params:   nextParams,
				Rounds:   []entity.Round{},
			}
			edge2 := entity.Edge{
				ID:            edge2ID,
				SourceNodeID:  imgNode.ID,
				SourcePort:    valueobject.DefaultEdgePort,
				TargetNodeID:  nextNode.ID,
				Kind:          entity.EdgeKindConnection,
				EdgeRole:      valueobject.EdgeRoleFirstFrame,
				SourceVersion: 1,
			}
			project.Nodes = append(project.Nodes, nextNode)
			project.Edges = append(project.Edges, edge2)
			nodeCopy := nextNode.Clone()
			createdNextVideo = &nodeCopy
		}

		if err := bindUnassignedWorkspaces(&project); err != nil {
			return err
		}
		if err := validateFinalGraph(&project); err != nil {
			return fmt.Errorf("图校验失败: %w", err)
		}
		project.Revision++
		saved, err := access.Save(ctx, project)
		if err != nil {
			return err
		}
		savedProject = saved
		return nil
	})
	if err != nil {
		return entity.Project{}, entity.Node{}, nil, err
	}
	delete(s.locks, input.TaskID)
	s.changed(savedProject.ID, savedProject.Revision)
	return savedProject, createdImage.Clone(), createdNextVideo, nil
}

// GetNodeAssetVersion validates node ownership and version binding before returning
// the immutable manifest payload for a multimodal node.
func (s *Service) GetNodeAssetVersion(ctx context.Context, nodeID string, version int, expectedProjectID string) (entity.AssetVersionDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.AssetVersionDetail{}, err
	}
	if nodeID == "" || expectedProjectID == "" || version < 1 {
		return entity.AssetVersionDetail{}, fmt.Errorf("%w: project, node and positive version are required", ErrInvalidInput)
	}
	var detail entity.AssetVersionDetail
	err := s.opts.Project.WithExclusive(ctx, func(access port.ProjectAccess) error {
		project, graph, err := loadProjectGraph(ctx, access)
		if err != nil {
			return err
		}
		if project.ID != expectedProjectID {
			return fmt.Errorf("%w: expected %s, active %s", ErrProjectChanged, expectedProjectID, project.ID)
		}
		node, err := requireNode(graph, nodeID, "node")
		if err != nil {
			return err
		}
		if !node.Type.IsMultimodal() {
			return fmt.Errorf("%w: node %s (%s) is not multimodal", ErrNodeKindMismatch, nodeID, node.Type)
		}
		var selected *entity.AssetVersion
		for i := range node.AssetVersions {
			if node.AssetVersions[i].N == version {
				selected = &node.AssetVersions[i]
				break
			}
		}
		if selected == nil {
			return fmt.Errorf("%w: node %s version %d", ErrSourceVersionNotFound, nodeID, version)
		}
		if selected.ArtifactID == "" {
			return fmt.Errorf("%w: version has no artifact reference", ErrScriptVersionCorrupt)
		}
		if s.opts.Artifacts == nil {
			return ErrArtifactStoreUnavailable
		}
		store, err := s.opts.Artifacts.ForProject(ctx, project.ID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrArtifactStoreUnavailable, err)
		}
		artifact, payload, err := store.Get(ctx, selected.ArtifactID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrScriptVersionCorrupt, err)
		}
		if artifact.ID != selected.ArtifactID || len(payload) > valueobject.MaxPendingPayloadSize || !utf8.Valid(payload) {
			return fmt.Errorf("%w: artifact reference or payload is invalid", ErrScriptVersionCorrupt)
		}
		expectedKind := expectedAssetManifestKind(node.Type)
		if expectedKind != "" {
			if err := valueobject.ValidateStructuredPayload(expectedKind, payload); err != nil {
				return fmt.Errorf("%w: %v", ErrScriptVersionCorrupt, err)
			}
		}
		detail = entity.AssetVersionDetail{
			NodeID:   node.ID,
			NodeType: node.Type,
			Version:  *selected,
			Kind:     expectedKind,
			Payload:  string(payload),
		}
		return nil
	})
	if err != nil {
		return entity.AssetVersionDetail{}, err
	}
	return detail, nil
}

func expectedAssetManifestKind(nodeType valueobject.NodeType) valueobject.OutputKind {
	switch nodeType {
	case valueobject.NodeTypeImage, valueobject.NodeTypeImageGen:
		return valueobject.OutputKindImageAsset
	case valueobject.NodeTypeVideoGen:
		return valueobject.OutputKindVideoAsset
	case valueobject.NodeTypeAudio:
		return valueobject.OutputKindAudioBundle
	default:
		return ""
	}
}
