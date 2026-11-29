package entity

import (
	"fmt"
	"strings"

	"audio-ui/internal/domain/valueobject"
)

// MultimodalSlotBinding freezes one selected incoming connection for a
// multimodal node, including its slot role, order, source version, and
// resolved immutable artifact or prompt instruction.
type MultimodalSlotBinding struct {
	EdgeID         string               `json:"edgeId"`
	SourceNodeID   string               `json:"sourceNodeId"`
	SourcePort     string               `json:"sourcePort"`
	SourceType     valueobject.NodeType `json:"sourceType"`
	EdgeRole       valueobject.EdgeRole `json:"edgeRole"`
	Order          int                  `json:"order"`
	SourceVersion  int                  `json:"sourceVersion,omitempty"`
	CandidateIndex *int                 `json:"candidateIndex,omitempty"`
	ArtifactID     string               `json:"artifactId,omitempty"`
	Instruction    string               `json:"instruction,omitempty"`
}

// MultimodalInputSnapshot freezes the direct upstream nodes, edges, and
// resolved slot bindings required to execute or inspect a multimodal node.
type MultimodalInputSnapshot struct {
	Version         int                     `json:"version"`
	ProjectVersion  int                     `json:"projectVersion"`
	ProjectID       string                  `json:"projectId"`
	ProjectRevision int64                   `json:"projectRevision"`
	TargetNodeID    string                  `json:"targetNodeId"`
	TargetType      valueobject.NodeType    `json:"targetType"`
	InputNodes      []Node                  `json:"inputNodes"`
	InputEdges      []Edge                  `json:"inputEdges"`
	Bindings        []MultimodalSlotBinding `json:"bindings"`
}

// Clone returns a deep copy of the multimodal input snapshot.
func (s MultimodalInputSnapshot) Clone() MultimodalInputSnapshot {
	clone := s
	clone.InputNodes = cloneNodes(s.InputNodes)
	clone.InputEdges = append([]Edge(nil), s.InputEdges...)
	clone.Bindings = append([]MultimodalSlotBinding(nil), s.Bindings...)
	for i, binding := range clone.Bindings {
		if binding.CandidateIndex != nil {
			index := *binding.CandidateIndex
			clone.Bindings[i].CandidateIndex = &index
		}
	}
	return clone
}

// MultimodalRoleAcceptsSource reports whether targetType can accept sourceType
// on the specified edgeRole.
func MultimodalRoleAcceptsSource(targetType valueobject.NodeType, role valueobject.EdgeRole, sourceType valueobject.NodeType) bool {
	if !targetType.IsMultimodal() || !TargetSupportsEdgeRole(targetType, role) || !sourceType.Valid() {
		return false
	}
	if sourceType == valueobject.NodeTypeTopic {
		return false
	}
	switch role {
	case valueobject.EdgeRoleFirstFrame, valueobject.EdgeRoleLastFrame, valueobject.EdgeRoleReferenceImage:
		return sourceType == valueobject.NodeTypeImage || sourceType == valueobject.NodeTypeImageGen
	case valueobject.EdgeRoleReferenceAudio, valueobject.EdgeRoleAudioTrack:
		return sourceType == valueobject.NodeTypeAudio
	case valueobject.EdgeRoleReferenceVideo:
		return sourceType == valueobject.NodeTypeVideoGen
	case valueobject.EdgeRolePrompt:
		return sourceType == valueobject.NodeTypePrompt ||
			sourceType == valueobject.NodeTypeScript ||
			sourceType == valueobject.NodeTypeStoryboard ||
			sourceType == valueobject.NodeTypeCandidate
	case valueobject.EdgeRoleTimelineClip:
		return sourceType == valueobject.NodeTypeVideoGen ||
			sourceType == valueobject.NodeTypeImage ||
			sourceType == valueobject.NodeTypeImageGen
	case valueobject.EdgeRoleDefault:
		switch targetType {
		case valueobject.NodeTypeImage:
			return sourceType == valueobject.NodeTypeVideoGen
		case valueobject.NodeTypeAudio:
			return sourceType == valueobject.NodeTypePrompt ||
				sourceType == valueobject.NodeTypeScript ||
				sourceType == valueobject.NodeTypeStoryboard ||
				sourceType == valueobject.NodeTypeCandidate
		case valueobject.NodeTypeStoryboard:
			return sourceType == valueobject.NodeTypeCandidate ||
				sourceType == valueobject.NodeTypePrompt ||
				sourceType == valueobject.NodeTypeScript ||
				sourceType == valueobject.NodeTypeStoryboard ||
				sourceType == valueobject.NodeTypeImage ||
				sourceType == valueobject.NodeTypeImageGen ||
				sourceType == valueobject.NodeTypeAudio ||
				sourceType == valueobject.NodeTypeVideoGen
		case valueobject.NodeTypeVideoGen, valueobject.NodeTypeImageGen:
			return sourceType == valueobject.NodeTypePrompt ||
				sourceType == valueobject.NodeTypeCandidate ||
				sourceType == valueobject.NodeTypeScript ||
				sourceType == valueobject.NodeTypeStoryboard
		case valueobject.NodeTypeVideoCompose:
			return sourceType == valueobject.NodeTypePrompt ||
				sourceType == valueobject.NodeTypeCandidate ||
				sourceType == valueobject.NodeTypeScript ||
				sourceType == valueobject.NodeTypeStoryboard ||
				sourceType == valueobject.NodeTypeImage ||
				sourceType == valueobject.NodeTypeImageGen ||
				sourceType == valueobject.NodeTypeAudio ||
				sourceType == valueobject.NodeTypeVideoGen
		}
	}
	return false
}

// SnapshotMultimodalInputs freezes direct slot inputs and their bound immutable
// versions for a v6 multimodal node.
func (g *Graph) SnapshotMultimodalInputs(nodeID string, selectedEdgeIDs []string) (MultimodalInputSnapshot, error) {
	if g.project.Version < valueobject.MultimodalDAGProjectVersion {
		return MultimodalInputSnapshot{}, fmt.Errorf("%w: multimodal snapshots require project v%d", ErrRunGraphUnsupported, valueobject.MultimodalDAGProjectVersion)
	}
	target, ok := g.Node(nodeID)
	if !ok {
		return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s", ErrGraphNodeNotFound, nodeID)
	}
	if !target.Type.IsMultimodal() {
		return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s is not a multimodal node", ErrRunGraphUnsupported, target.Type)
	}

	if selectedEdgeIDs == nil {
		selectedEdgeIDs = make([]string, 0, len(g.incoming[nodeID]))
		for _, edge := range g.incoming[nodeID] {
			if edge.Kind == EdgeKindConnection {
				selectedEdgeIDs = append(selectedEdgeIDs, edge.ID)
			}
		}
	}

	bindings := make([]MultimodalSlotBinding, 0, len(selectedEdgeIDs))
	inputEdges := make([]Edge, 0, len(selectedEdgeIDs))
	seenEdges := make(map[string]struct{}, len(selectedEdgeIDs))
	seenSources := make(map[string]struct{}, len(selectedEdgeIDs))
	inputNodes := make([]Node, 0, len(selectedEdgeIDs)+1)

	firstFrameCount := 0
	lastFrameCount := 0
	hasTextPrompt := false

	for order, edgeID := range selectedEdgeIDs {
		edge, exists := g.Edge(edgeID)
		if !exists || edge.Kind != EdgeKindConnection || edge.TargetNodeID != nodeID {
			return MultimodalInputSnapshot{}, fmt.Errorf("%w: selected input edge %s does not target %s", ErrRunGraphUnsupported, edgeID, nodeID)
		}
		if _, duplicate := seenEdges[edgeID]; duplicate {
			return MultimodalInputSnapshot{}, fmt.Errorf("%w: duplicate selected input %s", ErrRunGraphUnsupported, edgeID)
		}
		seenEdges[edgeID] = struct{}{}

		source, exists := g.Node(edge.SourceNodeID)
		if !exists {
			return MultimodalInputSnapshot{}, fmt.Errorf("%w: input source %s not found", ErrGraphInvalid, edge.SourceNodeID)
		}
		if source.Type == valueobject.NodeTypeTopic {
			return MultimodalInputSnapshot{}, fmt.Errorf("%w: Topic inputs must use a generated Candidate", ErrRunGraphUnsupported)
		}

		role := edge.NormalizedRole()
		if !MultimodalRoleAcceptsSource(target.Type, role, source.Type) {
			return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s (%s) cannot connect to %s slot %q", ErrSlotInputInvalid, source.ID, source.Type, target.Type, role)
		}
		switch role {
		case valueobject.EdgeRoleFirstFrame:
			firstFrameCount++
			if firstFrameCount > 1 {
				return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s allows at most one first_frame input", ErrSlotInputInvalid, target.ID)
			}
		case valueobject.EdgeRoleLastFrame:
			lastFrameCount++
			if lastFrameCount > 1 {
				return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s allows at most one last_frame input", ErrSlotInputInvalid, target.ID)
			}
		case valueobject.EdgeRolePrompt, valueobject.EdgeRoleDefault:
			if source.Type == valueobject.NodeTypePrompt || source.Type == valueobject.NodeTypeScript ||
				source.Type == valueobject.NodeTypeStoryboard || source.Type == valueobject.NodeTypeCandidate {
				hasTextPrompt = true
			}
		}

		binding := MultimodalSlotBinding{
			EdgeID:        edge.ID,
			SourceNodeID:  source.ID,
			SourcePort:    edge.NormalizedSourcePort(),
			SourceType:    source.Type,
			EdgeRole:      role,
			Order:         order,
			SourceVersion: edge.SourceVersion,
		}
		switch {
		case source.Type == valueobject.NodeTypePrompt:
			if strings.TrimSpace(source.Params.Instruction) == "" {
				return MultimodalInputSnapshot{}, fmt.Errorf("%w: Prompt %s has no task", ErrPromptTaskEmpty, source.ID)
			}
			binding.Instruction = source.Params.Instruction
		case source.Type == valueobject.NodeTypeCandidate:
			if source.CandidateSource == nil || source.CandidateSource.Index < 0 ||
				strings.TrimSpace(source.CandidateSource.ArtifactID) == "" {
				return MultimodalInputSnapshot{}, fmt.Errorf("%w: candidate %s has invalid source", ErrGraphInvalid, source.ID)
			}
			idx := source.CandidateSource.Index
			binding.CandidateIndex = &idx
			binding.ArtifactID = source.CandidateSource.ArtifactID
		default:
			if count, versioned := source.OutputVersionCount(); versioned {
				if edge.SourceVersion <= 0 {
					return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s (%s) edge %s has no bound sourceVersion", ErrSourceVersionUnbound, source.ID, source.Type, edge.ID)
				}
				if edge.SourceVersion > count {
					return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s (%s) does not have v%d", ErrRunGraphUnsupported, source.ID, source.Type, edge.SourceVersion)
				}
				artifactID, ok := source.OutputVersionArtifactID(edge.SourceVersion)
				if !ok || strings.TrimSpace(artifactID) == "" {
					return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s v%d has no artifact", ErrGraphInvalid, source.ID, edge.SourceVersion)
				}
				binding.ArtifactID = artifactID
			}
		}

		if _, seen := seenSources[source.ID]; !seen {
			seenSources[source.ID] = struct{}{}
			inputNodes = append(inputNodes, source.Clone())
		}
		inputEdges = append(inputEdges, edge.WithDefaults())
		bindings = append(bindings, binding)
	}

	if (target.Type == valueobject.NodeTypeVideoGen || target.Type == valueobject.NodeTypeImageGen) &&
		!hasTextPrompt && strings.TrimSpace(target.Params.Instruction) == "" {
		return MultimodalInputSnapshot{}, fmt.Errorf("%w: %s requires a prompt input or instruction", ErrPromptTaskEmpty, target.ID)
	}

	inputNodes = append(inputNodes, target.Clone())
	snapshot := MultimodalInputSnapshot{
		Version:         1,
		ProjectVersion:  g.project.Version,
		ProjectID:       g.project.ID,
		ProjectRevision: g.project.Revision,
		TargetNodeID:    target.ID,
		TargetType:      target.Type,
		InputNodes:      inputNodes,
		InputEdges:      inputEdges,
		Bindings:        bindings,
	}
	if err := snapshot.Validate(); err != nil {
		return MultimodalInputSnapshot{}, err
	}
	return snapshot, nil
}

// Validate verifies structural consistency and frozen version bindings of the
// multimodal input snapshot.
func (s MultimodalInputSnapshot) Validate() error {
	if s.Version != 1 || s.ProjectVersion < valueobject.MultimodalDAGProjectVersion ||
		strings.TrimSpace(s.ProjectID) == "" || strings.TrimSpace(s.TargetNodeID) == "" || !s.TargetType.IsMultimodal() || len(s.InputNodes) == 0 {
		return fmt.Errorf("%w: incomplete multimodal snapshot", ErrGraphInvalid)
	}
	if err := valueobject.ValidateID(s.ProjectID); err != nil {
		return err
	}
	if err := valueobject.ValidateID(s.TargetNodeID); err != nil {
		return err
	}
	target := s.InputNodes[len(s.InputNodes)-1]
	if target.ID != s.TargetNodeID || target.Type != s.TargetType {
		return fmt.Errorf("%w: invalid multimodal snapshot target", ErrGraphInvalid)
	}

	nodeByID := make(map[string]Node, len(s.InputNodes))
	for i, node := range s.InputNodes {
		if err := valueobject.ValidateID(node.ID); err != nil {
			return err
		}
		if !node.Type.Valid() {
			return fmt.Errorf("%w: invalid multimodal snapshot node type %q", ErrGraphInvalid, node.Type)
		}
		if i < len(s.InputNodes)-1 && node.Type == valueobject.NodeTypeTopic {
			return fmt.Errorf("%w: Topic inputs must use a generated Candidate", ErrRunGraphUnsupported)
		}
		if err := validateNodeOutputVersions(node); err != nil {
			return err
		}
		if _, duplicate := nodeByID[node.ID]; duplicate {
			return fmt.Errorf("%w: duplicate multimodal snapshot node %s", ErrGraphInvalid, node.ID)
		}
		if i < len(s.InputNodes)-1 && node.ID == s.TargetNodeID {
			return fmt.Errorf("%w: target must be last in multimodal snapshot", ErrGraphInvalid)
		}
		nodeByID[node.ID] = node
	}

	type slotEndpoints struct {
		source, port, target string
		role                 valueobject.EdgeRole
	}
	seenSlots := make(map[slotEndpoints]bool, len(s.InputEdges))
	edgeByID := make(map[string]Edge, len(s.InputEdges))
	referencedSources := make(map[string]struct{}, len(s.InputEdges))
	for _, edge := range s.InputEdges {
		if err := valueobject.ValidateID(edge.ID); err != nil {
			return err
		}
		if _, duplicate := edgeByID[edge.ID]; duplicate {
			return fmt.Errorf("%w: duplicate multimodal snapshot edge %s", ErrGraphInvalid, edge.ID)
		}
		if edge.Kind != EdgeKindConnection || edge.TargetNodeID != s.TargetNodeID || edge.SourceNodeID == s.TargetNodeID {
			return fmt.Errorf("%w: invalid multimodal snapshot edge %s", ErrGraphInvalid, edge.ID)
		}
		if _, ok := nodeByID[edge.SourceNodeID]; !ok {
			return fmt.Errorf("%w: multimodal snapshot edge %s source missing", ErrGraphInvalid, edge.ID)
		}
		sourcePort := edge.NormalizedSourcePort()
		if err := valueobject.ValidateEdgePort(sourcePort); err != nil {
			return fmt.Errorf("%w: multimodal snapshot edge %s port: %v", ErrGraphInvalid, edge.ID, err)
		}
		role := edge.NormalizedRole()
		if !role.Valid() {
			return fmt.Errorf("%w: multimodal snapshot edge %s role %q", ErrGraphInvalid, edge.ID, edge.EdgeRole)
		}
		slotKey := slotEndpoints{source: edge.SourceNodeID, port: sourcePort, target: edge.TargetNodeID, role: role}
		if seenSlots[slotKey] {
			return fmt.Errorf("%w: duplicate multimodal snapshot slot edge %s:%s -> %s (%s)", ErrGraphInvalid, slotKey.source, slotKey.port, slotKey.target, slotKey.role)
		}
		seenSlots[slotKey] = true
		edgeByID[edge.ID] = edge
		referencedSources[edge.SourceNodeID] = struct{}{}
	}
	for _, node := range s.InputNodes[:len(s.InputNodes)-1] {
		if _, used := referencedSources[node.ID]; !used {
			return fmt.Errorf("%w: multimodal snapshot contains unrelated node %s", ErrGraphInvalid, node.ID)
		}
	}
	if len(s.Bindings) != len(s.InputEdges) {
		return fmt.Errorf("%w: multimodal snapshot bindings count mismatch", ErrGraphInvalid)
	}

	seenBindings := make(map[string]struct{}, len(s.Bindings))
	firstFrameCount := 0
	lastFrameCount := 0
	hasTextPrompt := false
	for i, binding := range s.Bindings {
		if binding.Order != i || binding.EdgeID == "" {
			return fmt.Errorf("%w: invalid multimodal binding order", ErrGraphInvalid)
		}
		if _, duplicate := seenBindings[binding.EdgeID]; duplicate {
			return fmt.Errorf("%w: duplicate multimodal binding %s", ErrGraphInvalid, binding.EdgeID)
		}
		seenBindings[binding.EdgeID] = struct{}{}

		edge, ok := edgeByID[binding.EdgeID]
		if !ok || edge.SourceNodeID != binding.SourceNodeID ||
			edge.NormalizedSourcePort() != binding.SourcePort ||
			edge.NormalizedRole() != binding.EdgeRole ||
			edge.SourceVersion != binding.SourceVersion {
			return fmt.Errorf("%w: multimodal binding %s does not match edge", ErrGraphInvalid, binding.EdgeID)
		}
		source, ok := nodeByID[binding.SourceNodeID]
		if !ok || source.Type != binding.SourceType {
			return fmt.Errorf("%w: multimodal binding %s source mismatch", ErrGraphInvalid, binding.EdgeID)
		}
		if !MultimodalRoleAcceptsSource(s.TargetType, binding.EdgeRole, source.Type) {
			return fmt.Errorf("%w: invalid slot role %q for %s", ErrSlotInputInvalid, binding.EdgeRole, source.Type)
		}
		switch binding.EdgeRole {
		case valueobject.EdgeRoleFirstFrame:
			firstFrameCount++
			if firstFrameCount > 1 {
				return fmt.Errorf("%w: multiple first_frame bindings", ErrSlotInputInvalid)
			}
		case valueobject.EdgeRoleLastFrame:
			lastFrameCount++
			if lastFrameCount > 1 {
				return fmt.Errorf("%w: multiple last_frame bindings", ErrSlotInputInvalid)
			}
		case valueobject.EdgeRolePrompt, valueobject.EdgeRoleDefault:
			if source.Type == valueobject.NodeTypePrompt || source.Type == valueobject.NodeTypeScript ||
				source.Type == valueobject.NodeTypeStoryboard || source.Type == valueobject.NodeTypeCandidate {
				hasTextPrompt = true
			}
		}

		switch {
		case source.Type == valueobject.NodeTypePrompt:
			if strings.TrimSpace(source.Params.Instruction) == "" || binding.Instruction != source.Params.Instruction ||
				binding.SourceVersion != 0 || binding.ArtifactID != "" || binding.CandidateIndex != nil {
				return fmt.Errorf("%w: prompt binding %s mismatch", ErrGraphInvalid, binding.EdgeID)
			}
		case source.Type == valueobject.NodeTypeCandidate:
			if source.CandidateSource == nil || source.CandidateSource.Index < 0 ||
				strings.TrimSpace(source.CandidateSource.ArtifactID) == "" ||
				binding.CandidateIndex == nil || *binding.CandidateIndex != source.CandidateSource.Index ||
				strings.TrimSpace(binding.ArtifactID) == "" ||
				binding.ArtifactID != source.CandidateSource.ArtifactID ||
				binding.SourceVersion != 0 || binding.Instruction != "" {
				return fmt.Errorf("%w: candidate binding %s mismatch", ErrGraphInvalid, binding.EdgeID)
			}
		default:
			if _, versioned := source.OutputVersionCount(); !versioned {
				return fmt.Errorf("%w: unversioned source %s (%s) in multimodal binding %s", ErrGraphInvalid, source.ID, source.Type, binding.EdgeID)
			}
			artifactID, ok := source.OutputVersionArtifactID(binding.SourceVersion)
			if !ok || strings.TrimSpace(artifactID) == "" || strings.TrimSpace(binding.ArtifactID) == "" ||
				binding.ArtifactID != artifactID || binding.Instruction != "" || binding.CandidateIndex != nil {
				return fmt.Errorf("%w: versioned binding %s mismatch", ErrGraphInvalid, binding.EdgeID)
			}
		}
	}

	if (s.TargetType == valueobject.NodeTypeVideoGen || s.TargetType == valueobject.NodeTypeImageGen) &&
		!hasTextPrompt && strings.TrimSpace(target.Params.Instruction) == "" {
		return fmt.Errorf("%w: %s requires a prompt input or instruction", ErrPromptTaskEmpty, s.TargetNodeID)
	}
	return nil
}

// SlotBindings returns bindings targeting the specified edgeRole in preserved order.
func (s MultimodalInputSnapshot) SlotBindings(role valueobject.EdgeRole) []MultimodalSlotBinding {
	var result []MultimodalSlotBinding
	for _, binding := range s.Bindings {
		if binding.EdgeRole == role {
			result = append(result, binding)
		}
	}
	return result
}

// ValidateEdgeSlotCompatibility checks whether two nodes can connect on the
// given role if the target node is multimodal.
func ValidateEdgeSlotCompatibility(sourceType, targetType valueobject.NodeType, role valueobject.EdgeRole) bool {
	if !TargetSupportsEdgeRole(targetType, role) {
		return false
	}
	if targetType.IsMultimodal() {
		return MultimodalRoleAcceptsSource(targetType, role, sourceType)
	}
	return role == valueobject.EdgeRoleDefault
}
