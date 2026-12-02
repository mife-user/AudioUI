package valueobject

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var srtTimestampPattern = regexp.MustCompile(`^(\d{1,2}):(\d{2}):(\d{2})[,.](\d{1,3})\s*-->\s*(\d{1,2}):(\d{2}):(\d{2})[,.](\d{1,3})(?:\s+.*)?$`)

// FormatSRT renders timing segments into a canonical UTF-8 SubRip (.srt) document.
// When segments is empty and fallbackDurationMs > 0, a single valid fallback cue is
// emitted so the resulting .srt artifact is always non-empty and playable.
func FormatSRT(segments []TimingSegment, fallbackDurationMs int64, fallbackText string) string {
	cues := segments
	if len(cues) == 0 && fallbackDurationMs > 0 {
		label := normalizeSRTCueText(fallbackText)
		if label == "" {
			label = "[纯音频]"
		}
		cues = []TimingSegment{
			{Index: 0, Text: label, StartMs: 0, EndMs: fallbackDurationMs},
		}
	}
	var b strings.Builder
	seq := 1
	for _, seg := range cues {
		text := normalizeSRTCueText(seg.Text)
		if text == "" || seg.EndMs <= seg.StartMs {
			continue
		}
		startMs := seg.StartMs
		if startMs < 0 {
			startMs = 0
		}
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", seq, formatSRTTimestamp(startMs), formatSRTTimestamp(seg.EndMs), text)
		seq++
	}
	return b.String()
}

func normalizeSRTCueText(raw string) string {
	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	lines := strings.Split(cleaned, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, "\n")
}

func formatSRTTimestamp(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	hours := ms / 3_600_000
	ms %= 3_600_000
	minutes := ms / 60_000
	ms %= 60_000
	seconds := ms / 1_000
	millis := ms % 1_000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", hours, minutes, seconds, millis)
}

// ParseSRT parses a UTF-8 SubRip subtitle file into monotonically ordered TimingSegments.
// If durationMs > 0, cue endpoints slightly exceeding durationMs are clamped safely and
// cues that start at or after durationMs are rejected.
func ParseSRT(raw string, durationMs int64) ([]TimingSegment, error) {
	cleaned := strings.TrimPrefix(raw, "\uFEFF")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return nil, fmt.Errorf("%w: subtitle file is empty", ErrSubtitleInvalid)
	}

	blocks := splitSRTBlocks(cleaned)
	segments := make([]TimingSegment, 0, len(blocks))
	var prevStart int64
	for i, lines := range blocks {
		tsIdx := -1
		var startMs, endMs int64
		for j, line := range lines {
			s, e, ok, err := parseSRTTimeLine(line)
			if err != nil {
				return nil, fmt.Errorf("%w: block %d: %v", ErrSubtitleInvalid, i+1, err)
			}
			if ok {
				tsIdx = j
				startMs, endMs = s, e
				break
			}
		}
		if tsIdx < 0 {
			return nil, fmt.Errorf("%w: block %d missing timestamp line", ErrSubtitleInvalid, i+1)
		}
		textLines := make([]string, 0, len(lines)-tsIdx-1)
		for _, tl := range lines[tsIdx+1:] {
			trimmed := strings.TrimSpace(tl)
			if trimmed != "" {
				textLines = append(textLines, trimmed)
			}
		}
		text := strings.TrimSpace(strings.Join(textLines, "\n"))
		if text == "" {
			return nil, fmt.Errorf("%w: block %d has empty caption text", ErrSubtitleInvalid, i+1)
		}
		if startMs < 0 || endMs <= startMs {
			return nil, fmt.Errorf("%w: block %d has inverted interval [%d, %d]", ErrSubtitleInvalid, i+1, startMs, endMs)
		}
		if durationMs > 0 {
			if startMs >= durationMs {
				return nil, fmt.Errorf("%w: block %d starts at %dms beyond audio duration %dms", ErrSubtitleInvalid, i+1, startMs, durationMs)
			}
			if endMs > durationMs {
				endMs = durationMs
			}
			if endMs <= startMs {
				return nil, fmt.Errorf("%w: block %d collapsed after clamping to %dms", ErrSubtitleInvalid, i+1, durationMs)
			}
		}
		if len(segments) > 0 && startMs < prevStart {
			return nil, fmt.Errorf("%w: block %d start %dms precedes previous cue %dms", ErrSubtitleInvalid, i+1, startMs, prevStart)
		}
		prevStart = startMs
		segments = append(segments, TimingSegment{
			Index:   len(segments),
			Text:    text,
			StartMs: startMs,
			EndMs:   endMs,
		})
	}
	if len(segments) == 0 {
		return nil, fmt.Errorf("%w: no valid subtitle cues found", ErrSubtitleInvalid)
	}
	return segments, nil
}

func splitSRTBlocks(content string) [][]string {
	rawLines := strings.Split(content, "\n")
	var blocks [][]string
	var cur []string
	for _, line := range rawLines {
		if strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		blocks = append(blocks, cur)
	}
	return blocks
}

func parseSRTTimeLine(line string) (int64, int64, bool, error) {
	m := srtTimestampPattern.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return 0, 0, false, nil
	}
	start, err := hmsToMs(m[1], m[2], m[3], m[4])
	if err != nil {
		return 0, 0, true, err
	}
	end, err := hmsToMs(m[5], m[6], m[7], m[8])
	if err != nil {
		return 0, 0, true, err
	}
	return start, end, true, nil
}

func hmsToMs(hStr, mStr, sStr, msStr string) (int64, error) {
	h, err := strconv.ParseInt(hStr, 10, 64)
	if err != nil {
		return 0, err
	}
	m, err := strconv.ParseInt(mStr, 10, 64)
	if err != nil || m > 59 {
		return 0, fmt.Errorf("invalid minutes %q", mStr)
	}
	s, err := strconv.ParseInt(sStr, 10, 64)
	if err != nil || s > 59 {
		return 0, fmt.Errorf("invalid seconds %q", sStr)
	}
	for len(msStr) < 3 {
		msStr += "0"
	}
	ms, err := strconv.ParseInt(msStr, 10, 64)
	if err != nil || ms > 999 {
		return 0, fmt.Errorf("invalid millis %q", msStr)
	}
	return ((h*60+m)*60+s)*1000 + ms, nil
}

// SplitNarrationSentences splits narration text into non-empty sentence clauses
// on Chinese/English terminal punctuation and line breaks.
func SplitNarrationSentences(text string) []string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	var sentences []string
	var buf strings.Builder
	flush := func() {
		s := strings.TrimSpace(buf.String())
		if s != "" {
			sentences = append(sentences, s)
		}
		buf.Reset()
	}
	runes := []rune(normalized)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\n' {
			flush()
			continue
		}
		buf.WriteRune(r)
		if isSentenceTerminal(r) {
			// Include trailing closing quotes/brackets with the sentence.
			for i+1 < len(runes) && isClosingPunctuation(runes[i+1]) {
				i++
				buf.WriteRune(runes[i])
			}
			flush()
		}
	}
	flush()
	return sentences
}

func isSentenceTerminal(r rune) bool {
	switch r {
	case '。', '！', '？', '；', '!', '?', ';':
		return true
	case '.':
		return true
	default:
		return false
	}
}

func isClosingPunctuation(r rune) bool {
	switch r {
	case '”', '’', '」', '』', '》', '）', '"', '\'', ')', ']':
		return true
	default:
		return false
	}
}

// BuildProportionalSegments distributes [0, durationMs] deterministically across
// narration sentences by effective character weight, guaranteeing strict 0 <= StartMs < EndMs <= durationMs.
func BuildProportionalSegments(text string, durationMs int64) []TimingSegment {
	if durationMs <= 0 {
		return nil
	}
	clauses := SplitNarrationSentences(text)
	if len(clauses) == 0 {
		return nil
	}
	// If there are more clauses than milliseconds, merge into one segment.
	if int64(len(clauses)) > durationMs {
		joined := strings.TrimSpace(strings.Join(clauses, " "))
		return []TimingSegment{{Index: 0, Text: joined, StartMs: 0, EndMs: durationMs}}
	}

	weights := make([]int64, len(clauses))
	var totalWeight int64
	for i, c := range clauses {
		w := effectiveTextWeight(c)
		weights[i] = w
		totalWeight += w
	}

	segments := make([]TimingSegment, 0, len(clauses))
	var cursor int64
	var accWeight int64
	for i, clause := range clauses {
		accWeight += weights[i]
		var endMs int64
		if i == len(clauses)-1 {
			endMs = durationMs
		} else {
			remaining := int64(len(clauses) - 1 - i)
			endMs = (durationMs * accWeight) / totalWeight
			if endMs <= cursor {
				endMs = cursor + 1
			}
			if durationMs-endMs < remaining {
				endMs = durationMs - remaining
			}
		}
		segments = append(segments, TimingSegment{
			Index:   i,
			Text:    clause,
			StartMs: cursor,
			EndMs:   endMs,
		})
		cursor = endMs
	}
	return segments
}

func effectiveTextWeight(s string) int64 {
	var count int64
	for _, r := range s {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			count++
		}
	}
	if count == 0 {
		return 1
	}
	return count
}
