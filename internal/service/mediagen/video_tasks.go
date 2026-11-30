package mediagen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type resolvedVideoGenInputs struct {
	targetNode           entity.Node
	normalized           valueobject.NormalizedVideoGenParams
	prompt               string
	seed                 *int64
	generateAudio        bool
	watermark            bool
	images               []port.VideoInputImage
	slots                []entity.VideoGenSlotPreview
	credentialConfigured bool
}

// PreviewVideoGen resolves upstream prompt/image slots, validates Seedance model
// parameters, and reports credential status without starting any remote job.
func (s *Service) PreviewVideoGen(ctx context.Context, projectID, nodeID string, selectedEdgeIDs []string) (entity.VideoGenPreview, error) {
	if err := ctx.Err(); err != nil {
		return entity.VideoGenPreview{}, err
	}
	if s.opts.Workflow == nil {
		return entity.VideoGenPreview{}, fmt.Errorf("workflow coordinator unavailable")
	}
	_, snapshot, err := s.opts.Workflow.ReadMultimodalSnapshot(ctx, nodeID, selectedEdgeIDs, projectID)
	if err != nil {
		return entity.VideoGenPreview{}, err
	}
	resolved, err := s.resolveVideoGenInputs(ctx, projectID, snapshot)
	if err != nil {
		return entity.VideoGenPreview{}, err
	}
	return entity.VideoGenPreview{
		NodeID:               nodeID,
		Provider:             resolved.normalized.Provider,
		Model:                resolved.normalized.Model,
		ModelDisplayName:     resolved.normalized.Spec.DisplayName,
		CredentialConfigured: resolved.credentialConfigured,
		Prompt:               resolved.prompt,
		Resolution:           resolved.normalized.Resolution,
		AspectRatio:          resolved.normalized.AspectRatio,
		DurationSec:          resolved.normalized.DurationSec,
		Seed:                 resolved.seed,
		GenerateAudio:        resolved.generateAudio,
		Watermark:            resolved.watermark,
		Slots:                resolved.slots,
		Capabilities:         resolved.normalized.Spec.Capabilities,
	}, nil
}

// StartVideoGen validates inputs, acquires a workflow multimodal lock, persists
// the task snapshot, and dispatches asynchronous submission/polling/CAS storage.
func (s *Service) StartVideoGen(ctx context.Context, projectID, nodeID string, selectedEdgeIDs []string) (entity.MediaTask, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaTask{}, err
	}
	if s.opts.Workflow == nil || s.opts.TaskStores == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil || s.opts.Downloader == nil || s.opts.Inspector == nil {
		return entity.MediaTask{}, fmt.Errorf("mediagen dependencies unavailable")
	}
	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.MediaTask{}, err
	}
	_, snapshot, err := s.opts.Workflow.BeginMultimodalTask(ctx, taskID, nodeID, selectedEdgeIDs, projectID)
	if err != nil {
		return entity.MediaTask{}, err
	}

	releaseLockOnErr := true
	defer func() {
		if releaseLockOnErr {
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), taskID)
		}
	}()

	resolved, err := s.resolveVideoGenInputs(ctx, projectID, snapshot)
	if err != nil {
		return entity.MediaTask{}, err
	}
	if !resolved.credentialConfigured {
		return entity.MediaTask{}, fmt.Errorf("%w: %s", port.ErrSecretNotConfigured, resolved.normalized.Provider)
	}
	if _, err := s.providerFor(resolved.normalized.Provider); err != nil {
		return entity.MediaTask{}, err
	}

	taskStore, err := s.opts.TaskStores.ForProject(ctx, projectID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	now := nowUTC()
	snapCopy := snapshot.Clone()
	task := entity.MediaTask{
		MediaTaskSummary: entity.MediaTaskSummary{
			ID:        taskID,
			ProjectID: projectID,
			NodeID:    nodeID,
			NodeType:  valueobject.NodeTypeVideoGen,
			Provider:  resolved.normalized.Provider,
			Model:     resolved.normalized.Model,
			Status:    valueobject.MediaTaskSubmitting,
			CreatedAt: now,
			UpdatedAt: now,
		},
		InputSnapshot: &snapCopy,
		Spec: entity.VideoGenSpec{
			Provider:      resolved.normalized.Provider,
			Model:         resolved.normalized.Model,
			Prompt:        resolved.prompt,
			Resolution:    resolved.normalized.Resolution,
			AspectRatio:   resolved.normalized.AspectRatio,
			DurationSec:   resolved.normalized.DurationSec,
			Seed:          resolved.seed,
			GenerateAudio: resolved.generateAudio,
			Watermark:     resolved.watermark,
		},
	}
	if err := taskStore.Save(ctx, task); err != nil {
		return entity.MediaTask{}, err
	}
	s.emitTaskEvent(task)

	releaseLockOnErr = false
	s.launchTaskWorker(task, resolved.images)
	return task.Clone(), nil
}

// CancelVideoTask cancels an active remote video generation task and releases its node lock.
func (s *Service) CancelVideoTask(ctx context.Context, projectID, taskID string) (entity.MediaTask, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaTask{}, err
	}
	if s.opts.TaskStores == nil || s.opts.Workflow == nil {
		return entity.MediaTask{}, fmt.Errorf("mediagen dependencies unavailable")
	}
	store, err := s.opts.TaskStores.ForProject(ctx, projectID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	task, err := store.Load(ctx, taskID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	if task.Status.IsTerminal() {
		return entity.MediaTask{}, fmt.Errorf("%w: status %s", port.ErrMediaTaskNotCancelable, task.Status)
	}

	var doneCh chan struct{}
	var cancelFn context.CancelFunc
	s.mu.Lock()
	if handle, ok := s.activeWorkers[taskID]; ok {
		handle.userCanceled.Store(true)
		cancelFn = handle.cancel
		doneCh = handle.done
	}
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-ctx.Done():
			return entity.MediaTask{}, ctx.Err()
		}
	}

	// Reload after the worker exits so we never miss a freshly persisted ProviderTaskID
	// or overwrite an already-committed terminal node asset version.
	task, err = store.Load(ctx, taskID)
	if err != nil {
		return entity.MediaTask{}, err
	}
	if task.Status.IsTerminal() {
		return entity.MediaTask{}, fmt.Errorf("%w: status %s", port.ErrMediaTaskNotCancelable, task.Status)
	}

	if task.ProviderTaskID != "" {
		if provider, pErr := s.providerFor(task.Provider); pErr == nil {
			if cErr := provider.Cancel(ctx, task.ProviderTaskID); cErr != nil {
				s.opts.Logf("cancel provider task %s (%s) warning: %v", task.ID, task.ProviderTaskID, cErr)
			}
		}
	}

	_ = s.opts.Workflow.ReleaseTaskLock(ctx, taskID)
	now := nowUTC()
	task.Status = valueobject.MediaTaskCanceled
	task.DownloadURL = ""
	task.ErrorCode = ""
	task.Error = ""
	task.UpdatedAt = now
	task.FinishedAt = now
	if err := store.Save(ctx, task); err != nil {
		return entity.MediaTask{}, err
	}
	s.emitTaskEvent(task)
	return task.Clone(), nil
}

func (s *Service) launchTaskWorker(task entity.MediaTask, images []port.VideoInputImage) {
	taskCtx, cancel := context.WithCancel(s.appCtx)
	handle := &workerHandle{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	s.mu.Lock()
	if _, exists := s.activeWorkers[task.ID]; exists {
		s.mu.Unlock()
		cancel()
		close(handle.done)
		return
	}
	s.activeWorkers[task.ID] = handle
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.activeWorkers, task.ID)
			s.mu.Unlock()
			close(handle.done)
		}()
		s.runTaskWorker(taskCtx, handle, task, images)
	}()
}

func (s *Service) runTaskWorker(ctx context.Context, handle *workerHandle, task entity.MediaTask, images []port.VideoInputImage) {
	store, err := s.opts.TaskStores.ForProject(ctx, task.ProjectID)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, nil, "TASK_STORE_UNAVAILABLE", err.Error())
		}
		return
	}
	provider, err := s.providerFor(task.Provider)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, errorCodeOf(err, "VIDEO_PROVIDER_UNAVAILABLE"), err.Error())
		}
		return
	}

	if task.ProviderTaskID == "" {
		res, err := provider.Submit(ctx, port.VideoGenRequest{
			TaskID:        task.ID,
			Model:         task.Spec.Model,
			Prompt:        task.Spec.Prompt,
			Resolution:    task.Spec.Resolution,
			AspectRatio:   task.Spec.AspectRatio,
			DurationSec:   task.Spec.DurationSec,
			Seed:          task.Spec.Seed,
			GenerateAudio: task.Spec.GenerateAudio,
			Watermark:     task.Spec.Watermark,
			Images:        images,
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.failTask(task, store, errorCodeOf(err, "VIDEO_SUBMIT_FAILED"), err.Error())
			return
		}
		task.ProviderTaskID = res.ProviderTaskID
		task.Status = valueobject.MediaTaskQueued
		task.UpdatedAt = nowUTC()
		// Persist ProviderTaskID even if ctx was canceled right after Submit returned,
		// so CancelVideoTask or recovery can still observe the remote task ID.
		if saveErr := store.Save(context.Background(), task); saveErr != nil {
			if ctx.Err() == nil {
				s.failTask(task, store, "TASK_SAVE_FAILED", saveErr.Error())
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		s.emitTaskEvent(task)
	}

	consecutiveFailures := 0
	for {
		if ctx.Err() != nil {
			return
		}
		pollRes, err := provider.Poll(ctx, task.ProviderTaskID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, port.ErrVideoTransient) && consecutiveFailures < s.opts.MaxTransientRetries {
				consecutiveFailures++
				s.opts.Logf("transient poll error for task %s (retry %d/%d): %v", task.ID, consecutiveFailures, s.opts.MaxTransientRetries, err)
				if !sleepWithContext(ctx, transientBackoff(s.opts.PollInterval, consecutiveFailures)) {
					return
				}
				continue
			}
			s.failTask(task, store, errorCodeOf(err, "VIDEO_POLL_FAILED"), err.Error())
			return
		}
		consecutiveFailures = 0

		switch pollRes.Status {
		case valueobject.MediaTaskQueued, valueobject.MediaTaskRunning:
			if task.Status != pollRes.Status {
				task.Status = pollRes.Status
				task.UpdatedAt = nowUTC()
				if err := store.Save(ctx, task); err != nil {
					if ctx.Err() == nil {
						s.failTask(task, store, "TASK_SAVE_FAILED", err.Error())
					}
					return
				}
				s.emitTaskEvent(task)
			}
		case valueobject.MediaTaskFailed:
			code := pollRes.ErrorCode
			if code == "" {
				code = "VIDEO_GENERATION_FAILED"
			}
			s.failTask(task, store, code, pollRes.ErrorMessage)
			return
		case valueobject.MediaTaskCanceled:
			if handle.userCanceled.Load() || ctx.Err() != nil {
				return
			}
			now := nowUTC()
			task.Status = valueobject.MediaTaskCanceled
			task.DownloadURL = ""
			task.UpdatedAt = now
			task.FinishedAt = now
			_ = store.Save(context.Background(), task)
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), task.ID)
			s.emitTaskEvent(task)
			return
		case valueobject.MediaTaskSucceeded:
			task.DownloadURL = pollRes.VideoURL
			task.Status = valueobject.MediaTaskDownloading
			task.UpdatedAt = nowUTC()
			if err := store.Save(ctx, task); err != nil {
				if ctx.Err() == nil {
					s.failTask(task, store, "TASK_SAVE_FAILED", err.Error())
				}
				return
			}
			s.emitTaskEvent(task)
			s.downloadVerifyAndCommit(ctx, handle, store, provider, task)
			return
		}

		if !sleepWithContext(ctx, s.opts.PollInterval) {
			return
		}
	}
}

func (s *Service) downloadVerifyAndCommit(ctx context.Context, handle *workerHandle, store port.MediaTaskStore, provider port.VideoProvider, task entity.MediaTask) {
	mediaStore, err := s.opts.MediaArtifacts.ForProject(ctx, task.ProjectID)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "MEDIA_STORE_UNAVAILABLE", err.Error())
		}
		return
	}
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, task.ProjectID)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "ARTIFACT_STORE_UNAVAILABLE", err.Error())
		}
		return
	}

	var videoArtifact entity.MediaArtifact
	var dlErr error
	for attempt := 0; attempt <= s.opts.MaxTransientRetries; attempt++ {
		if ctx.Err() != nil {
			return
		}
		dlErr = s.opts.Downloader.Download(ctx, task.DownloadURL, func(r io.Reader) error {
			putArt, putErr := mediaStore.Put(ctx, r, entity.MediaArtifactMeta{
				MediaKind:    valueobject.MediaKindVideo,
				Extension:    "mp4",
				MIMEType:     valueobject.DefaultMediaMIMEType("mp4"),
				NodeID:       task.NodeID,
				CreatedAt:    nowUTC(),
				SourceTaskID: task.ID,
			})
			if putErr != nil {
				return putErr
			}
			videoArtifact = putArt
			return nil
		})
		if dlErr == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		if !errors.Is(dlErr, port.ErrVideoTransient) || attempt >= s.opts.MaxTransientRetries {
			s.failTask(task, store, errorCodeOf(dlErr, "VIDEO_DOWNLOAD_FAILED"), dlErr.Error())
			return
		}
		s.opts.Logf("transient download error for task %s (retry %d/%d): %v", task.ID, attempt+1, s.opts.MaxTransientRetries, dlErr)
		if !sleepWithContext(ctx, transientBackoff(s.opts.PollInterval, attempt+1)) {
			return
		}
		if provider != nil && task.ProviderTaskID != "" {
			if refreshed, pErr := provider.Poll(ctx, task.ProviderTaskID); pErr == nil && refreshed.Status == valueobject.MediaTaskSucceeded && refreshed.VideoURL != "" {
				task.DownloadURL = refreshed.VideoURL
			}
		}
	}
	if ctx.Err() != nil {
		return
	}

	task.Status = valueobject.MediaTaskVerifying
	task.MediaArtifactID = videoArtifact.ID
	task.UpdatedAt = nowUTC()
	if err := store.Save(ctx, task); err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "TASK_SAVE_FAILED", err.Error())
		}
		return
	}
	s.emitTaskEvent(task)

	_, blobPath, err := mediaStore.ResolveBlobPath(ctx, videoArtifact.ID)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "MEDIA_BLOB_INVALID", err.Error())
		}
		return
	}
	streamInfo, err := s.opts.Inspector.Probe(ctx, blobPath)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, errorCodeOf(err, "MEDIA_PROBE_FAILED"), err.Error())
		}
		return
	}
	if streamInfo.Video == nil || streamInfo.Video.Width <= 0 || streamInfo.Video.Height <= 0 {
		if ctx.Err() == nil {
			s.failTask(task, store, "MEDIA_PROBE_FAILED", "downloaded video has no valid video stream")
		}
		return
	}

	firstThumbID, lastThumbID := s.extractVideoThumbnails(ctx, mediaStore, task.NodeID, task.ID, blobPath)
	if ctx.Err() != nil {
		return
	}

	manifest := valueobject.VideoAssetManifest{
		SchemaVersion:             1,
		Kind:                      valueobject.OutputKindVideoAsset,
		MediaArtifactID:           videoArtifact.ID,
		Provider:                  task.Spec.Provider,
		Model:                     task.Spec.Model,
		ProviderTaskID:            task.ProviderTaskID,
		TaskID:                    task.ID,
		Prompt:                    task.Spec.Prompt,
		Resolution:                task.Spec.Resolution,
		AspectRatio:               task.Spec.AspectRatio,
		RequestedDurationSec:      task.Spec.DurationSec,
		Seed:                      task.Spec.Seed,
		GenerateAudio:             task.Spec.GenerateAudio,
		Watermark:                 task.Spec.Watermark,
		Stream:                    streamInfo,
		FirstFrameThumbArtifactID: firstThumbID,
		LastFrameThumbArtifactID:  lastThumbID,
		CreatedAt:                 nowUTC(),
	}
	rawManifest, err := json.Marshal(manifest)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "MANIFEST_MARSHAL_FAILED", err.Error())
		}
		return
	}
	canonical, err := valueobject.CanonicalJSON(rawManifest)
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "MANIFEST_INVALID", err.Error())
		}
		return
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindVideoAsset, canonical); err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "MANIFEST_INVALID", err.Error())
		}
		return
	}
	manifestArt, err := artifactStore.Put(ctx, canonical, entity.ArtifactMeta{
		Kind:      valueobject.OutputKindVideoAsset,
		NodeID:    task.NodeID,
		CreatedAt: nowUTC(),
	})
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, "ARTIFACT_PUT_FAILED", err.Error())
		}
		return
	}
	if ctx.Err() != nil || handle.userCanceled.Load() {
		return
	}

	_, committed, err := s.opts.Workflow.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          task.ProjectID,
		NodeID:             task.NodeID,
		TaskID:             task.ID,
		ManifestArtifactID: manifestArt.ID,
	})
	if err != nil {
		if ctx.Err() == nil {
			s.failTask(task, store, errorCodeOf(err, "COMMIT_ASSET_VERSION_FAILED"), err.Error())
		}
		return
	}

	now := nowUTC()
	task.Status = valueobject.MediaTaskSucceeded
	task.AssetVersion = committed.N
	task.ManifestID = manifestArt.ID
	task.MediaArtifactID = videoArtifact.ID
	task.DownloadURL = ""
	task.ErrorCode = ""
	task.Error = ""
	task.UpdatedAt = now
	task.FinishedAt = now
	if err := store.Save(context.Background(), task); err != nil {
		s.opts.Logf("save succeeded task %s warning: %v", task.ID, err)
	}
	s.emitTaskEvent(task)
}

func transientBackoff(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		base = defaultPollInterval
	}
	if attempt <= 1 {
		return base
	}
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= 30*time.Second {
			return 30 * time.Second
		}
		delay *= 2
	}
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Service) extractVideoThumbnails(
	ctx context.Context,
	mediaStore port.MediaArtifactStore,
	nodeID, taskID, videoBlobPath string,
) (firstID, lastID string) {
	cacheRoot := filepath.Join(s.opts.Layout.DataDir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return "", ""
	}
	tempDir, err := os.MkdirTemp(cacheRoot, ".thumb-"+taskID+"-")
	if err != nil {
		return "", ""
	}
	defer os.RemoveAll(tempDir)

	extractAndPut := func(name string, mode valueobject.FrameExtractMode) string {
		outPath := filepath.Join(tempDir, name+".png")
		if _, err := s.opts.Inspector.ExtractFrame(ctx, port.FrameExtractRequest{
			InputPath:  videoBlobPath,
			OutputPath: outPath,
			Mode:       mode,
			AtMs:       0,
			Format:     valueobject.FrameFormatPNG,
		}); err != nil {
			return ""
		}
		f, err := os.Open(outPath)
		if err != nil {
			return ""
		}
		defer f.Close()
		art, err := mediaStore.Put(ctx, f, entity.MediaArtifactMeta{
			MediaKind:    valueobject.MediaKindImage,
			Extension:    "png",
			MIMEType:     valueobject.DefaultMediaMIMEType("png"),
			NodeID:       nodeID,
			CreatedAt:    nowUTC(),
			SourceTaskID: taskID,
		})
		if err != nil {
			return ""
		}
		return art.ID
	}

	return extractAndPut("first", valueobject.FrameExtractAtMs), extractAndPut("last", valueobject.FrameExtractLast)
}

func (s *Service) failTask(task entity.MediaTask, store port.MediaTaskStore, code, msg string) {
	_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), task.ID)
	now := nowUTC()
	task.Status = valueobject.MediaTaskFailed
	task.DownloadURL = ""
	task.ErrorCode = code
	task.Error = msg
	task.UpdatedAt = now
	task.FinishedAt = now
	if store != nil {
		_ = store.Save(context.Background(), task)
	}
	s.emitTaskEvent(task)
}

func (s *Service) resolveVideoGenInputs(
	ctx context.Context,
	projectID string,
	snapshot entity.MultimodalInputSnapshot,
) (resolvedVideoGenInputs, error) {
	if snapshot.TargetType != valueobject.NodeTypeVideoGen {
		return resolvedVideoGenInputs{}, fmt.Errorf("%w: node %s (%s) is not video_gen", port.ErrNodeKindMismatch, snapshot.TargetNodeID, snapshot.TargetType)
	}
	if s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil {
		return resolvedVideoGenInputs{}, fmt.Errorf("artifact stores unavailable")
	}
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, projectID)
	if err != nil {
		return resolvedVideoGenInputs{}, err
	}
	mediaStore, err := s.opts.MediaArtifacts.ForProject(ctx, projectID)
	if err != nil {
		return resolvedVideoGenInputs{}, err
	}

	target := snapshot.InputNodes[len(snapshot.InputNodes)-1]
	var promptParts []string
	var firstFrameImg *port.VideoInputImage
	var lastFrameImg *port.VideoInputImage
	var refImages []port.VideoInputImage
	var refAudioCount, refVideoCount int
	slots := make([]entity.VideoGenSlotPreview, 0, len(snapshot.Bindings))

	for _, binding := range snapshot.Bindings {
		switch binding.EdgeRole {
		case valueobject.EdgeRoleFirstFrame, valueobject.EdgeRoleLastFrame, valueobject.EdgeRoleReferenceImage:
			img, summary, err := s.resolveImageSlot(ctx, artifactStore, mediaStore, binding)
			if err != nil {
				return resolvedVideoGenInputs{}, err
			}
			switch binding.EdgeRole {
			case valueobject.EdgeRoleFirstFrame:
				imgCopy := img
				firstFrameImg = &imgCopy
			case valueobject.EdgeRoleLastFrame:
				imgCopy := img
				lastFrameImg = &imgCopy
			case valueobject.EdgeRoleReferenceImage:
				refImages = append(refImages, img)
			}
			slots = append(slots, entity.VideoGenSlotPreview{
				EdgeID:        binding.EdgeID,
				SourceNodeID:  binding.SourceNodeID,
				SourceType:    binding.SourceType,
				EdgeRole:      binding.EdgeRole,
				SourceVersion: binding.SourceVersion,
				Summary:       summary,
			})
		case valueobject.EdgeRoleReferenceAudio:
			refAudioCount++
		case valueobject.EdgeRoleReferenceVideo:
			refVideoCount++
		case valueobject.EdgeRolePrompt, valueobject.EdgeRoleDefault:
			text, summary, err := resolveTextBinding(ctx, artifactStore, binding)
			if err != nil {
				return resolvedVideoGenInputs{}, err
			}
			if text != "" {
				promptParts = append(promptParts, text)
			}
			slots = append(slots, entity.VideoGenSlotPreview{
				EdgeID:        binding.EdgeID,
				SourceNodeID:  binding.SourceNodeID,
				SourceType:    binding.SourceType,
				EdgeRole:      binding.EdgeRole,
				SourceVersion: binding.SourceVersion,
				Summary:       summary,
			})
		}
	}

	if own := strings.TrimSpace(target.Params.Instruction); own != "" {
		promptParts = append(promptParts, own)
	}
	prompt := strings.TrimSpace(strings.Join(promptParts, "\n\n"))
	if prompt == "" {
		return resolvedVideoGenInputs{}, fmt.Errorf("%w: %s prompt is empty", entity.ErrPromptTaskEmpty, target.ID)
	}

	vg := entity.VideoGenParams{}
	if target.Params.VideoGen != nil {
		vg = *target.Params.VideoGen
	}
	normalized, err := valueobject.NormalizeAndValidateVideoGenInput(valueobject.VideoGenInputCheck{
		Provider:            vg.Provider,
		Model:               vg.Model,
		Resolution:          vg.Resolution,
		AspectRatio:         vg.AspectRatio,
		DurationSec:         vg.DurationSec,
		Seed:                vg.Seed,
		HasFirstFrame:       firstFrameImg != nil,
		HasLastFrame:        lastFrameImg != nil,
		ReferenceImageCount: len(refImages),
		ReferenceAudioCount: refAudioCount,
		ReferenceVideoCount: refVideoCount,
	})
	if err != nil {
		return resolvedVideoGenInputs{}, err
	}

	images := make([]port.VideoInputImage, 0, 2+len(refImages))
	if firstFrameImg != nil {
		images = append(images, *firstFrameImg)
	}
	if lastFrameImg != nil {
		images = append(images, *lastFrameImg)
	}
	images = append(images, refImages...)

	var seedCopy *int64
	if vg.Seed != nil {
		val := *vg.Seed
		seedCopy = &val
	}
	credConfigured := false
	if s.opts.Secrets != nil {
		if st, stErr := s.opts.Secrets.ProviderStatus(ctx, normalized.Provider); stErr == nil && st.Configured {
			credConfigured = true
		}
	}

	return resolvedVideoGenInputs{
		targetNode:           target,
		normalized:           normalized,
		prompt:               prompt,
		seed:                 seedCopy,
		generateAudio:        vg.GenerateAudio,
		watermark:            vg.Watermark,
		images:               images,
		slots:                slots,
		credentialConfigured: credConfigured,
	}, nil
}

func (s *Service) resolveImageSlot(
	ctx context.Context,
	artifactStore port.ArtifactStore,
	mediaStore port.MediaArtifactStore,
	binding entity.MultimodalSlotBinding,
) (port.VideoInputImage, string, error) {
	_, raw, err := artifactStore.Get(ctx, binding.ArtifactID)
	if err != nil {
		return port.VideoInputImage{}, "", fmt.Errorf("读取图像槽位 %s 产物失败: %w", binding.EdgeRole, err)
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindImageAsset, raw); err != nil {
		return port.VideoInputImage{}, "", fmt.Errorf("图像槽位 %s Manifest 无效: %w", binding.EdgeRole, err)
	}
	var manifest valueobject.ImageAssetManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return port.VideoInputImage{}, "", fmt.Errorf("解析图像槽位 %s Manifest 失败: %w", binding.EdgeRole, err)
	}
	mediaArt, blobPath, err := mediaStore.ResolveBlobPath(ctx, manifest.MediaArtifactID)
	if err != nil {
		return port.VideoInputImage{}, "", fmt.Errorf("读取图像槽位 %s 媒体文件失败: %w", binding.EdgeRole, err)
	}
	mimeType := mediaArt.MIMEType
	if mimeType == "" {
		mimeType = manifest.MIMEType
	}
	summary := fmt.Sprintf("%dx%d (%s)", manifest.Width, manifest.Height, manifest.Format)
	return port.VideoInputImage{
		Role:     binding.EdgeRole,
		BlobPath: blobPath,
		MIMEType: mimeType,
	}, summary, nil
}

func resolveTextBinding(
	ctx context.Context,
	artifactStore port.ArtifactStore,
	binding entity.MultimodalSlotBinding,
) (string, string, error) {
	switch binding.SourceType {
	case valueobject.NodeTypePrompt:
		text := strings.TrimSpace(binding.Instruction)
		return text, truncateSummary(text), nil
	case valueobject.NodeTypeCandidate:
		_, raw, err := artifactStore.Get(ctx, binding.ArtifactID)
		if err != nil {
			return "", "", fmt.Errorf("读取候选产物失败: %w", err)
		}
		var doc struct {
			Topics []entity.TopicCandidate `json:"topics"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || binding.CandidateIndex == nil ||
			*binding.CandidateIndex < 0 || *binding.CandidateIndex >= len(doc.Topics) {
			return "", "", fmt.Errorf("%w: invalid candidate source", port.ErrCandidateInvalid)
		}
		cand := doc.Topics[*binding.CandidateIndex]
		text := strings.TrimSpace(strings.Join([]string{cand.Title, cand.Angle, cand.Hook}, " / "))
		return text, truncateSummary(cand.Title), nil
	case valueobject.NodeTypeScript:
		_, raw, err := artifactStore.Get(ctx, binding.ArtifactID)
		if err != nil {
			return "", "", fmt.Errorf("读取脚本产物失败: %w", err)
		}
		var doc struct {
			Title  string `json:"title"`
			Scenes []struct {
				Narration string `json:"narration"`
			} `json:"scenes"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return "", "", fmt.Errorf("%w: invalid script artifact", port.ErrScriptVersionCorrupt)
		}
		parts := make([]string, 0, len(doc.Scenes)+1)
		if t := strings.TrimSpace(doc.Title); t != "" {
			parts = append(parts, t)
		}
		for _, sc := range doc.Scenes {
			if n := strings.TrimSpace(sc.Narration); n != "" {
				parts = append(parts, n)
			}
		}
		text := strings.Join(parts, "\n")
		return text, truncateSummary(doc.Title), nil
	default:
		if binding.ArtifactID == "" {
			return "", "", nil
		}
		_, raw, err := artifactStore.Get(ctx, binding.ArtifactID)
		if err != nil {
			return "", "", err
		}
		text := strings.TrimSpace(string(raw))
		return text, truncateSummary(text), nil
	}
}

func truncateSummary(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= 48 {
		return string(runes)
	}
	return string(runes[:48]) + "…"
}

func errorCodeOf(err error, fallback string) string {
	switch {
	case errors.Is(err, port.ErrSecretNotConfigured):
		return port.ErrSecretNotConfigured.Error()
	case errors.Is(err, port.ErrSecretStoreCorrupt):
		return port.ErrSecretStoreCorrupt.Error()
	case errors.Is(err, valueobject.ErrVideoModelUnsupported):
		return valueobject.ErrVideoModelUnsupported.Error()
	case errors.Is(err, valueobject.ErrVideoParamInvalid):
		return valueobject.ErrVideoParamInvalid.Error()
	case errors.Is(err, valueobject.ErrVideoParamIncompatible):
		return valueobject.ErrVideoParamIncompatible.Error()
	case errors.Is(err, valueobject.ErrVideoSlotIncompatible):
		return valueobject.ErrVideoSlotIncompatible.Error()
	case errors.Is(err, port.ErrMediaTooLarge):
		return port.ErrMediaTooLarge.Error()
	case errors.Is(err, port.ErrFFmpegUnavailable):
		return port.ErrFFmpegUnavailable.Error()
	case errors.Is(err, port.ErrMediaProbeFailed):
		return port.ErrMediaProbeFailed.Error()
	case errors.Is(err, port.ErrVideoSubmitFailed):
		return port.ErrVideoSubmitFailed.Error()
	case errors.Is(err, port.ErrVideoPollFailed):
		return port.ErrVideoPollFailed.Error()
	case errors.Is(err, port.ErrVideoDownloadFailed):
		return port.ErrVideoDownloadFailed.Error()
	default:
		return fallback
	}
}
