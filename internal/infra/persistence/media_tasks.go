package persistence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
)

const mediaTasksFileVersion = 1

// MediaTaskStore persists one project's media_tasks.json index and media_tasks/<taskId>.json details.
type MediaTaskStore struct {
	dir string
	mu  sync.Mutex
}

func NewMediaTaskStore(projectDir string) *MediaTaskStore {
	return &MediaTaskStore{dir: projectDir}
}

func (s *MediaTaskStore) List(ctx context.Context) ([]entity.MediaTaskSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	index, err := s.loadIndexLocked()
	if err != nil {
		return nil, err
	}
	for _, task := range index.Tasks {
		path := s.detailPath(task.ID)
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("%w: %s references missing %s", ErrCorruptMediaTasks, s.indexPath(), path)
			}
			return nil, err
		}
	}
	result := make([]entity.MediaTaskSummary, len(index.Tasks))
	copy(result, index.Tasks)
	return result, nil
}

func (s *MediaTaskStore) Load(ctx context.Context, id string) (entity.MediaTask, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaTask{}, err
	}
	if err := valueobject.ValidateID(id); err != nil {
		return entity.MediaTask{}, fmt.Errorf("%w: %v", ErrMediaTaskNotFound, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var task entity.MediaTask
	found, err := readJSONFile(s.detailPath(id), &task)
	if err != nil {
		return entity.MediaTask{}, fmt.Errorf("%w: %v", ErrCorruptMediaTasks, err)
	}
	if !found {
		return entity.MediaTask{}, fmt.Errorf("%w: %s", ErrMediaTaskNotFound, id)
	}
	task = task.Clone()
	if task.ID != id {
		return entity.MediaTask{}, fmt.Errorf("%w: id %q does not match file %q", ErrCorruptMediaTasks, task.ID, id)
	}
	if err := validateMediaTask(task, true); err != nil {
		return entity.MediaTask{}, fmt.Errorf("%w: %v", ErrCorruptMediaTasks, err)
	}
	return task.Clone(), nil
}

func (s *MediaTaskStore) Save(ctx context.Context, task entity.MediaTask) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	task = task.Clone()
	if err := validateMediaTask(task, true); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index, err := s.loadIndexLocked()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	if err := writeJSONAtomic(s.detailPath(task.ID), task); err != nil {
		return fmt.Errorf("写入媒体任务详情: %w", err)
	}
	updated := false
	for i := range index.Tasks {
		if index.Tasks[i].ID == task.ID {
			index.Tasks[i] = task.MediaTaskSummary
			updated = true
			break
		}
	}
	if !updated {
		index.Tasks = append(index.Tasks, task.MediaTaskSummary)
	}
	if err := writeJSONAtomic(s.indexPath(), index); err != nil {
		return fmt.Errorf("写入媒体任务索引: %w", err)
	}
	return nil
}

func (s *MediaTaskStore) loadIndexLocked() (entity.MediaTasksFile, error) {
	var index entity.MediaTasksFile
	found, err := readJSONFile(s.indexPath(), &index)
	if err != nil {
		return entity.MediaTasksFile{}, fmt.Errorf("%w: %v", ErrCorruptMediaTasks, err)
	}
	if !found {
		return entity.MediaTasksFile{Version: mediaTasksFileVersion, Tasks: []entity.MediaTaskSummary{}}, nil
	}
	if index.Version != mediaTasksFileVersion {
		return entity.MediaTasksFile{}, fmt.Errorf("%w: media_tasks version %d", ErrUnsupportedVersion, index.Version)
	}
	if index.Tasks == nil {
		index.Tasks = []entity.MediaTaskSummary{}
	}
	seen := make(map[string]struct{}, len(index.Tasks))
	for _, summary := range index.Tasks {
		if err := validateMediaTask(entity.MediaTask{MediaTaskSummary: summary}, false); err != nil {
			return entity.MediaTasksFile{}, fmt.Errorf("%w: %v", ErrCorruptMediaTasks, err)
		}
		if _, dup := seen[summary.ID]; dup {
			return entity.MediaTasksFile{}, fmt.Errorf("%w: duplicate media task id %q", ErrCorruptMediaTasks, summary.ID)
		}
		seen[summary.ID] = struct{}{}
	}
	return index, nil
}

func (s *MediaTaskStore) indexPath() string {
	return filepath.Join(s.dir, "media_tasks.json")
}

func (s *MediaTaskStore) detailPath(id string) string {
	return filepath.Join(s.dir, "media_tasks", id+".json")
}

func validateMediaTask(task entity.MediaTask, detail bool) error {
	if err := valueobject.ValidateID(task.ID); err != nil {
		return fmt.Errorf("%w: id: %v", ErrInvalidMediaTask, err)
	}
	if err := valueobject.ValidateID(task.ProjectID); err != nil {
		return fmt.Errorf("%w: projectId: %v", ErrInvalidMediaTask, err)
	}
	if err := valueobject.ValidateID(task.NodeID); err != nil {
		return fmt.Errorf("%w: nodeId: %v", ErrInvalidMediaTask, err)
	}
	if !task.NodeType.IsMultimodal() {
		return fmt.Errorf("%w: nodeType %q", ErrInvalidMediaTask, task.NodeType)
	}
	if strings.TrimSpace(task.Provider) == "" || strings.TrimSpace(task.Model) == "" {
		return fmt.Errorf("%w: provider and model are required", ErrInvalidMediaTask)
	}
	if !task.Status.Valid() {
		return fmt.Errorf("%w: status %q", ErrInvalidMediaTask, task.Status)
	}
	if task.AssetVersion < 0 {
		return fmt.Errorf("%w: assetVersion must not be negative", ErrInvalidMediaTask)
	}
	if detail && task.InputSnapshot != nil {
		if err := task.InputSnapshot.Validate(); err != nil {
			return fmt.Errorf("%w: inputSnapshot: %v", ErrInvalidMediaTask, err)
		}
		if task.InputSnapshot.ProjectID != task.ProjectID || task.InputSnapshot.TargetNodeID != task.NodeID {
			return fmt.Errorf("%w: inputSnapshot does not match task summary", ErrInvalidMediaTask)
		}
	}
	return nil
}
