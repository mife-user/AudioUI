package persistence

import (
	"context"
	"path/filepath"
	"sync"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

// MediaArtifactStoreProvider returns per-project streaming binary media stores.
type MediaArtifactStoreProvider struct {
	layout valueobject.Layout
	mu     sync.Mutex
	stores map[string]*MediaArtifactStore
}

func NewMediaArtifactStoreProvider(layout valueobject.Layout) *MediaArtifactStoreProvider {
	return &MediaArtifactStoreProvider{
		layout: layout,
		stores: make(map[string]*MediaArtifactStore),
	}
}

func (p *MediaArtifactStoreProvider) ForProject(ctx context.Context, projectID string) (port.MediaArtifactStore, error) {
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
		p.stores = make(map[string]*MediaArtifactStore)
	}
	if store, ok := p.stores[key]; ok {
		return store, nil
	}
	store := NewMediaArtifactStore(key)
	p.stores[key] = store
	return store, nil
}
