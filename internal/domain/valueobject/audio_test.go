package valueobject

import (
	"errors"
	"math"
	"net"
	"strings"
	"testing"
)

func TestListEdgeTTSVoicesAndNormalization(t *testing.T) {
	voices := ListEdgeTTSVoices()
	if len(voices) < 5 {
		t.Fatalf("expected built-in edge voices, got %d", len(voices))
	}
	if voices[0].ID != DefaultEdgeTTSVoice {
		t.Fatalf("first voice = %q, want default %q", voices[0].ID, DefaultEdgeTTSVoice)
	}
	voices[0].ID = "mutated"
	if ListEdgeTTSVoices()[0].ID != DefaultEdgeTTSVoice {
		t.Fatal("ListEdgeTTSVoices returned aliased slice")
	}

	got, err := NormalizeAndValidateAudioTTSInput(AudioTTSInputCheck{})
	if err != nil {
		t.Fatalf("default edge_tts input failed: %v", err)
	}
	if got.Provider != TTSProviderEdge || got.Voice != DefaultEdgeTTSVoice || got.Speed != 1.0 || got.Format != AudioFormatMP3 || got.Language != "zh-CN" {
		t.Fatalf("unexpected edge defaults: %+v", got)
	}

	custom, err := NormalizeAndValidateAudioTTSInput(AudioTTSInputCheck{
		Provider:  TTSProviderEdge,
		Voice:     "ja-JP-KeitaNeural",
		Speed:     1.25,
		PitchHz:   -10,
		VolumePct: 15,
		Format:    AudioFormatMP3,
	})
	if err != nil {
		t.Fatalf("custom edge voice failed: %v", err)
	}
	if custom.Language != "ja-JP" || custom.Speed != 1.25 {
		t.Fatalf("unexpected custom edge params: %+v", custom)
	}

	openai, err := NormalizeAndValidateAudioTTSInput(AudioTTSInputCheck{
		Provider: TTSProviderOpenAI,
		Model:    "gpt-4o-mini-tts",
		Voice:    "nova",
		Speed:    1.5,
		Format:   AudioFormatWAV,
		BaseURL:  "https://tts.example.com/v1/",
	})
	if err != nil {
		t.Fatalf("openai_tts input failed: %v", err)
	}
	if openai.BaseURL != "https://tts.example.com/v1" || openai.Format != AudioFormatWAV {
		t.Fatalf("unexpected openai params: %+v", openai)
	}
}

func TestAudioTTSValidationRejections(t *testing.T) {
	cases := []struct {
		name string
		in   AudioTTSInputCheck
		want error
	}{
		{name: "unknown provider", in: AudioTTSInputCheck{Provider: "mystery"}, want: ErrAudioModelUnsupported},
		{name: "edge non-mp3", in: AudioTTSInputCheck{Provider: TTSProviderEdge, Format: AudioFormatWAV}, want: ErrAudioParamInvalid},
		{name: "edge bad voice", in: AudioTTSInputCheck{Provider: TTSProviderEdge, Voice: "alloy"}, want: ErrAudioParamInvalid},
		{name: "speed too low", in: AudioTTSInputCheck{Speed: 0.4}, want: ErrAudioParamInvalid},
		{name: "speed too high", in: AudioTTSInputCheck{Speed: 2.1}, want: ErrAudioParamInvalid},
		{name: "speed NaN", in: AudioTTSInputCheck{Speed: math.NaN()}, want: ErrAudioParamInvalid},
		{name: "pitch out of range", in: AudioTTSInputCheck{PitchHz: 60}, want: ErrAudioParamInvalid},
		{name: "volume out of range", in: AudioTTSInputCheck{VolumePct: -60}, want: ErrAudioParamInvalid},
		{name: "openai bad format", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, Format: AudioFormatOGG}, want: ErrAudioParamInvalid},
		{name: "openai http url", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, BaseURL: "http://api.example.com/v1"}, want: ErrAudioParamInvalid},
		{name: "openai localhost url", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, BaseURL: "https://localhost/v1"}, want: ErrAudioParamInvalid},
		{name: "openai private ip", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, BaseURL: "https://192.168.1.10/v1"}, want: ErrAudioParamInvalid},
		{name: "openai cgnat ip", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, BaseURL: "https://100.64.1.1/v1"}, want: ErrAudioParamInvalid},
		{name: "openai userinfo url", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, BaseURL: "https://user:pass@api.example.com/v1"}, want: ErrAudioParamInvalid},
		{name: "openai pitch unsupported", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, PitchHz: 10}, want: ErrAudioParamInvalid},
		{name: "openai volume unsupported", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, VolumePct: -10}, want: ErrAudioParamInvalid},
		{name: "openai runes exceed 4096", in: AudioTTSInputCheck{Provider: TTSProviderOpenAI, RuneCount: MaxOpenAITTSInputRunes + 1}, want: ErrAudioParamInvalid},
	}
	for _, tc := range cases {
		if _, err := NormalizeAndValidateAudioTTSInput(tc.in); !errors.Is(err, tc.want) {
			t.Errorf("%s: got err=%v, want %v", tc.name, err, tc.want)
		}
	}

	if err := ValidateAudioNodeParams(AudioSourceLocalImport, "", "", "", 0, 0, 0, AudioFormatFLAC, "zh-CN", "", AudioAlignWhisperCLI); err != nil {
		t.Fatalf("valid local_import params rejected: %v", err)
	}
	if err := ValidateAudioNodeParams(AudioSourceMode("bad"), "", "", "", 0, 0, 0, "", "", "", ""); !errors.Is(err, ErrAudioParamInvalid) {
		t.Fatalf("expected invalid mode rejection, got %v", err)
	}
	if err := ValidateAudioNodeParams(AudioSourceTTS, TTSProviderEdge, "", DefaultEdgeTTSVoice, 1.0, 0, 0, AudioFormatWAV, "zh-CN", "", ""); !errors.Is(err, ErrAudioParamInvalid) {
		t.Fatalf("expected edge_tts wav rejection, got %v", err)
	}
	if err := ValidateAudioNodeParams(AudioSourceTTS, TTSProviderOpenAI, "tts-1", "alloy", 1.0, 5, 0, AudioFormatMP3, "", "", ""); !errors.Is(err, ErrAudioParamInvalid) {
		t.Fatalf("expected openai_tts pitchHz rejection, got %v", err)
	}
	if err := ValidateAudioNodeParams(AudioSourceTTS, TTSProviderOpenAI, "tts-1", "alloy", 1.0, 0, 0, AudioFormatOGG, "", "", ""); !errors.Is(err, ErrAudioParamInvalid) {
		t.Fatalf("expected openai_tts ogg rejection, got %v", err)
	}

	for _, disallowed := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.5", "169.254.169.254", "100.64.0.1", "198.18.0.1", "0.0.0.0", "::1", "::ffff:127.0.0.1"} {
		if !IsDisallowedAudioEndpointIP(net.ParseIP(disallowed)) {
			t.Errorf("IsDisallowedAudioEndpointIP(%s) = false, want true", disallowed)
		}
	}
	if IsDisallowedAudioEndpointIP(net.ParseIP("8.8.8.8")) {
		t.Errorf("IsDisallowedAudioEndpointIP(8.8.8.8) = true, want false")
	}
}

func TestSRTFormatParseAndProportionalSegments(t *testing.T) {
	segs := BuildProportionalSegments("第一句旁白！第二句继续说明。\n第三句总结", 6000)
	if len(segs) != 3 {
		t.Fatalf("expected 3 segments, got %d: %+v", len(segs), segs)
	}
	if segs[0].StartMs != 0 || segs[len(segs)-1].EndMs != 6000 {
		t.Fatalf("unexpected span: %+v", segs)
	}
	for i, s := range segs {
		if s.Index != i || s.EndMs <= s.StartMs {
			t.Fatalf("invalid segment %d: %+v", i, s)
		}
		if i > 0 && s.StartMs < segs[i-1].EndMs {
			t.Fatalf("overlapping segment %d: %+v", i, s)
		}
	}

	srt := FormatSRT(segs, 6000, "")
	if !strings.Contains(srt, "00:00:00,000 -->") || !strings.Contains(srt, "00:00:06,000") {
		t.Fatalf("unexpected formatted SRT:\n%s", srt)
	}
	parsed, err := ParseSRT("\uFEFF"+srt, 6000)
	if err != nil {
		t.Fatalf("ParseSRT roundtrip failed: %v", err)
	}
	if len(parsed) != 3 || parsed[0].Text != segs[0].Text || parsed[2].EndMs != 6000 {
		t.Fatalf("parsed SRT mismatch: %+v", parsed)
	}

	fallback := FormatSRT(nil, 2500, "")
	if !strings.Contains(fallback, "[纯音频]") || !strings.Contains(fallback, "00:00:02,500") {
		t.Fatalf("unexpected fallback SRT:\n%s", fallback)
	}

	// Ensure multi-paragraph text containing blank lines (\n\n) still roundtrips cleanly through ParseSRT.
	multiParaSRT := FormatSRT([]TimingSegment{
		{Index: 0, Text: "第一段\r\n\r\n   \n第二段", StartMs: 0, EndMs: 3000},
	}, 3000, "")
	parsedMulti, err := ParseSRT(multiParaSRT, 3000)
	if err != nil {
		t.Fatalf("ParseSRT multi-paragraph roundtrip failed: %v\nSRT:\n%s", err, multiParaSRT)
	}
	if len(parsedMulti) != 1 || parsedMulti[0].Text != "第一段\n第二段" {
		t.Fatalf("unexpected parsed multi-paragraph SRT: %+v", parsedMulti)
	}
	fallbackMultiSRT := FormatSRT(nil, 2000, "上游文案\n\n节点正文")
	parsedFallbackMulti, err := ParseSRT(fallbackMultiSRT, 2000)
	if err != nil || len(parsedFallbackMulti) != 1 || parsedFallbackMulti[0].Text != "上游文案\n节点正文" {
		t.Fatalf("fallback multi-paragraph roundtrip failed: parsed=%+v err=%v", parsedFallbackMulti, err)
	}

	// Clamp slight end drift within tolerance
	clamped, err := ParseSRT("1\n00:00:00,000 --> 00:00:03,120\n测试字幕\n", 3000)
	if err != nil || len(clamped) != 1 || clamped[0].EndMs != 3000 {
		t.Fatalf("expected clamped endMs=3000, got %+v err=%v", clamped, err)
	}

	// Reject inverted & out-of-bounds cues
	for _, bad := range []string{
		"",
		"1\n00:00:02,000 --> 00:00:01,000\n倒挂\n",
		"1\n00:00:02,000 --> 00:00:03,000\n第二句\n\n2\n00:00:01,000 --> 00:00:02,000\n乱序\n",
		"1\n00:00:05,000 --> 00:00:06,000\n超长\n",
	} {
		if _, err := ParseSRT(bad, 4000); !errors.Is(err, ErrSubtitleInvalid) {
			t.Errorf("ParseSRT(%q) err=%v, want SUBTITLE_INVALID", bad, err)
		}
	}
}

func TestValidateAudioNodeExtraParams(t *testing.T) {
	if err := ValidateAudioNodeExtraParams("", ""); err != nil {
		t.Fatalf("empty extra params should pass: %v", err)
	}
	if err := ValidateAudioNodeExtraParams("whisper-1", "https://api.example.com/v1"); err != nil {
		t.Fatalf("valid extra params should pass: %v", err)
	}
	if err := ValidateAudioNodeExtraParams("bad model!", ""); !errors.Is(err, ErrAudioModelUnsupported) {
		t.Fatalf("expected ErrAudioModelUnsupported, got %v", err)
	}
	if err := ValidateAudioNodeExtraParams("whisper-1", "http://127.0.0.1:8080/v1"); !errors.Is(err, ErrAudioParamInvalid) {
		t.Fatalf("expected ErrAudioParamInvalid for non-https loopback, got %v", err)
	}
}
