package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

const secretFileMagic = "AUDPAPI1"

type secretEntry struct {
	APIKey     string `json:"apiKey"`
	MaskedHint string `json:"maskedHint"`
	UpdatedAt  string `json:"updatedAt"`
}

type secretPayload struct {
	Version   int                    `json:"version"`
	Providers map[string]secretEntry `json:"providers"`
}

// DPAPISecretStore encrypts provider API credentials with Windows DPAPI
// and stores them atomically in <exe>/data/secrets.dpapi.
type DPAPISecretStore struct {
	filePath string
	mu       sync.Mutex
}

func NewDPAPISecretStore(filePath string) *DPAPISecretStore {
	return &DPAPISecretStore{filePath: filePath}
}

func (s *DPAPISecretStore) GetProviderKey(ctx context.Context, provider string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	normalized, err := normalizeProvider(provider)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, err := s.loadLocked()
	if err != nil {
		return "", err
	}
	entry, ok := payload.Providers[normalized]
	if !ok || strings.TrimSpace(entry.APIKey) == "" {
		return "", fmt.Errorf("%w: %s", port.ErrSecretNotConfigured, normalized)
	}
	return entry.APIKey, nil
}

func (s *DPAPISecretStore) SetProviderKey(ctx context.Context, provider, apiKey string) (valueobject.ProviderCredentialStatus, error) {
	if err := ctx.Err(); err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	normalized, err := normalizeProvider(provider)
	if err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	cleaned, err := validateAPIKey(apiKey)
	if err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, err := s.loadLocked()
	if err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	if payload.Providers == nil {
		payload.Providers = make(map[string]secretEntry)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	hint := maskKey(cleaned)
	payload.Providers[normalized] = secretEntry{
		APIKey:     cleaned,
		MaskedHint: hint,
		UpdatedAt:  now,
	}
	if err := s.saveLocked(payload); err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	return valueobject.ProviderCredentialStatus{
		Provider:   normalized,
		Configured: true,
		MaskedHint: hint,
		UpdatedAt:  now,
	}, nil
}

func (s *DPAPISecretStore) DeleteProviderKey(ctx context.Context, provider string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	normalized, err := normalizeProvider(provider)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Lstat(s.filePath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	payload, err := s.loadLocked()
	if err != nil {
		return err
	}
	if _, exists := payload.Providers[normalized]; !exists {
		return nil
	}
	delete(payload.Providers, normalized)
	return s.saveLocked(payload)
}

func (s *DPAPISecretStore) ProviderStatus(ctx context.Context, provider string) (valueobject.ProviderCredentialStatus, error) {
	if err := ctx.Err(); err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	normalized, err := normalizeProvider(provider)
	if err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, err := s.loadLocked()
	if err != nil {
		return valueobject.ProviderCredentialStatus{}, err
	}
	entry, ok := payload.Providers[normalized]
	if !ok || strings.TrimSpace(entry.APIKey) == "" {
		return valueobject.ProviderCredentialStatus{
			Provider:   normalized,
			Configured: false,
		}, nil
	}
	hint := entry.MaskedHint
	if hint == "" {
		hint = maskKey(entry.APIKey)
	}
	return valueobject.ProviderCredentialStatus{
		Provider:   normalized,
		Configured: true,
		MaskedHint: hint,
		UpdatedAt:  entry.UpdatedAt,
	}, nil
}

func (s *DPAPISecretStore) loadLocked() (secretPayload, error) {
	if strings.TrimSpace(s.filePath) == "" {
		return secretPayload{}, fmt.Errorf("%w: empty secrets path", port.ErrSecretStoreCorrupt)
	}
	dir := filepath.Dir(s.filePath)
	if err := rejectReparseIfExists(dir); err != nil {
		return secretPayload{}, err
	}
	info, err := os.Lstat(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return secretPayload{Version: 1, Providers: map[string]secretEntry{}}, nil
		}
		return secretPayload{}, err
	}
	if info.IsDir() {
		return secretPayload{}, fmt.Errorf("%w: secrets path is a directory", port.ErrSecretStoreCorrupt)
	}
	if reparse, repErr := paths.IsReparsePoint(s.filePath); repErr != nil || reparse {
		return secretPayload{}, fmt.Errorf("%w: secrets file is a reparse point", port.ErrSecretStoreCorrupt)
	}
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		return secretPayload{}, err
	}
	if !bytes.HasPrefix(raw, []byte(secretFileMagic)) || len(raw) <= len(secretFileMagic) {
		return secretPayload{}, fmt.Errorf("%w: invalid secrets envelope header", port.ErrSecretStoreCorrupt)
	}
	plain, err := unprotectDPAPI(raw[len(secretFileMagic):])
	if err != nil {
		return secretPayload{}, fmt.Errorf("%w: %v", port.ErrSecretStoreCorrupt, err)
	}
	var payload secretPayload
	if err := json.Unmarshal(plain, &payload); err != nil || payload.Version != 1 {
		return secretPayload{}, fmt.Errorf("%w: invalid decrypted payload", port.ErrSecretStoreCorrupt)
	}
	if payload.Providers == nil {
		payload.Providers = map[string]secretEntry{}
	}
	return payload, nil
}

func (s *DPAPISecretStore) saveLocked(payload secretPayload) error {
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := rejectReparseIfExists(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(s.filePath); err == nil {
		if reparse, repErr := paths.IsReparsePoint(s.filePath); repErr != nil || reparse {
			return fmt.Errorf("%w: secrets file is a reparse point", port.ErrSecretStoreCorrupt)
		}
	}
	payload.Version = 1
	plain, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	cipher, err := protectDPAPI(plain)
	if err != nil {
		return err
	}
	envelope := make([]byte, len(secretFileMagic)+len(cipher))
	copy(envelope, secretFileMagic)
	copy(envelope[len(secretFileMagic):], cipher)

	tmp, err := os.CreateTemp(dir, ".secrets-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(envelope); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.filePath)
}

func rejectReparseIfExists(dir string) error {
	if _, err := os.Lstat(dir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	reparse, err := paths.IsReparsePoint(dir)
	if err != nil {
		return fmt.Errorf("%w: inspect directory: %v", port.ErrSecretStoreCorrupt, err)
	}
	if reparse {
		return fmt.Errorf("%w: secrets directory is a reparse point", port.ErrSecretStoreCorrupt)
	}
	return nil
}

func normalizeProvider(provider string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(provider))
	switch trimmed {
	case valueobject.ProviderSeedance, valueobject.TTSProviderOpenAI, valueobject.ASRProviderOpenAI:
		return trimmed, nil
	default:
		return "", fmt.Errorf("%w: unsupported provider %q", port.ErrSecretInvalid, provider)
	}
}

func validateAPIKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 {
		return "", fmt.Errorf("%w: api key length invalid", port.ErrSecretInvalid)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || r == '\r' || r == '\n' {
			return "", fmt.Errorf("%w: api key contains control characters", port.ErrSecretInvalid)
		}
	}
	return trimmed, nil
}

func maskKey(key string) string {
	if len(key) < 8 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}
