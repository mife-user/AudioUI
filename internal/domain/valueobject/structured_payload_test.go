package valueobject

import (
	"bytes"
	"errors"
	"testing"
)

func TestValidateStructuredPayload(t *testing.T) {
	validTopics := []byte(`{"topics":[{"title":"a","angle":"a","hook":"a","extra":1},{"title":"b","angle":"b","hook":"b"},{"title":"c","angle":"c","hook":"c"}],"extra":true}`)
	if err := ValidateStructuredPayload(OutputKindTopics, validTopics); err != nil {
		t.Fatalf("valid topics: %v", err)
	}
	validScript := []byte(`{"title":"脚本","scenes":[{"narration":"旁白","duration":0,"extra":true}]}`)
	if err := ValidateStructuredPayload(OutputKindScript, validScript); err != nil {
		t.Fatalf("valid script: %v", err)
	}
	validImageManifest := []byte(`{"schemaVersion":1,"kind":"image_asset","mediaArtifactId":"sha256:abc","sourceMode":"local_import","format":"png","mimeType":"image/png","width":1280,"height":720,"sizeBytes":1024,"createdAt":"2026-11-29T00:00:00Z"}`)
	if err := ValidateStructuredPayload(OutputKindImageAsset, validImageManifest); err != nil {
		t.Fatalf("valid image manifest: %v", err)
	}
	validVideoManifest := []byte(`{"schemaVersion":1,"kind":"video_asset","mediaArtifactId":"sha256:def","provider":"seedance","model":"doubao-seedance-1-5-pro-251215","providerTaskId":"cgt-1","taskId":"mt_1","prompt":"hello","resolution":"720p","aspectRatio":"16:9","requestedDurationSec":5,"stream":{"formatName":"mp4","durationMs":5000,"sizeBytes":4096,"video":{"codec":"h264","width":1280,"height":720,"durationMs":5000}},"createdAt":"2026-11-29T00:00:00Z"}`)
	if err := ValidateStructuredPayload(OutputKindVideoAsset, validVideoManifest); err != nil {
		t.Fatalf("valid video manifest: %v", err)
	}
	validTimingManifest := []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"word","alignSource":"edge_tts_boundary","language":"zh-CN","segments":[{"index":0,"text":"你好世界","startMs":0,"endMs":3000,"words":[{"text":"你好","startMs":0,"endMs":1500},{"text":"世界","startMs":1500,"endMs":3000}]}],"beats":[{"atMs":500,"strength":0.8},{"atMs":1500,"strength":0.9}],"createdAt":"2026-12-02T00:00:00Z"}`)
	if err := ValidateStructuredPayload(OutputKindTiming, validTimingManifest); err != nil {
		t.Fatalf("valid timing manifest: %v", err)
	}
	validDurationOnlyTiming := []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"duration_only","alignSource":"estimated_proportional","segments":[],"createdAt":"2026-12-02T00:00:00Z"}`)
	if err := ValidateStructuredPayload(OutputKindTiming, validDurationOnlyTiming); err != nil {
		t.Fatalf("valid duration_only timing manifest: %v", err)
	}
	validAudioBundle := []byte(`{"schemaVersion":1,"kind":"audio_bundle","mediaArtifactId":"sha256:aud","timingArtifactId":"sha256:tim","srtArtifactId":"sha256:srt","sourceMode":"tts","provider":"edge_tts","model":"edge-neural","voice":"zh-CN-XiaoxiaoNeural","speed":1,"format":"mp3","mimeType":"audio/mpeg","durationMs":3000,"sizeBytes":12000,"stream":{"formatName":"mp3","durationMs":3000,"sizeBytes":12000,"audio":{"codec":"mp3","sampleRate":24000,"channels":1,"durationMs":3000}},"createdAt":"2026-12-02T00:00:00Z"}`)
	if err := ValidateStructuredPayload(OutputKindAudioBundle, validAudioBundle); err != nil {
		t.Fatalf("valid audio_bundle manifest: %v", err)
	}
	for _, test := range []struct {
		kind    OutputKind
		payload []byte
	}{
		{OutputKindTopics, []byte(`{"topics":[{"title":"a","angle":"a","hook":"a"}]}`)},
		{OutputKindTopics, []byte(`{"topics":[{"title":"a","angle":"a","hook":"a"},{"title":"b","angle":"b","hook":"b"},{"title":3,"angle":"c","hook":"c"}]}`)},
		{OutputKindScript, []byte(`{"title":"脚本","scenes":[{"narration":"旁白","duration":"1"}]}`)},
		{OutputKindScript, []byte(`{"title":"脚本","scenes":[]}`)},
		{OutputKindScript, []byte(`{"title":"脚本","scenes":[{"narration":"旁白","duration":1}]} {}`)},
		{OutputKindImageAsset, []byte(`{"schemaVersion":1,"kind":"image_asset","mediaArtifactId":"sha256:abc","sourceMode":"extract_frame","format":"png","mimeType":"image/png","width":1280,"height":720,"sizeBytes":1024,"createdAt":"2026-11-29T00:00:00Z"}`)},
		{OutputKindVideoAsset, []byte(`{"schemaVersion":1,"kind":"video_asset","mediaArtifactId":"sha256:def","provider":"seedance"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"word","alignSource":"edge_tts_boundary","segments":[],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"word","alignSource":"edge_tts_boundary","segments":[{"index":0,"text":"缺词锚点","startMs":0,"endMs":1000}],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"duration_only","alignSource":"estimated_proportional","segments":[{"index":0,"text":"不应有段","startMs":0,"endMs":1000}],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"segment","alignSource":"srt_import","segments":[{"index":0,"text":"超界","startMs":0,"endMs":4000}],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"word","alignSource":"edge_tts_boundary","segments":[{"index":0,"text":"越界词","startMs":100,"endMs":1000,"words":[{"text":"词","startMs":50,"endMs":500}]}],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"duration_only","alignSource":"estimated_proportional","segments":[],"beats":[{"atMs":500,"strength":"bad"}],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindTiming, []byte(`{"schemaVersion":1,"kind":"timing","audioArtifactId":"sha256:aud","durationMs":3000,"granularity":"duration_only","alignSource":"estimated_proportional","segments":[],"beats":[{"atMs":500,"strength":-0.5}],"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindAudioBundle, []byte(`{"schemaVersion":1,"kind":"audio_bundle","mediaArtifactId":"sha256:aud","timingArtifactId":"sha256:tim","srtArtifactId":"sha256:srt","sourceMode":"tts","format":"mp3","mimeType":"audio/mpeg","durationMs":3000,"sizeBytes":12000,"stream":{"formatName":"mp3","durationMs":3000,"sizeBytes":12000,"audio":{"codec":"mp3","durationMs":3000}},"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindAudioBundle, []byte(`{"schemaVersion":1,"kind":"audio_bundle","mediaArtifactId":"sha256:aud","timingArtifactId":"sha256:tim","srtArtifactId":"sha256:srt","sourceMode":"local_import","format":"exe","mimeType":"audio/mpeg","durationMs":3000,"sizeBytes":12000,"stream":{"formatName":"mp3","durationMs":3000,"sizeBytes":12000,"audio":{"codec":"mp3","durationMs":3000}},"createdAt":"2026-12-02T00:00:00Z"}`)},
		{OutputKindAudioBundle, []byte(`{"schemaVersion":1,"kind":"audio_bundle","mediaArtifactId":"sha256:aud","timingArtifactId":"sha256:tim","sourceMode":"local_import","format":"mp3","mimeType":"audio/mpeg","durationMs":3000,"sizeBytes":12000,"stream":{"formatName":"mp3","durationMs":3000,"sizeBytes":12000,"audio":{"codec":"mp3","durationMs":3000}},"createdAt":"2026-12-02T00:00:00Z"}`)},
	} {
		if err := ValidateStructuredPayload(test.kind, test.payload); !errors.Is(err, ErrSchemaInvalid) {
			t.Errorf("ValidateStructuredPayload(%s) error = %v, want SCHEMA_INVALID", test.kind, err)
		}
	}
	if err := ValidateStructuredPayload(OutputKindSceneDSL, []byte(`{}`)); !errors.Is(err, ErrUnsupportedOutput) {
		t.Fatalf("scene_dsl error = %v, want UNSUPPORTED_UNTIL_M3", err)
	}
}

func TestCanonicalJSONSortsKeysWithoutLosingNumberPrecision(t *testing.T) {
	first, err := CanonicalJSON([]byte(` {"z":1,"a":90071992547409931234567890,"html":"<"} `))
	if err != nil {
		t.Fatal(err)
	}
	second, err := CanonicalJSON([]byte(`{"html":"<","a":90071992547409931234567890,"z":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) || string(first) != `{"a":90071992547409931234567890,"html":"<","z":1}` {
		t.Fatalf("canonical values differ or lost precision: %s / %s", first, second)
	}
}
