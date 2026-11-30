package mediagen

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	projectsvc "audio-ui/internal/service/project"
	"audio-ui/internal/service/workflow"
)

type memProjectStore struct {
	mu       sync.Mutex
	projects map[string]entity.Project
}

func newMemProjectStore() *memProjectStore {
	return &memProjectStore{projects: make(map[string]entity.Project)}
}

func (m *memProjectStore) List(context.Context) ([]entity.ProjectSummary, error) {
	return nil, nil
}
func (m *memProjectStore) Create(_ context.Context, p entity.Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projects[p.ID] = p.Clone()
	return nil
}
func (m *memProjectStore) Save(_ context.Context, p entity.Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projects[p.ID] = p.Clone()
	return nil
}
func (m *memProjectStore) Load(_ context.Context, id string) (entity.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok {
		return entity.Project{}, errors.New("PROJECT_NOT_FOUND")
	}
	return p.Clone(), nil
}
func (m *memProjectStore) Exists(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.projects[id]
	return ok, nil
}

type memConfigStore struct {
	cfg valueobject.AppConfig
}

func (m *memConfigStore) Load(context.Context) (valueobject.AppConfig, error) {
	if m.cfg.ContextTokenBudget == 0 {
		m.cfg.ContextTokenBudget = valueobject.DefaultContextTokenBudget
	}
	return m.cfg, nil
}
func (m *memConfigStore) Save(_ context.Context, cfg valueobject.AppConfig) error {
	m.cfg = cfg
	return nil
}

type memArtifactStore struct {
	mu    sync.Mutex
	items map[string][]byte
	metas map[string]entity.ArtifactMeta
}

func newMemArtifactStore() *memArtifactStore {
	return &memArtifactStore{
		items: make(map[string][]byte),
		metas: make(map[string]entity.ArtifactMeta),
	}
}

func (m *memArtifactStore) Put(_ context.Context, payload []byte, meta entity.ArtifactMeta) (entity.Artifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sum := sha256.Sum256(payload)
	id := "sha256:" + hex.EncodeToString(sum[:])
	m.items[id] = append([]byte(nil), payload...)
	m.metas[id] = meta
	return entity.Artifact{ID: id, Kind: meta.Kind, NodeID: meta.NodeID, CreatedAt: meta.CreatedAt}, nil
}

func (m *memArtifactStore) Get(_ context.Context, id string) (entity.Artifact, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.items[id]
	if !ok {
		return entity.Artifact{}, nil, port.ErrArtifactNotFound
	}
	meta := m.metas[id]
	return entity.Artifact{ID: id, Kind: meta.Kind, NodeID: meta.NodeID, CreatedAt: meta.CreatedAt}, append([]byte(nil), p...), nil
}

func (m *memArtifactStore) Exists(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.items[id]
	return ok, nil
}

type memArtifactProvider struct{ store *memArtifactStore }

func (p memArtifactProvider) ForProject(context.Context, string) (port.ArtifactStore, error) {
	return p.store, nil
}

type memMediaArtifactStore struct {
	mu    sync.Mutex
	dir   string
	items map[string]entity.MediaArtifact
	paths map[string]string
}

func newMemMediaArtifactStore(dir string) *memMediaArtifactStore {
	return &memMediaArtifactStore{
		dir:   dir,
		items: make(map[string]entity.MediaArtifact),
		paths: make(map[string]string),
	}
}

func (m *memMediaArtifactStore) Put(_ context.Context, r io.Reader, meta entity.MediaArtifactMeta) (entity.MediaArtifact, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	sum := sha256.Sum256(data)
	hexHash := hex.EncodeToString(sum[:])
	id := "sha256:" + hexHash
	blobDir := filepath.Join(m.dir, "artifacts", hexHash)
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		return entity.MediaArtifact{}, err
	}
	blobPath := filepath.Join(blobDir, "blob."+meta.Extension)
	if err := os.WriteFile(blobPath, data, 0o644); err != nil {
		return entity.MediaArtifact{}, err
	}
	art := entity.MediaArtifact{
		ID:           id,
		MediaKind:    meta.MediaKind,
		Extension:    meta.Extension,
		BlobFile:     "blob." + meta.Extension,
		MIMEType:     meta.MIMEType,
		SizeBytes:    int64(len(data)),
		NodeID:       meta.NodeID,
		Path:         blobPath,
		CreatedAt:    meta.CreatedAt,
		SourceTaskID: meta.SourceTaskID,
	}
	m.mu.Lock()
	m.items[id] = art
	m.paths[id] = blobPath
	m.mu.Unlock()
	return art, nil
}

func (m *memMediaArtifactStore) Stat(_ context.Context, id string) (entity.MediaArtifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.items[id]
	if !ok {
		return entity.MediaArtifact{}, port.ErrArtifactNotFound
	}
	return a, nil
}

func (m *memMediaArtifactStore) Open(ctx context.Context, id string) (entity.MediaArtifact, io.ReadCloser, error) {
	a, p, err := m.ResolveBlobPath(ctx, id)
	if err != nil {
		return entity.MediaArtifact{}, nil, err
	}
	f, err := os.Open(p)
	return a, f, err
}

func (m *memMediaArtifactStore) ResolveBlobPath(_ context.Context, id string) (entity.MediaArtifact, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.items[id]
	if !ok {
		return entity.MediaArtifact{}, "", port.ErrArtifactNotFound
	}
	return a, m.paths[id], nil
}

func (m *memMediaArtifactStore) Verify(ctx context.Context, id string) (entity.MediaArtifact, error) {
	return m.Stat(ctx, id)
}

func (m *memMediaArtifactStore) Exists(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.items[id]
	return ok, nil
}

type memMediaProvider struct{ store *memMediaArtifactStore }

func (p memMediaProvider) ForProject(context.Context, string) (port.MediaArtifactStore, error) {
	return p.store, nil
}

type memTaskStore struct {
	mu    sync.Mutex
	tasks map[string]entity.MediaTask
}

func newMemTaskStore() *memTaskStore {
	return &memTaskStore{tasks: make(map[string]entity.MediaTask)}
}

func (m *memTaskStore) List(context.Context) ([]entity.MediaTaskSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]entity.MediaTaskSummary, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, t.MediaTaskSummary)
	}
	return out, nil
}

func (m *memTaskStore) Load(_ context.Context, id string) (entity.MediaTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return entity.MediaTask{}, port.ErrMediaTaskNotFound
	}
	return t.Clone(), nil
}

func (m *memTaskStore) Save(_ context.Context, task entity.MediaTask) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[task.ID] = task.Clone()
	return nil
}

type memTaskProvider struct {
	projectID string
	store     *memTaskStore
}

func (p memTaskProvider) ForProject(context.Context, string) (port.MediaTaskStore, error) {
	return p.store, nil
}
func (p memTaskProvider) ListProjectIDs(context.Context) ([]string, error) {
	return []string{p.projectID}, nil
}

type memSecrets struct {
	mu  sync.Mutex
	key string
}

func (m *memSecrets) GetProviderKey(context.Context, string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key == "" {
		return "", port.ErrSecretNotConfigured
	}
	return m.key, nil
}

func (m *memSecrets) SetProviderKey(_ context.Context, p, k string) (valueobject.ProviderCredentialStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.key = k
	return valueobject.ProviderCredentialStatus{Provider: p, Configured: true, MaskedHint: "****test"}, nil
}

func (m *memSecrets) DeleteProviderKey(context.Context, string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.key = ""
	return nil
}

func (m *memSecrets) ProviderStatus(_ context.Context, p string) (valueobject.ProviderCredentialStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return valueobject.ProviderCredentialStatus{Provider: p, Configured: m.key != ""}, nil
}

type fakeVideoProvider struct {
	mu            sync.Mutex
	submits       []port.VideoGenRequest
	submitGate    chan struct{}
	submitEntered chan struct{}
	pollScript    map[string][]port.ProviderTaskStatus
	pollErrs      map[string][]error
	pollCount     map[string]int
	canceled      []string
	nextSeq       int
}

func newFakeVideoProvider() *fakeVideoProvider {
	return &fakeVideoProvider{
		pollScript: make(map[string][]port.ProviderTaskStatus),
		pollErrs:   make(map[string][]error),
		pollCount:  make(map[string]int),
	}
}

func (f *fakeVideoProvider) ProviderID() string { return valueobject.ProviderSeedance }
func (f *fakeVideoProvider) Capabilities(model string) (valueobject.VideoProviderCapabilities, error) {
	spec, err := valueobject.ResolveSeedanceModelSpec(model)
	return spec.Capabilities, err
}

func (f *fakeVideoProvider) Submit(_ context.Context, req port.VideoGenRequest) (port.ProviderTaskHandle, error) {
	f.mu.Lock()
	entered := f.submitEntered
	gate := f.submitGate
	f.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if gate != nil {
		<-gate
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.submits = append(f.submits, req)
	f.nextSeq++
	id := "cgt-fake-" + string(rune('0'+f.nextSeq))
	return port.ProviderTaskHandle{ProviderTaskID: id}, nil
}

func (f *fakeVideoProvider) Poll(_ context.Context, providerTaskID string) (port.ProviderTaskStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := f.pollCount[providerTaskID]
	f.pollCount[providerTaskID] = idx + 1
	if errs := f.pollErrs[providerTaskID]; idx < len(errs) && errs[idx] != nil {
		return port.ProviderTaskStatus{}, errs[idx]
	}
	script := f.pollScript[providerTaskID]
	if len(script) == 0 {
		return port.ProviderTaskStatus{
			ProviderTaskID: providerTaskID,
			Status:         valueobject.MediaTaskSucceeded,
			VideoURL:       "https://cdn.fake.local/" + providerTaskID + ".mp4",
		}, nil
	}
	if idx >= len(script) {
		return script[len(script)-1], nil
	}
	return script[idx], nil
}

func (f *fakeVideoProvider) Cancel(_ context.Context, providerTaskID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, providerTaskID)
	return nil
}

type fakeDownloader struct{}

func (fakeDownloader) Download(_ context.Context, rawURL string, writeFn func(io.Reader) error) error {
	return writeFn(bytes.NewReader([]byte("mp4-payload:" + rawURL)))
}

type fakeInspector struct{}

func (fakeInspector) Probe(context.Context, string) (valueobject.MediaStreamInfo, error) {
	return valueobject.MediaStreamInfo{
		FormatName: "mp4",
		DurationMs: 5000,
		SizeBytes:  1024,
		Video: &valueobject.VideoStreamInfo{
			Codec: "h264", Width: 1280, Height: 720, FPS: 30, DurationMs: 5000,
		},
	}, nil
}

func (fakeInspector) ExtractFrame(_ context.Context, req port.FrameExtractRequest) (port.FrameExtractResult, error) {
	if err := os.MkdirAll(filepath.Dir(req.OutputPath), 0o755); err != nil {
		return port.FrameExtractResult{}, err
	}
	content := []byte("png-frame-data")
	if err := os.WriteFile(req.OutputPath, content, 0o644); err != nil {
		return port.FrameExtractResult{}, err
	}
	return port.FrameExtractResult{
		OutputPath: req.OutputPath,
		Format:     req.Format.Normalize(),
		Width:      1280,
		Height:     720,
		SizeBytes:  int64(len(content)),
	}, nil
}

func setupTestMediaGen(t *testing.T) (
	*Service,
	*workflow.Service,
	*projectsvc.Service,
	*fakeVideoProvider,
	*memTaskStore,
	*memSecrets,
	valueobject.Layout,
	entity.Project,
) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	layout := valueobject.Layout{
		Root:        root,
		DataDir:     filepath.Join(root, "data"),
		ToolsDir:    filepath.Join(root, "tools"),
		SecretsFile: filepath.Join(root, "data", "secrets.dpapi"),
	}
	projStore := newMemProjectStore()
	projSvc := projectsvc.New(projectsvc.Options{
		Layout:   layout,
		Config:   &memConfigStore{},
		Projects: projStore,
	})
	if err := projSvc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	p0, err := projSvc.New(ctx, "视频生成测试工程")
	if err != nil {
		t.Fatal(err)
	}

	artProvider := memArtifactProvider{store: newMemArtifactStore()}
	mediaProvider := memMediaProvider{store: newMemMediaArtifactStore(filepath.Join(layout.DataDir, "projects", p0.ID))}
	wfSvc := workflow.New(workflow.Options{
		Project:        projSvc,
		Artifacts:      artProvider,
		MediaArtifacts: mediaProvider,
	})
	taskStore := newMemTaskStore()
	secrets := &memSecrets{key: "test-ark-api-key"}
	provider := newFakeVideoProvider()

	svc := New(Options{
		Layout:         layout,
		Workflow:       wfSvc,
		Projects:       projSvc,
		Artifacts:      artProvider,
		MediaArtifacts: mediaProvider,
		TaskStores:     memTaskProvider{projectID: p0.ID, store: taskStore},
		Secrets:        secrets,
		Providers:      map[string]port.VideoProvider{valueobject.ProviderSeedance: provider},
		Downloader:     fakeDownloader{},
		Inspector:      fakeInspector{},
		PollInterval:   5 * time.Millisecond,
	})
	t.Cleanup(svc.Close)
	return svc, wfSvc, projSvc, provider, taskStore, secrets, layout, p0
}

func waitForTaskTerminal(t *testing.T, svc *Service, projectID, taskID string) entity.MediaTask {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		task, err := svc.GetMediaTask(context.Background(), projectID, taskID)
		if err == nil && task.Status.IsTerminal() {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach terminal state in time", taskID)
	return entity.MediaTask{}
}

func TestStartVideoGenTailFrameChainAndRerollPreservesVersion(t *testing.T) {
	ctx := context.Background()
	svc, wfSvc, projSvc, provider, _, _, _, p0 := setupTestMediaGen(t)

	p1, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypePrompt,
		Title:     "首镜提示词",
		Position:  entity.Position{X: 100, Y: 100},
		Params:    entity.NodeParams{Instruction: "航拍雪山日出"},
	})
	if err != nil {
		t.Fatal(err)
	}
	promptID := p1.Nodes[len(p1.Nodes)-1].ID

	p2, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "第一镜",
		Parent:    promptID,
		Position:  entity.Position{X: 420, Y: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	vid1ID := p2.Nodes[len(p2.Nodes)-1].ID

	preview, err := svc.PreviewVideoGen(ctx, p0.ID, vid1ID, nil)
	if err != nil || preview.Model != valueobject.DefaultSeedanceModel || preview.AspectRatio != valueobject.VideoRatio16x9 || !preview.CredentialConfigured {
		t.Fatalf("PreviewVideoGen = %+v, err=%v", preview, err)
	}

	task1, err := svc.StartVideoGen(ctx, p0.ID, vid1ID, nil)
	if err != nil {
		t.Fatalf("StartVideoGen error = %v", err)
	}
	done1 := waitForTaskTerminal(t, svc, p0.ID, task1.ID)
	if done1.Status != valueobject.MediaTaskSucceeded || done1.AssetVersion != 1 || done1.DownloadURL != "" {
		t.Fatalf("done1 = %+v", done1)
	}

	// Extract tail frame and chain a new video_gen node.
	chainRes, err := svc.ChainTailFrameToVideoGen(ctx, ChainTailFrameInput{
		ProjectID:          p0.ID,
		VideoNodeID:        vid1ID,
		CreateNextVideoGen: true,
		NextVideoTitle:     "第二镜",
		NextVideoParams:    entity.NodeParams{Instruction: "镜头切入山谷木屋"},
	})
	if err != nil || chainRes.NextVideoNode == nil {
		t.Fatalf("ChainTailFrameToVideoGen error = %v", err)
	}
	imgID := chainRes.ImageNode.ID
	vid2ID := chainRes.NextVideoNode.ID

	// Re-roll first video_gen -> produces v2, must NOT mutate video1 -> image edge sourceVersion=1.
	task2, err := svc.StartVideoGen(ctx, p0.ID, vid1ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	done2 := waitForTaskTerminal(t, svc, p0.ID, task2.ID)
	if done2.Status != valueobject.MediaTaskSucceeded || done2.AssetVersion != 2 {
		t.Fatalf("done2 = %+v", done2)
	}
	currProj, err := projSvc.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range currProj.Edges {
		if e.SourceNodeID == vid1ID && e.TargetNodeID == imgID && e.SourceVersion != 1 {
			t.Fatalf("edge sourceVersion mutated to %d", e.SourceVersion)
		}
	}

	// Verify incompatible ratio rejection before remote submit on second video_gen.
	if _, err := wfSvc.UpdateNodeParams(ctx, vid2ID, "第二镜", entity.NodeParams{
		Instruction: "镜头切入山谷木屋",
		VideoGen:    &entity.VideoGenParams{AspectRatio: valueobject.VideoRatio16x9},
	}, p0.ID); err != nil {
		t.Fatal(err)
	}
	submitsBefore := len(provider.submits)
	if _, err := svc.StartVideoGen(ctx, p0.ID, vid2ID, nil); !errors.Is(err, valueobject.ErrVideoParamIncompatible) {
		t.Fatalf("expected VIDEO_PARAM_INCOMPATIBLE, got %v", err)
	}
	if len(provider.submits) != submitsBefore {
		t.Fatalf("incompatible run must not submit to remote provider")
	}

	// Fix back to adaptive -> succeeds and carries first_frame image blob.
	if _, err := wfSvc.UpdateNodeParams(ctx, vid2ID, "第二镜", entity.NodeParams{
		Instruction: "镜头切入山谷木屋",
		VideoGen:    &entity.VideoGenParams{AspectRatio: valueobject.VideoRatioAdaptive},
	}, p0.ID); err != nil {
		t.Fatal(err)
	}
	task3, err := svc.StartVideoGen(ctx, p0.ID, vid2ID, nil)
	if err != nil {
		t.Fatalf("StartVideoGen vid2 error = %v", err)
	}
	done3 := waitForTaskTerminal(t, svc, p0.ID, task3.ID)
	if done3.Status != valueobject.MediaTaskSucceeded {
		t.Fatalf("done3 = %+v", done3)
	}
	lastSubmit := provider.submits[len(provider.submits)-1]
	if len(lastSubmit.Images) != 1 || lastSubmit.Images[0].Role != valueobject.EdgeRoleFirstFrame {
		t.Fatalf("expected first_frame image payload on second video_gen, got %+v", lastSubmit.Images)
	}
}

func TestRecoverTasksResumesAfterShutdownAndHandlesMissingCredentials(t *testing.T) {
	ctx := context.Background()
	svc, wfSvc, projSvc, provider, taskStore, secrets, layout, p0 := setupTestMediaGen(t)

	p1, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "恢复测试",
		Position:  entity.Position{X: 100, Y: 100},
		Params:    entity.NodeParams{Instruction: "海浪拍打礁石"},
	})
	if err != nil {
		t.Fatal(err)
	}
	vidID := p1.Nodes[len(p1.Nodes)-1].ID

	// Keep remote task running until simulated shutdown.
	provider.pollScript["cgt-fake-1"] = []port.ProviderTaskStatus{
		{ProviderTaskID: "cgt-fake-1", Status: valueobject.MediaTaskRunning},
	}

	task, err := svc.StartVideoGen(ctx, p0.ID, vidID, nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := svc.GetMediaTask(ctx, p0.ID, task.ID)
		if cur.Status == valueobject.MediaTaskRunning && cur.ProviderTaskID != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Simulate app shutdown: remote task must stay running, not failed.
	svc.Close()
	afterClose, err := taskStore.Load(ctx, task.ID)
	if err != nil || afterClose.Status != valueobject.MediaTaskRunning {
		t.Fatalf("afterClose = %+v, err=%v", afterClose, err)
	}

	// Now remote succeeds on next poll after restart.
	provider.mu.Lock()
	provider.pollScript["cgt-fake-1"] = []port.ProviderTaskStatus{
		{ProviderTaskID: "cgt-fake-1", Status: valueobject.MediaTaskSucceeded, VideoURL: "https://cdn.fake.local/recovered.mp4"},
	}
	provider.pollCount["cgt-fake-1"] = 0
	provider.mu.Unlock()

	wfSvc2 := workflow.New(workflow.Options{
		Project:        projSvc,
		Artifacts:      svc.opts.Artifacts,
		MediaArtifacts: svc.opts.MediaArtifacts,
	})
	svc2 := New(Options{
		Layout:         layout,
		Workflow:       wfSvc2,
		Projects:       projSvc,
		Artifacts:      svc.opts.Artifacts,
		MediaArtifacts: svc.opts.MediaArtifacts,
		TaskStores:     svc.opts.TaskStores,
		Secrets:        secrets,
		Providers:      map[string]port.VideoProvider{valueobject.ProviderSeedance: provider},
		Downloader:     fakeDownloader{},
		Inspector:      fakeInspector{},
		PollInterval:   5 * time.Millisecond,
	})
	defer svc2.Close()

	if err := svc2.RecoverTasks(ctx); err != nil {
		t.Fatalf("RecoverTasks error = %v", err)
	}
	recovered := waitForTaskTerminal(t, svc2, p0.ID, task.ID)
	if recovered.Status != valueobject.MediaTaskSucceeded || recovered.AssetVersion != 1 {
		t.Fatalf("recovered = %+v", recovered)
	}

	// Missing credentials during recovery -> explicit failure preserving providerTaskId.
	if err := taskStore.Save(ctx, entity.MediaTask{
		MediaTaskSummary: entity.MediaTaskSummary{
			ID:             "mt_orphaned",
			ProjectID:      p0.ID,
			NodeID:         vidID,
			NodeType:       valueobject.NodeTypeVideoGen,
			Provider:       valueobject.ProviderSeedance,
			Model:          valueobject.DefaultSeedanceModel,
			ProviderTaskID: "cgt-orphan-999",
			Status:         valueobject.MediaTaskDownloading,
			CreatedAt:      nowUTC(),
			UpdatedAt:      nowUTC(),
		},
	}); err != nil {
		t.Fatal(err)
	}
	_ = secrets.DeleteProviderKey(ctx, valueobject.ProviderSeedance)
	if err := svc2.RecoverTasks(ctx); err != nil {
		t.Fatal(err)
	}
	orphan, err := svc2.GetMediaTask(ctx, p0.ID, "mt_orphaned")
	if err != nil || orphan.Status != valueobject.MediaTaskFailed || orphan.ErrorCode != "INTERRUPTED_CREDENTIALS_MISSING" || orphan.ProviderTaskID != "cgt-orphan-999" {
		t.Fatalf("orphan = %+v, err=%v", orphan, err)
	}
}

func TestImportLocalImageAndCancelTask(t *testing.T) {
	ctx := context.Background()
	svc, wfSvc, _, provider, _, _, layout, p0 := setupTestMediaGen(t)

	// Reject importing protected path.
	if err := os.MkdirAll(layout.ToolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	protectedImg := filepath.Join(layout.ToolsDir, "bad.png")
	if err := os.WriteFile(protectedImg, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	p1, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeImage,
		Title:     "本地参考图",
		Position:  entity.Position{X: 100, Y: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	imgNodeID := p1.Nodes[len(p1.Nodes)-1].ID

	if _, _, err := svc.ImportLocalImage(ctx, ImportLocalImageInput{
		ProjectID: p0.ID, NodeID: imgNodeID, SourcePath: protectedImg,
	}); !errors.Is(err, workflow.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for protected path, got %v", err)
	}

	validImg := filepath.Join(t.TempDir(), "ref.png")
	if err := os.WriteFile(validImg, []byte("valid-png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ver, err := svc.ImportLocalImage(ctx, ImportLocalImageInput{
		ProjectID: p0.ID, NodeID: imgNodeID, SourcePath: validImg,
	})
	if err != nil || ver.N != 1 {
		t.Fatalf("ImportLocalImage = %+v, err=%v", ver, err)
	}

	// Cancel running video_gen task.
	p2, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "取消测试",
		Position:  entity.Position{X: 300, Y: 100},
		Params:    entity.NodeParams{Instruction: "测试取消"},
	})
	if err != nil {
		t.Fatal(err)
	}
	vidID := p2.Nodes[len(p2.Nodes)-1].ID
	provider.pollScript["cgt-fake-1"] = []port.ProviderTaskStatus{
		{ProviderTaskID: "cgt-fake-1", Status: valueobject.MediaTaskRunning},
	}
	task, err := svc.StartVideoGen(ctx, p0.ID, vidID, nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := svc.GetMediaTask(ctx, p0.ID, task.ID)
		if cur.ProviderTaskID != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	canceled, err := svc.CancelVideoTask(ctx, p0.ID, task.ID)
	if err != nil || canceled.Status != valueobject.MediaTaskCanceled {
		t.Fatalf("CancelVideoTask = %+v, err=%v", canceled, err)
	}
	if len(provider.canceled) != 1 || provider.canceled[0] != "cgt-fake-1" {
		t.Fatalf("provider.canceled = %v", provider.canceled)
	}
}

func TestTransientPollRetryConcurrentCancelAndFrameChainCASOwnership(t *testing.T) {
	ctx := context.Background()
	svc, wfSvc, _, provider, _, _, _, p0 := setupTestMediaGen(t)

	// 1. Two consecutive transient poll errors recover and succeed on the third poll.
	p1, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "瞬时重试验收",
		Position:  entity.Position{X: 100, Y: 100},
		Params:    entity.NodeParams{Instruction: "雨夜街景"},
	})
	if err != nil {
		t.Fatal(err)
	}
	vid1 := p1.Nodes[len(p1.Nodes)-1].ID
	provider.mu.Lock()
	provider.pollErrs["cgt-fake-1"] = []error{
		fmt.Errorf("%w: %w: 502", port.ErrVideoPollFailed, port.ErrVideoTransient),
		fmt.Errorf("%w: %w: 429", port.ErrVideoPollFailed, port.ErrVideoTransient),
	}
	provider.pollScript["cgt-fake-1"] = []port.ProviderTaskStatus{
		{}, {}, {ProviderTaskID: "cgt-fake-1", Status: valueobject.MediaTaskSucceeded, VideoURL: "https://cdn.fake.local/retried.mp4"},
	}
	provider.mu.Unlock()

	t1, err := svc.StartVideoGen(ctx, p0.ID, vid1, nil)
	if err != nil {
		t.Fatal(err)
	}
	done1 := waitForTaskTerminal(t, svc, p0.ID, t1.ID)
	if done1.Status != valueobject.MediaTaskSucceeded || done1.AssetVersion != 1 {
		t.Fatalf("expected task to succeed after transient poll errors, got %+v", done1)
	}

	// 2. ChainTailFrameToVideoGen attributes extracted image CAS & manifest to the new image node.
	chainRes, err := svc.ChainTailFrameToVideoGen(ctx, ChainTailFrameInput{
		ProjectID:   p0.ID,
		VideoNodeID: vid1,
	})
	if err != nil {
		t.Fatal(err)
	}
	artStore, err := svc.opts.Artifacts.ForProject(ctx, p0.ID)
	if err != nil {
		t.Fatal(err)
	}
	manifestArt, rawManifest, err := artStore.Get(ctx, chainRes.ImageNode.AssetVersions[0].ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if manifestArt.NodeID != chainRes.ImageNode.ID {
		t.Fatalf("manifest artifact NodeID = %q, want image node %q", manifestArt.NodeID, chainRes.ImageNode.ID)
	}
	var imgManifest valueobject.ImageAssetManifest
	if err := json.Unmarshal(rawManifest, &imgManifest); err != nil {
		t.Fatal(err)
	}
	mediaStore, err := svc.opts.MediaArtifacts.ForProject(ctx, p0.ID)
	if err != nil {
		t.Fatal(err)
	}
	mediaArt, err := mediaStore.Stat(ctx, imgManifest.MediaArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if mediaArt.NodeID != chainRes.ImageNode.ID {
		t.Fatalf("media artifact NodeID = %q, want image node %q", mediaArt.NodeID, chainRes.ImageNode.ID)
	}

	// 3. CancelVideoTask during in-flight Submit waits for worker exit, preserves ProviderTaskID, and calls provider.Cancel.
	p2, err := wfSvc.AddNode(ctx, workflow.AddNodeInput{
		ProjectID: p0.ID,
		Type:      valueobject.NodeTypeVideoGen,
		Title:     "提交中取消",
		Position:  entity.Position{X: 360, Y: 100},
		Params:    entity.NodeParams{Instruction: "海边日落"},
	})
	if err != nil {
		t.Fatal(err)
	}
	vid2 := p2.Nodes[len(p2.Nodes)-1].ID

	entered := make(chan struct{})
	gate := make(chan struct{})
	provider.mu.Lock()
	provider.submitEntered = entered
	provider.submitGate = gate
	provider.mu.Unlock()

	t2, err := svc.StartVideoGen(ctx, p0.ID, vid2, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-entered

	cancelErrCh := make(chan error, 1)
	canceledTaskCh := make(chan entity.MediaTask, 1)
	go func() {
		canceled, cErr := svc.CancelVideoTask(ctx, p0.ID, t2.ID)
		cancelErrCh <- cErr
		canceledTaskCh <- canceled
	}()

	time.Sleep(25 * time.Millisecond)
	close(gate)

	if cErr := <-cancelErrCh; cErr != nil {
		t.Fatalf("CancelVideoTask error = %v", cErr)
	}
	canceledTask := <-canceledTaskCh
	if canceledTask.Status != valueobject.MediaTaskCanceled || canceledTask.ProviderTaskID != "cgt-fake-2" {
		t.Fatalf("unexpected canceled task after concurrent Submit: %+v", canceledTask)
	}
	provider.mu.Lock()
	canceledIDs := append([]string(nil), provider.canceled...)
	provider.mu.Unlock()
	if len(canceledIDs) != 1 || canceledIDs[0] != "cgt-fake-2" {
		t.Fatalf("expected provider.Cancel(cgt-fake-2), got %v", canceledIDs)
	}
	persisted, err := svc.GetMediaTask(ctx, p0.ID, t2.ID)
	if err != nil || persisted.Status != valueobject.MediaTaskCanceled || persisted.ProviderTaskID != "cgt-fake-2" {
		t.Fatalf("persisted canceled task mismatch: %+v err=%v", persisted, err)
	}
}
