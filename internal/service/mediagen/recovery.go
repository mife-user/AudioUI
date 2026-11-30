package mediagen

import (
	"context"
	"errors"
	"fmt"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

// RecoverTasks scans all persisted projects on startup and either marks
// pre-submit interrupted tasks as failed or resumes active remote tasks for the
// active project when credentials remain configured.
func (s *Service) RecoverTasks(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.opts.TaskStores == nil {
		return nil
	}
	activeProjectID := ""
	if s.opts.Projects != nil {
		if active, err := s.opts.Projects.Current(ctx); err == nil {
			activeProjectID = active.ID
		}
	}
	projectIDs, err := s.opts.TaskStores.ListProjectIDs(ctx)
	if err != nil {
		return err
	}
	for _, projectID := range projectIDs {
		if err := s.recoverProjectTasks(ctx, projectID, projectID == activeProjectID); err != nil {
			s.opts.Logf("recover media tasks for project %s warning: %v", projectID, err)
		}
	}
	return nil
}

// ResumeProjectTasks recovers and resumes any in-flight media tasks belonging
// to the specified active project (e.g., right after opening/switching projects).
func (s *Service) ResumeProjectTasks(ctx context.Context, projectID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.opts.TaskStores == nil {
		return nil
	}
	if s.opts.Projects != nil {
		active, err := s.opts.Projects.Current(ctx)
		if err != nil {
			return err
		}
		if active.ID != projectID {
			return fmt.Errorf("project %s is not active", projectID)
		}
	}
	return s.recoverProjectTasks(ctx, projectID, true)
}

// TriggerResumeProjectAsync schedules project task recovery outside synchronous
// project.Service OnChange locks to prevent lock-order deadlocks.
func (s *Service) TriggerResumeProjectAsync(projectID string) {
	if projectID == "" || s.appCtx.Err() != nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.ResumeProjectTasks(s.appCtx, projectID); err != nil && s.appCtx.Err() == nil {
			s.opts.Logf("async resume project %s media tasks warning: %v", projectID, err)
		}
	}()
}

func (s *Service) recoverProjectTasks(ctx context.Context, projectID string, resumeWorkers bool) error {
	store, err := s.opts.TaskStores.ForProject(ctx, projectID)
	if err != nil {
		return err
	}
	summaries, err := store.List(ctx)
	if err != nil {
		return err
	}
	for _, summary := range summaries {
		if !summary.Status.IsActive() {
			continue
		}
		s.mu.Lock()
		_, alreadyRunning := s.activeWorkers[summary.ID]
		s.mu.Unlock()
		if alreadyRunning {
			continue
		}

		task, err := store.Load(ctx, summary.ID)
		if err != nil {
			s.opts.Logf("load media task %s/%s failed: %v", projectID, summary.ID, err)
			continue
		}

		// Interrupted before obtaining a provider task ID: cannot resume remotely.
		if task.ProviderTaskID == "" {
			now := nowUTC()
			task.Status = valueobject.MediaTaskFailed
			task.DownloadURL = ""
			task.ErrorCode = "INTERRUPTED_BEFORE_SUBMIT"
			task.Error = "应用在提交远端生成任务前中断"
			task.UpdatedAt = now
			task.FinishedAt = now
			if saveErr := store.Save(ctx, task); saveErr != nil {
				s.opts.Logf("save interrupted task %s failed: %v", task.ID, saveErr)
			} else {
				s.emitTaskEvent(task)
			}
			continue
		}

		// Credentials must be present to poll/download a remote job.
		if !s.hasConfiguredSecret(ctx, task.Provider) {
			now := nowUTC()
			task.Status = valueobject.MediaTaskFailed
			task.DownloadURL = ""
			task.ErrorCode = "INTERRUPTED_CREDENTIALS_MISSING"
			task.Error = "重启恢复媒体任务时缺少供应商凭据，远端任务 ID 已保留"
			task.UpdatedAt = now
			task.FinishedAt = now
			if saveErr := store.Save(ctx, task); saveErr != nil {
				s.opts.Logf("save interrupted task %s failed: %v", task.ID, saveErr)
			} else {
				s.emitTaskEvent(task)
			}
			continue
		}

		if !resumeWorkers {
			continue
		}

		if _, err := s.providerFor(task.Provider); err != nil {
			continue
		}
		if task.Status == valueobject.MediaTaskDownloading || task.Status == valueobject.MediaTaskVerifying {
			// Reset transient download/verify state back to running so Poll re-fetches a fresh video URL.
			task.Status = valueobject.MediaTaskRunning
			task.DownloadURL = ""
			task.UpdatedAt = nowUTC()
			if err := store.Save(ctx, task); err != nil {
				s.opts.Logf("reset downloading task %s failed: %v", task.ID, err)
				continue
			}
			s.emitTaskEvent(task)
		}

		if s.opts.Workflow != nil {
			members := recoveredMemberIDs(task)
			if err := s.opts.Workflow.AcquireRecoveredTaskLock(ctx, projectID, task.ID, task.NodeID, members); err != nil {
				if errors.Is(err, port.ErrNodeNotFound) || errors.Is(err, port.ErrNodeKindMismatch) {
					now := nowUTC()
					task.Status = valueobject.MediaTaskFailed
					task.DownloadURL = ""
					task.ErrorCode = "RECOVERY_TARGET_MISSING"
					task.Error = fmt.Sprintf("重启恢复媒体任务时目标节点不可用: %v", err)
					task.UpdatedAt = now
					task.FinishedAt = now
					if saveErr := store.Save(ctx, task); saveErr != nil {
						s.opts.Logf("save missing-target task %s failed: %v", task.ID, saveErr)
					} else {
						s.emitTaskEvent(task)
					}
					continue
				}
				if errors.Is(err, port.ErrRunningChainLocked) {
					s.opts.Logf("recovered task %s deferred due to lock conflict: %v", task.ID, err)
					s.scheduleDeferredResume(projectID)
					continue
				}
				s.opts.Logf("acquire recovered lock for task %s failed: %v", task.ID, err)
				continue
			}
		}
		s.launchTaskWorker(task, nil)
	}
	return nil
}

func (s *Service) scheduleDeferredResume(projectID string) {
	if projectID == "" || s.appCtx.Err() != nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for attempt := 1; attempt <= 5; attempt++ {
			if !sleepWithContext(s.appCtx, transientBackoff(s.opts.PollInterval, attempt)) {
				return
			}
			if err := s.ResumeProjectTasks(s.appCtx, projectID); err != nil {
				if s.appCtx.Err() != nil {
					return
				}
				continue
			}
			return
		}
	}()
}

func (s *Service) hasConfiguredSecret(ctx context.Context, provider string) bool {
	if s.opts.Secrets == nil {
		return false
	}
	key, err := s.opts.Secrets.GetProviderKey(ctx, provider)
	return err == nil && key != ""
}

func recoveredMemberIDs(task entity.MediaTask) []string {
	if task.InputSnapshot == nil {
		return []string{task.NodeID}
	}
	ids := make([]string, 0, len(task.InputSnapshot.InputNodes))
	for _, node := range task.InputSnapshot.InputNodes {
		ids = append(ids, node.ID)
	}
	return ids
}
