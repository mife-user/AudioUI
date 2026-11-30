package workflow

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode/utf8"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	ChangeReasonProject = "project"
	ChangeReasonGraph   = "graph"
	ChangeReasonPending = "pending"
	ChangeReasonRun     = "run"
	ChangeReasonRunLock = "run_lock"
)

type Options struct {
	Project         port.ProjectSession
	CandidateReader TopicCandidateReader
	Pending         port.PendingStoreProvider
	Artifacts       port.ArtifactStoreProvider
	MediaArtifacts  port.MediaArtifactStoreProvider
	ContextHasher   port.ContextHasher
	OnChange        func(projectID string, revision int64, reason string)
}

type Service struct {
	opts  Options
	mu    sync.Mutex
	locks map[string]runLock
}

func New(opts Options) *Service {
	return &Service{opts: opts, locks: make(map[string]runLock)}
}

type AddNodeInput struct {
	ProjectID       string
	Type            valueobject.NodeType
	Title           string
	Parent          string
	ParentCandidate *int
	Position        entity.Position
	Params          entity.NodeParams
}

func (s *Service) AddNode(ctx context.Context, input AddNodeInput) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	if !input.Type.Valid() {
		return entity.Project{}, fmt.Errorf("%w: %q", ErrUnknownNodeType, input.Type)
	}
	if err := validatePosition(input.Position.X, input.Position.Y); err != nil {
		return entity.Project{}, err
	}
	if err := validateParams(input.Params); err != nil {
		return entity.Project{}, err
	}
	title, err := normalizeTitle(input.Title, input.Type)
	if err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, err
	}
	node := entity.Node{
		Type:     input.Type,
		Title:    title,
		Position: input.Position,
		Size:     entity.DefaultNodeSize(input.Type),
		Params:   input.Params,
		Rounds:   []entity.Round{},
	}
	if input.ParentCandidate != nil {
		return entity.Project{}, fmt.Errorf("%w: parentCandidate is not supported", ErrNodeConnectionInvalid)
	}
	if input.Type == valueobject.NodeTypeCandidate {
		return entity.Project{}, fmt.Errorf("%w: candidate nodes are application-generated", ErrNodeConnectionInvalid)
	}
	if input.Parent != "" {
		parent, err := requireNode(graph, input.Parent, "parent")
		if err != nil {
			return entity.Project{}, err
		}
		if project.Version >= valueobject.MultimodalDAGProjectVersion &&
			!entity.ValidateEdgeSlotCompatibility(parent.Type, node.Type, valueobject.EdgeRoleDefault) {
			return entity.Project{}, fmt.Errorf("%w: %s cannot connect to %s slot %q", ErrNodeConnectionInvalid, parent.Type, node.Type, valueobject.EdgeRoleDefault)
		}
		if err := s.ensureEditable(parent.ID); err != nil {
			return entity.Project{}, err
		}
	}
	id, err := valueobject.NewID(valueobject.NodeIDPrefix)
	if err != nil {
		return entity.Project{}, err
	}
	node.ID = id
	if node.Type == valueobject.NodeTypeTopic {
		node.WorkspaceRootID = id
	}
	project.Nodes = append(project.Nodes, node)
	if input.Parent != "" {
		edgeID, err := valueobject.NewID(valueobject.EdgeIDPrefix)
		if err != nil {
			return entity.Project{}, err
		}
		parent, _ := graph.Node(input.Parent)
		edge := entity.Edge{
			ID: edgeID, SourceNodeID: input.Parent, TargetNodeID: id, Kind: entity.EdgeKindConnection,
			SourceVersion: sourceVersionAtConnection(project.Version, parent),
		}
		if project.Version >= valueobject.MultimodalDAGProjectVersion {
			edge.SourcePort = valueobject.DefaultEdgePort
			edge.EdgeRole = valueobject.EdgeRoleDefault
		}
		project.Edges = append(project.Edges, edge)
	}
	if err := bindUnassignedWorkspaces(&project); err != nil {
		return entity.Project{}, err
	}
	if err := validateFinalGraph(&project); err != nil {
		return entity.Project{}, fmt.Errorf("图校验失败: %w", err)
	}
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

type ConnectInput struct {
	ProjectID    string
	SourceNodeID string
	SourcePort   string
	TargetNodeID string
	EdgeRole     valueobject.EdgeRole
}

type ReconnectTargetInput struct {
	ProjectID    string
	ExpectedEdge entity.Edge
	TargetNodeID string
	SourcePort   string
	EdgeRole     valueobject.EdgeRole
}

func (s *Service) Connect(ctx context.Context, sourceID, targetID string, expectedProjectID ...string) (entity.Project, error) {
	return s.ConnectSlot(ctx, ConnectInput{
		ProjectID:    firstExpectedProjectID(expectedProjectID),
		SourceNodeID: sourceID,
		SourcePort:   valueobject.DefaultEdgePort,
		TargetNodeID: targetID,
		EdgeRole:     valueobject.EdgeRoleDefault,
	})
}

func (s *Service) ConnectSlot(ctx context.Context, input ConnectInput) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	sourcePort := input.SourcePort
	if sourcePort == "" {
		sourcePort = valueobject.DefaultEdgePort
	}
	if err := valueobject.ValidateEdgePort(sourcePort); err != nil {
		return entity.Project{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	role := input.EdgeRole
	if role == "" {
		role = valueobject.EdgeRoleDefault
	}
	if !role.Valid() {
		return entity.Project{}, fmt.Errorf("%w: edgeRole %q", ErrInvalidInput, input.EdgeRole)
	}
	project, graph, err := s.loadCurrentForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, err
	}
	source, err := requireNode(graph, input.SourceNodeID, "source")
	if err != nil {
		return entity.Project{}, err
	}
	target, err := requireNode(graph, input.TargetNodeID, "target")
	if err != nil {
		return entity.Project{}, err
	}
	if input.SourceNodeID == input.TargetNodeID {
		return entity.Project{}, fmt.Errorf("%w: %s", ErrSelfConnect, input.TargetNodeID)
	}
	if project.Version < valueobject.MultimodalDAGProjectVersion {
		if sourcePort != valueobject.DefaultEdgePort || role != valueobject.EdgeRoleDefault {
			return entity.Project{}, fmt.Errorf("%w: slot connections require project v%d", ErrNodeConnectionInvalid, valueobject.MultimodalDAGProjectVersion)
		}
		if _, exists := graph.EdgeBetween(input.SourceNodeID, input.TargetNodeID); exists {
			return project, nil
		}
	} else {
		if !entity.TargetSupportsEdgeRole(target.Type, role) {
			return entity.Project{}, fmt.Errorf("%w: %s does not accept edgeRole %q", ErrNodeConnectionInvalid, target.Type, role)
		}
		if !entity.ValidateEdgeSlotCompatibility(source.Type, target.Type, role) {
			return entity.Project{}, fmt.Errorf("%w: %s cannot connect to %s slot %q", ErrNodeConnectionInvalid, source.Type, target.Type, role)
		}
		if _, exists := graph.EdgeBySlot(input.SourceNodeID, sourcePort, input.TargetNodeID, role); exists {
			return project, nil
		}
	}
	if graph.IsAncestor(input.TargetNodeID, input.SourceNodeID) {
		return entity.Project{}, fmt.Errorf("%w: %s → %s", ErrCycleDetected, input.SourceNodeID, input.TargetNodeID)
	}
	descendants, err := graph.Subtree(input.TargetNodeID)
	if err != nil {
		return entity.Project{}, err
	}
	if err := s.ensureEditable(append(descendants, input.SourceNodeID)...); err != nil {
		return entity.Project{}, err
	}
	hadInputs := len(graph.Incoming(input.TargetNodeID)) > 0
	edgeID, err := valueobject.NewID(valueobject.EdgeIDPrefix)
	if err != nil {
		return entity.Project{}, err
	}
	edge := entity.Edge{
		ID: edgeID, SourceNodeID: input.SourceNodeID, TargetNodeID: input.TargetNodeID, Kind: entity.EdgeKindConnection,
		SourceVersion: sourceVersionAtConnection(project.Version, source),
	}
	if project.Version >= valueobject.MultimodalDAGProjectVersion {
		edge.SourcePort = sourcePort
		edge.EdgeRole = role
	}
	project.Edges = append(project.Edges, edge)
	if hadInputs {
		markSubtreeStale(&project, descendants)
	}
	if err := bindUnassignedWorkspaces(&project); err != nil {
		return entity.Project{}, err
	}
	if err := validateFinalGraph(&project); err != nil {
		return entity.Project{}, fmt.Errorf("图校验失败: %w", err)
	}
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

func (s *Service) Disconnect(ctx context.Context, edgeID string, expectedProjectID ...string) (entity.Project, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, "", err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, "", err
	}
	edge, ok := graph.Edge(edgeID)
	if !ok {
		return entity.Project{}, "", fmt.Errorf("%w: %s", ErrEdgeNotFound, edgeID)
	}
	if edge.Kind == entity.EdgeKindCandidateSource {
		return entity.Project{}, "", fmt.Errorf("%w: 候选生成来源不能断开", ErrProtectedEdge)
	}
	descendants, err := graph.Subtree(edge.TargetNodeID)
	if err != nil {
		return entity.Project{}, "", err
	}
	if err := s.ensureEditable(append(descendants, edge.SourceNodeID)...); err != nil {
		return entity.Project{}, "", err
	}
	for i := range project.Edges {
		if project.Edges[i].ID == edgeID {
			project.Edges = append(project.Edges[:i], project.Edges[i+1:]...)
			break
		}
	}
	markSubtreeStale(&project, descendants)
	if err := bindUnassignedWorkspaces(&project); err != nil {
		return entity.Project{}, "", err
	}
	if err := validateFinalGraph(&project); err != nil {
		return entity.Project{}, "", fmt.Errorf("图校验失败: %w", err)
	}
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, "", err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, edge.TargetNodeID, nil
}

func (s *Service) ReconnectTarget(ctx context.Context, expectedEdge entity.Edge, newTargetID string, expectedProjectID ...string) (entity.Project, error) {
	return s.ReconnectTargetSlot(ctx, ReconnectTargetInput{
		ProjectID:    firstExpectedProjectID(expectedProjectID),
		ExpectedEdge: expectedEdge,
		TargetNodeID: newTargetID,
	})
}

func (s *Service) ReconnectTargetSlot(ctx context.Context, input ReconnectTargetInput) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, err
	}
	edge, ok := graph.Edge(input.ExpectedEdge.ID)
	if !ok {
		return entity.Project{}, fmt.Errorf("%w: %s", ErrEdgeNotFound, input.ExpectedEdge.ID)
	}
	if project.Version >= valueobject.MultimodalDAGProjectVersion {
		if edge.WithDefaults() != input.ExpectedEdge.WithDefaults() {
			return entity.Project{}, fmt.Errorf("%w: edge %s changed", ErrEdgeConflict, edge.ID)
		}
	} else if edge != input.ExpectedEdge {
		return entity.Project{}, fmt.Errorf("%w: edge %s changed", ErrEdgeConflict, edge.ID)
	}
	newSourcePort := input.SourcePort
	if newSourcePort == "" {
		newSourcePort = edge.NormalizedSourcePort()
	}
	if err := valueobject.ValidateEdgePort(newSourcePort); err != nil {
		return entity.Project{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	newRole := input.EdgeRole
	if newRole == "" {
		newRole = edge.NormalizedRole()
	}
	if !newRole.Valid() {
		return entity.Project{}, fmt.Errorf("%w: edgeRole %q", ErrInvalidInput, input.EdgeRole)
	}
	newTargetID := input.TargetNodeID
	if newTargetID == edge.TargetNodeID && newSourcePort == edge.NormalizedSourcePort() && newRole == edge.NormalizedRole() {
		return project, nil
	}
	if edge.Kind == entity.EdgeKindCandidateSource {
		return entity.Project{}, fmt.Errorf("%w: 候选生成来源不能改接", ErrProtectedEdge)
	}
	target, err := requireNode(graph, newTargetID, "target")
	if err != nil {
		return entity.Project{}, err
	}
	if newTargetID == edge.SourceNodeID {
		return entity.Project{}, fmt.Errorf("%w: %s", ErrSelfConnect, newTargetID)
	}
	if project.Version < valueobject.MultimodalDAGProjectVersion {
		if newSourcePort != valueobject.DefaultEdgePort || newRole != valueobject.EdgeRoleDefault {
			return entity.Project{}, fmt.Errorf("%w: slot reconnect requires project v%d", ErrNodeConnectionInvalid, valueobject.MultimodalDAGProjectVersion)
		}
		if _, exists := graph.EdgeBetween(edge.SourceNodeID, newTargetID); exists {
			return entity.Project{}, fmt.Errorf("%w: 目标已连接该上游", ErrEdgeConflict)
		}
	} else {
		source, err := requireNode(graph, edge.SourceNodeID, "source")
		if err != nil {
			return entity.Project{}, err
		}
		if !entity.TargetSupportsEdgeRole(target.Type, newRole) {
			return entity.Project{}, fmt.Errorf("%w: %s does not accept edgeRole %q", ErrNodeConnectionInvalid, target.Type, newRole)
		}
		if !entity.ValidateEdgeSlotCompatibility(source.Type, target.Type, newRole) {
			return entity.Project{}, fmt.Errorf("%w: %s cannot connect to %s slot %q", ErrNodeConnectionInvalid, source.Type, target.Type, newRole)
		}
		if _, exists := graph.EdgeBySlot(edge.SourceNodeID, newSourcePort, newTargetID, newRole); exists {
			return entity.Project{}, fmt.Errorf("%w: 目标槽位已连接该上游端口", ErrEdgeConflict)
		}
	}
	if newTargetID != edge.TargetNodeID && graph.IsAncestor(newTargetID, edge.SourceNodeID) {
		return entity.Project{}, fmt.Errorf("%w: %s → %s", ErrCycleDetected, edge.SourceNodeID, newTargetID)
	}
	oldAffected, err := graph.Subtree(edge.TargetNodeID)
	if err != nil {
		return entity.Project{}, err
	}
	newAffected, err := graph.Subtree(newTargetID)
	if err != nil {
		return entity.Project{}, err
	}
	affected := make([]string, 0, len(oldAffected)+len(newAffected))
	seen := make(map[string]struct{}, cap(affected))
	addAffected := func(ids []string) {
		for _, id := range ids {
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			affected = append(affected, id)
		}
	}
	addAffected(oldAffected)
	addAffected(newAffected)
	if err := s.ensureEditable(append(affected, edge.SourceNodeID)...); err != nil {
		return entity.Project{}, err
	}
	for i := range project.Edges {
		if project.Edges[i].ID == edge.ID {
			project.Edges[i].TargetNodeID = newTargetID
			if project.Version >= valueobject.MultimodalDAGProjectVersion {
				project.Edges[i].SourcePort = newSourcePort
				project.Edges[i].EdgeRole = newRole
			}
			break
		}
	}
	markSubtreeStale(&project, affected)
	if err := bindUnassignedWorkspaces(&project); err != nil {
		return entity.Project{}, err
	}
	if err := validateFinalGraph(&project); err != nil {
		return entity.Project{}, fmt.Errorf("图校验失败: %w", err)
	}
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

func sourceVersionAtConnection(projectVersion int, source *entity.Node) int {
	if projectVersion < valueobject.VersionedDAGProjectVersion || source == nil {
		return 0
	}
	if source.Type == valueobject.NodeTypeScript {
		if len(source.ScriptVersions) == 0 {
			return 0
		}
		return source.ScriptVersions[len(source.ScriptVersions)-1].N
	}
	if projectVersion >= valueobject.MultimodalDAGProjectVersion && source.Type.IsMultimodal() {
		if len(source.AssetVersions) == 0 {
			return 0
		}
		return source.AssetVersions[len(source.AssetVersions)-1].N
	}
	return 0
}

func (s *Service) SetEdgeScriptVersion(ctx context.Context, edgeID string, version int, expectedProjectID ...string) (entity.Project, error) {
	return s.setEdgeSourceVersion(ctx, edgeID, version, true, firstExpectedProjectID(expectedProjectID))
}

func (s *Service) SetEdgeSourceVersion(ctx context.Context, edgeID string, version int, expectedProjectID ...string) (entity.Project, error) {
	return s.setEdgeSourceVersion(ctx, edgeID, version, false, firstExpectedProjectID(expectedProjectID))
}

func (s *Service) setEdgeSourceVersion(ctx context.Context, edgeID string, version int, scriptOnly bool, expectedProjectID string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	if version < 0 {
		return entity.Project{}, ErrInvalidInput
	}
	project, graph, err := s.loadCurrentForProject(ctx, expectedProjectID)
	if err != nil {
		return entity.Project{}, err
	}
	if project.Version < valueobject.VersionedDAGProjectVersion {
		return entity.Project{}, ErrInvalidInput
	}
	edge, ok := graph.Edge(edgeID)
	if !ok || edge.Kind != entity.EdgeKindConnection {
		return entity.Project{}, ErrEdgeNotFound
	}
	source, _ := graph.Node(edge.SourceNodeID)
	if scriptOnly || project.Version < valueobject.MultimodalDAGProjectVersion {
		if source.Type != valueobject.NodeTypeScript || version > len(source.ScriptVersions) {
			return entity.Project{}, ErrScriptVersionNotFound
		}
	} else {
		count, versioned := source.OutputVersionCount()
		if !versioned || version > count {
			return entity.Project{}, ErrSourceVersionNotFound
		}
	}
	if edge.SourceVersion == version {
		return project, nil
	}
	descendants, err := graph.Subtree(edge.TargetNodeID)
	if err != nil {
		return entity.Project{}, err
	}
	if err := s.ensureEditable(append(descendants, edge.SourceNodeID)...); err != nil {
		return entity.Project{}, err
	}
	for i := range project.Edges {
		if project.Edges[i].ID == edgeID {
			project.Edges[i].SourceVersion = version
			break
		}
	}
	markSubtreeStale(&project, descendants)
	if err := validateFinalGraph(&project); err != nil {
		return entity.Project{}, fmt.Errorf("图校验失败: %w", err)
	}
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

func (s *Service) MoveNode(ctx context.Context, id string, x, y float64, expectedProjectID ...string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	if err := validatePosition(x, y); err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, err
	}
	node, err := requireNode(graph, id, "node")
	if err != nil {
		return entity.Project{}, err
	}
	if node.Position.X == x && node.Position.Y == y {
		return project, nil
	}
	node.Position = entity.Position{X: x, Y: y}
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

func (s *Service) SetNodeLayout(ctx context.Context, id string, x, y, width, height float64, expectedProjectID ...string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	if err := validatePosition(x, y); err != nil {
		return entity.Project{}, err
	}
	size := entity.NodeSize{Width: width, Height: height}
	if err := validateNodeSize(size); err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, err
	}
	node, err := requireNode(graph, id, "node")
	if err != nil {
		return entity.Project{}, err
	}
	position := entity.Position{X: x, Y: y}
	if node.Position == position && node.Size == size {
		return project, nil
	}
	node.Position = position
	node.Size = size
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

func (s *Service) SetNodeCollapsed(ctx context.Context, id string, collapsed bool, expectedProjectID ...string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, err
	}
	node, err := requireNode(graph, id, "node")
	if err != nil {
		return entity.Project{}, err
	}
	if node.Collapsed == collapsed {
		return project, nil
	}
	node.Collapsed = collapsed
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

func (s *Service) UpdateNodeParams(ctx context.Context, id, title string, params entity.NodeParams, expectedProjectID ...string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	if err := validateParams(params); err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, err
	}
	node, err := requireNode(graph, id, "node")
	if err != nil {
		return entity.Project{}, err
	}
	if node.Type == valueobject.NodeTypeCandidate {
		return entity.Project{}, fmt.Errorf("%w: candidate content is artifact-bound", ErrNodeLocked)
	}
	if s.isNodeLocked(id) {
		return entity.Project{}, fmt.Errorf("%w: %s", ErrRunningChainLocked, id)
	}
	if node.Locked {
		return entity.Project{}, fmt.Errorf("%w: %s", ErrNodeLocked, id)
	}
	newTitle := node.Title
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		if utf8.RuneCountInString(trimmed) > valueobject.MaxNodeTitleLength {
			return entity.Project{}, fmt.Errorf("%w: title is too long", ErrInvalidInput)
		}
		newTitle = trimmed
	}
	if newTitle == node.Title && reflect.DeepEqual(node.Params, params) {
		return project, nil
	}
	node.Title = newTitle
	node.Params = params
	project.Revision++
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	s.changed(saved.ID, saved.Revision)
	return saved, nil
}

// EnsureExecutable rejects locked nodes and targets that cannot produce a valid run snapshot.
func (s *Service) EnsureExecutable(ctx context.Context, nodeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	_, graph, err := s.loadCurrent(ctx)
	if err != nil {
		return err
	}
	node, err := requireNode(graph, nodeID, "node")
	if err != nil {
		return err
	}
	if s.isNodeLocked(nodeID) {
		return fmt.Errorf("%w: %s", ErrRunningChainLocked, nodeID)
	}
	if node.Locked {
		return fmt.Errorf("%w: %s", ErrNodeLocked, nodeID)
	}
	if err := validateRunEntry(node); err != nil {
		return err
	}
	if _, err := graph.SnapshotForRun(nodeID); err != nil {
		return err
	}
	return nil
}

func (s *Service) SelectNode(ctx context.Context, id string, expectedProjectID ...string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return entity.Project{}, err
	}
	project, graph, err := s.loadCurrentForProject(ctx, firstExpectedProjectID(expectedProjectID))
	if err != nil {
		return entity.Project{}, err
	}
	if _, err := requireNode(graph, id, "node"); err != nil {
		return entity.Project{}, err
	}
	if project.ActiveNodeID == id {
		return project, nil
	}
	project.ActiveNodeID = id
	saved, err := s.opts.Project.Save(ctx, project)
	if err != nil {
		return entity.Project{}, err
	}
	return saved, nil
}

func (s *Service) changed(projectID string, revision int64) {
	s.changedWithReason(projectID, revision, ChangeReasonGraph)
}

func (s *Service) changedWithReason(projectID string, revision int64, reason string) {
	s.changedForProject(projectID, revision, reason)
}

func (s *Service) changedForProject(projectID string, revision int64, reason string) {
	for runID, lock := range s.locks {
		if lock.ProjectID == projectID {
			lock.ProjectRevision = revision
			s.locks[runID] = lock
		}
	}
	if s.opts.OnChange != nil {
		s.opts.OnChange(projectID, revision, reason)
	}
}
