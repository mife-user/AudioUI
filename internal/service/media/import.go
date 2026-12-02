package media

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type ImportLocalAudioInput struct {
	ProjectID    string
	NodeID       string
	SourcePath   string
	SubtitlePath string
}

// ImportLocalAudio validates an external local audio file (and optional .srt file),
// probes its audio stream via FFmpeg inside the project cache, ingests audio + timing@1
// + .srt + audio_bundle@1 into CAS, and commits a new immutable version to the audio node.
func (s *Service) ImportLocalAudio(ctx context.Context, input ImportLocalAudioInput) (entity.Project, entity.AssetVersion, error) {
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if s.opts.Workflow == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil || s.opts.Inspector == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("media service dependencies unavailable")
	}
	projectID := strings.TrimSpace(input.ProjectID)
	nodeID := strings.TrimSpace(input.NodeID)
	if projectID == "" || nodeID == "" {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: projectId and nodeId are required", port.ErrInvalidInput)
	}
	if err := valueobject.ValidateID(projectID); err != nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: projectId: %v", port.ErrInvalidInput, err)
	}
	if err := valueobject.ValidateID(nodeID); err != nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: nodeId: %v", port.ErrInvalidInput, err)
	}
	input.ProjectID = projectID
	input.NodeID = nodeID

	if s.appCtx != nil {
		if err := s.appCtx.Err(); err != nil {
			return entity.Project{}, entity.AssetVersion{}, err
		}
	}
	s.wg.Add(1)
	defer s.wg.Done()
	taskCtx, cancelTask := s.bindTaskContext(ctx)
	defer cancelTask()
	ctx = taskCtx

	absSource, ext, fileSize, err := s.validateImportMediaPath(input.SourcePath, valueobject.MediaKindAudio, valueobject.MaxImportAudioBytes)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	var rawSRT string
	if strings.TrimSpace(input.SubtitlePath) != "" {
		absSub, _, _, subErr := s.validateImportMediaPath(input.SubtitlePath, valueobject.MediaKindSubtitle, valueobject.MaxImportSubtitleBytes)
		if subErr != nil {
			return entity.Project{}, entity.AssetVersion{}, subErr
		}
		subBytes, readErr := readFileBounded(absSub, valueobject.MaxImportSubtitleBytes)
		if readErr != nil {
			return entity.Project{}, entity.AssetVersion{}, readErr
		}
		if !utf8.Valid(subBytes) {
			return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: subtitle file must be valid UTF-8", valueobject.ErrSubtitleInvalid)
		}
		rawSRT = string(subBytes)
		if _, parseErr := valueobject.ParseSRT(rawSRT, 0); parseErr != nil {
			return entity.Project{}, entity.AssetVersion{}, parseErr
		}
	}

	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	_, snapshot, err := s.opts.Workflow.BeginMultimodalTask(ctx, taskID, input.NodeID, nil, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	s.activeTasks.Add(1)
	defer s.activeTasks.Add(-1)

	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), taskID)
		}
	}()
	if snapshot.TargetType != valueobject.NodeTypeAudio {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: node %s (%s) is not audio", port.ErrNodeKindMismatch, input.NodeID, snapshot.TargetType)
	}

	cacheRoot := filepath.Join(s.opts.Layout.DataDir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	tempDir, err := os.MkdirTemp(cacheRoot, ".audio-import-"+taskID+"-")
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	defer os.RemoveAll(tempDir)

	stagedPath := filepath.Join(tempDir, "import."+ext)
	if err := copyFileBounded(absSource, stagedPath, valueobject.MaxImportAudioBytes); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	streamInfo, err := s.opts.Inspector.Probe(ctx, stagedPath)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if streamInfo.Audio == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: imported file has no valid audio stream", port.ErrMediaProbeFailed)
	}
	durationMs := effectiveAudioDurationMs(streamInfo)
	if durationMs <= 0 {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: imported audio duration is zero", port.ErrMediaProbeFailed)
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
	audioArt, putErr := mediaStore.Put(ctx, f, entity.MediaArtifactMeta{
		MediaKind:    valueobject.MediaKindAudio,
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

	target := snapshot.InputNodes[len(snapshot.InputNodes)-1]
	lang := ""
	alignMode := valueobject.AudioAlignAuto
	if target.Params.Audio != nil {
		lang = strings.TrimSpace(target.Params.Audio.Language)
		if target.Params.Audio.AlignMode != "" {
			alignMode = target.Params.Audio.AlignMode
		}
	}

	var timingManifest valueobject.TimingManifest
	var transcriptText string

	if rawSRT != "" {
		segments, err := valueobject.ParseSRT(rawSRT, durationMs)
		if err != nil {
			return entity.Project{}, entity.AssetVersion{}, err
		}
		lines := make([]string, len(segments))
		for i, seg := range segments {
			lines[i] = seg.Text
		}
		transcriptText = strings.Join(lines, "\n")
		timingManifest = valueobject.TimingManifest{
			SchemaVersion:   1,
			Kind:            valueobject.OutputKindTiming,
			AudioArtifactID: audioArt.ID,
			DurationMs:      durationMs,
			Granularity:     valueobject.TimingGranularitySegment,
			AlignSource:     valueobject.TimingAlignSRTImport,
			Language:        lang,
			Segments:        segments,
			CreatedAt:       nowUTC(),
		}
	} else if alignMode == valueobject.AudioAlignSRTOnly {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: subtitlePath is required when alignMode is srt_only", valueobject.ErrSubtitleInvalid)
	} else if alignMode == valueobject.AudioAlignNone {
		timingManifest = valueobject.TimingManifest{
			SchemaVersion:   1,
			Kind:            valueobject.OutputKindTiming,
			AudioArtifactID: audioArt.ID,
			DurationMs:      durationMs,
			Granularity:     valueobject.TimingGranularityDurationOnly,
			AlignSource:     valueobject.TimingAlignEstimatedProportional,
			Language:        lang,
			Segments:        []valueobject.TimingSegment{},
			CreatedAt:       nowUTC(),
		}
	} else {
		narration, _, err := collectAudioNarrationText(ctx, artifactStore, snapshot, target)
		if err != nil {
			return entity.Project{}, entity.AssetVersion{}, err
		}
		transcriptText = narration
		segments := valueobject.BuildProportionalSegments(narration, durationMs)
		gran := valueobject.TimingGranularitySegment
		if len(segments) == 0 {
			gran = valueobject.TimingGranularityDurationOnly
			segments = []valueobject.TimingSegment{}
		}
		timingManifest = valueobject.TimingManifest{
			SchemaVersion:   1,
			Kind:            valueobject.OutputKindTiming,
			AudioArtifactID: audioArt.ID,
			DurationMs:      durationMs,
			Granularity:     gran,
			AlignSource:     valueobject.TimingAlignEstimatedProportional,
			Language:        lang,
			Segments:        segments,
			CreatedAt:       nowUTC(),
		}
	}

	timingArt, err := persistTimingArtifact(ctx, artifactStore, input.NodeID, timingManifest)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	srtContent := valueobject.FormatSRT(timingManifest.Segments, durationMs, filepath.Base(absSource))
	srtArt, err := persistSRTArtifact(ctx, mediaStore, input.NodeID, taskID, srtContent)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	audioFmt := valueobject.AudioOutputFormat(ext).Normalize()
	bundle := valueobject.AudioBundleManifest{
		SchemaVersion:    1,
		Kind:             valueobject.OutputKindAudioBundle,
		MediaArtifactID:  audioArt.ID,
		TimingArtifactID: timingArt.ID,
		SRTArtifactID:    srtArt.ID,
		SourceMode:       valueobject.AudioSourceLocalImport,
		Text:             transcriptText,
		OriginalFilename: filepath.Base(absSource),
		Format:           audioFmt,
		MIMEType:         audioArt.MIMEType,
		DurationMs:       durationMs,
		SizeBytes:        audioArt.SizeBytes,
		Stream:           streamInfo,
		CreatedAt:        nowUTC(),
	}
	bundleArt, err := persistAudioBundleManifest(ctx, artifactStore, input.NodeID, bundle)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	updatedParams := entity.AudioNodeParams{}
	if target.Params.Audio != nil {
		updatedParams = *target.Params.Audio
	}
	updatedParams.Mode = valueobject.AudioSourceLocalImport

	project, version, err := s.opts.Workflow.CommitNodeAssetVersion(ctx, port.CommitAssetVersionInput{
		ProjectID:          input.ProjectID,
		NodeID:             input.NodeID,
		TaskID:             taskID,
		ManifestArtifactID: bundleArt.ID,
		UpdateAudioParams:  &updatedParams,
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	releaseOnErr = false
	return project, version, nil
}

func (s *Service) validateImportMediaPath(raw string, kind valueobject.MediaKind, maxBytes int64) (string, string, int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", 0, fmt.Errorf("%w: %s sourcePath is empty", port.ErrInvalidInput, kind)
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

	ext, err := valueobject.ValidateMediaKindExtension(kind, filepath.Ext(abs))
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", port.ErrInvalidInput, err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", port.ErrInvalidInput, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", 0, fmt.Errorf("%w: symlink media sources are forbidden", port.ErrInvalidInput)
	}
	if !info.Mode().IsRegular() {
		return "", "", 0, fmt.Errorf("%w: media source must be a regular file", port.ErrInvalidInput)
	}
	if info.Size() <= 0 || info.Size() > maxBytes {
		return "", "", 0, fmt.Errorf("%w: %s size %d out of allowed bounds", port.ErrInvalidInput, kind, info.Size())
	}
	resolved, evalErr := filepath.EvalSymlinks(abs)
	if evalErr != nil {
		return "", "", 0, fmt.Errorf("%w: resolve media path: %v", port.ErrInvalidInput, evalErr)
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
		return fmt.Errorf("%w: audio size out of bounds", port.ErrInvalidInput)
	}
	return out.Sync()
}

func readFileBounded(src string, maxBytes int64) ([]byte, error) {
	in, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: subtitle size out of bounds", port.ErrInvalidInput)
	}
	return data, nil
}
