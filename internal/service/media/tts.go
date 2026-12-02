package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type SynthesizeAudioInput struct {
	ProjectID       string
	NodeID          string
	SelectedEdgeIDs []string
}

type resolvedAudioTTSInputs struct {
	targetNode           entity.Node
	normalized           valueobject.NormalizedAudioTTSParams
	text                 string
	runeCount            int
	slots                []entity.VideoGenSlotPreview
	requiresCredential   bool
	credentialConfigured bool
}

// PreviewAudioSynthesis validates an audio node's upstream text bindings, TTS
// parameters, and credential availability without acquiring a node lock.
func (s *Service) PreviewAudioSynthesis(
	ctx context.Context,
	projectID string,
	nodeID string,
	selectedEdgeIDs []string,
) (entity.AudioSynthesisPreview, error) {
	if err := ctx.Err(); err != nil {
		return entity.AudioSynthesisPreview{}, err
	}
	if s.opts.Workflow == nil || s.opts.Artifacts == nil {
		return entity.AudioSynthesisPreview{}, fmt.Errorf("media service dependencies unavailable")
	}
	_, snapshot, err := s.opts.Workflow.ReadMultimodalSnapshot(ctx, nodeID, selectedEdgeIDs, projectID)
	if err != nil {
		return entity.AudioSynthesisPreview{}, err
	}
	resolved, err := s.resolveTTSInputs(ctx, projectID, snapshot)
	if err != nil {
		return entity.AudioSynthesisPreview{}, err
	}
	baseURL := ""
	if resolved.normalized.Provider == valueobject.TTSProviderOpenAI {
		baseURL = resolved.normalized.BaseURL
	}
	return entity.AudioSynthesisPreview{
		NodeID:               resolved.targetNode.ID,
		Provider:             resolved.normalized.Provider,
		Model:                resolved.normalized.Model,
		Voice:                resolved.normalized.Voice,
		Speed:                resolved.normalized.Speed,
		PitchHz:              resolved.normalized.PitchHz,
		VolumePct:            resolved.normalized.VolumePct,
		Format:               resolved.normalized.Format,
		Language:             resolved.normalized.Language,
		BaseURL:              baseURL,
		Text:                 resolved.text,
		RuneCount:            resolved.runeCount,
		RequiresCredential:   resolved.requiresCredential,
		CredentialConfigured: resolved.credentialConfigured,
		Slots:                resolved.slots,
	}, nil
}

// SynthesizeAudio synthesizes narration text for an audio node, verifies the
// produced audio via FFprobe, persists audio + timing@1 + .srt + audio_bundle@1
// to CAS, and commits a new immutable AssetVersion without altering downstream edges.
func (s *Service) SynthesizeAudio(ctx context.Context, input SynthesizeAudioInput) (entity.Project, entity.AssetVersion, error) {
	if err := ctx.Err(); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if s.opts.Workflow == nil || s.opts.Artifacts == nil || s.opts.MediaArtifacts == nil || s.opts.Inspector == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("media service dependencies unavailable")
	}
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

	taskID, err := valueobject.NewID(valueobject.MediaTaskIDPrefix)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	_, snapshot, err := s.opts.Workflow.BeginMultimodalTask(ctx, taskID, input.NodeID, input.SelectedEdgeIDs, input.ProjectID)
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

	resolved, err := s.resolveTTSInputs(ctx, input.ProjectID, snapshot)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if resolved.requiresCredential && !resolved.credentialConfigured {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: %s", port.ErrSecretNotConfigured, resolved.normalized.Provider)
	}
	provider, err := s.ttsProviderFor(resolved.normalized.Provider)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	cacheRoot := filepath.Join(s.opts.Layout.DataDir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	tempDir, err := os.MkdirTemp(cacheRoot, ".audio-tts-"+taskID+"-")
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	defer os.RemoveAll(tempDir)

	stagedPath := filepath.Join(tempDir, "speech."+string(resolved.normalized.Format))
	synthRes, err := provider.Synthesize(ctx, port.TTSSynthesisRequest{
		TaskID:     taskID,
		Model:      resolved.normalized.Model,
		Voice:      resolved.normalized.Voice,
		Text:       resolved.text,
		Language:   resolved.normalized.Language,
		Speed:      resolved.normalized.Speed,
		PitchHz:    resolved.normalized.PitchHz,
		VolumePct:  resolved.normalized.VolumePct,
		Format:     resolved.normalized.Format,
		BaseURL:    resolved.normalized.BaseURL,
		OutputPath: stagedPath,
	})
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	finalFormat := synthRes.Format.Normalize()
	if !finalFormat.Valid() {
		finalFormat = resolved.normalized.Format
	}

	streamInfo, err := s.opts.Inspector.Probe(ctx, synthRes.OutputPath)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	if streamInfo.Audio == nil {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: synthesized file contains no audio stream", port.ErrMediaProbeFailed)
	}
	durationMs := effectiveAudioDurationMs(streamInfo)
	if durationMs <= 0 {
		return entity.Project{}, entity.AssetVersion{}, fmt.Errorf("%w: synthesized audio duration is zero", port.ErrMediaProbeFailed)
	}

	mediaStore, err := s.opts.MediaArtifacts.ForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, input.ProjectID)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	f, err := os.Open(synthRes.OutputPath)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}
	audioArt, putErr := mediaStore.Put(ctx, f, entity.MediaArtifactMeta{
		MediaKind:    valueobject.MediaKindAudio,
		Extension:    string(finalFormat),
		MIMEType:     valueobject.DefaultMediaMIMEType(string(finalFormat)),
		NodeID:       input.NodeID,
		CreatedAt:    nowUTC(),
		SourceTaskID: taskID,
	})
	_ = f.Close()
	if putErr != nil {
		return entity.Project{}, entity.AssetVersion{}, putErr
	}

	aud := entity.AudioNodeParams{}
	if resolved.targetNode.Params.Audio != nil {
		aud = *resolved.targetNode.Params.Audio
	}

	var timingManifest valueobject.TimingManifest
	if len(synthRes.Words) > 0 || len(synthRes.Sentences) > 0 {
		timingManifest = buildTimingFromTTSBoundaries(
			audioArt.ID,
			durationMs,
			resolved.normalized.Language,
			resolved.text,
			synthRes.Words,
			synthRes.Sentences,
		)
		if aud.ExtractBeat && s.opts.SignalAnalyzer != nil {
			if analysis, beatErr := s.opts.SignalAnalyzer.Analyze(ctx, synthRes.OutputPath, durationMs, "", false, true); beatErr == nil {
				timingManifest.Beats = analysis.Beats
			} else {
				s.opts.Logf("tts extract beats skipped: %v", beatErr)
			}
		}
	} else {
		var alignErr error
		timingManifest, _, alignErr = s.resolveTimingWithAlignment(ctx, alignmentInput{
			AudioArtifactID: audioArt.ID,
			AudioPath:       synthRes.OutputPath,
			DurationMs:      durationMs,
			AlignMode:       aud.AlignMode,
			ExtractBeat:     aud.ExtractBeat,
			Language:        resolved.normalized.Language,
			NarrationText:   resolved.text,
			ASRModel:        aud.ASRModel,
			ASRBaseURL:      resolveASRBaseURL(aud),
		})
		if alignErr != nil {
			return entity.Project{}, entity.AssetVersion{}, alignErr
		}
	}
	timingArt, err := persistTimingArtifact(ctx, artifactStore, input.NodeID, timingManifest)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	srtContent := valueobject.FormatSRT(timingManifest.Segments, durationMs, resolved.text)
	srtArt, err := persistSRTArtifact(ctx, mediaStore, input.NodeID, taskID, srtContent)
	if err != nil {
		return entity.Project{}, entity.AssetVersion{}, err
	}

	bundle := valueobject.AudioBundleManifest{
		SchemaVersion:    1,
		Kind:             valueobject.OutputKindAudioBundle,
		MediaArtifactID:  audioArt.ID,
		TimingArtifactID: timingArt.ID,
		SRTArtifactID:    srtArt.ID,
		SourceMode:       valueobject.AudioSourceTTS,
		Provider:         resolved.normalized.Provider,
		Model:            resolved.normalized.Model,
		Voice:            resolved.normalized.Voice,
		Speed:            resolved.normalized.Speed,
		Text:             resolved.text,
		Format:           finalFormat,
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
	if resolved.targetNode.Params.Audio != nil {
		updatedParams = *resolved.targetNode.Params.Audio
	}
	updatedParams.Mode = valueobject.AudioSourceTTS
	updatedParams.Provider = resolved.normalized.Provider
	updatedParams.Model = resolved.normalized.Model
	updatedParams.Voice = resolved.normalized.Voice
	updatedParams.Speed = resolved.normalized.Speed
	updatedParams.PitchHz = resolved.normalized.PitchHz
	updatedParams.VolumePct = resolved.normalized.VolumePct
	updatedParams.Format = finalFormat
	updatedParams.Language = resolved.normalized.Language
	if resolved.normalized.Provider == valueobject.TTSProviderOpenAI && strings.TrimSpace(updatedParams.BaseURL) != "" {
		updatedParams.BaseURL = resolved.normalized.BaseURL
	}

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

func (s *Service) resolveTTSInputs(
	ctx context.Context,
	projectID string,
	snapshot entity.MultimodalInputSnapshot,
) (resolvedAudioTTSInputs, error) {
	if snapshot.TargetType != valueobject.NodeTypeAudio {
		return resolvedAudioTTSInputs{}, fmt.Errorf("%w: node %s (%s) is not audio", port.ErrNodeKindMismatch, snapshot.TargetNodeID, snapshot.TargetType)
	}
	artifactStore, err := s.opts.Artifacts.ForProject(ctx, projectID)
	if err != nil {
		return resolvedAudioTTSInputs{}, err
	}
	target := snapshot.InputNodes[len(snapshot.InputNodes)-1]
	text, slots, err := collectAudioNarrationText(ctx, artifactStore, snapshot, target)
	if err != nil {
		return resolvedAudioTTSInputs{}, err
	}
	if text == "" {
		return resolvedAudioTTSInputs{}, fmt.Errorf("%w: %s narration text is empty", port.ErrAudioTextEmpty, target.ID)
	}
	runeCount := utf8.RuneCountInString(text)
	if runeCount > valueobject.MaxTTSInputRunes {
		return resolvedAudioTTSInputs{}, fmt.Errorf("%w: narration text exceeds %d characters (got %d)", valueobject.ErrAudioParamInvalid, valueobject.MaxTTSInputRunes, runeCount)
	}

	aud := entity.AudioNodeParams{}
	if target.Params.Audio != nil {
		aud = *target.Params.Audio
	}
	normalized, err := valueobject.NormalizeAndValidateAudioTTSInput(valueobject.AudioTTSInputCheck{
		Provider:  aud.Provider,
		Model:     aud.Model,
		Voice:     aud.Voice,
		Speed:     aud.Speed,
		PitchHz:   aud.PitchHz,
		VolumePct: aud.VolumePct,
		Format:    aud.Format,
		Language:  aud.Language,
		BaseURL:   aud.BaseURL,
		RuneCount: runeCount,
	})
	if err != nil {
		return resolvedAudioTTSInputs{}, err
	}

	requiresCred := normalized.Provider == valueobject.TTSProviderOpenAI
	credConfigured := !requiresCred
	if requiresCred && s.opts.Secrets != nil {
		if st, stErr := s.opts.Secrets.ProviderStatus(ctx, normalized.Provider); stErr == nil && st.Configured {
			credConfigured = true
		}
	}

	return resolvedAudioTTSInputs{
		targetNode:           target,
		normalized:           normalized,
		text:                 text,
		runeCount:            runeCount,
		slots:                slots,
		requiresCredential:   requiresCred,
		credentialConfigured: credConfigured,
	}, nil
}

func collectAudioNarrationText(
	ctx context.Context,
	artifactStore port.ArtifactStore,
	snapshot entity.MultimodalInputSnapshot,
	target entity.Node,
) (string, []entity.VideoGenSlotPreview, error) {
	var parts []string
	slots := make([]entity.VideoGenSlotPreview, 0, len(snapshot.Bindings))
	for _, binding := range snapshot.Bindings {
		text, summary, err := resolveAudioTextBinding(ctx, artifactStore, binding)
		if err != nil {
			return "", nil, err
		}
		if text != "" {
			parts = append(parts, text)
		}
		slots = append(slots, entity.VideoGenSlotPreview{
			EdgeID:        binding.EdgeID,
			SourceNodeID:  binding.SourceNodeID,
			SourceType:    binding.SourceType,
			EdgeRole:      binding.EdgeRole,
			SourceVersion: binding.SourceVersion,
			Summary:       summary,
		})
	}
	if own := strings.TrimSpace(target.Params.Instruction); own != "" {
		parts = append(parts, own)
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n")), slots, nil
}

func resolveAudioTextBinding(
	ctx context.Context,
	artifactStore port.ArtifactStore,
	binding entity.MultimodalSlotBinding,
) (string, string, error) {
	switch binding.SourceType {
	case valueobject.NodeTypePrompt:
		text := strings.TrimSpace(binding.Instruction)
		return text, truncateSummary(text), nil
	case valueobject.NodeTypeCandidate:
		_, raw, err := artifactStore.Get(ctx, binding.ArtifactID)
		if err != nil {
			return "", "", fmt.Errorf("读取候选产物失败: %w", err)
		}
		var doc struct {
			Topics []entity.TopicCandidate `json:"topics"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || binding.CandidateIndex == nil ||
			*binding.CandidateIndex < 0 || *binding.CandidateIndex >= len(doc.Topics) {
			return "", "", fmt.Errorf("%w: invalid candidate source", port.ErrCandidateInvalid)
		}
		cand := doc.Topics[*binding.CandidateIndex]
		text := strings.TrimSpace(strings.Join([]string{cand.Title, cand.Angle, cand.Hook}, " / "))
		return text, truncateSummary(cand.Title), nil
	case valueobject.NodeTypeScript:
		_, raw, err := artifactStore.Get(ctx, binding.ArtifactID)
		if err != nil {
			return "", "", fmt.Errorf("读取脚本产物失败: %w", err)
		}
		var doc struct {
			Title  string `json:"title"`
			Scenes []struct {
				Narration string `json:"narration"`
			} `json:"scenes"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return "", "", fmt.Errorf("%w: invalid script artifact", port.ErrScriptVersionCorrupt)
		}
		parts := make([]string, 0, len(doc.Scenes))
		for _, sc := range doc.Scenes {
			if n := strings.TrimSpace(sc.Narration); n != "" {
				parts = append(parts, n)
			}
		}
		if len(parts) == 0 {
			if t := strings.TrimSpace(doc.Title); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n"), truncateSummary(doc.Title), nil
	default:
		return "", "", fmt.Errorf("%w: source node type %q narration extraction is not supported", port.ErrNodeKindMismatch, binding.SourceType)
	}
}

func effectiveAudioDurationMs(info valueobject.MediaStreamInfo) int64 {
	if info.Audio != nil && info.Audio.DurationMs > 0 {
		return info.Audio.DurationMs
	}
	return info.DurationMs
}

func truncateSummary(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= 48 {
		return string(runes)
	}
	return string(runes[:48]) + "…"
}
