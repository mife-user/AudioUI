package workflow

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
)

func (s *Service) loadCurrent(ctx context.Context) (entity.Project, *entity.Graph, error) {
	project, err := s.opts.Project.Current(ctx)
	if err != nil {
		return entity.Project{}, nil, err
	}
	graph, err := entity.NewGraph(&project)
	if err != nil {
		return entity.Project{}, nil, fmt.Errorf("图状态无效: %w", err)
	}
	if err := graph.Validate(); err != nil {
		return entity.Project{}, nil, fmt.Errorf("图状态无效: %w", err)
	}
	return project, graph, nil
}

func (s *Service) loadCurrentForProject(ctx context.Context, expectedProjectID string) (entity.Project, *entity.Graph, error) {
	project, graph, err := s.loadCurrent(ctx)
	if err != nil {
		return entity.Project{}, nil, err
	}
	if expectedProjectID != "" && project.ID != expectedProjectID {
		return entity.Project{}, nil, fmt.Errorf("%w: expected %s, active %s", ErrProjectChanged, expectedProjectID, project.ID)
	}
	return project, graph, nil
}

func firstExpectedProjectID(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func requireNode(graph *entity.Graph, id, what string) (*entity.Node, error) {
	node, ok := graph.Node(id)
	if !ok {
		return nil, fmt.Errorf("%w: %s %s", ErrNodeNotFound, what, id)
	}
	return node, nil
}

func bindUnassignedWorkspaces(project *entity.Project) error {
	graph, err := entity.NewGraph(project)
	if err != nil {
		return err
	}
	for i := range project.Nodes {
		node := &project.Nodes[i]
		if node.WorkspaceRootID != "" {
			continue
		}
		path, err := graph.PathToRoot(node.ID)
		if err != nil {
			continue
		}
		root, ok := graph.Node(path[0])
		if !ok || root.Type != valueobject.NodeTypeTopic {
			continue
		}
		valid := true
		for j, id := range path {
			current, _ := graph.Node(id)
			if current.WorkspaceRootID != "" && current.WorkspaceRootID != root.ID {
				valid = false
				break
			}
			if j > 0 {
				parent, _ := graph.Node(path[j-1])
				if entity.ValidateNodeConnection(*parent, *current) != nil {
					valid = false
					break
				}
			}
		}
		if valid {
			node.WorkspaceRootID = root.ID
		}
	}
	return nil
}

func markSubtreeStale(project *entity.Project, ids []string) {
	index := make(map[string]*entity.Node, len(project.Nodes))
	for i := range project.Nodes {
		index[project.Nodes[i].ID] = &project.Nodes[i]
	}
	for _, id := range ids {
		if node, ok := index[id]; ok {
			node.Stale = true
		}
	}
}

func validateRunEntry(node *entity.Node) error {
	switch node.Type {
	case valueobject.NodeTypeTopic, valueobject.NodeTypeAgent:
		return nil
	case valueobject.NodeTypePrompt:
		return fmt.Errorf("%w: prompt nodes require a connected Agent", ErrRunEntryUnavailable)
	default:
		return fmt.Errorf("%w: %s", ErrRunEntryUnavailable, node.Type)
	}
}

func normalizeTitle(title string, nodeType valueobject.NodeType) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		switch nodeType {
		case valueobject.NodeTypeTopic:
			title = "新选题"
		case valueobject.NodeTypeCandidate:
			title = "候选"
		case valueobject.NodeTypePrompt:
			title = "新提示词"
		case valueobject.NodeTypeAgent:
			title = "新 Agent"
		case valueobject.NodeTypeScript:
			title = "新脚本"
		case valueobject.NodeTypeStoryboard:
			title = "新分镜"
		case valueobject.NodeTypeImage:
			title = "新图片"
		case valueobject.NodeTypeImageGen:
			title = "新生图"
		case valueobject.NodeTypeAudio:
			title = "新音频"
		case valueobject.NodeTypeVideoGen:
			title = "新视频生成"
		case valueobject.NodeTypeVideoCompose:
			title = "新视频合成"
		}
	}
	if utf8.RuneCountInString(title) > valueobject.MaxNodeTitleLength {
		return "", fmt.Errorf("%w: title is too long", ErrInvalidInput)
	}
	return title, nil
}

func validatePosition(x, y float64) error {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
		return fmt.Errorf("%w: coordinates must be finite", ErrInvalidPosition)
	}
	return nil
}

func validateNodeSize(size entity.NodeSize) error {
	if !size.Valid() {
		return fmt.Errorf("%w: dimensions must be finite and within %d×%d to %d×%d", ErrInvalidNodeSize,
			entity.MinNodeWidth, entity.MinNodeHeight, entity.MaxNodeWidth, entity.MaxNodeHeight)
	}
	return nil
}

func validateParams(params entity.NodeParams) error {
	if params.OutputKind != "" && !params.OutputKind.Valid() {
		return fmt.Errorf("%w: outputKind %q", ErrInvalidInput, params.OutputKind)
	}
	if params.CandidateCount < 0 {
		return fmt.Errorf("%w: candidateCount must not be negative", ErrInvalidInput)
	}
	if params.VideoGen != nil {
		vg := params.VideoGen
		if vg.Provider != "" && vg.Provider != valueobject.ProviderSeedance {
			return fmt.Errorf("%w: unsupported video provider %q", ErrInvalidInput, vg.Provider)
		}
		if vg.Resolution != "" && !vg.Resolution.Valid() {
			return fmt.Errorf("%w: invalid video resolution %q", ErrInvalidInput, vg.Resolution)
		}
		if vg.AspectRatio != "" && !vg.AspectRatio.Valid() {
			return fmt.Errorf("%w: invalid video aspectRatio %q", ErrInvalidInput, vg.AspectRatio)
		}
		if vg.DurationSec != 0 && vg.DurationSec != -1 && (vg.DurationSec < 4 || vg.DurationSec > 30) {
			return fmt.Errorf("%w: video durationSec must be 0, -1, or within [4, 30]", ErrInvalidInput)
		}
	}
	if params.Image != nil {
		img := params.Image
		if img.Mode != "" && !img.Mode.Valid() {
			return fmt.Errorf("%w: invalid image mode %q", ErrInvalidInput, img.Mode)
		}
		if img.ExtractMode != "" && !img.ExtractMode.Valid() {
			return fmt.Errorf("%w: invalid image extractMode %q", ErrInvalidInput, img.ExtractMode)
		}
		if img.AtMs < 0 {
			return fmt.Errorf("%w: image atMs must not be negative", ErrInvalidInput)
		}
		if img.Format != "" && !img.Format.Normalize().Valid() {
			return fmt.Errorf("%w: invalid image format %q", ErrInvalidInput, img.Format)
		}
	}
	return nil
}

func validateFinalGraph(project *entity.Project) error {
	graph, err := entity.NewGraph(project)
	if err != nil {
		return err
	}
	return graph.Validate()
}
