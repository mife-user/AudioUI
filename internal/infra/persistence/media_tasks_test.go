package persistence

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
)

func TestMediaTaskStoreSaveLoadListAndCorruptIndex(t *testing.T) {
	ctx := context.Background()
	projectDir := filepath.Join(t.TempDir(), "p_one")
	store := NewMediaTaskStore(projectDir)

	list, err := store.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty List = %v, err=%v", list, err)
	}

	task := entity.MediaTask{
		MediaTaskSummary: entity.MediaTaskSummary{
			ID:        "mt_001",
			ProjectID: "p_one",
			NodeID:    "n_vid1",
			NodeType:  valueobject.NodeTypeVideoGen,
			Provider:  valueobject.ProviderSeedance,
			Model:     valueobject.DefaultSeedanceModel,
			Status:    valueobject.MediaTaskQueued,
			CreatedAt: "2026-11-29T00:00:00Z",
			UpdatedAt: "2026-11-29T00:00:00Z",
		},
		InputSnapshot: &entity.MultimodalInputSnapshot{
			Version:         1,
			ProjectVersion:  valueobject.MultimodalDAGProjectVersion,
			ProjectID:       "p_one",
			ProjectRevision: 3,
			TargetNodeID:    "n_vid1",
			TargetType:      valueobject.NodeTypeVideoGen,
			InputNodes: []entity.Node{
				{
					ID:     "n_vid1",
					Type:   valueobject.NodeTypeVideoGen,
					Title:  "视频",
					Params: entity.NodeParams{Instruction: "一只猫在草地上奔跑"},
				},
			},
			InputEdges: []entity.Edge{},
			Bindings:   []entity.MultimodalSlotBinding{},
		},
		Spec: entity.VideoGenSpec{
			Provider:    valueobject.ProviderSeedance,
			Model:       valueobject.DefaultSeedanceModel,
			Prompt:      "一只猫在草地上奔跑",
			Resolution:  valueobject.VideoResolution720p,
			AspectRatio: valueobject.VideoRatio16x9,
			DurationSec: 5,
		},
	}

	if err := store.Save(ctx, task); err != nil {
		t.Fatalf("Save error = %v", err)
	}

	task.Status = valueobject.MediaTaskRunning
	task.ProviderTaskID = "cgt-abc-123"
	if err := store.Save(ctx, task); err != nil {
		t.Fatalf("Save update error = %v", err)
	}

	list, err = store.List(ctx)
	if err != nil || len(list) != 1 || list[0].Status != valueobject.MediaTaskRunning {
		t.Fatalf("List = %+v, err=%v", list, err)
	}
	loaded, err := store.Load(ctx, "mt_001")
	if err != nil || loaded.ProviderTaskID != "cgt-abc-123" || loaded.Spec.Prompt != "一只猫在草地上奔跑" {
		t.Fatalf("Load = %+v, err=%v", loaded, err)
	}

	// Missing detail file referenced by index must fail with MEDIA_TASKS_CORRUPT.
	if err := os.Remove(filepath.Join(projectDir, "media_tasks", "mt_001.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(ctx); !errors.Is(err, ErrCorruptMediaTasks) {
		t.Fatalf("missing detail List err = %v, want MEDIA_TASKS_CORRUPT", err)
	}
}

func TestMediaTaskStoreProviderConcurrentSavesShareLock(t *testing.T) {
	ctx := context.Background()
	layout := testLayout(t.TempDir())
	provider := NewMediaTaskStoreProvider(layout)

	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			store, err := provider.ForProject(ctx, "p_conc")
			if err != nil {
				errs <- err
				return
			}
			taskID := fmt.Sprintf("mt_%03d", i)
			task := entity.MediaTask{
				MediaTaskSummary: entity.MediaTaskSummary{
					ID:        taskID,
					ProjectID: "p_conc",
					NodeID:    fmt.Sprintf("n_%03d", i),
					NodeType:  valueobject.NodeTypeVideoGen,
					Provider:  valueobject.ProviderSeedance,
					Model:     valueobject.DefaultSeedanceModel,
					Status:    valueobject.MediaTaskSubmitting,
					CreatedAt: "2026-11-29T00:00:00Z",
					UpdatedAt: "2026-11-29T00:00:00Z",
				},
				Spec: entity.VideoGenSpec{
					Provider:    valueobject.ProviderSeedance,
					Model:       valueobject.DefaultSeedanceModel,
					Prompt:      "prompt",
					Resolution:  valueobject.VideoResolution720p,
					AspectRatio: valueobject.VideoRatio16x9,
					DurationSec: 5,
				},
			}
			if err := store.Save(ctx, task); err != nil {
				errs <- err
				return
			}
			task.Status = valueobject.MediaTaskRunning
			task.ProviderTaskID = fmt.Sprintf("cgt-%03d", i)
			if err := store.Save(ctx, task); err != nil {
				errs <- err
				return
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Save error = %v", err)
		}
	}

	store, err := provider.ForProject(ctx, "p_conc")
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if len(list) != workers {
		t.Fatalf("List count = %d, want %d", len(list), workers)
	}
}
