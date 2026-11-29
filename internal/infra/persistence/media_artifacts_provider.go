package persistence

import (
	"context"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

// MediaArtifactStoreProvider returns per-project streaming binary media stores.
type MediaArtifactStoreProvider struct {
	layout valueobject.Layout
}

func NewMediaArtifactStoreProvider(layout valueobject.Layout) *MediaArtifactStoreProvider {
	return &MediaArtifactStoreProvider{layout: layout}
}

func (p *MediaArtifactStoreProvider) ForProject(ctx context.Context, projectID string) (port.MediaArtifactStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	projectPaths, err := paths.ResolveProject(p.layout, projectID)
	if err != nil {
		return nil, err
	}
	return NewMediaArtifactStore(projectPaths.Dir), nil
}
