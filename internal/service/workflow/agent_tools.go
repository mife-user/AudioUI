package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

func (s *Service) ReadRunGraph(ctx context.Context, scope port.RunScope) (port.RunGraph, error) {
	_, graph, err := s.runGraph(ctx, scope)
	if err != nil {
		return port.RunGraph{}, err
	}
	result := port.RunGraph{Nodes: make([]port.RunGraphNode, 0, len(scope.ExecutionSnapshot.ScopeNodeIDs()))}
	if scope.ExecutionSnapshot.Version != 0 && scope.ExecutionSnapshot.OutputBinding.Bound {
		binding := scope.ExecutionSnapshot.OutputBinding
		result.OutputBinding = &binding
	}
	nodeIDs := scope.ChainPath
	if scope.ExecutionSnapshot.Version >= 3 {
		nodeIDs = scope.InputNodeIDs
		result.Edges = append([]entity.Edge(nil), scope.ExecutionSnapshot.InputEdges...)
	} else {
		result.Edges = append([]entity.Edge(nil), scope.ExecutionSnapshot.PathEdges...)
	}
	for _, id := range nodeIDs {
		node, ok := graph.Node(id)
		if !ok {
			return port.RunGraph{}, port.ErrChainScopeDenied
		}
		result.Nodes = append(result.Nodes, runGraphNode(graph, node))
	}
	return result, nil
}

func (s *Service) ReadRunNode(ctx context.Context, scope port.RunScope, nodeID string) (port.RunNode, error) {
	project, graph, err := s.runGraph(ctx, scope)
	if err != nil {
		return port.RunNode{}, err
	}
	allowedNodes := scope.ChainPath
	if scope.ExecutionSnapshot.Version >= 3 {
		allowedNodes = scope.InputNodeIDs
	}
	if !slices.Contains(allowedNodes, nodeID) {
		return port.RunNode{}, port.ErrChainScopeDenied
	}
	node, ok := graph.Node(nodeID)
	if !ok {
		return port.RunNode{}, port.ErrChainScopeDenied
	}
	rounds := make([]port.RunRound, 0, len(node.Rounds))
	if scope.ExecutionSnapshot.Version == 0 || project.Version < 2 {
		for _, round := range node.Rounds {
			rounds = append(rounds, port.RunRound{
				N: round.N, Kind: round.Kind, ArtifactID: round.ArtifactID,
				PendingID: round.PendingID, RunID: round.RunID,
			})
		}
	}
	return port.RunNode{
		RunGraphNode:        runGraphNode(graph, node),
		Params:              node.Params,
		Rounds:              rounds,
		LatestScriptVersion: latestScriptVersion(node),
	}, nil
}

func latestScriptVersion(node *entity.Node) *entity.ScriptVersion {
	if len(node.ScriptVersions) == 0 {
		return nil
	}
	latest := node.ScriptVersions[len(node.ScriptVersions)-1]
	return &latest
}

func (s *Service) ReadRunArtifact(ctx context.Context, scope port.RunScope, artifactID string) (port.RunArtifact, error) {
	if scope.ExecutionSnapshot.Version != 0 {
		return s.readSnapshotRunArtifact(ctx, scope, artifactID)
	}
	project, graph, err := s.runGraph(ctx, scope)
	if err != nil {
		return port.RunArtifact{}, err
	}
	type artifactRef struct {
		kind      valueobject.OutputKind
		candidate int
	}
	refs := make([]artifactRef, 0, 1)
	for i, nodeID := range scope.ChainPath[:len(scope.ChainPath)-1] {
		node, ok := graph.Node(nodeID)
		if !ok {
			return port.RunArtifact{}, port.ErrChainScopeDenied
		}
		for _, round := range node.Rounds {
			if round.ArtifactID != artifactID {
				continue
			}
			ref := artifactRef{kind: round.Kind, candidate: -1}
			if round.Kind == valueobject.OutputKindTopics {
				child, ok := graph.Node(scope.ChainPath[i+1])
				if !ok || child.Type != valueobject.NodeTypeCandidate || child.CandidateSource == nil || child.CandidateSource.TopicNodeID != node.ID || child.CandidateSource.ArtifactID != round.ArtifactID || child.CandidateSource.Index < 0 {
					return port.RunArtifact{}, ErrCandidateInvalid
				}
				ref.candidate = child.CandidateSource.Index
			}
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return port.RunArtifact{}, port.ErrChainScopeDenied
	}
	if s.opts.Artifacts == nil {
		return port.RunArtifact{}, ErrArtifactStoreUnavailable
	}
	store, err := s.opts.Artifacts.ForProject(ctx, project.ID)
	if err != nil {
		return port.RunArtifact{}, err
	}
	artifact, payload, err := store.Get(ctx, artifactID)
	if err != nil {
		if errors.Is(err, port.ErrArtifactBinaryNotReadable) {
			return port.RunArtifact{}, port.ErrArtifactBinaryNotReadable
		}
		if errors.Is(err, port.ErrArtifactNotFound) {
			return port.RunArtifact{}, port.ErrArtifactNotFound
		}
		if errors.Is(err, port.ErrArtifactCorrupt) {
			return port.RunArtifact{}, port.ErrArtifactCorrupt
		}
		return port.RunArtifact{}, fmt.Errorf("%w: %v", port.ErrArtifactCorrupt, err)
	}
	if artifact.ID != artifactID || len(payload) > valueobject.MaxPendingPayloadSize || !utf8.Valid(payload) {
		return port.RunArtifact{}, port.ErrArtifactCorrupt
	}

	var result port.RunArtifact
	for i, ref := range refs {
		if ref.kind == valueobject.OutputKindSceneDSL {
			return port.RunArtifact{}, ErrUnsupportedUntilM3
		}
		if err := valueobject.ValidateStructuredPayload(ref.kind, payload); err != nil {
			return port.RunArtifact{}, fmt.Errorf("%w: %v", port.ErrArtifactCorrupt, err)
		}
		view, err := artifactView(ref.kind, ref.candidate, payload)
		if err != nil {
			return port.RunArtifact{}, err
		}
		if i == 0 {
			result = view
			continue
		}
		if result.Kind != view.Kind || string(result.Data) != string(view.Data) {
			return port.RunArtifact{}, port.ErrChainScopeDenied
		}
	}
	return result, nil
}

func (s *Service) readSnapshotRunArtifact(ctx context.Context, scope port.RunScope, artifactID string) (port.RunArtifact, error) {
	project, _, err := s.runGraph(ctx, scope)
	if err != nil {
		return port.RunArtifact{}, err
	}
	var references []entity.RunArtifactReference
	for _, reference := range scope.ExecutionSnapshot.Artifacts {
		if reference.ArtifactID == artifactID {
			references = append(references, reference)
		}
	}
	if len(references) == 0 {
		return port.RunArtifact{}, port.ErrChainScopeDenied
	}
	if s.opts.Artifacts == nil {
		return port.RunArtifact{}, ErrArtifactStoreUnavailable
	}
	store, err := s.opts.Artifacts.ForProject(ctx, project.ID)
	if err != nil {
		return port.RunArtifact{}, err
	}
	artifact, payload, err := store.Get(ctx, artifactID)
	if err != nil {
		if errors.Is(err, port.ErrArtifactBinaryNotReadable) {
			return port.RunArtifact{}, port.ErrArtifactBinaryNotReadable
		}
		if errors.Is(err, port.ErrArtifactNotFound) {
			return port.RunArtifact{}, port.ErrArtifactNotFound
		}
		if errors.Is(err, port.ErrArtifactCorrupt) {
			return port.RunArtifact{}, port.ErrArtifactCorrupt
		}
		return port.RunArtifact{}, fmt.Errorf("%w: %v", port.ErrArtifactCorrupt, err)
	}
	if artifact.ID != artifactID || len(payload) > valueobject.MaxPendingPayloadSize || !utf8.Valid(payload) {
		return port.RunArtifact{}, port.ErrArtifactCorrupt
	}
	var result port.RunArtifact
	for i, reference := range references {
		if reference.Kind == valueobject.OutputKindSceneDSL {
			return port.RunArtifact{}, ErrUnsupportedUntilM3
		}
		if err := valueobject.ValidateStructuredPayload(reference.Kind, payload); err != nil {
			return port.RunArtifact{}, fmt.Errorf("%w: %v", port.ErrArtifactCorrupt, err)
		}
		candidate := -1
		if reference.CandidateIndex != nil {
			candidate = *reference.CandidateIndex
		}
		view, err := artifactView(reference.Kind, candidate, payload)
		if err != nil {
			return port.RunArtifact{}, err
		}
		if i == 0 {
			result = view
			continue
		}
		if result.Kind != view.Kind || string(result.Data) != string(view.Data) {
			return port.RunArtifact{}, port.ErrChainScopeDenied
		}
	}
	return result, nil
}

func (s *Service) runGraph(ctx context.Context, scope port.RunScope) (entity.Project, *entity.Graph, error) {
	if err := ctx.Err(); err != nil {
		return entity.Project{}, nil, err
	}
	if scope.RunID == "" || scope.ProjectID == "" || scope.NodeID == "" || scope.ChainID != "c_"+scope.NodeID {
		return entity.Project{}, nil, port.ErrTurnNotActive
	}
	if scope.ExecutionSnapshot.Version >= 3 {
		snapshot := scope.ExecutionSnapshot
		if snapshot.Validate() != nil || snapshot.ProjectID != scope.ProjectID || snapshot.TreeID != scope.TreeID ||
			snapshot.NodeID != scope.NodeID || len(scope.ChainPath) != 0 || !slices.Equal(snapshot.ScopeNodeIDs(), scope.InputNodeIDs) {
			return entity.Project{}, nil, port.ErrChainScopeDenied
		}
		project := entity.Project{
			Version: snapshot.ProjectVersion, ID: snapshot.ProjectID, Revision: snapshot.ProjectRevision,
			Nodes: make([]entity.Node, 0, len(snapshot.InputNodes)+len(snapshot.InputRoots)),
			Edges: append([]entity.Edge(nil), snapshot.InputEdges...),
		}
		for _, node := range snapshot.InputNodes {
			project.Nodes = append(project.Nodes, node.Clone())
		}
		for _, root := range snapshot.InputRoots {
			project.Nodes = append(project.Nodes, root.Clone())
		}
		graph, err := entity.NewGraph(&project)
		if err != nil {
			return entity.Project{}, nil, port.ErrChainScopeDenied
		}
		return project, graph, nil
	}
	if scope.TreeID == "" || len(scope.ChainPath) == 0 || scope.ChainPath[len(scope.ChainPath)-1] != scope.NodeID {
		return entity.Project{}, nil, port.ErrTurnNotActive
	}
	if scope.ExecutionSnapshot.Version != 0 {
		snapshot := scope.ExecutionSnapshot
		if snapshot.Validate() != nil || snapshot.ProjectID != scope.ProjectID || snapshot.TreeID != scope.TreeID || snapshot.NodeID != scope.NodeID || !slices.Equal(snapshot.ChainPath, scope.ChainPath) {
			return entity.Project{}, nil, port.ErrChainScopeDenied
		}
		project := entity.Project{
			Version: snapshot.ProjectVersion, ID: snapshot.ProjectID,
			Revision: snapshot.ProjectRevision, Nodes: make([]entity.Node, len(snapshot.PathNodes)),
			Edges: append([]entity.Edge(nil), snapshot.PathEdges...),
		}
		for i, node := range snapshot.PathNodes {
			project.Nodes[i] = node.Clone()
		}
		graph, err := entity.NewGraph(&project)
		if err != nil {
			return entity.Project{}, nil, port.ErrChainScopeDenied
		}
		return project, graph, nil
	}
	project, err := s.opts.Project.Current(ctx)
	if err != nil {
		return entity.Project{}, nil, err
	}
	if project.ID != scope.ProjectID {
		return entity.Project{}, nil, port.ErrChainScopeDenied
	}
	graph, err := entity.NewGraph(&project)
	if err != nil {
		return entity.Project{}, nil, err
	}
	if err := graph.Validate(); err != nil {
		return entity.Project{}, nil, err
	}
	path, err := graph.PathToRoot(scope.NodeID)
	if err != nil {
		return entity.Project{}, nil, port.ErrChainScopeDenied
	}
	root, ok := graph.Node(path[0])
	if !ok || root.Type != valueobject.NodeTypeTopic || root.ID != scope.TreeID || !slices.Equal(path, scope.ChainPath) {
		return entity.Project{}, nil, port.ErrChainScopeDenied
	}
	return project, graph, nil
}

func runGraphNode(graph *entity.Graph, node *entity.Node) port.RunGraphNode {
	parentID := ""
	if parent, ok := graph.Parent(node.ID); ok {
		parentID = parent.ID
	}
	var candidate *int
	if node.ParentCandidate != nil {
		value := *node.ParentCandidate
		candidate = &value
	}
	var source *entity.CandidateSource
	if node.CandidateSource != nil {
		value := *node.CandidateSource
		source = &value
	}
	return port.RunGraphNode{
		ID: node.ID, Type: node.Type, Title: node.Title, Parent: parentID,
		ParentCandidate: candidate, CandidateSource: source, Locked: node.Locked, Stale: node.Stale,
	}
}

func artifactView(kind valueobject.OutputKind, candidate int, payload []byte) (port.RunArtifact, error) {
	if kind != valueobject.OutputKindTopics {
		data, err := valueobject.CanonicalJSON(payload)
		if err != nil {
			return port.RunArtifact{}, fmt.Errorf("%w: %v", port.ErrArtifactCorrupt, err)
		}
		return port.RunArtifact{Kind: kind, Data: data}, nil
	}
	var document struct {
		Topics []json.RawMessage `json:"topics"`
	}
	if err := json.Unmarshal(payload, &document); err != nil || candidate < 0 || candidate >= len(document.Topics) {
		return port.RunArtifact{}, ErrCandidateInvalid
	}
	data, err := valueobject.CanonicalJSON(document.Topics[candidate])
	if err != nil {
		return port.RunArtifact{}, fmt.Errorf("%w: %v", port.ErrArtifactCorrupt, err)
	}
	return port.RunArtifact{Kind: kind, Data: data}, nil
}
