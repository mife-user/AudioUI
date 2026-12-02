package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type Options struct {
	Layout         valueobject.Layout
	Workflow       port.MultimodalWorkflow
	Artifacts      port.ArtifactStoreProvider
	MediaArtifacts port.MediaArtifactStoreProvider
	Secrets        port.SecretStore
	TTSProviders   map[string]port.TTSProvider
	Inspector      port.MediaInspector
	WhisperAligner port.SpeechAligner
	CloudAligner   port.SpeechAligner
	SignalAnalyzer port.AudioSignalAnalyzer
	Logf           func(format string, args ...any)
}

// Service orchestrates TTS speech synthesis, local audio/SRT import, FFprobe
// duration verification, and immutable audio_bundle@1 / timing@1 versioning.
type Service struct {
	opts        Options
	appCtx      context.Context
	appCancel   context.CancelFunc
	wg          sync.WaitGroup
	activeTasks atomic.Int32
}

func New(opts Options) *Service {
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	appCtx, appCancel := context.WithCancel(context.Background())
	if strings.TrimSpace(opts.Layout.DataDir) != "" {
		cleanStaleAudioTempDirs(filepath.Join(opts.Layout.DataDir, "cache"))
	}
	return &Service{
		opts:      opts,
		appCtx:    appCtx,
		appCancel: appCancel,
	}
}

// Close cancels in-flight audio synthesis or import operations and waits for
// task locks and staged temporary directories to clean up.
func (s *Service) Close() {
	if s == nil {
		return
	}
	if s.appCancel != nil {
		s.appCancel()
	}
	s.wg.Wait()
}

func (s *Service) bindTaskContext(ctx context.Context) (context.Context, context.CancelFunc) {
	taskCtx, cancel := context.WithCancel(ctx)
	if s.appCtx == nil {
		return taskCtx, cancel
	}
	stop := context.AfterFunc(s.appCtx, cancel)
	return taskCtx, func() {
		stop()
		cancel()
	}
}

func cleanStaleAudioTempDirs(cacheRoot string) {
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".audio-tts-") ||
			strings.HasPrefix(name, ".audio-import-") ||
			strings.HasPrefix(name, ".audio-realign-") ||
			strings.HasPrefix(name, ".whisper-align-") {
			_ = os.RemoveAll(filepath.Join(cacheRoot, name))
		}
	}
}

func (s *Service) HasActiveTasks() bool {
	return s.activeTasks.Load() > 0
}

func (s *Service) ListEdgeTTSVoices() []valueobject.EdgeTTSVoiceSpec {
	return valueobject.ListEdgeTTSVoices()
}

// GetNodeTiming validates project/node/version ownership and returns the parsed timing@1 document.
func (s *Service) GetNodeTiming(ctx context.Context, projectID, nodeID string, version int) (valueobject.TimingManifest, error) {
	if err := ctx.Err(); err != nil {
		return valueobject.TimingManifest{}, err
	}
	if s == nil || s.opts.Workflow == nil || s.opts.Artifacts == nil {
		return valueobject.TimingManifest{}, fmt.Errorf("media service dependencies unavailable")
	}
	projectID = strings.TrimSpace(projectID)
	nodeID = strings.TrimSpace(nodeID)
	if projectID == "" || nodeID == "" || version < 1 {
		return valueobject.TimingManifest{}, fmt.Errorf("%w: projectId, nodeId and positive version are required", port.ErrInvalidInput)
	}
	detail, err := s.opts.Workflow.GetNodeAssetVersion(ctx, nodeID, version, projectID)
	if err != nil {
		return valueobject.TimingManifest{}, err
	}
	if detail.Kind != valueobject.OutputKindAudioBundle {
		return valueobject.TimingManifest{}, fmt.Errorf("%w: node %s (%s) does not store audio_bundle", port.ErrNodeKindMismatch, nodeID, detail.NodeType)
	}
	var bundle valueobject.AudioBundleManifest
	if err := json.Unmarshal([]byte(detail.Payload), &bundle); err != nil {
		return valueobject.TimingManifest{}, fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
	}
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, projectID)
	if err != nil {
		return valueobject.TimingManifest{}, err
	}
	_, rawTiming, err := artifactStore.Get(ctx, bundle.TimingArtifactID)
	if err != nil {
		return valueobject.TimingManifest{}, fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindTiming, rawTiming); err != nil {
		return valueobject.TimingManifest{}, fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
	}
	var timing valueobject.TimingManifest
	if err := json.Unmarshal(rawTiming, &timing); err != nil {
		return valueobject.TimingManifest{}, fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
	}
	return timing, nil
}

func (s *Service) ttsProviderFor(id string) (port.TTSProvider, error) {
	if s.opts.TTSProviders == nil {
		return nil, fmt.Errorf("%w: %q", valueobject.ErrAudioModelUnsupported, id)
	}
	provider, ok := s.opts.TTSProviders[id]
	if !ok || provider == nil {
		return nil, fmt.Errorf("%w: %q", valueobject.ErrAudioModelUnsupported, id)
	}
	return provider, nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
