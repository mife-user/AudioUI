package mediagen

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultPollInterval        = 5 * time.Second
	defaultMaxTransientRetries = 3
)

type Options struct {
	Layout              valueobject.Layout
	Workflow            port.MultimodalWorkflow
	Projects            port.ProjectSession
	Artifacts           port.ArtifactStoreProvider
	MediaArtifacts      port.MediaArtifactStoreProvider
	TaskStores          port.MediaTaskStoreProvider
	Secrets             port.SecretStore
	Providers           map[string]port.VideoProvider
	Downloader          port.MediaDownloader
	Inspector           port.MediaInspector
	Publisher           port.MediaTaskEventPublisher
	PollInterval        time.Duration
	MaxTransientRetries int
	Logf                func(format string, args ...any)
}

type workerHandle struct {
	cancel       context.CancelFunc
	done         chan struct{}
	userCanceled atomic.Bool
}

// Service orchestrates asynchronous media generation tasks, crash recovery,
// credential management, and deterministic image operations.
type Service struct {
	opts Options

	appCtx    context.Context
	appCancel context.CancelFunc
	wg        sync.WaitGroup

	mu            sync.Mutex
	activeWorkers map[string]*workerHandle
}

func New(opts Options) *Service {
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.MaxTransientRetries <= 0 {
		opts.MaxTransientRetries = defaultMaxTransientRetries
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	appCtx, appCancel := context.WithCancel(context.Background())
	return &Service{
		opts:          opts,
		appCtx:        appCtx,
		appCancel:     appCancel,
		activeWorkers: make(map[string]*workerHandle),
	}
}

// Close stops in-process polling goroutines cleanly without failing remote tasks
// that have already been submitted, so the next startup can recover them.
func (s *Service) Close() {
	s.appCancel()
	s.wg.Wait()
}

func (s *Service) HasActiveTasks() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.activeWorkers) > 0
}

func (s *Service) ListVideoModels() []valueobject.SeedanceModelSpec {
	return valueobject.ListSeedanceModels()
}

func (s *Service) ProviderCredentialStatus(ctx context.Context, provider string) (valueobject.ProviderCredentialStatus, error) {
	if s.opts.Secrets == nil {
		return valueobject.ProviderCredentialStatus{}, port.ErrSecretNotConfigured
	}
	return s.opts.Secrets.ProviderStatus(ctx, provider)
}

func (s *Service) SetProviderAPIKey(ctx context.Context, provider, apiKey string) (valueobject.ProviderCredentialStatus, error) {
	if s.opts.Secrets == nil {
		return valueobject.ProviderCredentialStatus{}, port.ErrSecretNotConfigured
	}
	return s.opts.Secrets.SetProviderKey(ctx, provider, apiKey)
}

func (s *Service) DeleteProviderAPIKey(ctx context.Context, provider string) error {
	if s.opts.Secrets == nil {
		return port.ErrSecretNotConfigured
	}
	return s.opts.Secrets.DeleteProviderKey(ctx, provider)
}

func (s *Service) ListMediaTasks(ctx context.Context, projectID string) ([]entity.MediaTaskSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.opts.TaskStores == nil {
		return nil, fmt.Errorf("media task store unavailable")
	}
	store, err := s.opts.TaskStores.ForProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return store.List(ctx)
}

func (s *Service) GetMediaTask(ctx context.Context, projectID, taskID string) (entity.MediaTask, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaTask{}, err
	}
	if s.opts.TaskStores == nil {
		return entity.MediaTask{}, fmt.Errorf("media task store unavailable")
	}
	store, err := s.opts.TaskStores.ForProject(ctx, projectID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	return store.Load(ctx, taskID)
}

func (s *Service) providerFor(id string) (port.VideoProvider, error) {
	if s.opts.Providers == nil {
		return nil, fmt.Errorf("%w: %q", valueobject.ErrVideoModelUnsupported, id)
	}
	provider, ok := s.opts.Providers[id]
	if !ok || provider == nil {
		return nil, fmt.Errorf("%w: %q", valueobject.ErrVideoModelUnsupported, id)
	}
	return provider, nil
}

func (s *Service) emitTaskEvent(task entity.MediaTask) {
	if s.opts.Publisher == nil {
		return
	}
	s.opts.Publisher.PublishMediaTask(valueobject.MediaTaskEvent{
		ProjectID:      task.ProjectID,
		TaskID:         task.ID,
		NodeID:         task.NodeID,
		Status:         task.Status,
		ProviderTaskID: task.ProviderTaskID,
		AssetVersion:   task.AssetVersion,
		ErrorCode:      task.ErrorCode,
		Error:          task.Error,
		UpdatedAt:      task.UpdatedAt,
	})
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
