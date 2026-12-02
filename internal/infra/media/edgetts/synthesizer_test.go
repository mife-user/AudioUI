package edgetts

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

type fakeWSFrame struct {
	isBinary bool
	payload  []byte
}

type fakeWSConn struct {
	written [][]byte
	frames  []fakeWSFrame
	idx     int
}

func (f *fakeWSConn) WriteText(_ context.Context, payload []byte) error {
	f.written = append(f.written, append([]byte(nil), payload...))
	return nil
}

func (f *fakeWSConn) ReadFrame(ctx context.Context) (bool, []byte, error) {
	if err := ctx.Err(); err != nil {
		return false, nil, err
	}
	if f.idx >= len(f.frames) {
		return false, nil, errors.New("unexpected end of frames")
	}
	frame := f.frames[f.idx]
	f.idx++
	return frame.isBinary, frame.payload, nil
}

func (f *fakeWSConn) Close() error { return nil }

func makeAudioBinaryFrame(audio []byte) fakeWSFrame {
	header := []byte("X-RequestId:abc\r\nContent-Type:audio/mpeg\r\nPath:audio\r\n")
	buf := make([]byte, 2+len(header)+len(audio))
	binary.BigEndian.PutUint16(buf[:2], uint16(len(header)))
	copy(buf[2:], header)
	copy(buf[2+len(header):], audio)
	return fakeWSFrame{isBinary: true, payload: buf}
}

func TestEdgeTTSSynthesizeWithBoundariesChunkingAndXMLEscaping(t *testing.T) {
	var dialedURLs []string
	var conns []*fakeWSConn

	fixedNow := time.Date(2026, 12, 2, 10, 3, 0, 0, time.UTC)
	synth := NewSynthesizer(Options{
		Now:       func() time.Time { return fixedNow },
		ChunkSize: 12,
		Dial: func(_ context.Context, wsURL string, headers http.Header) (WSConn, error) {
			dialedURLs = append(dialedURLs, wsURL)
			if headers.Get("Origin") == "" {
				t.Errorf("missing Origin header")
			}
			chunkIndex := len(conns)
			var conn *fakeWSConn
			if chunkIndex == 0 {
				conn = &fakeWSConn{
					frames: []fakeWSFrame{
						{
							isBinary: false,
							payload:  []byte("Path:audio.metadata\r\n\r\n{\"Metadata\":[{\"Type\":\"WordBoundary\",\"Data\":{\"Offset\":0,\"Duration\":5000000,\"text\":{\"Text\":\"A&B\"}}},{\"Type\":\"SentenceBoundary\",\"Data\":{\"Offset\":0,\"Duration\":10000000,\"text\":{\"Text\":\"A&B<tag>\"}}}]}"),
						},
						makeAudioBinaryFrame([]byte("MP3_PART_1")),
						{isBinary: false, payload: []byte("Path:turn.end\r\n\r\n")},
					},
				}
			} else {
				conn = &fakeWSConn{
					frames: []fakeWSFrame{
						{
							isBinary: false,
							payload:  []byte("Path:audio.metadata\r\n\r\n{\"Metadata\":[{\"Type\":\"WordBoundary\",\"Data\":{\"Offset\":0,\"Duration\":6000000,\"text\":{\"Text\":\"第二句\"}}}]}"),
						},
						makeAudioBinaryFrame([]byte("MP3_PART_2")),
						{isBinary: false, payload: []byte("Path:turn.end\r\n\r\n")},
					},
				}
			}
			conns = append(conns, conn)
			return conn, nil
		},
	})

	outPath := filepath.Join(t.TempDir(), "out.mp3")
	res, err := synth.Synthesize(context.Background(), port.TTSSynthesisRequest{
		TaskID:     "mt_1",
		Voice:      "zh-CN-XiaoxiaoNeural",
		Language:   "zh-CN",
		Text:       "A&B<tag>测试。第二句继续。",
		Speed:      1.2,
		PitchHz:    5,
		VolumePct:  -10,
		Format:     valueobject.AudioFormatMP3,
		OutputPath: outPath,
	})
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if len(conns) != 2 {
		t.Fatalf("expected 2 chunk sessions, got %d", len(conns))
	}
	// Verify Sec-MS-GEC determinism
	if !strings.Contains(dialedURLs[0], "Sec-MS-GEC="+GenerateSecMSGEC(fixedNow)) {
		t.Fatalf("missing Sec-MS-GEC token in %s", dialedURLs[0])
	}
	// Verify SSML XML escaping prevented tag injection
	ssmlFrame := string(conns[0].written[1])
	if !strings.Contains(ssmlFrame, "A&amp;B&lt;tag&gt;") || !strings.Contains(ssmlFrame, "rate='+20%'") || !strings.Contains(ssmlFrame, "pitch='+5Hz'") {
		t.Fatalf("unexpected SSML frame:\n%s", ssmlFrame)
	}
	// Verify combined MP3 bytes
	gotBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(gotBytes) != "MP3_PART_1MP3_PART_2" {
		t.Fatalf("output bytes = %q, want MP3_PART_1MP3_PART_2", string(gotBytes))
	}
	// Verify second chunk word timestamp offset by first chunk end (1000ms)
	if len(res.Words) != 2 || res.Words[0].StartMs != 0 || res.Words[0].EndMs != 500 ||
		res.Words[1].StartMs != 1000 || res.Words[1].EndMs != 1600 {
		t.Fatalf("unexpected word boundaries: %+v", res.Words)
	}
	if len(res.Sentences) != 1 || res.Sentences[0].EndMs != 1000 {
		t.Fatalf("unexpected sentence boundaries: %+v", res.Sentences)
	}
}

func TestEdgeTTSSynthesizeErrors(t *testing.T) {
	synth := NewSynthesizer(Options{
		Dial: func(_ context.Context, _ string, _ http.Header) (WSConn, error) {
			return &fakeWSConn{
				frames: []fakeWSFrame{
					{isBinary: false, payload: []byte("Path:turn.end\r\n\r\n")},
				},
			}, nil
		},
	})
	if _, err := synth.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       "   ",
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "empty.mp3"),
	}); !errors.Is(err, port.ErrAudioTextEmpty) {
		t.Fatalf("blank text err = %v, want AUDIO_TEXT_EMPTY", err)
	}
	if _, err := synth.Synthesize(context.Background(), port.TTSSynthesisRequest{
		Text:       "你好",
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "empty_stream.mp3"),
	}); !errors.Is(err, port.ErrTTSSynthesisFailed) {
		t.Fatalf("empty audio stream err = %v, want TTS_SYNTHESIS_FAILED", err)
	}
}

func TestEdgeTTSSynthesizeChunkOffsetIncludesTrailingSilenceCBRDuration(t *testing.T) {
	session := 0
	// 8400 bytes at 48kbps CBR (6000 bytes/s) = 1400ms physical duration (1000ms speech + 400ms silence).
	cbrChunk1 := make([]byte, 8400)
	cbrChunk2 := make([]byte, 3600)

	synth := NewSynthesizer(Options{
		ChunkSize: 8,
		Dial: func(_ context.Context, _ string, _ http.Header) (WSConn, error) {
			idx := session
			session++
			if idx == 0 {
				return &fakeWSConn{
					frames: []fakeWSFrame{
						{
							isBinary: false,
							payload:  []byte("Path:audio.metadata\r\n\r\n{\"Metadata\":[{\"Type\":\"WordBoundary\",\"Data\":{\"Offset\":0,\"Duration\":10000000,\"text\":{\"Text\":\"第一段\"}}}]}"),
						},
						makeAudioBinaryFrame(cbrChunk1),
						{isBinary: false, payload: []byte("Path:turn.end\r\n\r\n")},
					},
				}, nil
			}
			return &fakeWSConn{
				frames: []fakeWSFrame{
					{
						isBinary: false,
						payload:  []byte("Path:audio.metadata\r\n\r\n{\"Metadata\":[{\"Type\":\"WordBoundary\",\"Data\":{\"Offset\":0,\"Duration\":5000000,\"text\":{\"Text\":\"第二段\"}}}]}"),
					},
					makeAudioBinaryFrame(cbrChunk2),
					{isBinary: false, payload: []byte("Path:turn.end\r\n\r\n")},
				},
			}, nil
		},
	})

	res, err := synth.Synthesize(context.Background(), port.TTSSynthesisRequest{
		TaskID:     "mt_cbr",
		Voice:      valueobject.DefaultEdgeTTSVoice,
		Text:       "第一段内容。第二段内容。",
		Format:     valueobject.AudioFormatMP3,
		OutputPath: filepath.Join(t.TempDir(), "cbr.mp3"),
	})
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if len(res.Words) != 2 {
		t.Fatalf("expected 2 words, got %+v", res.Words)
	}
	if res.Words[1].StartMs != 1400 || res.Words[1].EndMs != 1900 {
		t.Fatalf("second chunk offset = [%d, %d], want [1400, 1900] (including 400ms trailing silence)", res.Words[1].StartMs, res.Words[1].EndMs)
	}
}
