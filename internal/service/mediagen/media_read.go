package mediagen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	MediaAssetPrimary    = "primary"
	MediaAssetFirstThumb = "first_thumb"
	MediaAssetLastThumb  = "last_thumb"
	MediaAssetSRT        = "srt"
)

// ResolveNodeVersionMedia verifies project/node/version ownership and manifest integrity
// before resolving the local CAS media artifact and its blob file path.
func (s *Service) ResolveNodeVersionMedia(
	ctx context.Context,
	projectID string,
	nodeID string,
	version int,
	assetTarget string,
	expectedManifestID string,
) (entity.MediaArtifact, string, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaArtifact{}, "", err
	}
	if s == nil || s.opts.Workflow == nil || s.opts.MediaArtifacts == nil {
		return entity.MediaArtifact{}, "", fmt.Errorf("mediagen dependencies unavailable")
	}

	projectID = strings.TrimSpace(projectID)
	nodeID = strings.TrimSpace(nodeID)
	if projectID == "" || nodeID == "" || version < 1 {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: projectId, nodeId and positive version are required", port.ErrInvalidInput)
	}
	if err := valueobject.ValidateID(projectID); err != nil {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: projectId: %v", port.ErrInvalidInput, err)
	}
	if err := valueobject.ValidateID(nodeID); err != nil {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: nodeId: %v", port.ErrInvalidInput, err)
	}

	target := strings.TrimSpace(assetTarget)
	if target == "" {
		target = MediaAssetPrimary
	}
	switch target {
	case MediaAssetPrimary, MediaAssetFirstThumb, MediaAssetLastThumb, MediaAssetSRT:
	default:
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: invalid media asset target %q", port.ErrInvalidInput, assetTarget)
	}

	detail, err := s.opts.Workflow.GetNodeAssetVersion(ctx, nodeID, version, projectID)
	if err != nil {
		return entity.MediaArtifact{}, "", err
	}
	if trimmedExpected := strings.TrimSpace(expectedManifestID); trimmedExpected != "" && trimmedExpected != detail.Version.ArtifactID {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: manifest artifact mismatch", port.ErrInvalidInput)
	}

	mediaArtifactID, err := resolveManifestMediaID(detail, target)
	if err != nil {
		return entity.MediaArtifact{}, "", err
	}
	mediaStore, err := s.opts.MediaArtifacts.ForProject(ctx, projectID)
	if err != nil {
		return entity.MediaArtifact{}, "", err
	}
	return mediaStore.ResolveBlobPath(ctx, mediaArtifactID)
}

func resolveManifestMediaID(detail entity.AssetVersionDetail, target string) (string, error) {
	switch detail.Kind {
	case valueobject.OutputKindImageAsset:
		if target != MediaAssetPrimary {
			return "", fmt.Errorf("%w: image_asset does not expose %q", port.ErrInvalidInput, target)
		}
		var manifest valueobject.ImageAssetManifest
		if err := json.Unmarshal([]byte(detail.Payload), &manifest); err != nil {
			return "", fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
		}
		if strings.TrimSpace(manifest.MediaArtifactID) == "" {
			return "", fmt.Errorf("%w: missing image mediaArtifactId", port.ErrArtifactNotFound)
		}
		return manifest.MediaArtifactID, nil
	case valueobject.OutputKindVideoAsset:
		var manifest valueobject.VideoAssetManifest
		if err := json.Unmarshal([]byte(detail.Payload), &manifest); err != nil {
			return "", fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
		}
		var mediaID string
		switch target {
		case MediaAssetPrimary:
			mediaID = manifest.MediaArtifactID
		case MediaAssetFirstThumb:
			mediaID = manifest.FirstFrameThumbArtifactID
		case MediaAssetLastThumb:
			mediaID = manifest.LastFrameThumbArtifactID
		}
		if strings.TrimSpace(mediaID) == "" {
			return "", fmt.Errorf("%w: thumbnail %s unavailable", port.ErrArtifactNotFound, target)
		}
		return mediaID, nil
	case valueobject.OutputKindAudioBundle:
		var manifest valueobject.AudioBundleManifest
		if err := json.Unmarshal([]byte(detail.Payload), &manifest); err != nil {
			return "", fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
		}
		var mediaID string
		switch target {
		case MediaAssetPrimary:
			mediaID = manifest.MediaArtifactID
		case MediaAssetSRT:
			mediaID = manifest.SRTArtifactID
		default:
			return "", fmt.Errorf("%w: audio_bundle does not expose %q", port.ErrInvalidInput, target)
		}
		if strings.TrimSpace(mediaID) == "" {
			return "", fmt.Errorf("%w: audio asset %s unavailable", port.ErrArtifactNotFound, target)
		}
		return mediaID, nil
	default:
		return "", fmt.Errorf("%w: node kind %q has no readable media asset", port.ErrInvalidInput, detail.Kind)
	}
}
