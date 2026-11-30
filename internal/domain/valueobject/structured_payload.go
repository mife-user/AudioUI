package valueobject

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
