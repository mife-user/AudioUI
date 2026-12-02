package valueobject

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

var (
	ErrSchemaInvalid     = errors.New("SCHEMA_INVALID")
	ErrUnsupportedOutput = errors.New("UNSUPPORTED_UNTIL_M3")
	ErrOutputKindInvalid = errors.New("OUTPUT_KIND_INVALID")
)

func ValidateStructuredPayload(kind OutputKind, payload []byte) error {
	if kind == OutputKindSceneDSL {
		return ErrUnsupportedOutput
	}
	value, err := decodeJSON(payload)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSchemaInvalid, err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: payload must be an object", ErrSchemaInvalid)
	}
	switch kind {
	case OutputKindTopics:
		return validateTopics(object)
	case OutputKindScript:
		return validateScript(object)
	case OutputKindImageAsset:
		return validateImageAssetManifest(object)
	case OutputKindVideoAsset:
		return validateVideoAssetManifest(object)
	case OutputKindAudioBundle:
		return validateAudioBundleManifest(object)
	case OutputKindTiming:
		return validateTimingManifest(object)
	default:
		return fmt.Errorf("%w: %q", ErrOutputKindInvalid, kind)
	}
}

func CanonicalJSON(payload []byte) ([]byte, error) {
	value, err := decodeJSON(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSchemaInvalid, err)
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSchemaInvalid, err)
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
}

func decodeJSON(payload []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("multiple JSON values")
		}
		return nil, err
	}
	return value, nil
}

func validateTopics(object map[string]any) error {
	topics, ok := object["topics"].([]any)
	if !ok || len(topics) < 3 || len(topics) > 10 {
		return fmt.Errorf("%w: topics must contain 3 to 10 candidates", ErrSchemaInvalid)
	}
	for i, value := range topics {
		candidate, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: topics[%d] must be an object", ErrSchemaInvalid, i)
		}
		for _, key := range []string{"title", "angle", "hook"} {
			if _, ok := candidate[key].(string); !ok {
				return fmt.Errorf("%w: topics[%d].%s must be a string", ErrSchemaInvalid, i, key)
			}
		}
	}
	return nil
}

func validateScript(object map[string]any) error {
	if _, ok := object["title"].(string); !ok {
		return fmt.Errorf("%w: title must be a string", ErrSchemaInvalid)
	}
	scenes, ok := object["scenes"].([]any)
	if !ok || len(scenes) == 0 {
		return fmt.Errorf("%w: scenes must contain at least one scene", ErrSchemaInvalid)
	}
	for i, value := range scenes {
		scene, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: scenes[%d] must be an object", ErrSchemaInvalid, i)
		}
		if _, ok := scene["narration"].(string); !ok {
			return fmt.Errorf("%w: scenes[%d].narration must be a string", ErrSchemaInvalid, i)
		}
		if _, ok := scene["duration"].(json.Number); !ok {
			return fmt.Errorf("%w: scenes[%d].duration must be a number", ErrSchemaInvalid, i)
		}
	}
	return nil
}

func validateImageAssetManifest(object map[string]any) error {
	if err := requireManifestHeader(object, OutputKindImageAsset); err != nil {
		return err
	}
	for _, key := range []string{"mediaArtifactId", "format", "mimeType", "createdAt"} {
		if err := requireNonEmptyStringField(object, key); err != nil {
			return err
		}
	}
	modeRaw, err := requireNonEmptyStringFieldValue(object, "sourceMode")
	if err != nil {
		return err
	}
	mode := ImageSourceMode(modeRaw)
	if !mode.Valid() {
		return fmt.Errorf("%w: invalid sourceMode %q", ErrSchemaInvalid, modeRaw)
	}
	if _, err := requirePositiveInt64Field(object, "width"); err != nil {
		return err
	}
	if _, err := requirePositiveInt64Field(object, "height"); err != nil {
		return err
	}
	if _, err := requirePositiveInt64Field(object, "sizeBytes"); err != nil {
		return err
	}
	if mode == ImageSourceExtractFrame {
		for _, key := range []string{"sourceNodeId", "sourceVideoAssetId", "extractMode"} {
			if err := requireNonEmptyStringField(object, key); err != nil {
				return err
			}
		}
		if _, err := requirePositiveInt64Field(object, "sourceVideoVersion"); err != nil {
			return err
		}
	}
	return nil
}

func validateVideoAssetManifest(object map[string]any) error {
	if err := requireManifestHeader(object, OutputKindVideoAsset); err != nil {
		return err
	}
	for _, key := range []string{"mediaArtifactId", "provider", "model", "providerTaskId", "taskId", "prompt", "resolution", "aspectRatio", "createdAt"} {
		if err := requireNonEmptyStringField(object, key); err != nil {
			return err
		}
	}
	if _, ok := object["requestedDurationSec"].(json.Number); !ok {
		return fmt.Errorf("%w: requestedDurationSec must be a number", ErrSchemaInvalid)
	}
	stream, ok := object["stream"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: stream must be an object", ErrSchemaInvalid)
	}
	video, ok := stream["video"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: stream.video must be an object", ErrSchemaInvalid)
	}
	if _, err := requirePositiveInt64Field(video, "width"); err != nil {
		return fmt.Errorf("%w: stream.video.%v", ErrSchemaInvalid, err)
	}
	if _, err := requirePositiveInt64Field(video, "height"); err != nil {
		return fmt.Errorf("%w: stream.video.%v", ErrSchemaInvalid, err)
	}
	return nil
}

func validateAudioBundleManifest(object map[string]any) error {
	if err := requireManifestHeader(object, OutputKindAudioBundle); err != nil {
		return err
	}
	for _, key := range []string{"mediaArtifactId", "timingArtifactId", "srtArtifactId", "format", "mimeType", "createdAt"} {
		if err := requireNonEmptyStringField(object, key); err != nil {
			return err
		}
	}
	formatRaw, _ := object["format"].(string)
	formatVal := AudioOutputFormat(formatRaw)
	if !formatVal.Valid() || string(formatVal) != formatRaw {
		return fmt.Errorf("%w: invalid audio format %q", ErrSchemaInvalid, formatRaw)
	}
	modeRaw, err := requireNonEmptyStringFieldValue(object, "sourceMode")
	if err != nil {
		return err
	}
	mode := AudioSourceMode(modeRaw)
	if !mode.Valid() {
		return fmt.Errorf("%w: invalid sourceMode %q", ErrSchemaInvalid, modeRaw)
	}
	if mode == AudioSourceTTS {
		if err := requireNonEmptyStringField(object, "provider"); err != nil {
			return err
		}
	}
	if _, err := requirePositiveInt64Field(object, "durationMs"); err != nil {
		return err
	}
	if _, err := requirePositiveInt64Field(object, "sizeBytes"); err != nil {
		return err
	}
	stream, ok := object["stream"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: stream must be an object", ErrSchemaInvalid)
	}
	audio, ok := stream["audio"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: stream.audio must be an object", ErrSchemaInvalid)
	}
	if _, err := requireNonNegativeInt64Field(audio, "durationMs"); err != nil {
		return fmt.Errorf("%w: stream.audio.%v", ErrSchemaInvalid, err)
	}
	return nil
}

func validateTimingManifest(object map[string]any) error {
	if err := requireManifestHeader(object, OutputKindTiming); err != nil {
		return err
	}
	for _, key := range []string{"audioArtifactId", "createdAt"} {
		if err := requireNonEmptyStringField(object, key); err != nil {
			return err
		}
	}
	durationMs, err := requirePositiveInt64Field(object, "durationMs")
	if err != nil {
		return err
	}
	granRaw, err := requireNonEmptyStringFieldValue(object, "granularity")
	if err != nil {
		return err
	}
	gran := TimingGranularity(granRaw)
	if !gran.Valid() {
		return fmt.Errorf("%w: invalid granularity %q", ErrSchemaInvalid, granRaw)
	}
	srcRaw, err := requireNonEmptyStringFieldValue(object, "alignSource")
	if err != nil {
		return err
	}
	if !TimingAlignSource(srcRaw).Valid() {
		return fmt.Errorf("%w: invalid alignSource %q", ErrSchemaInvalid, srcRaw)
	}

	rawSegments, ok := object["segments"].([]any)
	if !ok {
		return fmt.Errorf("%w: segments must be an array", ErrSchemaInvalid)
	}
	if gran == TimingGranularityDurationOnly && len(rawSegments) != 0 {
		return fmt.Errorf("%w: segments must be empty for granularity %q", ErrSchemaInvalid, gran)
	}
	if gran != TimingGranularityDurationOnly && len(rawSegments) == 0 {
		return fmt.Errorf("%w: segments must be non-empty for granularity %q", ErrSchemaInvalid, gran)
	}
	var prevSegStart int64
	totalWords := 0
	for i, item := range rawSegments {
		seg, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: segments[%d] must be an object", ErrSchemaInvalid, i)
		}
		idx, err := requireNonNegativeInt64Field(seg, "index")
		if err != nil || int(idx) != i {
			return fmt.Errorf("%w: segments[%d].index must equal %d", ErrSchemaInvalid, i, i)
		}
		if err := requireNonEmptyStringField(seg, "text"); err != nil {
			return fmt.Errorf("%w: segments[%d].%v", ErrSchemaInvalid, i, err)
		}
		segStart, err := requireNonNegativeInt64Field(seg, "startMs")
		if err != nil {
			return fmt.Errorf("%w: segments[%d].%v", ErrSchemaInvalid, i, err)
		}
		segEnd, err := requirePositiveInt64Field(seg, "endMs")
		if err != nil {
			return fmt.Errorf("%w: segments[%d].%v", ErrSchemaInvalid, i, err)
		}
		if segEnd <= segStart || segEnd > durationMs {
			return fmt.Errorf("%w: segments[%d] interval [%d, %d] out of bounds [0, %d]", ErrSchemaInvalid, i, segStart, segEnd, durationMs)
		}
		if i > 0 && segStart < prevSegStart {
			return fmt.Errorf("%w: segments[%d].startMs %d precedes previous %d", ErrSchemaInvalid, i, segStart, prevSegStart)
		}
		prevSegStart = segStart

		if rawWords, hasWords := seg["words"]; hasWords && rawWords != nil {
			words, ok := rawWords.([]any)
			if !ok {
				return fmt.Errorf("%w: segments[%d].words must be an array", ErrSchemaInvalid, i)
			}
			totalWords += len(words)
			var prevWordStart int64
			for j, wItem := range words {
				word, ok := wItem.(map[string]any)
				if !ok {
					return fmt.Errorf("%w: segments[%d].words[%d] must be an object", ErrSchemaInvalid, i, j)
				}
				if err := requireNonEmptyStringField(word, "text"); err != nil {
					return fmt.Errorf("%w: segments[%d].words[%d].%v", ErrSchemaInvalid, i, j, err)
				}
				wStart, err := requireNonNegativeInt64Field(word, "startMs")
				if err != nil {
					return fmt.Errorf("%w: segments[%d].words[%d].%v", ErrSchemaInvalid, i, j, err)
				}
				wEnd, err := requirePositiveInt64Field(word, "endMs")
				if err != nil {
					return fmt.Errorf("%w: segments[%d].words[%d].%v", ErrSchemaInvalid, i, j, err)
				}
				if wStart < segStart || wEnd <= wStart || wEnd > segEnd {
					return fmt.Errorf("%w: segments[%d].words[%d] interval [%d, %d] out of segment [%d, %d]", ErrSchemaInvalid, i, j, wStart, wEnd, segStart, segEnd)
				}
				if j > 0 && wStart < prevWordStart {
					return fmt.Errorf("%w: segments[%d].words[%d].startMs %d precedes previous %d", ErrSchemaInvalid, i, j, wStart, prevWordStart)
				}
				prevWordStart = wStart
			}
		}
	}
	if gran == TimingGranularityWord && totalWords == 0 {
		return fmt.Errorf("%w: granularity %q requires at least one word boundary", ErrSchemaInvalid, gran)
	}

	if rawBeats, hasBeats := object["beats"]; hasBeats && rawBeats != nil {
		beats, ok := rawBeats.([]any)
		if !ok {
			return fmt.Errorf("%w: beats must be an array", ErrSchemaInvalid)
		}
		var prevBeat int64 = -1
		for k, bItem := range beats {
			beat, ok := bItem.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: beats[%d] must be an object", ErrSchemaInvalid, k)
			}
			atMs, err := requireNonNegativeInt64Field(beat, "atMs")
			if err != nil {
				return fmt.Errorf("%w: beats[%d].%v", ErrSchemaInvalid, k, err)
			}
			if atMs > durationMs {
				return fmt.Errorf("%w: beats[%d].atMs %d exceeds durationMs %d", ErrSchemaInvalid, k, atMs, durationMs)
			}
			if k > 0 && atMs <= prevBeat {
				return fmt.Errorf("%w: beats[%d].atMs %d must strictly increase after %d", ErrSchemaInvalid, k, atMs, prevBeat)
			}
			if rawStrength, hasStrength := beat["strength"]; hasStrength && rawStrength != nil {
				num, ok := rawStrength.(json.Number)
				if !ok {
					return fmt.Errorf("%w: beats[%d].strength must be a number", ErrSchemaInvalid, k)
				}
				val, err := num.Float64()
				if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
					return fmt.Errorf("%w: beats[%d].strength must be a non-negative finite number", ErrSchemaInvalid, k)
				}
			}
			prevBeat = atMs
		}
	}
	return nil
}

func requireManifestHeader(object map[string]any, expectedKind OutputKind) error {
	verNum, ok := object["schemaVersion"].(json.Number)
	if !ok {
		return fmt.Errorf("%w: schemaVersion must be a number", ErrSchemaInvalid)
	}
	ver, err := verNum.Int64()
	if err != nil || ver != 1 {
		return fmt.Errorf("%w: schemaVersion must be 1", ErrSchemaInvalid)
	}
	kindVal, ok := object["kind"].(string)
	if !ok || OutputKind(kindVal) != expectedKind {
		return fmt.Errorf("%w: kind must be %q", ErrSchemaInvalid, expectedKind)
	}
	return nil
}

func requireNonEmptyStringField(object map[string]any, key string) error {
	_, err := requireNonEmptyStringFieldValue(object, key)
	return err
}

func requireNonEmptyStringFieldValue(object map[string]any, key string) (string, error) {
	val, ok := object[key].(string)
	if !ok || len(val) == 0 {
		return "", fmt.Errorf("%w: %s must be a non-empty string", ErrSchemaInvalid, key)
	}
	return val, nil
}

func requirePositiveInt64Field(object map[string]any, key string) (int64, error) {
	num, ok := object[key].(json.Number)
	if !ok {
		return 0, fmt.Errorf("%w: %s must be a number", ErrSchemaInvalid, key)
	}
	val, err := num.Int64()
	if err != nil || val <= 0 {
		return 0, fmt.Errorf("%w: %s must be > 0", ErrSchemaInvalid, key)
	}
	return val, nil
}

func requireNonNegativeInt64Field(object map[string]any, key string) (int64, error) {
	num, ok := object[key].(json.Number)
	if !ok {
		return 0, fmt.Errorf("%w: %s must be a number", ErrSchemaInvalid, key)
	}
	val, err := num.Int64()
	if err != nil || val < 0 {
		return 0, fmt.Errorf("%w: %s must be >= 0", ErrSchemaInvalid, key)
	}
	return val, nil
}
