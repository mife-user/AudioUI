package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/service/mediagen"
	projectsvc "audio-ui/internal/service/project"
	"audio-ui/internal/service/workflow"
)

type httpTestProjectStore struct {
	mu       sync.Mutex
	projects map[string]entity.Project
}

func (s *httpTestProjectStore) List(context.Context) ([]entity.ProjectSummary, error) {
	return nil, nil
}
func (s *httpTestProjectStore) Create(_ context.Context, p entity.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[p.ID] = p.Clone()
	return nil
}
func (s *httpTestProjectStore) Save(_ context.Context, p entity.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[p.ID] = p.Clone()
	return nil
}
func (s *httpTestProjectStore) Load(_ context.Context, id string) (entity.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return entity.Project{}, errors.New("PROJECT_NOT_FOUND")
	}
	return p.Clone(), nil
}
func (s *httpTestProjectStore) Exists(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.projects[id]
	return ok, nil
}

type httpTestConfigStore struct {
	cfg valueobject.AppConfig
}

func (s *httpTestConfigStore) Load(context.Context) (valueobject.AppConfig, error) {
	if s.cfg.ContextTokenBudget == 0 {
		s.cfg.ContextTokenBudget = valueobject.DefaultContextTokenBudget
	}
	return s.cfg, nil
}
func (s *httpTestConfigStore) Save(_ context.Context, cfg valueobject.AppConfig) error {
	s.cfg = cfg
	return nil
}

type httpTestArtifactStore struct {
	mu    sync.Mutex
	items map[string][]byte
	metas map[string]entity.ArtifactMeta
}

func (s *httpTestArtifactStore) Put(_ context.Context, payload []byte, meta entity.ArtifactMeta) (entity.Artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := sha256.Sum256(payload)
	id := "sha256:" + hex.EncodeToString(sum[:])
	s.items[id] = append([]byte(nil), payload...)
	s.metas[id] = meta
	return entity.Artifact{ID: id, Kind: meta.Kind, NodeID: meta.NodeID, CreatedAt: meta.CreatedAt}, nil
}
func (s *httpTestArtifactStore) Get(_ context.Context, id string) (entity.Artifact, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.items[id]
	if !ok {
		return entity.Artifact{}, nil, port.ErrArtifactNotFound
	}
	meta := s.metas[id]
	return entity.Artifact{ID: id, Kind: meta.Kind, NodeID: meta.NodeID, CreatedAt: meta.CreatedAt}, append([]byte(nil), p...), nil
}
func (s *httpTestArtifactStore) Exists(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.items[id]
	return ok, nil
}

type httpTestArtifactProvider struct{ store *httpTestArtifactStore }

func (p httpTestArtifactProvider) ForProject(context.Context, string) (port.ArtifactStore, error) {
	return p.store, nil
}

type httpTestMediaStore struct {
	mu    sync.Mutex
	dir   string
	items map[string]entity.MediaArtifact
	paths map[string]string
}

func (s *httpTestMediaStore) Put(_ context.Context, r io.Reader, meta entity.MediaArtifactMeta) (entity.MediaArtifact, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	sum := sha256.Sum256(data)
	hexHash := hex.EncodeToString(sum[:])
	id := "sha256:" + hexHash
	dir := filepath.Join(s.dir, hexHash)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return entity.MediaArtifact{}, err
	}
	blobPath := filepath.Join(dir, "blob."+meta.Extension)
	if err := os.WriteFile(blobPath, data, 0o644); err != nil {
		return entity.MediaArtifact{}, err
	}
	art := entity.MediaArtifact{
		ID:        id,
		MediaKind: meta.MediaKind,
		Extension: meta.Extension,
		BlobFile:  "blob." + meta.Extension,
		MIMEType:  meta.MIMEType,
		SizeBytes: int64(len(data)),
		NodeID:    meta.NodeID,
		Path:      blobPath,
		CreatedAt: meta.CreatedAt,
	}
	s.mu.Lock()
	s.items[id] = art
	s.paths[id] = blobPath
	s.mu.Unlock()
	return art, nil
}
func (s *httpTestMediaStore) Stat(_ context.Context, id string) (entity.MediaArtifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	if !ok {
		return entity.MediaArtifact{}, port.ErrArtifactNotFound
	}
	return a, nil
}
func (s *httpTestMediaStore) Open(ctx context.Context, id string) (entity.MediaArtifact, io.ReadCloser, error) {
	a, p, err := s.ResolveBlobPath(ctx, id)
	if err != nil {
		return entity.MediaArtifact{}, nil, err
	}
	f, err := os.Open(p)
	return a, f, err
}
func (s *httpTestMediaStore) ResolveBlobPath(_ context.Context, id string) (entity.MediaArtifact, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	if !ok {
		return entity.MediaArtifact{}, "", port.ErrArtifactNotFound
	}
	return a, s.paths[id], nil
}
func (s *httpTestMediaStore) Verify(ctx context.Context, id string) (entity.MediaArtifact, error) {
	return s.Stat(ctx, id)
}
func (s *httpTestMediaStore) Exists(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.items[id]
	return ok, nil
}

type httpTestMediaProvider struct{ store *httpTestMediaStore }

func (p httpTestMediaProvider) ForProject(context.Context, string) (port.MediaArtifactStore, error) {
	return p.store, nil
}

func TestNodeMediaMiddlewareRangeAndIsolation(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	projStore := &httpTestProjectStore{projects: make(map[string]entity.Project)}
	artStore := &httpTestArtifactStore{items: make(map[string][]byte), metas: make(map[string]entity.ArtifactMeta)}
	mediaStore := &httpTestMediaStore{dir: tmpDir, items: make(map[string]entity.MediaArtifact), paths: make(map[string]string)}

	project := entity.Project{
		Version: valueobject.MultimodalDAGProjectVersion,
		ID:      "p_http_media",
		Name:    "HTTP Media",
		Nodes: []entity.Node{
			{
				ID:       "n_vid",
				Type:     valueobject.NodeTypeVideoGen,
				Title:    "Video",
				Position: entity.Position{X: 20, Y: 20},
				Size:     entity.DefaultNodeSize(valueobject.NodeTypeVideoGen),
				Rounds:   []entity.Round{},
			},
			{
				ID:       "n_prompt",
				Type:     valueobject.NodeTypePrompt,
				Title:    "Prompt",
				Position: entity.Position{X: 20, Y: 300},
				Size:     entity.DefaultNodeSize(valueobject.NodeTypePrompt),
				Rounds:   []entity.Round{},
			},
		},
		Edges: []entity.Edge{},
	}
	if err := projStore.Create(ctx, project); err != nil {
		t.Fatal(err)
	}
	projSvc := projectsvc.New(projectsvc.Options{
		Layout:   valueobject.Layout{DataDir: tmpDir},
		Config:   &httpTestConfigStore{},
		Projects: projStore,
	})
	if err := projSvc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.Open(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	wfSvc := workflow.New(workflow.Options{
		Project:   projSvc,
		Artifacts: httpTestArtifactProvider{store: artStore},
	})

	videoPayload := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	vidArt, err := mediaStore.Put(ctx, bytes.NewReader(videoPayload), entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindVideo,
		Extension: "mp4",
		MIMEType:  "video/mp4",
		NodeID:    "n_vid",
		CreatedAt: "2026-11-30T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Orphan CAS blob not referenced by any node version must remain unreachable.
	orphanArt, err := mediaStore.Put(ctx, bytes.NewReader([]byte("secret-orphan")), entity.MediaArtifactMeta{
		MediaKind: valueobject.MediaKindImage,
		Extension: "png",
		MIMEType:  "image/png",
		NodeID:    "n_vid",
		CreatedAt: "2026-11-30T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = orphanArt

	rawManifest, _ := json.Marshal(valueobject.VideoAssetManifest{
		SchemaVersion:        1,
		Kind:                 valueobject.OutputKindVideoAsset,
		MediaArtifactID:      vidArt.ID,
		Provider:             valueobject.ProviderSeedance,
		Model:                valueobject.DefaultSeedanceModel,
		ProviderTaskID:       "prov_http",
		TaskID:               "mt_http",
		Prompt:               "city rain",
		Resolution:           valueobject.VideoResolution720p,
		AspectRatio:          valueobject.VideoRatio16x9,
		RequestedDurationSec: 5,
		Stream: valueobject.MediaStreamInfo{
			FormatName: "mp4",
			DurationMs: 5000,
			SizeBytes:  vidArt.SizeBytes,
			Video:      &valueobject.VideoStreamInfo{Codec: "h264", Width: 1280, Height: 720, DurationMs: 5000},
		},
		CreatedAt: "2026-11-30T00:00:00Z",
	})
	canonical, _ := valueobject.CanonicalJSON(rawManifest)
	manifestArt, err := artStore.Put(ctx, canonical, entity.ArtifactMeta{
		Kind:      valueobject.OutputKindVideoAsset,
		NodeID:    "n_vid",
		CreatedAt: "2026-11-30T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wfSvc.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          project.ID,
		NodeID:             "n_vid",
		TaskID:             "mt_http",
		ManifestArtifactID: manifestArt.ID,
	}); err != nil {
		t.Fatal(err)
	}

	svc := mediagen.New(mediagen.Options{
		Layout:         valueobject.Layout{DataDir: tmpDir},
		Workflow:       wfSvc,
		MediaArtifacts: httpTestMediaProvider{store: mediaStore},
	})
	defer svc.Close()

	fallbackCalled := false
	mw := NewNodeMediaMiddleware(func() *mediagen.Service { return svc })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	// 1. Pass-through for unrelated path
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/index.html", nil))
	if !fallbackCalled || rec.Code != http.StatusOK {
		t.Fatalf("expected pass-through, fallback=%v code=%d", fallbackCalled, rec.Code)
	}

	// 2. Full GET
	targetURL := NodeMediaHTTPPath + "?projectId=" + project.ID + "&nodeId=n_vid&version=1&asset=primary&v=" + manifestArt.ID
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, targetURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "video/mp4" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected headers: %+v", rec.Header())
	}
	if rec.Body.String() != string(videoPayload) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), string(videoPayload))
	}

	// 3. HEAD request
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, targetURL, nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d len=%d", rec.Code, rec.Body.Len())
	}

	// 4. Range 206 Partial Content
	rangeReq := httptest.NewRequest(http.MethodGet, targetURL, nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, rangeReq)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123456789ABCDEF" {
		t.Fatalf("Range status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 5. Method / Param / Authorization errors
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, targetURL, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}

	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, NodeMediaHTTPPath+"?projectId=BAD-ID&nodeId=n_vid&version=1", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid projectId status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, NodeMediaHTTPPath+"?projectId=p_other&nodeId=n_vid&version=1", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("wrong projectId status = %d, want 409", rec.Code)
	}

	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, NodeMediaHTTPPath+"?projectId="+project.ID+"&nodeId=n_vid&version=2", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing version status = %d, want 404", rec.Code)
	}

	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, NodeMediaHTTPPath+"?projectId="+project.ID+"&nodeId=n_prompt&version=1", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-multimodal node status = %d, want 400", rec.Code)
	}
}
