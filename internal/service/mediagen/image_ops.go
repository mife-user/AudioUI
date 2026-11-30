package mediagen

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type ImportLocalImageInput struct {
	ProjectID  string
	NodeID     string
	SourcePath string
}

type ExtractVideoFrameInput struct {
	ProjectID   string
	ImageNodeID string
	ExtractMode valueobject.FrameExtractMode
	AtMs        int64
	Format      valueobject.FrameImageFormat
}

type ChainTailFrameInput struct {
	ProjectID          string
	VideoNodeID        string
	SourceVideoVersion int
	ExtractMode        valueobject.FrameExtractMode
	AtMs               int64
	Format             valueobject.FrameImageFormat
	ImageTitle         string
	CreateNextVideoGen bool
	NextVideoTitle     string
	NextVideoParams    entity.NodeParams
}

// ImportLocalImage validates an external local image file, probes its dimensions via
// FFmpeg inside the project cache, ingests it into MediaArtifactStore, and commits
// an immutable image_asset@1 version to the target image node.
func (s *Service) ImportLocalImage(ctx context.Context, input ImportLocalImageInput) (entity.Project, entity.AssetVersion, error) {
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if s.opts.Workflow == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil || s.opts.Inspector == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("mediagen dependencies unavailable")
	}

	absSource, ext, fileSize, err := s.validateImportImagePath(input.SourcePath)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	_, snapshot, err := s.opts.Workflow.BeginMultimodalTask(ctx, taskID, input.NodeID, nil, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), taskID)
		}
	}()
	if snapshot.TargetType != valueobject.NodeTypeImage {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: node %s (%s) is not image", port.ErrNodeKindMismatch, input.NodeID, snapshot.TargetType)
	}

	cacheRoot := filepath.Join(s.opts.Layout.DataDir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	tempDir, err := os.MkdirTemp(cacheRoot, ".import-"+taskID+"-")
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	defer os.RemoveAll(tempDir)

	stagedPath := filepath.Join(tempDir, "import."+ext)
	if err := copyFileBounded(absSource, stagedPath, valueobject.MaxImportImageBytes); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	streamInfo, err := s.opts.Inspector.Probe(ctx, stagedPath)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if streamInfo.Video == nil || streamInfo.Video.Width <= 0 || streamInfo.Video.Height <= 0 {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: imported file is not a valid image", port.ErrMediaProbeFailed)
	}

	mediaStore, err := s.opts.MediaArtifacts.ForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	f, err := os.Open(stagedPath)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	mediaArt, putErr := mediaStore.Put(ctx, f, entity.MediaArtifactMeta{
		MediaKind:    valueobject.MediaKindImage,
		Extension:    ext,
		MIMEType:     valueobject.DefaultMediaMIMEType(ext),
		SizeBytes:    fileSize,
		NodeID:       input.NodeID,
		CreatedAt:    nowUTC(),
		SourceTaskID: taskID,
	})
	_ = f.Close()
	if putErr != nil {
		return entity.Project{}, entity.AssetVersion{}, putErr
	}

	frameFmt := valueobject.FrameImageFormat(ext).Normalize()
	if !frameFmt.Valid() {
		frameFmt = valueobject.FrameImageFormat(ext)
	}
	manifest := valueobject.ImageAssetManifest{
		SchemaVersion:    1,
		Kind:             valueobject.OutputKindImageAsset,
		MediaArtifactID:  mediaArt.ID,
		SourceMode:       valueobject.ImageSourceLocalImport,
		Format:           frameFmt,
		MIMEType:         mediaArt.MIMEType,
		Width:            streamInfo.Video.Width,
		Height:           streamInfo.Video.Height,
		SizeBytes:        mediaArt.SizeBytes,
		OriginalFilename: filepath.Base(absSource),
		CreatedAt:        nowUTC(),
	}
	manifestArt, err := persistImageManifest(ctx, artifactStore, input.NodeID, manifest)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	imgParams := entity.ImageNodeParams{
		Mode:   valueobject.ImageSourceLocalImport,
		Format: frameFmt,
	}
	project, version, err := s.opts.Workflow.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          input.ProjectID,
		NodeID:             input.NodeID,
		TaskID:             taskID,
		ManifestArtifactID: manifestArt.ID,
		UpdateImageParams:  &imgParams,
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	releaseOnErr = false
	return project, version, nil
}

// ExtractVideoFrame extracts a single frame from the upstream video_gen version
// bound to an image node and commits a new immutable image_asset@1 version.
func (s *Service) ExtractVideoFrame(ctx context.Context, input ExtractVideoFrameInput) (entity.Project, entity.AssetVersion, error) {
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if s.opts.Workflow == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil || s.opts.Inspector == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("mediagen dependencies unavailable")
	}

	mode := input.ExtractMode
	if mode == "" {
		mode = valueobject.FrameExtractLast
	}
	if !mode.Valid() {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: invalid extractMode %q", port.ErrInvalidInput, input.ExtractMode)
	}
	if mode == valueobject.FrameExtractAtMs && input.AtMs < 0 {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: atMs must be non-negative", port.ErrInvalidInput)
	}
	format := input.Format.Normalize()
	if !format.Valid() {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: unsupported format %q", port.ErrInvalidInput, input.Format)
	}

	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	_, snapshot, err := s.opts.Workflow.BeginMultimodalTask(ctx, taskID, input.ImageNodeID, nil, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), taskID)
		}
	}()
	if snapshot.TargetType != valueobject.NodeTypeImage {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: node %s (%s) is not image", port.ErrNodeKindMismatch, input.ImageNodeID, snapshot.TargetType)
	}
	if len(snapshot.Bindings) != 1 || snapshot.Bindings[0].SourceType != valueobject.NodeTypeVideoGen ||
		snapshot.Bindings[0].ArtifactID == "" || snapshot.Bindings[0].SourceVersion < 1 {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: image extract_frame requires exactly one version-bound video_gen input", entity.ErrSlotInputInvalid)
	}
	binding := snapshot.Bindings[0]

	manifestArt, imgParams, err := s.extractFrameToCAS(
		ctx,
		input.ProjectID,
		input.ImageNodeID,
		binding.SourceNodeID,
		binding.SourceVersion,
		binding.ArtifactID,
		taskID,
		mode,
		input.AtMs,
		format,
	)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	project, version, err := s.opts.Workflow.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          input.ProjectID,
		NodeID:             input.ImageNodeID,
		TaskID:             taskID,
		ManifestArtifactID: manifestArt.ID,
		UpdateImageParams:  &imgParams,
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	releaseOnErr = false
	return project, version, nil
}

// ChainTailFrameToVideoGen extracts a frame from a video_gen node's version, writes
// the image CAS and manifest, and atomically creates the image node and optional
// next video_gen node connected via first_frame.
func (s *Service) ChainTailFrameToVideoGen(ctx context.Context, input ChainTailFrameInput) (entity.ChainTailFrameResult, error) {
	if err := ctx.Err(); err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	if s.opts.Workflow == nil || s.opts.Projects == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil || s.opts.Inspector == nil {
		return entity.ChainTailFrameResult{}, fmt.Errorf("mediagen dependencies unavailable")
	}

	mode := input.ExtractMode
	if mode == "" {
		mode = valueobject.FrameExtractLast
	}
	if !mode.Valid() {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: invalid extractMode %q", port.ErrInvalidInput, input.ExtractMode)
	}
	if mode == valueobject.FrameExtractAtMs && input.AtMs < 0 {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: atMs must be non-negative", port.ErrInvalidInput)
	}
	format := input.Format.Normalize()
	if !format.Valid() {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: unsupported format %q", port.ErrInvalidInput, input.Format)
	}

	project, err := s.opts.Projects.Current(ctx)
	if err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	if project.ID != input.ProjectID {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: expected %s, active %s", port.ErrProjectChanged, input.ProjectID, project.ID)
	}
	var videoNode *entity.Node
	for i := range project.Nodes {
		if project.Nodes[i].ID == input.VideoNodeID {
			videoNode = &project.Nodes[i]
			break
		}
	}
	if videoNode == nil {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: %s", port.ErrNodeNotFound, input.VideoNodeID)
	}
	if videoNode.Type != valueobject.NodeTypeVideoGen {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: node %s (%s) is not video_gen", port.ErrNodeKindMismatch, videoNode.ID, videoNode.Type)
	}
	if len(videoNode.AssetVersions) == 0 {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: %s has no generated video versions", port.ErrSourceVersionNotFound, videoNode.ID)
	}
	versionNum := input.SourceVideoVersion
	if versionNum == 0 {
		versionNum = videoNode.AssetVersions[len(videoNode.AssetVersions)-1].N
	}
	videoManifestID, ok := videoNode.OutputVersionArtifactID(versionNum)
	if !ok || videoManifestID == "" {
		return entity.ChainTailFrameResult{}, fmt.Errorf("%w: %s does not have v%d", port.ErrSourceVersionNotFound, videoNode.ID, versionNum)
	}

	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	imageNodeID, err := valueobject.NewID(valueobject.NodeIDPrefix)
	if err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	if err := s.opts.Workflow.AcquireRecoveredTaskLock(ctx, input.ProjectID, taskID, videoNode.ID, nil); err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), taskID)
		}
	}()

	manifestArt, imgParams, err := s.extractFrameToCAS(
		ctx,
		input.ProjectID,
		imageNodeID,
		videoNode.ID,
		versionNum,
		videoManifestID,
		taskID,
		mode,
		input.AtMs,
		format,
	)
	if err != nil {
		return entity.ChainTailFrameResult{}, err
	}

	savedProject, imgNode, nextVideoNode, err := s.opts.Workflow.CommitExtractedFrameChain(ctx, port.CommitFrameChainInput{
		ProjectID:          input.ProjectID,
		VideoNodeID:        videoNode.ID,
		ImageNodeID:        imageNodeID,
		SourceVideoVersion: versionNum,
		TaskID:             taskID,
		ManifestArtifactID: manifestArt.ID,
		ImageTitle:         input.ImageTitle,
		ImageParams:        imgParams,
		CreateNextVideoGen: input.CreateNextVideoGen,
		NextVideoTitle:     input.NextVideoTitle,
		NextVideoParams:    input.NextVideoParams,
	})
	if err != nil {
		return entity.ChainTailFrameResult{}, err
	}
	releaseOnErr = false
	return entity.ChainTailFrameResult{
		Project:       savedProject,
		ImageNode:     imgNode,
		NextVideoNode: nextVideoNode,
	}, nil
}

func (s *Service) extractFrameToCAS(
	ctx context.Context,
	projectID string,
	ownerNodeID string,
	sourceVideoNodeID string,
	sourceVideoVersion int,
	videoManifestID string,
	taskID string,
	mode valueobject.FrameExtractMode,
	atMs int64,
	format valueobject.FrameImageFormat,
) (entity.Artifact, entity.ImageNodeParams, error) {
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, projectID)
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	mediaStore, err := s.opts.MediaArtifacts.ForProject(ctx, projectID)
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}

	_, rawManifest, err := artifactStore.Get(ctx, videoManifestID)
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindVideoAsset, rawManifest); err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	var videoManifest valueobject.VideoAssetManifest
	if err := json.Unmarshal(rawManifest, &videoManifest); err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	_, videoBlobPath, err := mediaStore.ResolveBlobPath(ctx, videoManifest.MediaArtifactID)
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}

	cacheRoot := filepath.Join(s.opts.Layout.DataDir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	tempDir, err := os.MkdirTemp(cacheRoot, ".extract-"+taskID+"-")
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	defer os.RemoveAll(tempDir)

	outPath := filepath.Join(tempDir, "frame."+string(format))
	extractRes, err := s.opts.Inspector.ExtractFrame(ctx, port.FrameExtractRequest{
		InputPath:  videoBlobPath,
		OutputPath: outPath,
		Mode:       mode,
		AtMs:       atMs,
		Format:     format,
	})
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}

	f, err := os.Open(extractRes.OutputPath)
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	mediaArt, putErr := mediaStore.Put(ctx, f, entity.MediaArtifactMeta{
		MediaKind:    valueobject.MediaKindImage,
		Extension:    string(format),
		MIMEType:     valueobject.DefaultMediaMIMEType(string(format)),
		SizeBytes:    extractRes.SizeBytes,
		NodeID:       ownerNodeID,
		CreatedAt:    nowUTC(),
		SourceTaskID: taskID,
	})
	_ = f.Close()
	if putErr != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, putErr
	}

	imgManifest := valueobject.ImageAssetManifest{
		SchemaVersion:      1,
		Kind:               valueobject.OutputKindImageAsset,
		MediaArtifactID:    mediaArt.ID,
		SourceMode:         valueobject.ImageSourceExtractFrame,
		Format:             format,
		MIMEType:           mediaArt.MIMEType,
		Width:              extractRes.Width,
		Height:             extractRes.Height,
		SizeBytes:          mediaArt.SizeBytes,
		SourceNodeID:       sourceVideoNodeID,
		SourceVideoVersion: sourceVideoVersion,
		SourceVideoAssetID: videoManifest.MediaArtifactID,
		ExtractMode:        mode,
		ExtractAtMs:        atMs,
		CreatedAt:          nowUTC(),
	}
	manifestArt, err := persistImageManifest(ctx, artifactStore, ownerNodeID, imgManifest)
	if err != nil {
		return entity.Artifact{}, entity.ImageNodeParams{}, err
	}
	return manifestArt, entity.ImageNodeParams{
		Mode:        valueobject.ImageSourceExtractFrame,
		ExtractMode: mode,
		AtMs:        atMs,
		Format:      format,
	}, nil
}

func persistImageManifest(
	ctx context.Context,
	store port.ArtifactStore,
	nodeID string,
	manifest valueobject.ImageAssetManifest,
) (entity.Artifact, error) {
	raw, err := json.Marshal(manifest)
	if err != nil {
		return entity.Artifact{}, err
	}
	canonical, err := valueobject.CanonicalJSON(raw)
	if err != nil {
		return entity.Artifact{}, err
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindImageAsset, canonical); err != nil {
		return entity.Artifact{}, err
	}
	return store.Put(ctx, canonical, entity.ArtifactMeta{
		Kind:      valueobject.OutputKindImageAsset,
		NodeID:    nodeID,
		CreatedAt: nowUTC(),
	})
}

func (s *Service) validateImportImagePath(raw string) (string, string, int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", 0, fmt.Errorf("%w: image sourcePath is empty", port.ErrInvalidInput)
	}
	if strings.HasPrefix(trimmed, `\`) || strings.HasPrefix(trimmed, "//") || (runtime.GOOS == "windows" && strings.HasPrefix(trimmed, "/")) {
		return "", "", 0, fmt.Errorf("%w: UNC and root-relative paths are forbidden", port.ErrInvalidInput)
	}
	if strings.Contains(trimmed, "://") {
		return "", "", 0, fmt.Errorf("%w: URI paths are forbidden", port.ErrInvalidInput)
	}
	for _, r := range trimmed {
		if r < 0x20 {
			return "", "", 0, fmt.Errorf("%w: path contains control characters", port.ErrInvalidInput)
		}
	}
	for _, seg := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", "", 0, fmt.Errorf("%w: path traversal is forbidden", port.ErrInvalidInput)
		}
	}
	if colon := strings.IndexByte(trimmed, ':'); colon >= 0 {
		validDrive := colon == 1 && len(trimmed) >= 3 && (trimmed[2] == '\\' || trimmed[2] == '/') && strings.IndexByte(trimmed[2:], ':') < 0
		if !validDrive {
			return "", "", 0, fmt.Errorf("%w: invalid drive or ADS path", port.ErrInvalidInput)
		}
	}

	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", port.ErrInvalidInput, err)
	}
	if s.isProtectedImportPath(abs) {
		return "", "", 0, fmt.Errorf("%w: protected application path is forbidden", port.ErrInvalidInput)
	}

	ext, err := valueobject.ValidateMediaKindExtension(valueobject.MediaKindImage, filepath.Ext(abs))
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", port.ErrInvalidInput, err)
	}
	if ext == "bmp" {
		return "", "", 0, fmt.Errorf("%w: bmp import is not supported; use png/jpg/webp", port.ErrInvalidInput)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", port.ErrInvalidInput, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", 0, fmt.Errorf("%w: symlink image sources are forbidden", port.ErrInvalidInput)
	}
	if !info.Mode().IsRegular() {
		return "", "", 0, fmt.Errorf("%w: image source must be a regular file", port.ErrInvalidInput)
	}
	if info.Size() <= 0 || info.Size() > valueobject.MaxImportImageBytes {
		return "", "", 0, fmt.Errorf("%w: image size %d out of allowed bounds", port.ErrInvalidInput, info.Size())
	}
	resolved, evalErr := filepath.EvalSymlinks(abs)
	if evalErr != nil {
		return "", "", 0, fmt.Errorf("%w: resolve image path: %v", port.ErrInvalidInput, evalErr)
	}
	if s.isProtectedImportPath(resolved) {
		return "", "", 0, fmt.Errorf("%w: protected application path is forbidden", port.ErrInvalidInput)
	}
	return resolved, ext, info.Size(), nil
}

func (s *Service) isProtectedImportPath(abs string) bool {
	cleanedAbs := filepath.Clean(abs)
	if s.opts.Layout.ToolsDir != "" {
		if isWithinDir(s.opts.Layout.ToolsDir, cleanedAbs) {
			return true
		}
		if resolvedTools, err := filepath.EvalSymlinks(s.opts.Layout.ToolsDir); err == nil && isWithinDir(resolvedTools, cleanedAbs) {
			return true
		}
	}
	if s.opts.Layout.SecretsFile != "" {
		if strings.EqualFold(filepath.Clean(s.opts.Layout.SecretsFile), cleanedAbs) {
			return true
		}
		if resolvedSecretsDir, err := filepath.EvalSymlinks(filepath.Dir(s.opts.Layout.SecretsFile)); err == nil {
			resolvedSecrets := filepath.Join(resolvedSecretsDir, filepath.Base(s.opts.Layout.SecretsFile))
			if strings.EqualFold(filepath.Clean(resolvedSecrets), cleanedAbs) {
				return true
			}
		}
	}
	base := strings.ToLower(filepath.Base(cleanedAbs))
	return base == "secrets" || strings.HasPrefix(base, "secrets.")
}

func isWithinDir(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func copyFileBounded(src, dst string, maxBytes int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = out.Close()
	}()
	n, err := io.Copy(out, io.LimitReader(in, maxBytes+1))
	if err != nil {
		return err
	}
	if n == 0 || n > maxBytes {
		return fmt.Errorf("%w: image size out of bounds", port.ErrInvalidInput)
	}
	return out.Sync()
}
