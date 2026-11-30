package persistence

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

type MediaTaskStoreProvider struct {
	layout valueobject.Layout
	mu     sync.Mutex
	stores map[string]*MediaTaskStore
}

func NewMediaTaskStoreProvider(layout valueobject.Layout) *MediaTaskStoreProvider {
	return &MediaTaskStoreProvider{
		layout: layout,
		stores: make(map[string]*MediaTaskStore),
	}
}

func (p *MediaTaskStoreProvider) ForProject(ctx context.Context, projectID string) (port.MediaTaskStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	projectPaths, err := paths.ResolveProject(p.layout, projectID)
	if err != nil {
		return nil, err
	}
	key := filepath.Clean(projectPaths.Dir)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stores == nil {
		p.stores = make(map[string]*MediaTaskStore)
	}
	if store, ok := p.stores[key]; ok {
		return store, nil
	}
	store := NewMediaTaskStore(key)
	p.stores[key] = store
	return store, nil
}

func (p *MediaTaskStoreProvider) ListProjectIDs(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(p.layout.ProjectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if err := valueobject.ValidateID(name); err != nil {
			continue
		}
		ids = append(ids, name)
	}
	sort.Strings(ids)
	return ids, nil
}
