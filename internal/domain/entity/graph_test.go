package entity

import (
	"errors"
	"testing"

	"audio-ui/internal/domain/valueobject"
)

func graphProject() Project {
	return Project{
		Version: 3, ID: "p_test", Name: "测试", Revision: 1,
		ActiveNodeID: "n_a",
		Nodes: []Node{
			{ID: "n_topic", Type: valueobject.NodeTypeTopic, Title: "选题", Rounds: []Round{{N: 1, Kind: valueobject.OutputKindTopics, ArtifactID: "sha256:a"}}},
			{ID: "n_candidate", Type: valueobject.NodeTypeCandidate, Title: "候选一", Parent: "n_topic", CandidateSource: &CandidateSource{TopicNodeID: "n_topic", ArtifactID: "sha256:a", Index: 0}, Rounds: []Round{}},
			{ID: "n_a", Type: valueobject.NodeTypePrompt, Title: "A", Parent: "n_candidate", Rounds: []Round{}},
			{ID: "n_agent", Type: valueobject.NodeTypeAgent, Title: "Agent", Parent: "n_a", Rounds: []Round{}},
			{ID: "n_script", Type: valueobject.NodeTypeScript, Title: "脚本", Parent: "n_agent", Rounds: []Round{}},
			{ID: "n_b", Type: valueobject.NodeTypePrompt, Title: "B", Parent: "n_script", Rounds: []Round{}},
			{ID: "n_candidate2", Type: valueobject.NodeTypeCandidate, Title: "候选二", Parent: "n_topic", CandidateSource: &CandidateSource{TopicNodeID: "n_topic", ArtifactID: "sha256:a", Index: 1}, Rounds: []Round{}},
			{ID: "n_c", Type: valueobject.NodeTypePrompt, Title: "C", Parent: "n_candidate2", Rounds: []Round{}},
			{ID: "n_draft", Type: valueobject.NodeTypePrompt, Title: "草稿", Rounds: []Round{}},
		},
	}
}

func TestDefaultNodeSizes(t *testing.T) {
	cases := []struct {
		nodeType valueobject.NodeType
		want     NodeSize
	}{
		{valueobject.NodeTypeTopic, NodeSize{Width: 280, Height: 250}},
		{valueobject.NodeTypeCandidate, NodeSize{Width: 235, Height: 160}},
		{valueobject.NodeTypePrompt, NodeSize{Width: 280, Height: 230}},
		{valueobject.NodeTypeAgent, NodeSize{Width: 235, Height: 165}},
		{valueobject.NodeTypeScript, NodeSize{Width: 270, Height: 205}},
		{valueobject.NodeTypeStoryboard, NodeSize{Width: 300, Height: 240}},
		{valueobject.NodeTypeImage, NodeSize{Width: 260, Height: 210}},
		{valueobject.NodeTypeImageGen, NodeSize{Width: 280, Height: 230}},
		{valueobject.NodeTypeAudio, NodeSize{Width: 280, Height: 210}},
		{valueobject.NodeTypeVideoGen, NodeSize{Width: 300, Height: 250}},
		{valueobject.NodeTypeVideoCompose, NodeSize{Width: 320, Height: 260}},
	}
	for _, tc := range cases {
		if got := DefaultNodeSize(tc.nodeType); got != tc.want || !got.Valid() {
			t.Errorf("DefaultNodeSize(%s) = %+v, want %+v", tc.nodeType, got, tc.want)
		}
	}
}

func TestGraphValidate(t *testing.T) {
	project := graphProject()
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestGraphRejectsDuplicateIDs(t *testing.T) {
	project := graphProject()
	project.Nodes = append(project.Nodes, project.Nodes[0])
	if _, err := NewGraph(&project); !errors.Is(err, ErrGraphInvalid) {
		t.Fatalf("error = %v, want ErrGraphInvalid", err)
	}
}

func TestGraphValidateInvariants(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Project)
	}{
		{"topic parent", func(p *Project) { p.Nodes[0].Parent = "n_a" }},
		{"missing parent", func(p *Project) { p.Nodes[2].Parent = "n_missing" }},
		{"invalid topic connection", func(p *Project) { p.Nodes[2].Parent = "n_topic" }},
		{"candidate source missing", func(p *Project) { p.Nodes[1].CandidateSource = nil }},
		{"candidate source mismatch", func(p *Project) { p.Nodes[1].CandidateSource.TopicNodeID = "n_candidate2" }},
		{"candidate artifact mismatch", func(p *Project) { p.Nodes[1].CandidateSource.ArtifactID = "sha256:b" }},
		{"candidate index negative", func(p *Project) { p.Nodes[1].CandidateSource.Index = -1 }},
		{"legacy candidate port", func(p *Project) { p.Nodes[2].ParentCandidate = intPtr(0) }},
		{"cycle", func(p *Project) { p.Nodes[1].Parent = "n_b" }},
		{"self parent", func(p *Project) { p.Nodes[2].Parent = "n_a" }},
		{"invalid type", func(p *Project) { p.Nodes[2].Type = "render" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := graphProject()
			tc.mutate(&project)
			graph, err := NewGraph(&project)
			if err != nil {
				t.Fatal(err)
			}
			if err := graph.Validate(); err == nil {
				t.Fatal("Validate() error = nil")
			}
		})
	}
}

func TestGraphRejectsMultipleScriptOutputs(t *testing.T) {
	project := graphProject()
	project.Nodes = append(project.Nodes, Node{
		ID: "n_script2", Type: valueobject.NodeTypeScript, Title: "第二脚本", Parent: "n_agent",
	})
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Validate(); !errors.Is(err, ErrOutputBindingConflict) {
		t.Fatalf("Validate() error = %v, want OUTPUT_BINDING_CONFLICT", err)
	}
}

func TestGraphPathsSubtreeAndChains(t *testing.T) {
	project := graphProject()
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	path, err := graph.PathToRoot("n_b")
	if err != nil {
		t.Fatal(err)
	}
	if len(path) != 6 || path[0] != "n_topic" || path[1] != "n_candidate" || path[2] != "n_a" || path[3] != "n_agent" || path[4] != "n_script" || path[5] != "n_b" {
		t.Fatalf("path = %+v", path)
	}
	root, err := graph.Root("n_c")
	if err != nil || root != "n_topic" {
		t.Fatalf("root = %q err = %v", root, err)
	}
	if !graph.IsAncestor("n_topic", "n_b") || graph.IsAncestor("n_b", "n_topic") {
		t.Fatal("IsAncestor result wrong")
	}
	subtree, err := graph.Subtree("n_topic")
	if err != nil {
		t.Fatal(err)
	}
	if len(subtree) != 8 || subtree[0] != "n_topic" || subtree[1] != "n_candidate" || subtree[2] != "n_a" || subtree[3] != "n_agent" || subtree[4] != "n_script" || subtree[5] != "n_b" || subtree[6] != "n_candidate2" || subtree[7] != "n_c" {
		t.Fatalf("subtree = %+v", subtree)
	}
	chains := graph.LeafChains()
	if len(chains) != 2 || chains[0].ID != "c_n_b" || chains[1].ID != "c_n_c" {
		t.Fatalf("chains = %+v", chains)
	}
	if len(chains[0].Path) != 6 || chains[0].TailNodeID != "n_b" {
		t.Fatalf("chain = %+v", chains[0])
	}
}

func TestGraphMissingNode(t *testing.T) {
	project := graphProject()
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := graph.Subtree("n_missing"); !errors.Is(err, ErrGraphNodeNotFound) {
		t.Fatalf("error = %v, want ErrGraphNodeNotFound", err)
	}
	if _, err := graph.PathToRoot("n_missing"); !errors.Is(err, ErrGraphNodeNotFound) {
		t.Fatalf("error = %v, want ErrGraphNodeNotFound", err)
	}
}

func intPtr(value int) *int { return &value }

func dagProject() Project {
	project := graphProject()
	project.Version = valueobject.DAGProjectVersion
	for i := range project.Nodes {
		node := &project.Nodes[i]
		if node.ID != "n_draft" {
			node.WorkspaceRootID = "n_topic"
		}
		if node.Parent == "" {
			continue
		}
		kind := EdgeKindConnection
		if node.Type == valueobject.NodeTypeCandidate {
			kind = EdgeKindCandidateSource
		}
		project.Edges = append(project.Edges, Edge{
			ID: "e_" + node.ID, SourceNodeID: node.Parent, TargetNodeID: node.ID, Kind: kind,
		})
		node.Parent = ""
	}
	return project
}

func TestDAGAcceptsMultipleInputsAndArbitraryNodeTypes(t *testing.T) {
	project := dagProject()
	project.Edges = append(project.Edges,
		Edge{ID: "e_merge", SourceNodeID: "n_candidate2", TargetNodeID: "n_b", Kind: EdgeKindConnection},
		Edge{ID: "e_same_type", SourceNodeID: "n_a", TargetNodeID: "n_c", Kind: EdgeKindConnection},
		Edge{ID: "e_topic_input", SourceNodeID: "n_draft", TargetNodeID: "n_topic", Kind: EdgeKindConnection},
	)
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if parents := graph.Parents("n_b"); len(parents) != 2 || parents[0] != "n_script" || parents[1] != "n_candidate2" {
		t.Fatalf("parents = %v", parents)
	}
	if !graph.IsAncestor("n_candidate2", "n_b") || !graph.IsAncestor("n_a", "n_c") {
		t.Fatal("ancestor relationships missing")
	}
	descendants, err := graph.Subtree("n_topic")
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, id := range descendants {
		if seen[id] {
			t.Fatalf("shared descendant %s visited twice", id)
		}
		seen[id] = true
	}
	if len(descendants) != 8 {
		t.Fatalf("descendants = %v", descendants)
	}
	chains := graph.LeafChains()
	if len(chains) != 2 || !chains[0].Ambiguous || len(chains[0].Path) != 0 || len(chains[0].NodeIDs) == 0 {
		t.Fatalf("chains = %+v", chains)
	}
}

func TestDAGRejectsInvalidEdgesAndCandidateSources(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Project)
	}{
		{"missing endpoint", func(p *Project) { p.Edges[0].SourceNodeID = "n_missing" }},
		{"self edge", func(p *Project) { p.Edges[1].SourceNodeID = p.Edges[1].TargetNodeID }},
		{"long cycle", func(p *Project) {
			p.Edges = append(p.Edges, Edge{ID: "e_cycle", SourceNodeID: "n_b", TargetNodeID: "n_topic", Kind: EdgeKindConnection})
		}},
		{"duplicate endpoints", func(p *Project) {
			duplicate := p.Edges[1]
			duplicate.ID = "e_duplicate"
			p.Edges = append(p.Edges, duplicate)
		}},
		{"duplicate edge id", func(p *Project) { p.Edges[1].ID = p.Edges[0].ID }},
		{"invalid edge kind", func(p *Project) { p.Edges[1].Kind = "unknown" }},
		{"missing source edge", func(p *Project) { p.Edges[0].Kind = EdgeKindConnection }},
		{"forged candidate source", func(p *Project) { p.Nodes[1].CandidateSource.TopicNodeID = "n_candidate2" }},
		{"legacy parent in v4", func(p *Project) { p.Nodes[2].Parent = "n_topic" }},
		{"invalid workspace root", func(p *Project) { p.Nodes[2].WorkspaceRootID = "n_a" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := dagProject()
			tc.mutate(&project)
			graph, err := NewGraph(&project)
			if err == nil {
				err = graph.Validate()
			}
			if err == nil {
				t.Fatal("expected graph rejection")
			}
		})
	}
}

func TestDAGRunSnapshotRejectsAmbiguousInputsAndOutputs(t *testing.T) {
	project := dagProject()
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := graph.SnapshotForRun("n_agent")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Version != 2 || len(snapshot.PathEdges) != len(snapshot.ChainPath)-1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if err := snapshot.Validate(); err != nil {
		t.Fatalf("snapshot.Validate() = %v", err)
	}
	project.Edges = append(project.Edges, Edge{ID: "e_extra_input", SourceNodeID: "n_draft", TargetNodeID: "n_agent", Kind: EdgeKindConnection})
	project.Nodes[2].Params.Instruction = "主任务"
	project.Nodes[8].Params.Instruction = "附加任务"
	graph, _ = NewGraph(&project)
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}
	snapshot, err = graph.SnapshotForRun("n_agent")
	if err != nil || snapshot.Version != 3 || len(snapshot.Inputs) != 2 {
		t.Fatalf("multi-input snapshot=%+v error=%v", snapshot, err)
	}
	project = dagProject()
	project.Nodes[2].Params.Instruction = "主任务"
	project.Nodes = append(project.Nodes, Node{ID: "n_script2", Type: valueobject.NodeTypeScript, WorkspaceRootID: "n_topic"})
	project.Edges = append(project.Edges, Edge{ID: "e_script2", SourceNodeID: "n_agent", TargetNodeID: "n_script2", Kind: EdgeKindConnection})
	graph, _ = NewGraph(&project)
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := graph.SnapshotForRun("n_agent"); !errors.Is(err, ErrOutputBindingConflict) {
		t.Fatalf("multiple outputs error = %v", err)
	}
}

func TestDAGRunSnapshotReportsEmptyPromptTask(t *testing.T) {
	project := dagProject()
	project.Version = valueobject.ProjectFileVersion
	project.Nodes[2].Params.Instruction = " \t\n "
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := graph.SnapshotForRunWithOptions("n_agent", RunStartOptions{CreateOutput: true}); !errors.Is(err, ErrPromptTaskEmpty) {
		t.Fatalf("empty Prompt task error = %v, want PROMPT_TASK_EMPTY", err)
	}
}

func TestDAGRunSnapshotFreezesSelectedInputOrderAndRoles(t *testing.T) {
	project := dagProject()
	project.Nodes[2].Params.Instruction = "主任务"
	project.Nodes = append(project.Nodes, Node{
		ID: "n_input_script", Type: valueobject.NodeTypeScript, WorkspaceRootID: "n_topic",
		ScriptVersions: []ScriptVersion{{N: 1, ArtifactID: "sha256:input", RunID: "r_seed"}},
	})
	project.Edges = append(project.Edges,
		Edge{ID: "e_script_input", SourceNodeID: "n_input_script", TargetNodeID: "n_agent", Kind: EdgeKindConnection},
	)
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}

	selected, err := graph.SnapshotForRunWithInputs("n_agent", []string{"e_script_input", "e_n_agent"})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Version != 3 || len(selected.ChainPath) != 0 || len(selected.Inputs) != 2 ||
		selected.Inputs[0] != (RunInput{EdgeID: "e_script_input", SourceNodeID: "n_input_script", Role: "artifact", Order: 0}) ||
		selected.Inputs[1] != (RunInput{EdgeID: "e_n_agent", SourceNodeID: "n_a", Role: "task", Order: 1}) {
		t.Fatalf("selected inputs = %+v", selected.Inputs)
	}
	if err := selected.Validate(); err != nil {
		t.Fatalf("selected.Validate() = %v", err)
	}

	withoutScript, err := graph.SnapshotForRunWithInputs("n_agent", []string{"e_n_agent"})
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range withoutScript.InputNodes {
		if node.ID == "n_input_script" {
			t.Fatal("deselected Script was included in the frozen input subgraph")
		}
	}
	if _, err := graph.SnapshotForRunWithInputs("n_agent", []string{"e_script_input"}); !errors.Is(err, ErrRunGraphUnsupported) {
		t.Fatalf("snapshot without a Prompt task error = %v", err)
	}
}

func TestDAGRunSnapshotIsolatesDifferentWorkspaceRoot(t *testing.T) {
	project := dagProject()
	project.Nodes = append(project.Nodes, Node{ID: "n_topic2", Type: valueobject.NodeTypeTopic, WorkspaceRootID: "n_topic2"})
	project.Nodes[2].Params.Instruction = "延续已选输入"
	project.Nodes[2].WorkspaceRootID = "n_topic2"
	graph, _ := NewGraph(&project)
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := graph.SnapshotForRun("n_agent")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Version != 3 || len(snapshot.ChainPath) != 0 || len(snapshot.InputRoots) != 1 || snapshot.InputRoots[0].ID != "n_topic2" {
		t.Fatalf("DAG snapshot did not preserve the isolated source root: %+v", snapshot)
	}
	if err := snapshot.Validate(); err != nil {
		t.Fatalf("snapshot.Validate() = %v", err)
	}
}

func v6MultimodalProject() Project {
	return Project{
		Version:  valueobject.MultimodalDAGProjectVersion,
		ID:       "p_v6",
		Name:     "多模态工程",
		Revision: 1,
		Nodes: []Node{
			{
				ID:     "n_prompt",
				Type:   valueobject.NodeTypePrompt,
				Title:  "镜头提示词",
				Params: NodeParams{Instruction: "航拍城市霓虹夜景，慢推镜头"},
				Rounds: []Round{},
			},
			{
				ID:    "n_img_ref",
				Type:  valueobject.NodeTypeImage,
				Title: "角色设定图",
				AssetVersions: []AssetVersion{
					{N: 1, ArtifactID: "sha256:img_v1", RunID: "r_import_1"},
				},
				Rounds: []Round{},
			},
			{
				ID:    "n_img_end",
				Type:  valueobject.NodeTypeImageGen,
				Title: "尾帧图",
				AssetVersions: []AssetVersion{
					{N: 1, ArtifactID: "sha256:imggen_v1", TaskID: "t_imggen_1"},
				},
				Rounds: []Round{},
			},
			{
				ID:    "n_audio",
				Type:  valueobject.NodeTypeAudio,
				Title: "旁白配音",
				AssetVersions: []AssetVersion{
					{N: 1, ArtifactID: "sha256:audio_v1", TaskID: "t_audio_1"},
				},
				Rounds: []Round{},
			},
			{
				ID:    "n_video",
				Type:  valueobject.NodeTypeVideoGen,
				Title: "生成镜头",
				AssetVersions: []AssetVersion{
					{N: 1, ArtifactID: "sha256:video_v1", TaskID: "t_video_1"},
				},
				Rounds: []Round{},
			},
			{
				ID:     "n_compose",
				Type:   valueobject.NodeTypeVideoCompose,
				Title:  "成片合成",
				Rounds: []Round{},
			},
		},
		Edges: []Edge{
			{ID: "e_prompt", SourceNodeID: "n_prompt", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRolePrompt},
			{ID: "e_first", SourceNodeID: "n_img_ref", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 1},
			{ID: "e_last", SourceNodeID: "n_img_ref", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleLastFrame, SourceVersion: 1},
			{ID: "e_ref1", SourceNodeID: "n_img_ref", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleReferenceImage, SourceVersion: 1},
			{ID: "e_ref2", SourceNodeID: "n_img_end", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleReferenceImage, SourceVersion: 1},
			{ID: "e_clip", SourceNodeID: "n_video", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_compose", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleTimelineClip, SourceVersion: 1},
			{ID: "e_audio", SourceNodeID: "n_audio", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_compose", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleAudioTrack, SourceVersion: 1},
		},
	}
}

func TestV6MultimodalGraphValidationAndMultiSlotEdges(t *testing.T) {
	project := v6MultimodalProject()
	project.Nodes = append(project.Nodes, Node{
		ID:     "n_storyboard",
		Type:   valueobject.NodeTypeStoryboard,
		Title:  "分镜",
		Rounds: []Round{},
		AssetVersions: []AssetVersion{
			{N: 1, ArtifactID: "sha256:sb_v1", RunID: "r_sb_1"},
		},
	})
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("v6 Validate() error = %v", err)
	}

	if parents := graph.Parents("n_video"); len(parents) != 3 || parents[0] != "n_prompt" || parents[1] != "n_img_ref" || parents[2] != "n_img_end" {
		t.Fatalf("deduped parents = %v", parents)
	}
	if children := graph.Children("n_img_ref"); len(children) != 1 || children[0] != "n_video" {
		t.Fatalf("deduped children = %v", children)
	}
	if subtree, err := graph.Subtree("n_img_ref"); err != nil || len(subtree) != 3 || subtree[0] != "n_img_ref" || subtree[1] != "n_video" || subtree[2] != "n_compose" {
		t.Fatalf("subtree = %v err = %v", subtree, err)
	}
	if _, err := graph.PathToRoot("n_video"); !errors.Is(err, ErrRunGraphUnsupported) {
		t.Fatalf("parallel incoming PathToRoot error = %v, want RUN_GRAPH_UNSUPPORTED", err)
	}
	if chains := graph.LeafChains(); len(chains) != 1 || chains[0].TailNodeID != "n_compose" || !chains[0].Ambiguous {
		t.Fatalf("chains = %+v", chains)
	}
	if _, ok := graph.EdgeBySlot("n_img_ref", valueobject.DefaultEdgePort, "n_video", valueobject.EdgeRoleLastFrame); !ok {
		t.Fatal("EdgeBySlot did not locate parallel slot edge")
	}

	cases := []struct {
		name   string
		mutate func(*Project)
	}{
		{
			name: "duplicate same slot",
			mutate: func(p *Project) {
				p.Edges = append(p.Edges, Edge{
					ID: "e_dup_slot", SourceNodeID: "n_img_ref", SourcePort: valueobject.DefaultEdgePort,
					TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 1,
				})
			},
		},
		{
			name: "unsupported edgeRole on prompt target",
			mutate: func(p *Project) {
				p.Edges = append(p.Edges, Edge{
					ID: "e_bad_role", SourceNodeID: "n_img_ref", SourcePort: valueobject.DefaultEdgePort,
					TargetNodeID: "n_prompt", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 1,
				})
			},
		},
		{
			name: "non-multimodal node with assetVersions",
			mutate: func(p *Project) {
				p.Nodes[0].AssetVersions = []AssetVersion{{N: 1, ArtifactID: "sha256:bad", RunID: "r_1"}}
			},
		},
		{
			name: "assetVersions gap in sequence",
			mutate: func(p *Project) {
				p.Nodes[1].AssetVersions = append(p.Nodes[1].AssetVersions, AssetVersion{N: 3, ArtifactID: "sha256:v3", RunID: "r_3"})
			},
		},
		{
			name: "assetVersions missing run and task id",
			mutate: func(p *Project) {
				p.Nodes[1].AssetVersions[0].RunID = ""
				p.Nodes[1].AssetVersions[0].TaskID = ""
			},
		},
		{
			name: "assetVersions artifactId with whitespace",
			mutate: func(p *Project) {
				p.Nodes[1].AssetVersions[0].ArtifactID = " sha256:img_v1 "
			},
		},
		{
			name: "incompatible source on named slot",
			mutate: func(p *Project) {
				p.Edges = append(p.Edges, Edge{
					ID: "e_bad_slot_src", SourceNodeID: "n_audio", SourcePort: valueobject.DefaultEdgePort,
					TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 1,
				})
			},
		},
		{
			name: "multimodal node rejected on v5",
			mutate: func(p *Project) {
				p.Version = valueobject.VersionedDAGProjectVersion
			},
		},
		{
			name: "cycle with multi-slot edges",
			mutate: func(p *Project) {
				p.Edges = append(p.Edges, Edge{
					ID: "e_cycle", SourceNodeID: "n_compose", SourcePort: valueobject.DefaultEdgePort,
					TargetNodeID: "n_prompt", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleDefault,
				})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copyProj := project.Clone()
			tc.mutate(&copyProj)
			g, err := NewGraph(&copyProj)
			if err == nil {
				err = g.Validate()
			}
			if err == nil {
				t.Fatalf("expected v6 graph validation failure for %s", tc.name)
			}
		})
	}
}

func TestSnapshotMultimodalInputsLocksVersionsAndRejectsInvalidSlots(t *testing.T) {
	project := v6MultimodalProject()
	graph, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	videoSnap, err := graph.SnapshotMultimodalInputs("n_video", []string{"e_prompt", "e_first", "e_last", "e_ref2", "e_ref1"})
	if err != nil {
		t.Fatalf("SnapshotMultimodalInputs(n_video) error = %v", err)
	}
	if len(videoSnap.Bindings) != 5 || videoSnap.Bindings[3].SourceNodeID != "n_img_end" || videoSnap.Bindings[4].SourceNodeID != "n_img_ref" {
		t.Fatalf("ordered reference_image bindings not preserved: %+v", videoSnap.Bindings)
	}
	if videoSnap.Bindings[1].ArtifactID != "sha256:img_v1" || videoSnap.Bindings[1].SourceVersion != 1 {
		t.Fatalf("first_frame binding = %+v", videoSnap.Bindings[1])
	}

	composeSnap, err := graph.SnapshotMultimodalInputs("n_compose", nil)
	if err != nil {
		t.Fatalf("SnapshotMultimodalInputs(n_compose) error = %v", err)
	}
	if len(composeSnap.SlotBindings(valueobject.EdgeRoleTimelineClip)) != 1 ||
		composeSnap.SlotBindings(valueobject.EdgeRoleTimelineClip)[0].ArtifactID != "sha256:video_v1" ||
		len(composeSnap.SlotBindings(valueobject.EdgeRoleAudioTrack)) != 1 ||
		composeSnap.SlotBindings(valueobject.EdgeRoleAudioTrack)[0].ArtifactID != "sha256:audio_v1" {
		t.Fatalf("compose snapshot bindings = %+v", composeSnap.Bindings)
	}

	// Appending v2 on upstream video_gen keeps downstream edge pinned to sourceVersion=1.
	project.Nodes[4].AssetVersions = append(project.Nodes[4].AssetVersions, AssetVersion{
		N: 2, ArtifactID: "sha256:video_v2", TaskID: "t_video_2",
	})
	graphV2, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	pinnedComposeSnap, err := graphV2.SnapshotMultimodalInputs("n_compose", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pinnedComposeSnap.SlotBindings(valueobject.EdgeRoleTimelineClip)[0].SourceVersion != 1 ||
		pinnedComposeSnap.SlotBindings(valueobject.EdgeRoleTimelineClip)[0].ArtifactID != "sha256:video_v1" {
		t.Fatalf("upstream v2 silently changed pinned downstream edge: %+v", pinnedComposeSnap.Bindings)
	}

	// Tamper validation.
	tampered := videoSnap.Clone()
	tampered.Bindings[1].ArtifactID = "sha256:tampered"
	if err := tampered.Validate(); !errors.Is(err, ErrGraphInvalid) {
		t.Fatalf("tampered snapshot error = %v, want GRAPH_INVALID", err)
	}
	blankArtifact := videoSnap.Clone()
	blankArtifact.Bindings[1].ArtifactID = "   "
	if err := blankArtifact.Validate(); !errors.Is(err, ErrGraphInvalid) {
		t.Fatalf("blank artifact snapshot error = %v, want GRAPH_INVALID", err)
	}
	extraInstruction := videoSnap.Clone()
	extraInstruction.Bindings[1].Instruction = "extra"
	if err := extraInstruction.Validate(); !errors.Is(err, ErrGraphInvalid) {
		t.Fatalf("extra instruction on versioned binding error = %v, want GRAPH_INVALID", err)
	}

	t.Run("duplicate first_frame rejected", func(t *testing.T) {
		p := v6MultimodalProject()
		p.Edges = append(p.Edges, Edge{
			ID: "e_first2", SourceNodeID: "n_img_end", SourcePort: valueobject.DefaultEdgePort,
			TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 1,
		})
		g, _ := NewGraph(&p)
		if _, err := g.SnapshotMultimodalInputs("n_video", nil); !errors.Is(err, ErrSlotInputInvalid) {
			t.Fatalf("error = %v, want ErrSlotInputInvalid", err)
		}
	})

	t.Run("unbound sourceVersion rejected", func(t *testing.T) {
		p := v6MultimodalProject()
		p.Edges[1].SourceVersion = 0
		g, _ := NewGraph(&p)
		if _, err := g.SnapshotMultimodalInputs("n_video", nil); !errors.Is(err, ErrSourceVersionUnbound) {
			t.Fatalf("error = %v, want ErrSourceVersionUnbound", err)
		}
	})

	t.Run("incompatible source node type for slot rejected", func(t *testing.T) {
		p := v6MultimodalProject()
		p.Edges = append(p.Edges, Edge{
			ID: "e_bad_src", SourceNodeID: "n_audio", SourcePort: valueobject.DefaultEdgePort,
			TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 1,
		})
		g, _ := NewGraph(&p)
		if _, err := g.SnapshotMultimodalInputs("n_video", []string{"e_prompt", "e_bad_src"}); !errors.Is(err, ErrSlotInputInvalid) {
			t.Fatalf("error = %v, want ErrSlotInputInvalid", err)
		}
	})

	t.Run("missing prompt input and instruction rejected", func(t *testing.T) {
		p := v6MultimodalProject()
		g, _ := NewGraph(&p)
		if _, err := g.SnapshotMultimodalInputs("n_video", []string{"e_first"}); !errors.Is(err, ErrPromptTaskEmpty) {
			t.Fatalf("error = %v, want ErrPromptTaskEmpty", err)
		}
	})
}

func TestValidateEdgeSlotCompatibility(t *testing.T) {
	if !ValidateEdgeSlotCompatibility(valueobject.NodeTypeImage, valueobject.NodeTypeVideoGen, valueobject.EdgeRoleFirstFrame) {
		t.Fatal("expected image -> video_gen:first_frame to be compatible")
	}
	if ValidateEdgeSlotCompatibility(valueobject.NodeTypeAudio, valueobject.NodeTypeVideoGen, valueobject.EdgeRoleFirstFrame) {
		t.Fatal("expected audio -> video_gen:first_frame to be rejected")
	}
	if ValidateEdgeSlotCompatibility(valueobject.NodeTypeTopic, valueobject.NodeTypeVideoGen, valueobject.EdgeRolePrompt) {
		t.Fatal("expected topic -> video_gen:prompt to be rejected")
	}
	if !ValidateEdgeSlotCompatibility(valueobject.NodeTypePrompt, valueobject.NodeTypeAgent, valueobject.EdgeRoleDefault) {
		t.Fatal("expected prompt -> agent:default to be compatible")
	}
	if ValidateEdgeSlotCompatibility(valueobject.NodeTypeImage, valueobject.NodeTypeAgent, valueobject.EdgeRoleFirstFrame) {
		t.Fatal("expected non-multimodal target to reject named slot role")
	}
	if !MultimodalRoleAcceptsSource(valueobject.NodeTypeStoryboard, valueobject.EdgeRoleDefault, valueobject.NodeTypeStoryboard) {
		t.Fatal("expected storyboard -> storyboard:default to be accepted")
	}
	if !ValidateEdgeSlotCompatibility(valueobject.NodeTypeStoryboard, valueobject.NodeTypeStoryboard, valueobject.EdgeRoleDefault) {
		t.Fatal("expected storyboard -> storyboard:default to be compatible")
	}
	if ValidateEdgeSlotCompatibility(valueobject.NodeTypeImage, valueobject.NodeTypeVideoGen, valueobject.EdgeRoleDefault) {
		t.Fatal("expected image -> video_gen:default to be rejected")
	}
}

func TestAgentSnapshotRejectsMultimodalAncestors(t *testing.T) {
	baseV6AgentProject := func() Project {
		return Project{
			Version:  valueobject.MultimodalDAGProjectVersion,
			ID:       "p_v6_agent",
			Name:     "v6 Agent",
			Revision: 1,
			Nodes: []Node{
				{ID: "n_prompt", Type: valueobject.NodeTypePrompt, Title: "任务", Params: NodeParams{Instruction: "写脚本"}, Rounds: []Round{}},
				{ID: "n_agent", Type: valueobject.NodeTypeAgent, Title: "Agent", Rounds: []Round{}},
			},
			Edges: []Edge{
				{ID: "e_pa", SourceNodeID: "n_prompt", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_agent", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleDefault},
			},
		}
	}

	t.Run("indirect video_gen with unbound first_frame rejected", func(t *testing.T) {
		p := baseV6AgentProject()
		p.Nodes = append(p.Nodes,
			Node{ID: "n_img", Type: valueobject.NodeTypeImage, Title: "图", AssetVersions: []AssetVersion{{N: 1, ArtifactID: "sha256:img_v1", RunID: "r_1"}}, Rounds: []Round{}},
			Node{ID: "n_video", Type: valueobject.NodeTypeVideoGen, Title: "视频", Rounds: []Round{}},
		)
		p.Edges = append(p.Edges,
			Edge{ID: "e_iv", SourceNodeID: "n_img", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleFirstFrame, SourceVersion: 0},
			Edge{ID: "e_vp", SourceNodeID: "n_video", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_prompt", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleDefault},
		)
		g, err := NewGraph(&p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.SnapshotForRun("n_agent"); !errors.Is(err, ErrRunGraphUnsupported) {
			t.Fatalf("SnapshotForRun error = %v, want RUN_GRAPH_UNSUPPORTED", err)
		}
	})

	t.Run("indirect storyboard default ancestor rejected", func(t *testing.T) {
		p := baseV6AgentProject()
		p.Nodes = append(p.Nodes,
			Node{ID: "n_sb", Type: valueobject.NodeTypeStoryboard, Title: "分镜", AssetVersions: []AssetVersion{{N: 1, ArtifactID: "sha256:sb_v1", RunID: "r_1"}}, Rounds: []Round{}},
		)
		p.Edges = append(p.Edges,
			Edge{ID: "e_sp", SourceNodeID: "n_sb", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_prompt", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRoleDefault, SourceVersion: 1},
		)
		g, err := NewGraph(&p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.SnapshotForRun("n_agent"); !errors.Is(err, ErrRunGraphUnsupported) {
			t.Fatalf("SnapshotForRun error = %v, want RUN_GRAPH_UNSUPPORTED", err)
		}
	})

	t.Run("tampered DAG snapshot with multimodal node or named edgeRole rejected", func(t *testing.T) {
		p := baseV6AgentProject()
		g, err := NewGraph(&p)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := g.SnapshotForRun("n_agent")
		if err != nil {
			t.Fatal(err)
		}
		withMM := snap.Clone()
		withMM.InputNodes[0].Type = valueobject.NodeTypeStoryboard
		if err := withMM.Validate(); !errors.Is(err, ErrGraphInvalid) {
			t.Fatalf("tampered multimodal node Validate() = %v, want GRAPH_INVALID", err)
		}
		withRole := snap.Clone()
		withRole.InputEdges[0].EdgeRole = valueobject.EdgeRolePrompt
		if err := withRole.Validate(); !errors.Is(err, ErrGraphInvalid) {
			t.Fatalf("tampered named edgeRole Validate() = %v, want GRAPH_INVALID", err)
		}
		withPort := snap.Clone()
		withPort.InputEdges[0].SourcePort = "alt"
		if err := withPort.Validate(); !errors.Is(err, ErrGraphInvalid) {
			t.Fatalf("tampered non-default sourcePort Validate() = %v, want GRAPH_INVALID", err)
		}
	})
}

func TestMultimodalSnapshotCandidateIndexAndInvariants(t *testing.T) {
	project := v6MultimodalProject()
	project.Nodes = append(project.Nodes,
		Node{
			ID: "n_topic", Type: valueobject.NodeTypeTopic, Title: "选题", WorkspaceRootID: "n_topic",
			Rounds: []Round{{N: 1, Kind: valueobject.OutputKindTopics, ArtifactID: "sha256:topics_v1", RunID: "r_topic_1"}},
		},
		Node{
			ID: "n_cand", Type: valueobject.NodeTypeCandidate, Title: "候选", WorkspaceRootID: "n_topic",
			CandidateSource: &CandidateSource{TopicNodeID: "n_topic", Round: 1, RunID: "r_topic_1", ArtifactID: "sha256:topics_v1", Index: 2},
		},
		Node{
			ID: "n_script_src", Type: valueobject.NodeTypeScript, Title: "脚本",
			ScriptVersions: []ScriptVersion{{N: 1, ArtifactID: "sha256:script_v1", RunID: "r_script_1"}},
		},
	)
	project.Edges = append(project.Edges,
		Edge{ID: "e_cand_src", SourceNodeID: "n_topic", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_cand", Kind: EdgeKindCandidateSource, EdgeRole: valueobject.EdgeRoleDefault},
		Edge{ID: "e_cand_prompt", SourceNodeID: "n_cand", SourcePort: valueobject.DefaultEdgePort, TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRolePrompt},
		Edge{ID: "e_script_prompt", SourceNodeID: "n_script_src", SourcePort: "p_alt", TargetNodeID: "n_video", Kind: EdgeKindConnection, EdgeRole: valueobject.EdgeRolePrompt, SourceVersion: 1},
	)
	g, err := NewGraph(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	snap, err := g.SnapshotMultimodalInputs("n_video", []string{"e_cand_prompt", "e_first", "e_script_prompt"})
	if err != nil {
		t.Fatalf("SnapshotMultimodalInputs() error = %v", err)
	}
	if snap.Bindings[0].CandidateIndex == nil || *snap.Bindings[0].CandidateIndex != 2 {
		t.Fatalf("candidate binding CandidateIndex = %v, want 2", snap.Bindings[0].CandidateIndex)
	}
	if snap.Bindings[1].CandidateIndex != nil || snap.Bindings[2].CandidateIndex != nil {
		t.Fatalf("non-candidate bindings should have nil CandidateIndex: %+v", snap.Bindings)
	}

	// Clone deep-copies CandidateIndex pointer.
	cloned := snap.Clone()
	*cloned.Bindings[0].CandidateIndex = 99
	if *snap.Bindings[0].CandidateIndex != 2 {
		t.Fatalf("Clone shared CandidateIndex pointer: original=%d", *snap.Bindings[0].CandidateIndex)
	}

	cases := []struct {
		name   string
		mutate func(*MultimodalInputSnapshot)
	}{
		{
			name: "candidate binding missing candidateIndex",
			mutate: func(s *MultimodalInputSnapshot) {
				s.Bindings[0].CandidateIndex = nil
			},
		},
		{
			name: "candidate binding mismatched candidateIndex",
			mutate: func(s *MultimodalInputSnapshot) {
				s.Bindings[0].CandidateIndex = intPtr(1)
			},
		},
		{
			name: "non-candidate binding with candidateIndex",
			mutate: func(s *MultimodalInputSnapshot) {
				s.Bindings[1].CandidateIndex = intPtr(0)
			},
		},
		{
			name: "duplicate slot 4-tuple edge",
			mutate: func(s *MultimodalInputSnapshot) {
				dupEdge := s.InputEdges[1]
				dupEdge.ID = "e_dup_tuple"
				dupBinding := s.Bindings[1]
				dupBinding.EdgeID = dupEdge.ID
				dupBinding.Order = len(s.Bindings)
				s.InputEdges = append(s.InputEdges, dupEdge)
				s.Bindings = append(s.Bindings, dupBinding)
			},
		},
		{
			name: "non-script node with scriptVersions",
			mutate: func(s *MultimodalInputSnapshot) {
				s.InputNodes[1].ScriptVersions = []ScriptVersion{{N: 1, ArtifactID: "sha256:bad", RunID: "r_1"}}
			},
		},
		{
			name: "script node with invalid scriptVersions",
			mutate: func(s *MultimodalInputSnapshot) {
				s.InputNodes[2].ScriptVersions[0].RunID = ""
			},
		},
		{
			name: "non-multimodal node with assetVersions",
			mutate: func(s *MultimodalInputSnapshot) {
				s.InputNodes[0].AssetVersions = []AssetVersion{{N: 1, ArtifactID: "sha256:bad", RunID: "r_1"}}
			},
		},
		{
			name: "multimodal node assetVersion artifact whitespace",
			mutate: func(s *MultimodalInputSnapshot) {
				s.InputNodes[1].AssetVersions[0].ArtifactID = " sha256:img_v1"
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tampered := snap.Clone()
			tc.mutate(&tampered)
			if err := tampered.Validate(); !errors.Is(err, ErrGraphInvalid) {
				t.Fatalf("Validate() = %v, want GRAPH_INVALID", err)
			}
		})
	}
}

func TestV6AgentSnapshotNormalizesDefaultsAndRejectsNonDefaultSourcePort(t *testing.T) {
	base := func() Project {
		return Project{
			Version:  valueobject.MultimodalDAGProjectVersion,
			ID:       "p_v6_dag",
			Name:     "v6 Agent",
			Revision: 1,
			Nodes: []Node{
				{ID: "n_prompt_anc", Type: valueobject.NodeTypePrompt, Title: "前置", Params: NodeParams{Instruction: "前置"}},
				{ID: "n_prompt", Type: valueobject.NodeTypePrompt, Title: "主任务", Params: NodeParams{Instruction: "写脚本"}},
				{ID: "n_agent", Type: valueobject.NodeTypeAgent, Title: "Agent"},
				{ID: "n_script", Type: valueobject.NodeTypeScript, Title: "脚本"},
			},
			Edges: []Edge{
				{ID: "e_anc", SourceNodeID: "n_prompt_anc", TargetNodeID: "n_prompt", Kind: EdgeKindConnection},
				{ID: "e_in", SourceNodeID: "n_prompt", TargetNodeID: "n_agent", Kind: EdgeKindConnection},
				{ID: "e_out", SourceNodeID: "n_agent", TargetNodeID: "n_script", Kind: EdgeKindConnection},
			},
		}
	}

	t.Run("normalizes omitted slot fields with WithDefaults", func(t *testing.T) {
		p := base()
		g, err := NewGraph(&p)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := g.SnapshotForRun("n_agent")
		if err != nil {
			t.Fatalf("SnapshotForRun() error = %v", err)
		}
		for _, edge := range snap.InputEdges {
			if edge.SourcePort != valueobject.DefaultEdgePort || edge.EdgeRole != valueobject.EdgeRoleDefault {
				t.Fatalf("InputEdge not normalized: %+v", edge)
			}
		}
		if snap.OutputEdge == nil || snap.OutputEdge.SourcePort != valueobject.DefaultEdgePort || snap.OutputEdge.EdgeRole != valueobject.EdgeRoleDefault {
			t.Fatalf("OutputEdge not normalized: %+v", snap.OutputEdge)
		}
	})

	cases := []struct {
		name   string
		mutate func(*Project)
	}{
		{
			name:   "direct input non-default sourcePort",
			mutate: func(p *Project) { p.Edges[1].SourcePort = "alt" },
		},
		{
			name:   "ancestor input non-default sourcePort",
			mutate: func(p *Project) { p.Edges[0].SourcePort = "alt" },
		},
		{
			name:   "output edge non-default sourcePort",
			mutate: func(p *Project) { p.Edges[2].SourcePort = "alt" },
		},
		{
			name:   "output edge non-default edgeRole",
			mutate: func(p *Project) { p.Edges[2].EdgeRole = valueobject.EdgeRolePrompt },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := base()
			tc.mutate(&p)
			g, err := NewGraph(&p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.SnapshotForRun("n_agent"); !errors.Is(err, ErrRunGraphUnsupported) {
				t.Fatalf("SnapshotForRun() error = %v, want RUN_GRAPH_UNSUPPORTED", err)
			}
		})
	}
}
