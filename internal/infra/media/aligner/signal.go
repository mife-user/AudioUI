package aligner

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	signalSampleRate     = 8000
	signalFrameMs        = 20
	signalFrameSamples   = signalSampleRate * signalFrameMs / 1000 // 160 samples per 20ms frame
	minSilenceFrames     = 12                                      // 240ms
	minSpeechFrames      = 6                                       // 120ms
	speechPadMs          = int64(40)
	minPeakSpeechDb      = -50.0
	minBeatGapFrames     = 13 // 260ms (~230 BPM ceiling)
	maxExtractedBeats    = 2000
	onsetWindowHalfWidth = 8 // 160ms local average window on each side
)

// SpeechInterval describes one active (non-silent) span in milliseconds.
type SpeechInterval struct {
	StartMs int64
	EndMs   int64
}

// SignalAnalysisResult captures both speech activity intervals and optional beat anchors
// extracted in a single streaming PCM pass.
type SignalAnalysisResult struct {
	Intervals []SpeechInterval
	Beats     []valueobject.TimingBeat
}

// SignalAnalyzer implements port.AudioSignalAnalyzer using a streaming PCM processor.
type SignalAnalyzer struct {
	processor port.AudioSignalProcessor
}

func NewSignalAnalyzer(processor port.AudioSignalProcessor) *SignalAnalyzer {
	return &SignalAnalyzer{processor: processor}
}

func (a *SignalAnalyzer) Analyze(
	ctx context.Context,
	audioPath string,
	durationMs int64,
	narration string,
	wantSilence bool,
	wantBeats bool,
) (port.AudioSignalAnalysis, error) {
	if a == nil || a.processor == nil {
		return port.AudioSignalAnalysis{}, fmt.Errorf("%w: audio signal processor unavailable", port.ErrAudioAlignFailed)
	}
	res, err := AnalyzeAudioSignal(ctx, a.processor, audioPath, durationMs, wantSilence, wantBeats)
	if err != nil {
		return port.AudioSignalAnalysis{}, err
	}
	var segments []valueobject.TimingSegment
	if wantSilence && len(res.Intervals) > 0 {
		segments = BuildSegmentsFromSpeechIntervals(res.Intervals, narration, durationMs)
	}
	return port.AudioSignalAnalysis{
		Segments: segments,
		Beats:    res.Beats,
	}, nil
}

// AnalyzeAudioSignal streams 8kHz mono PCM16 frames from processor and computes
// non-silent speech intervals and/or music onset beat anchors in a single pass.
func AnalyzeAudioSignal(
	ctx context.Context,
	processor port.AudioSignalProcessor,
	audioPath string,
	durationMs int64,
	wantSilence bool,
	wantBeats bool,
) (SignalAnalysisResult, error) {
	if !wantSilence && !wantBeats {
		return SignalAnalysisResult{}, nil
	}
	if processor == nil {
		return SignalAnalysisResult{}, fmt.Errorf("%w: audio signal processor unavailable", port.ErrAudioAlignFailed)
	}

	var frameDBs []float64
	var frameLogEnergies []float64
	var pending [signalFrameSamples]int16
	pendingLen := 0

	pushFrame := func(samples []int16) {
		var sumSq float64
		for _, s := range samples {
			v := float64(s) / 32768.0
			sumSq += v * v
		}
		meanSq := sumSq / float64(len(samples))
		rms := math.Sqrt(meanSq)
		db := -96.0
		if rms > 1e-6 {
			db = 20.0 * math.Log10(rms)
		}
		frameDBs = append(frameDBs, db)
		frameLogEnergies = append(frameLogEnergies, math.Log1p(1000.0*meanSq))
	}

	err := processor.StreamMonoPCM16(ctx, audioPath, signalSampleRate, func(samples []int16) error {
		idx := 0
		for idx < len(samples) {
			take := signalFrameSamples - pendingLen
			if take > len(samples)-idx {
				take = len(samples) - idx
			}
			copy(pending[pendingLen:pendingLen+take], samples[idx:idx+take])
			pendingLen += take
			idx += take
			if pendingLen == signalFrameSamples {
				pushFrame(pending[:])
				pendingLen = 0
			}
		}
		return nil
	})
	if err != nil {
		return SignalAnalysisResult{}, err
	}
	if pendingLen > 0 {
		pushFrame(pending[:pendingLen])
	}

	if durationMs <= 0 {
		durationMs = int64(len(frameDBs)) * signalFrameMs
	}
	if durationMs <= 0 || len(frameDBs) == 0 {
		return SignalAnalysisResult{}, nil
	}

	var result SignalAnalysisResult
	if wantSilence {
		result.Intervals = DetectSpeechIntervalsFromDB(frameDBs, durationMs)
	}
	if wantBeats {
		result.Beats = ExtractBeatsFromLogEnergies(frameLogEnergies, durationMs)
	}
	return result, nil
}

// DetectSpeechIntervalsFromDB detects active non-silent speech intervals from 20ms frame dBFS levels.
func DetectSpeechIntervalsFromDB(frameDBs []float64, durationMs int64) []SpeechInterval {
	if len(frameDBs) == 0 || durationMs <= 0 {
		return nil
	}
	peakDb := -96.0
	for _, db := range frameDBs {
		if db > peakDb {
			peakDb = db
		}
	}
	if peakDb < minPeakSpeechDb {
		return nil
	}
	threshDb := math.Max(-45.0, peakDb-28.0)

	// Mark active frames and bridge brief silent dips shorter than minSilenceFrames.
	active := make([]bool, len(frameDBs))
	for i, db := range frameDBs {
		active[i] = db >= threshDb
	}
	for i := 0; i < len(active); {
		if active[i] {
			i++
			continue
		}
		j := i
		for j < len(active) && !active[j] {
			j++
		}
		if i > 0 && j < len(active) && (j-i) < minSilenceFrames {
			for k := i; k < j; k++ {
				active[k] = true
			}
		}
		i = j
	}

	var intervals []SpeechInterval
	for i := 0; i < len(active); {
		if !active[i] {
			i++
			continue
		}
		j := i
		for j < len(active) && active[j] {
			j++
		}
		if j-i >= minSpeechFrames {
			startMs := int64(i)*signalFrameMs - speechPadMs
			endMs := int64(j)*signalFrameMs + speechPadMs
			if startMs < 0 {
				startMs = 0
			}
			if endMs > durationMs {
				endMs = durationMs
			}
			if len(intervals) > 0 && startMs < intervals[len(intervals)-1].EndMs {
				startMs = intervals[len(intervals)-1].EndMs
			}
			if endMs > startMs {
				intervals = append(intervals, SpeechInterval{StartMs: startMs, EndMs: endMs})
			}
		}
		i = j
	}
	return intervals
}

// BuildSegmentsFromSpeechIntervals maps narration clauses across detected non-silent speech islands,
// or produces labeled non-silent segments when narration text is empty.
func BuildSegmentsFromSpeechIntervals(intervals []SpeechInterval, narration string, durationMs int64) []valueobject.TimingSegment {
	if len(intervals) == 0 || durationMs <= 0 {
		return nil
	}
	clauses := valueobject.SplitNarrationSentences(narration)
	if len(clauses) == 0 {
		segments := make([]valueobject.TimingSegment, 0, len(intervals))
		for i, iv := range intervals {
			if iv.EndMs <= iv.StartMs || iv.EndMs > durationMs {
				continue
			}
			segments = append(segments, valueobject.TimingSegment{
				Index:   len(segments),
				Text:    fmt.Sprintf("语音片段 %d", len(segments)+1),
				StartMs: iv.StartMs,
				EndMs:   iv.EndMs,
			})
			_ = i
		}
		return segments
	}

	if len(clauses) == len(intervals) {
		segments := make([]valueobject.TimingSegment, 0, len(clauses))
		for i, clause := range clauses {
			iv := intervals[i]
			if iv.EndMs <= iv.StartMs || iv.EndMs > durationMs {
				continue
			}
			segments = append(segments, valueobject.TimingSegment{
				Index:   len(segments),
				Text:    clause,
				StartMs: iv.StartMs,
				EndMs:   iv.EndMs,
			})
		}
		if len(segments) > 0 {
			return segments
		}
	}

	// Map each sentence proportionally across the concatenated active speech timeline,
	// so silent pauses between speech islands are naturally skipped.
	var totalSpeechMs int64
	for _, iv := range intervals {
		totalSpeechMs += iv.EndMs - iv.StartMs
	}
	if totalSpeechMs < int64(len(clauses)) {
		return valueobject.BuildProportionalSegments(narration, durationMs)
	}

	weights := make([]int64, len(clauses))
	var totalWeight int64
	for i, c := range clauses {
		w := clauseTextWeight(c)
		weights[i] = w
		totalWeight += w
	}

	mapSpeechOffset := func(offsetMs int64, isEnd bool) int64 {
		if offsetMs <= 0 {
			return intervals[0].StartMs
		}
		var acc int64
		for _, iv := range intervals {
			span := iv.EndMs - iv.StartMs
			if offsetMs < acc+span || (isEnd && offsetMs == acc+span) {
				return iv.StartMs + (offsetMs - acc)
			}
			acc += span
		}
		return intervals[len(intervals)-1].EndMs
	}

	segments := make([]valueobject.TimingSegment, 0, len(clauses))
	var speechCursor int64
	var accWeight int64
	var prevSegStart int64
	for i, clause := range clauses {
		accWeight += weights[i]
		var speechEnd int64
		if i == len(clauses)-1 {
			speechEnd = totalSpeechMs
		} else {
			remaining := int64(len(clauses) - 1 - i)
			speechEnd = (totalSpeechMs * accWeight) / totalWeight
			if speechEnd <= speechCursor {
				speechEnd = speechCursor + 1
			}
			if totalSpeechMs-speechEnd < remaining {
				speechEnd = totalSpeechMs - remaining
			}
		}

		startMs := mapSpeechOffset(speechCursor, false)
		endMs := mapSpeechOffset(speechEnd, true)
		if i > 0 && startMs < prevSegStart {
			startMs = prevSegStart
		}
		if endMs > durationMs {
			endMs = durationMs
		}
		if endMs <= startMs {
			if startMs+1 <= durationMs {
				endMs = startMs + 1
			} else {
				continue
			}
		}
		prevSegStart = startMs
		segments = append(segments, valueobject.TimingSegment{
			Index:   len(segments),
			Text:    clause,
			StartMs: startMs,
			EndMs:   endMs,
		})
		speechCursor = speechEnd
	}
	return segments
}

// ExtractBeatsFromLogEnergies detects transient beat/onset anchors from 20ms log-energy frames.
func ExtractBeatsFromLogEnergies(logEnergies []float64, durationMs int64) []valueobject.TimingBeat {
	n := len(logEnergies)
	if n < 3 || durationMs <= 0 {
		return nil
	}

	flux := make([]float64, n)
	var maxFlux float64
	for i := 1; i < n; i++ {
		diff := logEnergies[i] - logEnergies[i-1]
		if diff > 0 {
			flux[i] = diff
			if diff > maxFlux {
				maxFlux = diff
			}
		}
	}
	if maxFlux < 0.05 {
		return nil
	}

	type rawPeak struct {
		frame int
		value float64
	}
	var peaks []rawPeak
	lastPeakFrame := -minBeatGapFrames

	for i := 1; i < n-1; i++ {
		v := flux[i]
		if v <= 0 || v < flux[i-1] || v < flux[i+1] {
			continue
		}
		lo := i - onsetWindowHalfWidth
		if lo < 0 {
			lo = 0
		}
		hi := i + onsetWindowHalfWidth + 1
		if hi > n {
			hi = n
		}
		var sum float64
		for k := lo; k < hi; k++ {
			sum += flux[k]
		}
		localMean := sum / float64(hi-lo)
		threshold := math.Max(localMean*1.55+0.02, maxFlux*0.18)
		if v < threshold {
			continue
		}
		if i-lastPeakFrame < minBeatGapFrames {
			if len(peaks) > 0 && v > peaks[len(peaks)-1].value {
				peaks[len(peaks)-1] = rawPeak{frame: i, value: v}
				lastPeakFrame = i
			}
			continue
		}
		peaks = append(peaks, rawPeak{frame: i, value: v})
		lastPeakFrame = i
		if len(peaks) >= maxExtractedBeats {
			break
		}
	}

	if len(peaks) == 0 {
		return nil
	}

	beats := make([]valueobject.TimingBeat, 0, len(peaks))
	var prevAtMs int64 = -1
	for _, p := range peaks {
		atMs := int64(p.frame) * signalFrameMs
		if atMs > durationMs {
			atMs = durationMs
		}
		if atMs <= prevAtMs {
			continue
		}
		strength := p.value / maxFlux
		if strength < 0.1 {
			strength = 0.1
		}
		if strength > 1.0 {
			strength = 1.0
		}
		strength = math.Round(strength*1000) / 1000
		prevAtMs = atMs
		beats = append(beats, valueobject.TimingBeat{
			AtMs:     atMs,
			Strength: strength,
		})
	}
	return beats
}

func clauseTextWeight(s string) int64 {
	var count int64
	for _, r := range strings.TrimSpace(s) {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			count++
		}
	}
	if count == 0 {
		return 1
	}
	return count
}
