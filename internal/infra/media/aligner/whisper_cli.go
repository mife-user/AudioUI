package aligner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultWhisperAlignTimeout = 5 * time.Minute
	maxWhisperPromptRunes      = 250
)

type WhisperCLIOptions struct {
	Locator    *WhisperLocator
	Processor  port.AudioSignalProcessor
	TempRoot   string
	RunCommand func(ctx context.Context, bin string, args ...string) ([]byte, error)
}

// WhisperCLIAligner executes a local bundled whisper.cpp CLI binary to generate
// sentence/word millisecond timestamps offline.
type WhisperCLIAligner struct {
	locator    *WhisperLocator
	processor  port.AudioSignalProcessor
	tempRoot   string
	runCommand func(ctx context.Context, bin string, args ...string) ([]byte, error)
}

func NewWhisperCLIAligner(opts WhisperCLIOptions) *WhisperCLIAligner {
	runCmd := opts.RunCommand
	if runCmd == nil {
		runCmd = defaultRunWhisperCommand
	}
	return &WhisperCLIAligner{
		locator:    opts.Locator,
		processor:  opts.Processor,
		tempRoot:   strings.TrimSpace(opts.TempRoot),
		runCommand: runCmd,
	}
}

func (a *WhisperCLIAligner) AlignerID() string {
	return string(valueobject.AudioAlignWhisperCLI)
}

func (a *WhisperCLIAligner) Available(_ context.Context) bool {
	if a == nil || a.locator == nil {
		return false
	}
	_, err := a.locator.Locate()
	return err == nil
}

func (a *WhisperCLIAligner) Align(ctx context.Context, req port.AudioAlignmentRequest) (port.AudioAlignmentResult, error) {
	if err := ctx.Err(); err != nil {
		return port.AudioAlignmentResult{}, err
	}
	if a == nil || a.locator == nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: whisper locator not configured", port.ErrWhisperUnavailable)
	}
	tc, err := a.locator.Locate()
	if err != nil {
		return port.AudioAlignmentResult{}, err
	}
	audioPath := strings.TrimSpace(req.AudioPath)
	if audioPath == "" {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: audioPath is required", port.ErrInvalidInput)
	}

	tempBase := a.tempRoot
	if tempBase == "" {
		tempBase = filepath.Dir(audioPath)
	}
	if err := os.MkdirAll(tempBase, 0o755); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: create whisper temp base: %v", port.ErrAudioAlignFailed, err)
	}
	workDir, err := os.MkdirTemp(tempBase, ".whisper-align-*")
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: create whisper work dir: %v", port.ErrAudioAlignFailed, err)
	}
	defer os.RemoveAll(workDir)

	inputWAV := audioPath
	if a.processor != nil {
		wavPath := filepath.Join(workDir, "speech_16k.wav")
		if err := a.processor.TranscodeWAV16kMono(ctx, audioPath, wavPath); err != nil {
			return port.AudioAlignmentResult{}, err
		}
		inputWAV = wavPath
	} else if !strings.EqualFold(filepath.Ext(audioPath), ".wav") {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: whisper_cli requires FFmpeg transcoder for %s input", port.ErrAudioAlignFailed, filepath.Ext(audioPath))
	}

	outPrefix := filepath.Join(workDir, "transcript")
	args := []string{
		"-m", tc.ModelPath,
		"-f", inputWAV,
		"-ojf",
		"-osrt",
		"-of", outPrefix,
	}
	lang := primaryLanguageTag(req.Language)
	if lang != "" {
		args = append(args, "-l", lang)
	} else {
		args = append(args, "-l", "auto")
	}
	if prompt := truncateRunesText(strings.TrimSpace(req.PromptText), maxWhisperPromptRunes); prompt != "" {
		args = append(args, "--prompt", prompt)
	}

	runCtx, cancel := context.WithTimeout(ctx, defaultWhisperAlignTimeout)
	defer cancel()

	out, runErr := a.runCommand(runCtx, tc.BinaryPath, args...)
	if runErr != nil {
		detail := truncateRunesText(strings.TrimSpace(string(out)), 240)
		if detail != "" {
			return port.AudioAlignmentResult{}, fmt.Errorf("%w: whisper-cli failed: %v: %s", port.ErrAudioAlignFailed, runErr, detail)
		}
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: whisper-cli failed: %v", port.ErrAudioAlignFailed, runErr)
	}

	jsonPath := outPrefix + ".json"
	if rawJSON, readErr := os.ReadFile(jsonPath); readErr == nil && len(rawJSON) > 0 {
		return parseWhisperCPPJSON(rawJSON, req.DurationMs, req.Language)
	}

	srtPath := outPrefix + ".srt"
	if rawSRT, readErr := os.ReadFile(srtPath); readErr == nil && len(rawSRT) > 0 {
		segments, parseErr := valueobject.ParseSRT(string(rawSRT), req.DurationMs)
		if parseErr != nil {
			return port.AudioAlignmentResult{}, fmt.Errorf("%w: parse whisper srt: %v", port.ErrAudioAlignFailed, parseErr)
		}
		return port.AudioAlignmentResult{
			Source:      valueobject.TimingAlignWhisperCLI,
			Granularity: valueobject.TimingGranularitySegment,
			Language:    strings.TrimSpace(req.Language),
			Segments:    segments,
		}, nil
	}

	return port.AudioAlignmentResult{}, fmt.Errorf("%w: whisper-cli produced neither json nor srt output", port.ErrAudioAlignFailed)
}

type whisperCPPOutput struct {
	Result struct {
		Language string `json:"language"`
	} `json:"result"`
	Transcription []whisperCPPSegment `json:"transcription"`
}

type whisperCPPSegment struct {
	Offsets struct {
		From int64 `json:"from"`
		To   int64 `json:"to"`
	} `json:"offsets"`
	Text   string            `json:"text"`
	Tokens []whisperCPPToken `json:"tokens"`
}

type whisperCPPToken struct {
	Text    string `json:"text"`
	Offsets struct {
		From int64 `json:"from"`
		To   int64 `json:"to"`
	} `json:"offsets"`
}

func parseWhisperCPPJSON(raw []byte, durationMs int64, fallbackLang string) (port.AudioAlignmentResult, error) {
	var doc whisperCPPOutput
	if err := json.Unmarshal(raw, &doc); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: decode whisper json: %v", port.ErrAudioAlignFailed, err)
	}
	if durationMs <= 0 {
		for _, seg := range doc.Transcription {
			if seg.Offsets.To > durationMs {
				durationMs = seg.Offsets.To
			}
		}
	}
	if durationMs <= 0 {
		durationMs = 1
	}

	segments := make([]valueobject.TimingSegment, 0, len(doc.Transcription))
	hasWords := false
	var prevSegStart int64
	for _, rawSeg := range doc.Transcription {
		text := strings.TrimSpace(rawSeg.Text)
		if text == "" {
			continue
		}
		startMs, endMs, ok := clampInterval(rawSeg.Offsets.From, rawSeg.Offsets.To, prevSegStart, 0, durationMs)
		if !ok {
			continue
		}
		prevSegStart = startMs
		words := extractWhisperTokens(rawSeg.Tokens, startMs, endMs)
		if len(words) > 0 {
			hasWords = true
		}
		segments = append(segments, valueobject.TimingSegment{
			Index:   len(segments),
			Text:    text,
			StartMs: startMs,
			EndMs:   endMs,
			Words:   words,
		})
	}

	lang := strings.TrimSpace(doc.Result.Language)
	if lang == "" {
		lang = strings.TrimSpace(fallbackLang)
	}
	gran := valueobject.TimingGranularityDurationOnly
	if len(segments) > 0 {
		if hasWords {
			gran = valueobject.TimingGranularityWord
		} else {
			gran = valueobject.TimingGranularitySegment
		}
	}
	return port.AudioAlignmentResult{
		Source:      valueobject.TimingAlignWhisperCLI,
		Granularity: gran,
		Language:    lang,
		Segments:    segments,
	}, nil
}

func extractWhisperTokens(tokens []whisperCPPToken, segStart, segEnd int64) []valueobject.TimingWord {
	if len(tokens) == 0 {
		return nil
	}
	type mergedTok struct {
		text  string
		start int64
		end   int64
	}
	merged := make([]mergedTok, 0, len(tokens))
	var byteBuf []byte
	var bufStart, bufEnd int64

	flushBytes := func() {
		if len(byteBuf) == 0 {
			return
		}
		txt := strings.TrimSpace(string(byteBuf))
		if txt != "" && utf8.ValidString(txt) {
			merged = append(merged, mergedTok{text: txt, start: bufStart, end: bufEnd})
		}
		byteBuf = byteBuf[:0]
	}

	for _, tok := range tokens {
		rawText := tok.Text
		trimmed := strings.TrimSpace(rawText)
		if trimmed == "" || isWhisperSpecialToken(trimmed) {
			flushBytes()
			continue
		}
		if len(byteBuf) == 0 {
			bufStart = tok.Offsets.From
		}
		bufEnd = tok.Offsets.To
		byteBuf = append(byteBuf, rawText...)
		if utf8.Valid(byteBuf) {
			flushBytes()
		}
	}
	flushBytes()

	words := make([]valueobject.TimingWord, 0, len(merged))
	prevStart := segStart
	for _, m := range merged {
		ws, we, ok := clampInterval(m.start, m.end, prevStart, segStart, segEnd)
		if !ok {
			continue
		}
		prevStart = ws
		words = append(words, valueobject.TimingWord{
			Text:    m.text,
			StartMs: ws,
			EndMs:   we,
		})
	}
	return words
}

func isWhisperSpecialToken(s string) bool {
	return (strings.HasPrefix(s, "[_") && strings.HasSuffix(s, "]")) ||
		(strings.HasPrefix(s, "<|") && strings.HasSuffix(s, "|>"))
}

func clampInterval(start, end, minStart, floor, ceiling int64) (int64, int64, bool) {
	if ceiling <= floor {
		return 0, 0, false
	}
	if start < floor {
		start = floor
	}
	if start < minStart {
		start = minStart
	}
	if start >= ceiling {
		start = ceiling - 1
	}
	if start < floor || start < minStart {
		return 0, 0, false
	}
	if end > ceiling {
		end = ceiling
	}
	if end <= start {
		if start+1 <= ceiling {
			end = start + 1
		} else {
			return 0, 0, false
		}
	}
	return start, end, true
}

func primaryLanguageTag(lang string) string {
	trimmed := strings.TrimSpace(lang)
	if trimmed == "" {
		return ""
	}
	if primary, _, ok := strings.Cut(trimmed, "-"); ok {
		trimmed = primary
	}
	if primary, _, ok := strings.Cut(trimmed, "_"); ok {
		trimmed = primary
	}
	return strings.ToLower(strings.TrimSpace(trimmed))
}

func truncateRunesText(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
