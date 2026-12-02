//go:build windows

package secrets

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

func TestDPAPISecretStoreRoundTripAndTamperProtection(t *testing.T) {
	ctx := context.Background()
	secretsPath := filepath.Join(t.TempDir(), "data", "secrets.dpapi")
	store := NewDPAPISecretStore(secretsPath)

	status, err := store.ProviderStatus(ctx, valueobject.ProviderSeedance)
	if err != nil {
		t.Fatalf("ProviderStatus error = %v", err)
	}
	if status.Configured {
		t.Fatalf("expected unconfigured status initially")
	}

	if _, err := store.GetProviderKey(ctx, valueobject.ProviderSeedance); !errors.Is(err, port.ErrSecretNotConfigured) {
		t.Fatalf("GetProviderKey unconfigured = %v, want SECRET_NOT_CONFIGURED", err)
	}

	rawKey := "ark-test-secret-key-9876"
	setStatus, err := store.SetProviderKey(ctx, valueobject.ProviderSeedance, "  "+rawKey+"  ")
	if err != nil {
		t.Fatalf("SetProviderKey error = %v", err)
	}
	if !setStatus.Configured || setStatus.MaskedHint != "****9876" {
		t.Fatalf("unexpected set status: %+v", setStatus)
	}

	diskBytes, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatalf("read secrets.dpapi: %v", err)
	}
	if !bytes.HasPrefix(diskBytes, []byte(secretFileMagic)) {
		t.Fatalf("secrets.dpapi missing magic header")
	}
	if bytes.Contains(diskBytes, []byte(rawKey)) {
		t.Fatalf("secrets.dpapi contains plaintext api key")
	}

	// Re-open with a fresh store instance to simulate app restart.
	reopened := NewDPAPISecretStore(secretsPath)
	gotKey, err := reopened.GetProviderKey(ctx, valueobject.ProviderSeedance)
	if err != nil {
		t.Fatalf("reopened GetProviderKey error = %v", err)
	}
	if gotKey != rawKey {
		t.Fatalf("gotKey = %q, want %q", gotKey, rawKey)
	}

	// Corrupt ciphertext -> must fail closed with SECRET_STORE_CORRUPT.
	corrupted := append([]byte(nil), diskBytes...)
	corrupted[len(corrupted)-1] ^= 0xff
	if err := os.WriteFile(secretsPath, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.GetProviderKey(ctx, valueobject.ProviderSeedance); !errors.Is(err, port.ErrSecretStoreCorrupt) {
		t.Fatalf("corrupted file error = %v, want SECRET_STORE_CORRUPT", err)
	}

	// Valid store deletion flow.
	cleanPath := filepath.Join(t.TempDir(), "data", "secrets.dpapi")
	cleanStore := NewDPAPISecretStore(cleanPath)
	if _, err := cleanStore.SetProviderKey(ctx, valueobject.ProviderSeedance, rawKey); err != nil {
		t.Fatal(err)
	}
	if err := cleanStore.DeleteProviderKey(ctx, valueobject.ProviderSeedance); err != nil {
		t.Fatal(err)
	}
	afterDelete, err := cleanStore.ProviderStatus(ctx, valueobject.ProviderSeedance)
	if err != nil || afterDelete.Configured {
		t.Fatalf("afterDelete = %+v, err=%v", afterDelete, err)
	}
}

func TestDPAPISecretStoreRejectsInvalidKeys(t *testing.T) {
	ctx := context.Background()
	store := NewDPAPISecretStore(filepath.Join(t.TempDir(), "secrets.dpapi"))
	if _, err := store.SetProviderKey(ctx, valueobject.ProviderSeedance, "   "); !errors.Is(err, port.ErrSecretInvalid) {
		t.Fatalf("blank key err = %v, want SECRET_INVALID", err)
	}
	if _, err := store.SetProviderKey(ctx, valueobject.ProviderSeedance, "abc\ndef"); !errors.Is(err, port.ErrSecretInvalid) {
		t.Fatalf("newline key err = %v, want SECRET_INVALID", err)
	}
	if _, err := store.SetProviderKey(ctx, "unknown", "abc"); !errors.Is(err, port.ErrSecretInvalid) {
		t.Fatalf("unknown provider err = %v, want SECRET_INVALID", err)
	}
}

func TestDPAPISecretStoreMultiProviderCoexistence(t *testing.T) {
	ctx := context.Background()
	store := NewDPAPISecretStore(filepath.Join(t.TempDir(), "data", "secrets.dpapi"))

	if _, err := store.SetProviderKey(ctx, valueobject.ProviderSeedance, "ark-key-1111"); err != nil {
		t.Fatalf("set seedance: %v", err)
	}
	if _, err := store.SetProviderKey(ctx, valueobject.TTSProviderOpenAI, "sk-tts-2222"); err != nil {
		t.Fatalf("set openai_tts: %v", err)
	}
	if _, err := store.SetProviderKey(ctx, valueobject.ASRProviderOpenAI, "sk-asr-3333"); err != nil {
		t.Fatalf("set openai_asr: %v", err)
	}

	gotTTS, err := store.GetProviderKey(ctx, valueobject.TTSProviderOpenAI)
	if err != nil || gotTTS != "sk-tts-2222" {
		t.Fatalf("GetProviderKey(openai_tts) = %q, %v", gotTTS, err)
	}
	gotASR, err := store.GetProviderKey(ctx, valueobject.ASRProviderOpenAI)
	if err != nil || gotASR != "sk-asr-3333" {
		t.Fatalf("GetProviderKey(openai_asr) = %q, %v", gotASR, err)
	}

	if err := store.DeleteProviderKey(ctx, valueobject.TTSProviderOpenAI); err != nil {
		t.Fatalf("delete openai_tts: %v", err)
	}
	if _, err := store.GetProviderKey(ctx, valueobject.TTSProviderOpenAI); !errors.Is(err, port.ErrSecretNotConfigured) {
		t.Fatalf("deleted openai_tts err = %v, want SECRET_NOT_CONFIGURED", err)
	}
	if gotSeed, err := store.GetProviderKey(ctx, valueobject.ProviderSeedance); err != nil || gotSeed != "ark-key-1111" {
		t.Fatalf("seedance should remain intact, got %q, %v", gotSeed, err)
	}
}
