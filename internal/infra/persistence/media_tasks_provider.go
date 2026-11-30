package persistence

import (
	"context"
	"os"
	"sort"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

type MediaTaskStoreProvider struct {
	layout valueobject.Layout
}

func NewMediaTaskStoreProvider(layout valueobject.Layout) *MediaTaskStoreProvider {
	return &MediaTaskStoreProvider{layout: layout}
}

func (p *MediaTaskStoreProvider) ForProject(ctx context.Context, projectID string) (port.MediaTaskStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	projectPaths, err := paths.ResolveProject(p.layout, projectID)
	if err != nil {
		return nil, err
	}
	return NewMediaTaskStore(projectPaths.Dir), nil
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
