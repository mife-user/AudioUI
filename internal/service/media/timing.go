package media

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

func buildTimingFromTTSBoundaries(
	audioArtifactID string,
	durationMs int64,
	language string,
	narration string,
	words []port.TTSWordBoundary,
	sentences []port.TTSSentenceBoundary,
) valueobject.TimingManifest {
	if durationMs <= 0 {
		durationMs = 1
	}
	clampedWords := clampWords(words, durationMs)
	clampedSentences := clampSentences(sentences, durationMs)

	var segments []valueobject.TimingSegment
	granularity := valueobject.TimingGranularitySegment
	alignSource := valueobject.TimingAlignEdgeTTSBoundary

	switch {
	case len(clampedSentences) > 0:
		segments = attachWordsToSentences(clampedSentences, clampedWords, durationMs)
		if hasAnyWord(segments) {
			granularity = valueobject.TimingGranularityWord
		}
	case len(clampedWords) > 0:
		segments = groupWordsIntoSegments(clampedWords, durationMs)
		granularity = valueobject.TimingGranularityWord
	default:
		segments = valueobject.BuildProportionalSegments(narration, durationMs)
		alignSource = valueobject.TimingAlignEstimatedProportional
		if len(segments) == 0 {
			granularity = valueobject.TimingGranularityDurationOnly
			segments = []valueobject.TimingSegment{}
		}
	}

	return valueobject.TimingManifest{
		SchemaVersion:   1,
		Kind:            valueobject.OutputKindTiming,
		AudioArtifactID: audioArtifactID,
		DurationMs:      durationMs,
		Granularity:     granularity,
		AlignSource:     alignSource,
		Language:        language,
		Segments:        segments,
		CreatedAt:       nowUTC(),
	}
}

func clampWords(raw []port.TTSWordBoundary, durationMs int64) []valueobject.TimingWord {
	if len(raw) == 0 || durationMs <= 0 {
		return nil
	}
	out := make([]valueobject.TimingWord, 0, len(raw))
	var prevStart int64
	var prevEnd int64
	for _, w := range raw {
		txt := strings.TrimSpace(w.Text)
		if txt == "" {
			continue
		}
		start := w.StartMs
		end := w.EndMs
		if start < 0 {
			start = 0
		}
		if start >= durationMs {
			start = durationMs - 1
		}
		if len(out) > 0 && start < prevStart {
			start = prevStart
		}
		if end > durationMs {
			end = durationMs
		}
		if len(out) > 0 && start < prevEnd && end > prevEnd && prevEnd < durationMs {
			start = prevEnd
		}
		if end <= start {
			if start+1 <= durationMs {
				end = start + 1
			} else if start > prevStart && start > 0 {
				start--
				end = durationMs
			} else {
				continue
			}
		}
		prevStart = start
		prevEnd = end
		out = append(out, valueobject.TimingWord{
			Text:    txt,
			StartMs: start,
			EndMs:   end,
		})
	}
	return out
}

func clampSentences(raw []port.TTSSentenceBoundary, durationMs int64) []valueobject.TimingSegment {
	if len(raw) == 0 || durationMs <= 0 {
		return nil
	}
	out := make([]valueobject.TimingSegment, 0, len(raw))
	var prevStart int64
	var prevEnd int64
	for _, s := range raw {
		txt := strings.TrimSpace(s.Text)
		if txt == "" {
			continue
		}
		start := s.StartMs
		end := s.EndMs
		if start < 0 {
			start = 0
		}
		if start >= durationMs {
			start = durationMs - 1
		}
		if len(out) > 0 && start < prevStart {
			start = prevStart
		}
		if end > durationMs {
			end = durationMs
		}
		if len(out) > 0 && start < prevEnd && end > prevEnd && prevEnd < durationMs {
			start = prevEnd
		}
		if end <= start {
			if start+1 <= durationMs {
				end = start + 1
			} else {
				continue
			}
		}
		prevStart = start
		prevEnd = end
		out = append(out, valueobject.TimingSegment{
			Index:   len(out),
			Text:    txt,
			StartMs: start,
			EndMs:   end,
		})
	}
	return out
}

func attachWordsToSentences(sentences []valueobject.TimingSegment, words []valueobject.TimingWord, durationMs int64) []valueobject.TimingSegment {
	if len(words) == 0 {
		return sentences
	}
	result := make([]valueobject.TimingSegment, 0, len(sentences)+2)
	wIdx := 0
	for i := range sentences {
		seg := sentences[i]

		// Preserve any orphan words that precede this sentence boundary (e.g., gap between chunks).
		var gapWords []valueobject.TimingWord
		for wIdx < len(words) && words[wIdx].StartMs < seg.StartMs {
			w := words[wIdx]
			wIdx++
			if w.EndMs > seg.StartMs {
				w.EndMs = seg.StartMs
			}
			if w.EndMs > w.StartMs {
				gapWords = append(gapWords, w)
			}
		}
		if len(gapWords) > 0 {
			result = append(result, groupWordsIntoSegments(gapWords, seg.StartMs)...)
		}

		var prevWordStart int64
		for wIdx < len(words) {
			w := words[wIdx]
			if i+1 < len(sentences) && w.StartMs >= sentences[i+1].StartMs {
				break
			}
			if w.StartMs >= seg.EndMs {
				break
			}
			wIdx++
			ws := w.StartMs
			we := w.EndMs
			if ws < seg.StartMs {
				ws = seg.StartMs
			}
			if len(seg.Words) > 0 && ws < prevWordStart {
				ws = prevWordStart
			}
			if we > seg.EndMs {
				we = seg.EndMs
			}
			if we <= ws {
				if ws+1 <= seg.EndMs {
					we = ws + 1
				} else {
					continue
				}
			}
			prevWordStart = ws
			seg.Words = append(seg.Words, valueobject.TimingWord{
				Text:    w.Text,
				StartMs: ws,
				EndMs:   we,
			})
		}
		result = append(result, seg)
	}

	// Preserve any trailing words beyond the last SentenceBoundary (e.g., chunk without sentence metadata).
	if wIdx < len(words) {
		result = append(result, groupWordsIntoSegments(words[wIdx:], durationMs)...)
	}

	for i := range result {
		result[i].Index = i
	}
	return result
}

func groupWordsIntoSegments(words []valueobject.TimingWord, durationMs int64) []valueobject.TimingSegment {
	if len(words) == 0 {
		return nil
	}
	const maxWordsPerSegment = 18
	const pauseSplitMs = int64(500)

	var segments []valueobject.TimingSegment
	var cur []valueobject.TimingWord
	flush := func() {
		if len(cur) == 0 {
			return
		}
		segStart := cur[0].StartMs
		segEnd := cur[0].EndMs
		for _, w := range cur[1:] {
			if w.EndMs > segEnd {
				segEnd = w.EndMs
			}
		}
		if segEnd > durationMs {
			segEnd = durationMs
		}
		if segEnd <= segStart {
			if segStart+1 <= durationMs {
				segEnd = segStart + 1
			} else {
				cur = nil
				return
			}
		}
		parts := make([]string, len(cur))
		wordsCopy := make([]valueobject.TimingWord, 0, len(cur))
		for i, w := range cur {
			parts[i] = w.Text
			if w.EndMs > segEnd {
				w.EndMs = segEnd
			}
			if w.StartMs < segStart {
				w.StartMs = segStart
			}
			if w.EndMs > w.StartMs {
				wordsCopy = append(wordsCopy, w)
			}
		}
		segments = append(segments, valueobject.TimingSegment{
			Index:   len(segments),
			Text:    joinWordTexts(parts),
			StartMs: segStart,
			EndMs:   segEnd,
			Words:   wordsCopy,
		})
		cur = nil
	}

	for _, w := range words {
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			if len(cur) >= maxWordsPerSegment || w.StartMs-prev.EndMs >= pauseSplitMs {
				flush()
			}
		}
		cur = append(cur, w)
		if endsWithSentenceBreak(w.Text) {
			flush()
		}
	}
	flush()
	return segments
}

func joinWordTexts(parts []string) string {
	var b strings.Builder
	for i, part := range parts {
		if i > 0 && needsSpaceBetween(parts[i-1], part) {
			b.WriteByte(' ')
		}
		b.WriteString(part)
	}
	return strings.TrimSpace(b.String())
}

func needsSpaceBetween(prev, next string) bool {
	if prev == "" || next == "" {
		return false
	}
	pRunes := []rune(prev)
	nRunes := []rune(next)
	last := pRunes[len(pRunes)-1]
	first := nRunes[0]
	isASCIIWord := func(r rune) bool {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	return isASCIIWord(last) && isASCIIWord(first)
}

func endsWithSentenceBreak(text string) bool {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return false
	}
	switch runes[len(runes)-1] {
	case '。', '！', '？', '；', '.', '!', '?', ';':
		return true
	default:
		return false
	}
}

func hasAnyWord(segments []valueobject.TimingSegment) bool {
	for _, s := range segments {
		if len(s.Words) > 0 {
			return true
		}
	}
	return false
}

func persistTimingArtifact(
	ctx context.Context,
	store port.ArtifactStore,
	nodeID string,
	manifest valueobject.TimingManifest,
) (entity.Artifact, error) {
	if manifest.Segments == nil {
		manifest.Segments = []valueobject.TimingSegment{}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return entity.Artifact{}, err
	}
	canonical, err := valueobject.CanonicalJSON(raw)
	if err != nil {
		return entity.Artifact{}, err
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindTiming, canonical); err != nil {
		return entity.Artifact{}, err
	}
	return store.Put(ctx, canonical, entity.ArtifactMeta{
		Kind:      valueobject.OutputKindTiming,
		NodeID:    nodeID,
		CreatedAt: nowUTC(),
	})
}

func persistAudioBundleManifest(
	ctx context.Context,
	store port.ArtifactStore,
	nodeID string,
	manifest valueobject.AudioBundleManifest,
) (entity.Artifact, error) {
	raw, err := json.Marshal(manifest)
	if err != nil {
		return entity.Artifact{}, err
	}
	canonical, err := valueobject.CanonicalJSON(raw)
	if err != nil {
		return entity.Artifact{}, err
	}
	if err := valueobject.ValidateStructuredPayload(valueobject.OutputKindAudioBundle, canonical); err != nil {
		return entity.Artifact{}, err
	}
	return store.Put(ctx, canonical, entity.ArtifactMeta{
		Kind:      valueobject.OutputKindAudioBundle,
		NodeID:    nodeID,
		CreatedAt: nowUTC(),
	})
}

func persistSRTArtifact(
	ctx context.Context,
	mediaStore port.MediaArtifactStore,
	nodeID string,
	taskID string,
	srtContent string,
) (entity.MediaArtifact, error) {
	if strings.TrimSpace(srtContent) == "" {
		return entity.MediaArtifact{}, fmt.Errorf("%w: generated SRT content is empty", valueobject.ErrSubtitleInvalid)
	}
	data := []byte(srtContent)
	return mediaStore.Put(ctx, strings.NewReader(srtContent), entity.MediaArtifactMeta{
		MediaKind:    valueobject.MediaKindSubtitle,
		Extension:    "srt",
		MIMEType:     valueobject.DefaultMediaMIMEType("srt"),
		SizeBytes:    int64(len(data)),
		NodeID:       nodeID,
		CreatedAt:    nowUTC(),
		SourceTaskID: taskID,
	})
}
