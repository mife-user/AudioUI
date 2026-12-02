package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type RealignAudioInput struct {
	ProjectID     string
	NodeID        string
	SourceVersion int
}

type alignmentInput struct {
	AudioArtifactID string
	AudioPath       string
	DurationMs      int64
	AlignMode       valueobject.AudioAlignMode
	ExtractBeat     bool
	Language        string
	NarrationText   string
	RawSRT          string
	ASRModel        string
	ASRBaseURL      string
}

func (s *Service) resolveTimingWithAlignment(
	ctx context.Context,
	in alignmentInput,
) (valueobject.TimingManifest, string, error) {
	durationMs := in.DurationMs
	if durationMs <= 0 {
		durationMs = 1
	}
	mode := in.AlignMode
	if mode == "" {
		mode = valueobject.AudioAlignAuto
	}
	lang := strings.TrimSpace(in.Language)
	narration := strings.TrimSpace(in.NarrationText)
	rawSRT := strings.TrimSpace(in.RawSRT)

	var (
		segments       []valueobject.TimingSegment
		granularity    valueobject.TimingGranularity
		alignSource    valueobject.TimingAlignSource
		transcriptText = narration
		beats          []valueobject.TimingBeat
		beatsComputed  bool
	)

	switch mode {
	case valueobject.AudioAlignSRTOnly:
		if rawSRT == "" {
			return valueobject.TimingManifest{}, "", fmt.Errorf("%w: srt_only mode requires an imported .srt subtitle file", valueobject.ErrSubtitleInvalid)
		}
		parsed, err := valueobject.ParseSRT(rawSRT, durationMs)
		if err != nil {
			return valueobject.TimingManifest{}, "", err
		}
		segments = parsed
		granularity = valueobject.TimingGranularitySegment
		alignSource = valueobject.TimingAlignSRTImport
		transcriptText = joinSegmentTexts(segments)

	case valueobject.AudioAlignWhisperCLI:
		if s.opts.WhisperAligner == nil || !s.opts.WhisperAligner.Available(ctx) {
			return valueobject.TimingManifest{}, "", fmt.Errorf("%w: local whisper CLI is not installed under tools/whisper", port.ErrWhisperUnavailable)
		}
		res, err := s.opts.WhisperAligner.Align(ctx, port.AudioAlignmentRequest{
			AudioPath:  in.AudioPath,
			DurationMs: durationMs,
			Language:   lang,
			PromptText: narration,
		})
		if err != nil {
			return valueobject.TimingManifest{}, "", err
		}
		segments = res.Segments
		granularity = res.Granularity
		alignSource = valueobject.TimingAlignWhisperCLI
		if res.Language != "" {
			lang = res.Language
		}
		if len(segments) > 0 {
			transcriptText = joinSegmentTexts(segments)
		}

	case valueobject.AudioAlignCloudASR:
		if s.opts.CloudAligner == nil {
			return valueobject.TimingManifest{}, "", fmt.Errorf("%w: cloud ASR aligner unavailable", port.ErrAudioAlignFailed)
		}
		res, err := s.opts.CloudAligner.Align(ctx, port.AudioAlignmentRequest{
			AudioPath:  in.AudioPath,
			DurationMs: durationMs,
			Language:   lang,
			PromptText: narration,
			Model:      strings.TrimSpace(in.ASRModel),
			BaseURL:    strings.TrimSpace(in.ASRBaseURL),
		})
		if err != nil {
			return valueobject.TimingManifest{}, "", err
		}
		segments = res.Segments
		granularity = res.Granularity
		alignSource = valueobject.TimingAlignCloudASR
		if res.Language != "" {
			lang = res.Language
		}
		if len(segments) > 0 {
			transcriptText = joinSegmentTexts(segments)
		}

	case valueobject.AudioAlignNone:
		segments = []valueobject.TimingSegment{}
		granularity = valueobject.TimingGranularityDurationOnly
		alignSource = valueobject.TimingAlignEstimatedProportional
		transcriptText = ""

	case valueobject.AudioAlignAuto:
		switch {
		case rawSRT != "":
			parsed, err := valueobject.ParseSRT(rawSRT, durationMs)
			if err != nil {
				return valueobject.TimingManifest{}, "", err
			}
			segments = parsed
			granularity = valueobject.TimingGranularitySegment
			alignSource = valueobject.TimingAlignSRTImport
			transcriptText = joinSegmentTexts(segments)

		case s.opts.WhisperAligner != nil && s.opts.WhisperAligner.Available(ctx):
			res, err := s.opts.WhisperAligner.Align(ctx, port.AudioAlignmentRequest{
				AudioPath:  in.AudioPath,
				DurationMs: durationMs,
				Language:   lang,
				PromptText: narration,
			})
			if err == nil && len(res.Segments) > 0 {
				segments = res.Segments
				granularity = res.Granularity
				alignSource = valueobject.TimingAlignWhisperCLI
				if res.Language != "" {
					lang = res.Language
				}
				transcriptText = joinSegmentTexts(segments)
			} else {
				if err != nil {
					s.opts.Logf("whisper_cli auto fallback: %v", err)
				}
				segments, granularity, alignSource, beats, beatsComputed = s.runSilenceFallback(ctx, in.AudioPath, durationMs, narration, in.ExtractBeat)
			}

		default:
			segments, granularity, alignSource, beats, beatsComputed = s.runSilenceFallback(ctx, in.AudioPath, durationMs, narration, in.ExtractBeat)
		}

	default:
		return valueobject.TimingManifest{}, "", fmt.Errorf("%w: unsupported alignMode %q", valueobject.ErrAudioParamInvalid, mode)
	}

	if in.ExtractBeat && !beatsComputed && s.opts.SignalAnalyzer != nil && strings.TrimSpace(in.AudioPath) != "" {
		analysis, err := s.opts.SignalAnalyzer.Analyze(ctx, in.AudioPath, durationMs, "", false, true)
		if err != nil {
			s.opts.Logf("extract beats skipped: %v", err)
		} else {
			beats = analysis.Beats
		}
	}

	if segments == nil {
		segments = []valueobject.TimingSegment{}
	}
	if len(segments) == 0 {
		granularity = valueobject.TimingGranularityDurationOnly
	} else if granularity == "" || granularity == valueobject.TimingGranularityDurationOnly {
		granularity = valueobject.TimingGranularitySegment
	}

	manifest := valueobject.TimingManifest{
		SchemaVersion:   1,
		Kind:            valueobject.OutputKindTiming,
		AudioArtifactID: in.AudioArtifactID,
		DurationMs:      durationMs,
		Granularity:     granularity,
		AlignSource:     alignSource,
		Language:        lang,
		Segments:        segments,
		Beats:           beats,
		CreatedAt:       nowUTC(),
	}
	return manifest, transcriptText, nil
}

func (s *Service) runSilenceFallback(
	ctx context.Context,
	audioPath string,
	durationMs int64,
	narration string,
	wantBeats bool,
) ([]valueobject.TimingSegment, valueobject.TimingGranularity, valueobject.TimingAlignSource, []valueobject.TimingBeat, bool) {
	if s.opts.SignalAnalyzer != nil && strings.TrimSpace(audioPath) != "" {
		analysis, err := s.opts.SignalAnalyzer.Analyze(ctx, audioPath, durationMs, narration, true, wantBeats)
		if err == nil {
			if len(analysis.Segments) > 0 {
				return analysis.Segments, valueobject.TimingGranularitySegment, valueobject.TimingAlignSilenceSplit, analysis.Beats, wantBeats
			}
			segs, gran, src := fallbackEstimatedTiming(narration, durationMs)
			return segs, gran, src, analysis.Beats, wantBeats
		}
		s.opts.Logf("silence split fallback: %v", err)
	}
	segs, gran, src := fallbackEstimatedTiming(narration, durationMs)
	return segs, gran, src, nil, false
}

func fallbackEstimatedTiming(narration string, durationMs int64) ([]valueobject.TimingSegment, valueobject.TimingGranularity, valueobject.TimingAlignSource) {
	segments := valueobject.BuildProportionalSegments(narration, durationMs)
	if len(segments) == 0 {
		return []valueobject.TimingSegment{}, valueobject.TimingGranularityDurationOnly, valueobject.TimingAlignEstimatedProportional
	}
	return segments, valueobject.TimingGranularitySegment, valueobject.TimingAlignEstimatedProportional
}

func joinSegmentTexts(segments []valueobject.TimingSegment) string {
	lines := make([]string, 0, len(segments))
	for _, seg := range segments {
		if t := strings.TrimSpace(seg.Text); t != "" {
			lines = append(lines, t)
		}
	}
	return strings.Join(lines, "\n")
}

func resolveASRBaseURL(aud entity.AudioNodeParams) string {
	if u := strings.TrimSpace(aud.ASRBaseURL); u != "" {
		return u
	}
	if aud.Mode == valueobject.AudioSourceLocalImport || aud.Provider == valueobject.TTSProviderOpenAI {
		return strings.TrimSpace(aud.BaseURL)
	}
	return ""
}

// RealignAudio re-runs speech alignment and/or beat extraction on an existing
// immutable audio version, reusing its persisted CAS audio blob and committing
// a new AssetVersion without modifying historical versions or downstream edges.
func (s *Service) RealignAudio(ctx context.Context, input RealignAudioInput) (entity.Project, entity.AssetVersion, error) {
	taskCtx, cancelTask := s.bindTaskContext(ctx)
	defer cancelTask()
	if err := taskCtx.Err(); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if s.opts.Workflow == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("media service dependencies unavailable")
	}
	projectID := strings.TrimSpace(input.ProjectID)
	nodeID := strings.TrimSpace(input.NodeID)
	if projectID == "" || nodeID == "" {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: projectId and nodeId are required", port.ErrInvalidInput)
	}

	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	_, snapshot, err := s.opts.Workflow.BeginMultimodalTask(taskCtx, taskID, nodeID, nil, projectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	s.wg.Add(1)
	defer s.wg.Done()
	s.activeTasks.Add(1)
	defer s.activeTasks.Add(-1)

	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			_ = s.opts.Workflow.ReleaseTaskLock(context.Background(), taskID)
		}
	}()
	if snapshot.TargetType != valueobject.NodeTypeAudio {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: node %s (%s) is not audio", port.ErrNodeKindMismatch, nodeID, snapshot.TargetType)
	}

	target := snapshot.InputNodes[len(snapshot.InputNodes)-1]
	versionNum := input.SourceVersion
	if versionNum <= 0 {
		versionNum = len(target.AssetVersions)
	}
	if versionNum < 1 || versionNum > len(target.AssetVersions) {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: audio node %s has no version v%d", port.ErrInvalidInput, nodeID, versionNum)
	}

	detail, err := s.opts.Workflow.GetNodeAssetVersion(taskCtx, nodeID, versionNum, projectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if detail.Kind != valueobject.OutputKindAudioBundle {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: node %s version v%d is not audio_bundle", port.ErrNodeKindMismatch, nodeID, versionNum)
	}
	var prevBundle valueobject.AudioBundleManifest
	if err := json.Unmarshal([]byte(detail.Payload), &prevBundle); err != nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: %v", port.ErrScriptVersionCorrupt, err)
	}

	mediaStore, err := s.opts.MediaArtifacts.ForProject(taskCtx, projectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	artifactStore, err := s.opts.Artifacts.ForProject(taskCtx, projectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	audioArt, blobPath, err := mediaStore.ResolveBlobPath(taskCtx, prevBundle.MediaArtifactID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	cacheRoot := filepath.Join(s.opts.Layout.DataDir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	tempDir, err := os.MkdirTemp(cacheRoot, ".audio-realign-"+taskID+"-")
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	defer os.RemoveAll(tempDir)

	ext := strings.TrimPrefix(strings.ToLower(audioArt.Extension), ".")
	if ext == "" {
		ext = string(prevBundle.Format.Normalize())
	}
	stagedPath := filepath.Join(tempDir, "source."+ext)
	if err := copyFileBounded(blobPath, stagedPath, valueobject.MaxImportAudioBytes); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	aud := entity.AudioNodeParams{}
	if target.Params.Audio != nil {
		aud = *target.Params.Audio
	}
	narration, _, err := collectAudioNarrationText(taskCtx, artifactStore, snapshot, target)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if narration == "" {
		narration = strings.TrimSpace(prevBundle.Text)
	}

	timingManifest, transcriptText, err := s.resolveTimingWithAlignment(taskCtx, alignmentInput{
		AudioArtifactID: prevBundle.MediaArtifactID,
		AudioPath:       stagedPath,
		DurationMs:      prevBundle.DurationMs,
		AlignMode:       aud.AlignMode,
		ExtractBeat:     aud.ExtractBeat,
		Language:        aud.Language,
		NarrationText:   narration,
		ASRModel:        aud.ASRModel,
		ASRBaseURL:      resolveASRBaseURL(aud),
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	timingArt, err := persistTimingArtifact(taskCtx, artifactStore, nodeID, timingManifest)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	fallbackLabel := prevBundle.OriginalFilename
	if fallbackLabel == "" {
		fallbackLabel = transcriptText
	}
	srtContent := valueobject.FormatSRT(timingManifest.Segments, prevBundle.DurationMs, fallbackLabel)
	srtArt, err := persistSRTArtifact(taskCtx, mediaStore, nodeID, taskID, srtContent)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	newBundle := prevBundle
	newBundle.TimingArtifactID = timingArt.ID
	newBundle.SRTArtifactID = srtArt.ID
	newBundle.Text = transcriptText
	newBundle.CreatedAt = nowUTC()

	bundleArt, err := persistAudioBundleManifest(taskCtx, artifactStore, nodeID, newBundle)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	project, version, err := s.opts.Workflow.CommitNodeAssetVersion(taskCtx, port.CommitAssetVersionInput{
		ProjectID:          projectID,
		NodeID:             nodeID,
		TaskID:             taskID,
		ManifestArtifactID: bundleArt.ID,
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	releaseOnErr = false
	return project, version, nil
}
