package app

import (
	"context"
	"fmt"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/handler"
	"audio-ui/internal/infra/ffmpeg"
	"audio-ui/internal/infra/mediagen/seedance"
	"audio-ui/internal/infra/persistence"
	"audio-ui/internal/infra/secrets"
	"audio-ui/internal/service/mediagen"
	"audio-ui/internal/service/project"
	"audio-ui/internal/service/workflow"

	"go.uber.org/zap"
)

type mediaGenSetup struct {
	handler *handler.MediaGenService
	service *mediagen.Service
}

func newMediaGenSetup(
	layout valueobject.Layout,
	logger *zap.Logger,
	bus port.MediaTaskEventPublisher,
	projectService *project.Service,
	workflowService *workflow.Service,
) (*mediaGenSetup, error) {
	secretStore := secrets.NewDPAPISecretStore(layout.SecretsFile)
	inspector := ffmpeg.NewInspector(layout.FFmpegDir, layout.DataDir)
	seedanceProvider := seedance.NewProvider(seedance.Options{
		Secrets: secretStore,
	})
	downloader := seedance.NewDownloader(seedance.DownloaderOptions{})
	service := mediagen.New(mediagen.Options{
		Layout:         layout,
		Workflow:       workflowService,
		Projects:       projectService,
		Artifacts:      persistence.NewArtifactStoreProvider(layout),
		MediaArtifacts: persistence.NewMediaArtifactStoreProvider(layout),
		TaskStores:     persistence.NewMediaTaskStoreProvider(layout),
		Secrets:        secretStore,
		Providers: map[string]port.VideoProvider{
			valueobject.ProviderSeedance: seedanceProvider,
		},
		Downloader: downloader,
		Inspector:  inspector,
		Publisher:  bus,
		Logf: func(format string, args ...any) {
			logger.Info("mediagen", zap.String("detail", fmt.Sprintf(format, args...)))
		},
	})
	if err := service.RecoverTasks(context.Background()); err != nil {
		logger.Warn("recover media tasks warning", zap.Error(err))
	}
	return &mediaGenSetup{
		handler: handler.NewMediaGenService(service),
		service: service,
	}, nil
}
