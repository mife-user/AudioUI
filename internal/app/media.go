package app

import (
	"fmt"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/handler"
	"audio-ui/internal/infra/media/edgetts"
	"audio-ui/internal/infra/media/openaitts"
	"audio-ui/internal/infra/persistence"
	"audio-ui/internal/service/media"
	"audio-ui/internal/service/workflow"

	"go.uber.org/zap"
)

type mediaSetup struct {
	handler *handler.MediaService
	service *media.Service
}

func newMediaSetup(
	layout valueobject.Layout,
	logger *zap.Logger,
	secretStore port.SecretStore,
	inspector port.MediaInspector,
	workflowService *workflow.Service,
) *mediaSetup {
	edgeProvider := edgetts.NewSynthesizer(edgetts.Options{})
	openAIProvider := openaitts.NewProvider(openaitts.Options{
		Secrets: secretStore,
	})
	svc := media.New(media.Options{
		Layout:         layout,
		Workflow:       workflowService,
		Artifacts:      persistence.NewArtifactStoreProvider(layout),
		MediaArtifacts: persistence.NewMediaArtifactStoreProvider(layout),
		Secrets:        secretStore,
		TTSProviders: map[string]port.TTSProvider{
			valueobject.TTSProviderEdge:   edgeProvider,
			valueobject.TTSProviderOpenAI: openAIProvider,
		},
		Inspector: inspector,
		Logf: func(format string, args ...any) {
			logger.Info("media", zap.String("detail", fmt.Sprintf(format, args...)))
		},
	})
	return &mediaSetup{
		handler: handler.NewMediaService(svc),
		service: svc,
	}
}
