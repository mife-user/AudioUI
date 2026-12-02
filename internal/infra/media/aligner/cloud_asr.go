package aligner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultCloudASRTimeout = 2 * time.Minute
	maxASRErrorBodyBytes   = 64 * 1024
	maxASRErrorRunes       = 240
	maxASRPromptRunes      = 500
)

type CloudASROptions struct {
	BaseURL    string
	HTTPClient *http.Client
	Secrets    port.SecretStore
}

// CloudASRAligner implements port.SpeechAligner against OpenAI-compatible
// /audio/transcriptions endpoints with verbose_json word/segment timestamps.
type CloudASRAligner struct {
	defaultBaseURL string
	httpClient     *http.Client
	secrets        port.SecretStore
}

func NewCloudASRAligner(opts CloudASROptions) *CloudASRAligner {
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = valueobject.DefaultOpenAITTSBaseURL
	}
	client := opts.HTTPClient
	if client == nil {
		baseTransport, ok := http.DefaultTransport.(*http.Transport)
		var transport *http.Transport
		if ok {
			transport = baseTransport.Clone()
		} else {
			transport = &http.Transport{}
		}
		dialer := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		transport.DialContext = newSafeCloudASRDialContext(net.DefaultResolver.LookupIPAddr, dialer.DialContext)
		client = &http.Client{
			Timeout:   defaultCloudASRTimeout,
			Transport: transport,
		}
	}
	// Clone client config so CheckRedirect never mutates caller-supplied http.Client.
	cloned := *client
	cloned.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirects are forbidden for openai_asr")
	}
	return &CloudASRAligner{
		defaultBaseURL: baseURL,
		httpClient:     &cloned,
		secrets:        opts.Secrets,
	}
}

func newSafeCloudASRDialContext(
	lookup func(ctx context.Context, host string) ([]net.IPAddr, error),
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid target address %q: %v", valueobject.ErrAudioParamInvalid, address, err)
		}
		if ip := net.ParseIP(host); ip != nil {
			if valueobject.IsDisallowedAudioEndpointIP(ip) {
				return nil, fmt.Errorf("%w: disallowed target IP %s", valueobject.ErrAudioParamInvalid, ip.String())
			}
			return dial(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		ips, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%w: host %q resolved to no IP addresses", valueobject.ErrAudioParamInvalid, host)
		}
		for _, addr := range ips {
			if valueobject.IsDisallowedAudioEndpointIP(addr.IP) {
				return nil, fmt.Errorf("%w: host %q resolved to disallowed IP %s", valueobject.ErrAudioParamInvalid, host, addr.IP.String())
			}
		}
		var lastErr error
		for _, addr := range ips {
			conn, dialErr := dial(ctx, network, net.JoinHostPort(addr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

func (a *CloudASRAligner) AlignerID() string {
	return string(valueobject.AudioAlignCloudASR)
}

func (a *CloudASRAligner) Available(ctx context.Context) bool {
	if a == nil || a.secrets == nil {
		return false
	}
	st, err := a.secrets.ProviderStatus(ctx, valueobject.ASRProviderOpenAI)
	return err == nil && st.Configured
}

func (a *CloudASRAligner) Align(ctx context.Context, req port.AudioAlignmentRequest) (port.AudioAlignmentResult, error) {
	if err := ctx.Err(); err != nil {
		return port.AudioAlignmentResult{}, err
	}
	if a == nil || a.secrets == nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: openai_asr secret store unavailable", port.ErrSecretNotConfigured)
	}
	apiKey, err := a.secrets.GetProviderKey(ctx, valueobject.ASRProviderOpenAI)
	if err != nil {
		return port.AudioAlignmentResult{}, err
	}

	audioPath := strings.TrimSpace(req.AudioPath)
	if audioPath == "" {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: audioPath is required", port.ErrInvalidInput)
	}
	stat, err := os.Stat(audioPath)
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: stat audio file: %v", port.ErrAudioAlignFailed, err)
	}
	if !stat.Mode().IsRegular() || stat.Size() <= 0 {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: invalid audio file %s", port.ErrInvalidInput, audioPath)
	}
	if stat.Size() > valueobject.MaxCloudASRBytes {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: audio file %d bytes exceeds cloud ASR limit %d bytes", port.ErrMediaTooLarge, stat.Size(), valueobject.MaxCloudASRBytes)
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = valueobject.DefaultOpenAIASRModel
	}
	if err := valueobject.ValidateAudioNodeExtraParams(model, req.BaseURL); err != nil {
		return port.AudioAlignmentResult{}, err
	}

	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL != "" {
		validated, valErr := valueobject.ValidateAudioBaseURL(baseURL)
		if valErr != nil {
			return port.AudioAlignmentResult{}, valErr
		}
		baseURL = validated
	} else {
		baseURL = a.defaultBaseURL
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", filepath.Base(audioPath))
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: build multipart file: %v", port.ErrAudioAlignFailed, err)
	}
	f, err := os.Open(audioPath)
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: open audio file: %v", port.ErrAudioAlignFailed, err)
	}
	written, copyErr := io.Copy(part, io.LimitReader(f, valueobject.MaxCloudASRBytes+1))
	_ = f.Close()
	if copyErr != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: read audio file: %v", port.ErrAudioAlignFailed, copyErr)
	}
	if written <= 0 || written > valueobject.MaxCloudASRBytes {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: audio file exceeds cloud ASR limit", port.ErrMediaTooLarge)
	}

	if err := writer.WriteField("model", model); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: write model field: %v", port.ErrAudioAlignFailed, err)
	}
	if err := writer.WriteField("response_format", "verbose_json"); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: write response_format field: %v", port.ErrAudioAlignFailed, err)
	}
	if err := writer.WriteField("timestamp_granularities[]", "word"); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: write granularity word: %v", port.ErrAudioAlignFailed, err)
	}
	if err := writer.WriteField("timestamp_granularities[]", "segment"); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: write granularity segment: %v", port.ErrAudioAlignFailed, err)
	}
	if lang := primaryLanguageTag(req.Language); lang != "" {
		if err := writer.WriteField("language", lang); err != nil {
			return port.AudioAlignmentResult{}, fmt.Errorf("%w: write language field: %v", port.ErrAudioAlignFailed, err)
		}
	}
	if prompt := truncateRunesText(strings.TrimSpace(req.PromptText), maxASRPromptRunes); prompt != "" {
		if err := writer.WriteField("prompt", prompt); err != nil {
			return port.AudioAlignmentResult{}, fmt.Errorf("%w: write prompt field: %v", port.ErrAudioAlignFailed, err)
		}
	}
	if err := writer.Close(); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: close multipart body: %v", port.ErrAudioAlignFailed, err)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/audio/transcriptions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: build request: %v", port.ErrAudioAlignFailed, err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", writer.FormDataContentType())
	httpReq.Header.Set("Accept", "application/json")

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: %s", port.ErrAudioAlignFailed, redactSecret(err.Error(), apiKey))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxASRErrorBodyBytes))
		msg := truncateRunesText(redactSecret(strings.TrimSpace(string(errBody)), apiKey), maxASRErrorRunes)
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: http %d: %s", port.ErrAudioAlignFailed, resp.StatusCode, msg)
	}

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: read response: %s", port.ErrAudioAlignFailed, redactSecret(err.Error(), apiKey))
	}
	return parseOpenAIVerboseJSON(payload, req.DurationMs, req.Language)
}

type openAIVerboseResponse struct {
	Language string                 `json:"language"`
	Duration float64                `json:"duration"`
	Text     string                 `json:"text"`
	Segments []openAIVerboseSegment `json:"segments"`
	Words    []openAIVerboseWord    `json:"words"`
}

type openAIVerboseSegment struct {
	Text  string              `json:"text"`
	Start float64             `json:"start"`
	End   float64             `json:"end"`
	Words []openAIVerboseWord `json:"words"`
}

type openAIVerboseWord struct {
	Word  string  `json:"word"`
	Text  string  `json:"text"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

func parseOpenAIVerboseJSON(raw []byte, durationMs int64, fallbackLang string) (port.AudioAlignmentResult, error) {
	var doc openAIVerboseResponse
	if err := json.Unmarshal(raw, &doc); err != nil {
		return port.AudioAlignmentResult{}, fmt.Errorf("%w: decode cloud ASR json: %v", port.ErrAudioAlignFailed, err)
	}
	if durationMs <= 0 && doc.Duration > 0 {
		durationMs = secToMs(doc.Duration)
	}
	if durationMs <= 0 {
		durationMs = 1
	}

	topWords := make([]valueobject.TimingWord, 0, len(doc.Words))
	var prevTopStart int64
	for _, w := range doc.Words {
		txt := strings.TrimSpace(w.Word)
		if txt == "" {
			txt = strings.TrimSpace(w.Text)
		}
		if txt == "" {
			continue
		}
		ws, we, ok := clampInterval(secToMs(w.Start), secToMs(w.End), prevTopStart, 0, durationMs)
		if !ok {
			continue
		}
		prevTopStart = ws
		topWords = append(topWords, valueobject.TimingWord{
			Text:    txt,
			StartMs: ws,
			EndMs:   we,
		})
	}

	segments := make([]valueobject.TimingSegment, 0, len(doc.Segments))
	var prevSegStart int64
	hasWords := false

	for _, s := range doc.Segments {
		txt := strings.TrimSpace(s.Text)
		if txt == "" {
			continue
		}
		ss, se, ok := clampInterval(secToMs(s.Start), secToMs(s.End), prevSegStart, 0, durationMs)
		if !ok {
			continue
		}
		prevSegStart = ss
		segWords := make([]valueobject.TimingWord, 0, len(s.Words))
		prevWStart := ss
		for _, w := range s.Words {
			wtxt := strings.TrimSpace(w.Word)
			if wtxt == "" {
				wtxt = strings.TrimSpace(w.Text)
			}
			if wtxt == "" {
				continue
			}
			ws, we, wok := clampInterval(secToMs(w.Start), secToMs(w.End), prevWStart, ss, se)
			if !wok {
				continue
			}
			prevWStart = ws
			segWords = append(segWords, valueobject.TimingWord{
				Text:    wtxt,
				StartMs: ws,
				EndMs:   we,
			})
		}
		if len(segWords) > 0 {
			hasWords = true
		}
		segments = append(segments, valueobject.TimingSegment{
			Index:   len(segments),
			Text:    txt,
			StartMs: ss,
			EndMs:   se,
			Words:   segWords,
		})
	}

	if len(segments) > 0 && !hasWords && len(topWords) > 0 {
		wIdx := 0
		for i := range segments {
			seg := &segments[i]
			prevWStart := seg.StartMs
			for wIdx < len(topWords) {
				w := topWords[wIdx]
				if i+1 < len(segments) && w.StartMs >= segments[i+1].StartMs {
					break
				}
				wIdx++
				ws, we, ok := clampInterval(w.StartMs, w.EndMs, prevWStart, seg.StartMs, seg.EndMs)
				if !ok {
					continue
				}
				prevWStart = ws
				seg.Words = append(seg.Words, valueobject.TimingWord{
					Text:    w.Text,
					StartMs: ws,
					EndMs:   we,
				})
				hasWords = true
			}
		}
	}

	if len(segments) == 0 && len(topWords) > 0 {
		segments = groupCloudWords(topWords, durationMs)
		hasWords = len(segments) > 0
	} else if len(segments) == 0 && strings.TrimSpace(doc.Text) != "" {
		segments = valueobject.BuildProportionalSegments(doc.Text, durationMs)
	}

	lang := strings.TrimSpace(doc.Language)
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
		Source:      valueobject.TimingAlignCloudASR,
		Granularity: gran,
		Language:    lang,
		Segments:    segments,
	}, nil
}

func groupCloudWords(words []valueobject.TimingWord, durationMs int64) []valueobject.TimingSegment {
	const maxWordsPerSeg = 18
	const pauseSplitMs = int64(500)
	var segments []valueobject.TimingSegment
	var cur []valueobject.TimingWord

	flush := func() {
		if len(cur) == 0 {
			return
		}
		startMs := cur[0].StartMs
		endMs := cur[len(cur)-1].EndMs
		if endMs > durationMs {
			endMs = durationMs
		}
		if endMs <= startMs {
			cur = nil
			return
		}
		parts := make([]string, len(cur))
		for i, w := range cur {
			parts[i] = w.Text
		}
		segments = append(segments, valueobject.TimingSegment{
			Index:   len(segments),
			Text:    strings.TrimSpace(strings.Join(parts, " ")),
			StartMs: startMs,
			EndMs:   endMs,
			Words:   append([]valueobject.TimingWord(nil), cur...),
		})
		cur = nil
	}

	for _, w := range words {
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			if len(cur) >= maxWordsPerSeg || w.StartMs-prev.EndMs >= pauseSplitMs {
				flush()
			}
		}
		cur = append(cur, w)
	}
	flush()
	return segments
}

func secToMs(sec float64) int64 {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return 0
	}
	return int64(math.Round(sec * 1000))
}

func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}
