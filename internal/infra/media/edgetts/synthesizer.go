package edgetts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"

	"github.com/coder/websocket"
)

const (
	edgeBaseEndpoint   = "wss://speech.platform.bing.com/consumer/speech/synthesize/readaloud/edge/v1"
	trustedClientToken = "6A5AA1D4EAFF4E9FB37E23D68491D6F4"
	secMSGECVersion    = "1-130.0.2849.68"
	edgeOrigin         = "chrome-extension://jdiccldimpdaibmpdkjnbmckianbfold"
	edgeUserAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 Edg/130.0.0.0"
	edgeOutputFormat   = "audio-24khz-48kbitrate-mono-mp3"
	winEpochOffsetSec  = int64(11644473600)
	defaultChunkRunes  = 2200
	defaultDialTimeout = 45 * time.Second
	maxAudioOutputSize = valueobject.MaxImportAudioBytes
)

// WSConn abstracts a WebSocket frame stream so tests can replay Edge TTS frames in-memory.
type WSConn interface {
	WriteText(ctx context.Context, payload []byte) error
	ReadFrame(ctx context.Context) (isBinary bool, payload []byte, err error)
	Close() error
}

// DialFunc establishes a WebSocket session to the Edge Read Aloud endpoint.
type DialFunc func(ctx context.Context, wsURL string, headers http.Header) (WSConn, error)

type Options struct {
	Dial      DialFunc
	Now       func() time.Time
	ChunkSize int
	Timeout   time.Duration
}

// Synthesizer implements port.TTSProvider using Microsoft Edge Read Aloud WebSocket protocol.
type Synthesizer struct {
	dial      DialFunc
	now       func() time.Time
	chunkSize int
	timeout   time.Duration
}

func NewSynthesizer(opts Options) *Synthesizer {
	dialFn := opts.Dial
	if dialFn == nil {
		dialFn = defaultDialWS
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	chunkSize := opts.ChunkSize
	if chunkSize <= 0 {
		chunkSize = defaultChunkRunes
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultDialTimeout
	}
	return &Synthesizer{
		dial:      dialFn,
		now:       nowFn,
		chunkSize: chunkSize,
		timeout:   timeout,
	}
}

func (s *Synthesizer) ProviderID() string {
	return valueobject.TTSProviderEdge
}

func (s *Synthesizer) Synthesize(ctx context.Context, req port.TTSSynthesisRequest) (port.TTSSynthesisResult, error) {
	if err := ctx.Err(); err != nil {
		return port.TTSSynthesisResult{}, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: narration text is empty", port.ErrAudioTextEmpty)
	}
	if strings.TrimSpace(req.OutputPath) == "" {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: outputPath is required", port.ErrInvalidInput)
	}
	format := req.Format.Normalize()
	if format != valueobject.AudioFormatMP3 {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: edge_tts only supports mp3 (got %q)", valueobject.ErrAudioParamInvalid, req.Format)
	}

	chunks := splitTextForTTS(text, s.chunkSize)
	if len(chunks) == 0 {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: narration text is empty", port.ErrAudioTextEmpty)
	}

	outDir := filepath.Dir(req.OutputPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: create output dir: %v", port.ErrTTSSynthesisFailed, err)
	}
	tmpFile, err := os.CreateTemp(outDir, ".edgetts-*.mp3")
	if err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: create temp audio: %v", port.ErrTTSSynthesisFailed, err)
	}
	tmpPath := tmpFile.Name()
	closed := false
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		_ = os.Remove(tmpPath)
	}()

	var totalWritten int64
	var timeOffsetMs int64
	var allWords []port.TTSWordBoundary
	var allSentences []port.TTSSentenceBoundary

	for idx, chunk := range chunks {
		chunkCtx, cancel := context.WithTimeout(ctx, s.timeout)
		written, chunkWords, chunkSentences, chunkMaxEndMs, err := s.synthesizeChunk(chunkCtx, req, chunk, tmpFile, maxAudioOutputSize-totalWritten)
		cancel()
		if err != nil {
			return port.TTSSynthesisResult{}, fmt.Errorf("%w: chunk %d: %v", port.ErrTTSSynthesisFailed, idx+1, err)
		}
		totalWritten += written
		for _, w := range chunkWords {
			allWords = append(allWords, port.TTSWordBoundary{
				Text:    w.Text,
				StartMs: w.StartMs + timeOffsetMs,
				EndMs:   w.EndMs + timeOffsetMs,
			})
		}
		for _, seg := range chunkSentences {
			allSentences = append(allSentences, port.TTSSentenceBoundary{
				Text:    seg.Text,
				StartMs: seg.StartMs + timeOffsetMs,
				EndMs:   seg.EndMs + timeOffsetMs,
			})
		}
		// audio-24khz-48kbitrate-mono-mp3 is 48 kbps CBR (6,000 bytes/s).
		// Include trailing silence frames emitted after the last boundary event.
		cbrDurationMs := (written * 1000) / 6000
		chunkDurationMs := chunkMaxEndMs
		if cbrDurationMs > chunkDurationMs {
			chunkDurationMs = cbrDurationMs
		}
		if chunkDurationMs <= 0 {
			chunkDurationMs = written / 6
		}
		timeOffsetMs += chunkDurationMs
	}

	if totalWritten == 0 {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: edge_tts returned empty audio stream", port.ErrTTSSynthesisFailed)
	}
	if err := tmpFile.Sync(); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: sync audio: %v", port.ErrTTSSynthesisFailed, err)
	}
	if err := tmpFile.Close(); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: close audio: %v", port.ErrTTSSynthesisFailed, err)
	}
	closed = true

	if err := os.Rename(tmpPath, req.OutputPath); err != nil {
		return port.TTSSynthesisResult{}, fmt.Errorf("%w: finalize audio file: %v", port.ErrTTSSynthesisFailed, err)
	}

	return port.TTSSynthesisResult{
		OutputPath: req.OutputPath,
		Format:     valueobject.AudioFormatMP3,
		Words:      allWords,
		Sentences:  allSentences,
	}, nil
}

func (s *Synthesizer) synthesizeChunk(
	ctx context.Context,
	req port.TTSSynthesisRequest,
	chunkText string,
	out io.Writer,
	remainingBytes int64,
) (int64, []port.TTSWordBoundary, []port.TTSSentenceBoundary, int64, error) {
	connID, err := randomHexID()
	if err != nil {
		return 0, nil, nil, 0, err
	}
	now := s.now().UTC()
	wsURL := buildEdgeWSURL(connID, now)
	headers := http.Header{
		"Origin":     []string{edgeOrigin},
		"User-Agent": []string{edgeUserAgent},
		"Pragma":     []string{"no-cache"},
	}

	conn, err := s.dial(ctx, wsURL, headers)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	defer func() { _ = conn.Close() }()

	ts := now.Format(time.RFC1123)
	configMsg := fmt.Sprintf(
		"X-Timestamp:%s\r\nContent-Type:application/json; charset=utf-8\r\nPath:speech.config\r\n\r\n"+
			`{"context":{"synthesis":{"audio":{"metadataoptions":{"sentenceBoundaryEnabled":"true","wordBoundaryEnabled":"true"},"outputFormat":"%s"}}}}`,
		ts,
		edgeOutputFormat,
	)
	if err := conn.WriteText(ctx, []byte(configMsg)); err != nil {
		return 0, nil, nil, 0, fmt.Errorf("write speech.config: %w", err)
	}

	ssmlBody, err := buildSSML(req, chunkText)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	ssmlMsg := fmt.Sprintf(
		"X-RequestId:%s\r\nContent-Type:application/ssml+xml\r\nX-Timestamp:%s\r\nPath:ssml\r\n\r\n%s",
		connID,
		ts,
		ssmlBody,
	)
	if err := conn.WriteText(ctx, []byte(ssmlMsg)); err != nil {
		return 0, nil, nil, 0, fmt.Errorf("write ssml: %w", err)
	}

	var written int64
	var words []port.TTSWordBoundary
	var sentences []port.TTSSentenceBoundary
	var maxEndMs int64

	for {
		isBinary, frame, err := conn.ReadFrame(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) && written > 0 {
				break
			}
			return written, words, sentences, maxEndMs, fmt.Errorf("read frame: %w", err)
		}
		if isBinary {
			audioBytes, ok := extractBinaryAudioPayload(frame)
			if !ok || len(audioBytes) == 0 {
				continue
			}
			if written+int64(len(audioBytes)) > remainingBytes {
				return written, words, sentences, maxEndMs, fmt.Errorf("%w: synthesized audio exceeds limit", port.ErrMediaTooLarge)
			}
			n, wErr := out.Write(audioBytes)
			written += int64(n)
			if wErr != nil {
				return written, words, sentences, maxEndMs, wErr
			}
			continue
		}

		headersText, bodyText := splitEdgeTextFrame(string(frame))
		pathHeader := extractEdgeHeader(headersText, "Path")
		switch strings.ToLower(pathHeader) {
		case "audio.metadata":
			wList, sList, endMs := parseMetadataBody(bodyText)
			words = append(words, wList...)
			sentences = append(sentences, sList...)
			if endMs > maxEndMs {
				maxEndMs = endMs
			}
		case "turn.end":
			if written == 0 {
				return 0, nil, nil, 0, errors.New("turn.end received before any audio bytes")
			}
			return written, words, sentences, maxEndMs, nil
		}
	}

	if written == 0 {
		return 0, nil, nil, 0, errors.New("stream ended without audio bytes")
	}
	return written, words, sentences, maxEndMs, nil
}

func buildEdgeWSURL(connID string, now time.Time) string {
	return fmt.Sprintf(
		"%s?TrustedClientToken=%s&ConnectionId=%s&Sec-MS-GEC=%s&Sec-MS-GEC-Version=%s",
		edgeBaseEndpoint,
		trustedClientToken,
		connID,
		GenerateSecMSGEC(now),
		secMSGECVersion,
	)
}

// GenerateSecMSGEC computes the 5-minute-quantized Windows filetime SHA-256 token required by Edge TTS.
func GenerateSecMSGEC(now time.Time) string {
	ticks := now.UTC().Unix() + winEpochOffsetSec
	ticks -= ticks % 300
	ticks100ns := ticks * 10_000_000
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d%s", ticks100ns, trustedClientToken)))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func buildSSML(req port.TTSSynthesisRequest, text string) (string, error) {
	var escaped bytes.Buffer
	if err := xml.EscapeText(&escaped, []byte(text)); err != nil {
		return "", err
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "zh-CN"
	}
	voice := strings.TrimSpace(req.Voice)
	if voice == "" {
		voice = valueobject.DefaultEdgeTTSVoice
	}
	speed := req.Speed
	if speed <= 0 {
		speed = 1.0
	}
	ratePct := int(math.Round((speed - 1.0) * 100))
	rateStr := fmt.Sprintf("%+d%%", ratePct)
	pitchStr := fmt.Sprintf("%+dHz", req.PitchHz)
	volStr := fmt.Sprintf("%+d%%", req.VolumePct)

	escapedLang, err := xmlEscapeString(lang)
	if err != nil {
		return "", err
	}
	escapedVoice, err := xmlEscapeString(voice)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(
		"<speak version='1.0' xmlns='http://www.w3.org/2001/10/synthesis' xml:lang='%s'><voice name='%s'><prosody pitch='%s' rate='%s' volume='%s'>%s</prosody></voice></speak>",
		escapedLang, escapedVoice, pitchStr, rateStr, volStr, escaped.String(),
	), nil
}

func xmlEscapeString(raw string) (string, error) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(raw)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func extractBinaryAudioPayload(frame []byte) ([]byte, bool) {
	if len(frame) < 2 {
		return nil, false
	}
	hdrLen := int(binary.BigEndian.Uint16(frame[:2]))
	if hdrLen < 0 || 2+hdrLen > len(frame) {
		return nil, false
	}
	header := string(frame[2 : 2+hdrLen])
	if !strings.EqualFold(extractEdgeHeader(header, "Path"), "audio") {
		return nil, false
	}
	return frame[2+hdrLen:], true
}

func splitEdgeTextFrame(frame string) (string, string) {
	if idx := strings.Index(frame, "\r\n\r\n"); idx >= 0 {
		return frame[:idx], frame[idx+4:]
	}
	if idx := strings.Index(frame, "\n\n"); idx >= 0 {
		return frame[:idx], frame[idx+2:]
	}
	return frame, ""
}

func extractEdgeHeader(headers, key string) string {
	for _, line := range strings.Split(headers, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type edgeMetadataEnvelope struct {
	Metadata []struct {
		Type string `json:"Type"`
		Data struct {
			Offset   int64 `json:"Offset"`
			Duration int64 `json:"Duration"`
			Text     struct {
				Text string `json:"Text"`
			} `json:"text"`
		} `json:"Data"`
	} `json:"Metadata"`
}

func parseMetadataBody(body string) ([]port.TTSWordBoundary, []port.TTSSentenceBoundary, int64) {
	var env edgeMetadataEnvelope
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		return nil, nil, 0
	}
	var words []port.TTSWordBoundary
	var sentences []port.TTSSentenceBoundary
	var maxEndMs int64
	for _, item := range env.Metadata {
		txt := strings.TrimSpace(item.Data.Text.Text)
		if txt == "" || item.Data.Offset < 0 || item.Data.Duration < 0 {
			continue
		}
		startMs := item.Data.Offset / 10_000
		endMs := (item.Data.Offset + item.Data.Duration) / 10_000
		if endMs <= startMs {
			endMs = startMs + 1
		}
		if endMs > maxEndMs {
			maxEndMs = endMs
		}
		switch item.Type {
		case "WordBoundary":
			words = append(words, port.TTSWordBoundary{Text: txt, StartMs: startMs, EndMs: endMs})
		case "SentenceBoundary":
			sentences = append(sentences, port.TTSSentenceBoundary{Text: txt, StartMs: startMs, EndMs: endMs})
		}
	}
	return words, sentences, maxEndMs
}

func splitTextForTTS(text string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = defaultChunkRunes
	}
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return nil
	}
	if len(runes) <= maxRunes {
		return []string{string(runes)}
	}
	sentences := valueobject.SplitNarrationSentences(string(runes))
	if len(sentences) == 0 {
		return splitRunesHard(runes, maxRunes)
	}
	var chunks []string
	var cur strings.Builder
	curLen := 0
	for _, s := range sentences {
		sRunes := []rune(s)
		if len(sRunes) > maxRunes {
			if curLen > 0 {
				chunks = append(chunks, strings.TrimSpace(cur.String()))
				cur.Reset()
				curLen = 0
			}
			chunks = append(chunks, splitRunesHard(sRunes, maxRunes)...)
			continue
		}
		if curLen > 0 && curLen+1+len(sRunes) > maxRunes {
			chunks = append(chunks, strings.TrimSpace(cur.String()))
			cur.Reset()
			curLen = 0
		}
		if curLen > 0 {
			cur.WriteByte('\n')
			curLen++
		}
		cur.WriteString(s)
		curLen += len(sRunes)
	}
	if curLen > 0 {
		chunks = append(chunks, strings.TrimSpace(cur.String()))
	}
	return chunks
}

func splitRunesHard(runes []rune, maxRunes int) []string {
	var out []string
	for start := 0; start < len(runes); start += maxRunes {
		end := start + maxRunes
		if end > len(runes) {
			end = len(runes)
		}
		if part := strings.TrimSpace(string(runes[start:end])); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func randomHexID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

type coderWSConn struct {
	conn *websocket.Conn
}

func defaultDialWS(ctx context.Context, wsURL string, headers http.Header) (WSConn, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: headers,
	})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	return &coderWSConn{conn: conn}, nil
}

func (c *coderWSConn) WriteText(ctx context.Context, payload []byte) error {
	return c.conn.Write(ctx, websocket.MessageText, payload)
}

func (c *coderWSConn) ReadFrame(ctx context.Context) (bool, []byte, error) {
	msgType, payload, err := c.conn.Read(ctx)
	if err != nil {
		return false, nil, err
	}
	return msgType == websocket.MessageBinary, payload, nil
}

func (c *coderWSConn) Close() error {
	return c.conn.Close(websocket.StatusNormalClosure, "")
}
