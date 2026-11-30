package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

const mediaStreamBufferSize = 64 * 1024

// MediaArtifactStore persists immutable binary media artifacts under
// artifacts/<sha256>/blob.<ext> alongside a meta.json index without buffering
// entire files in memory.
type MediaArtifactStore struct {
	dir      string
	maxBytes int64
	mu       sync.Mutex
}

func NewMediaArtifactStore(projectDir string) *MediaArtifactStore {
	return &MediaArtifactStore{
		dir:      projectDir,
		maxBytes: valueobject.MaxMediaArtifactSize,
	}
}

func NewMediaArtifactStoreWithLimit(projectDir string, maxBytes int64) *MediaArtifactStore {
	if maxBytes <= 0 {
		maxBytes = valueobject.MaxMediaArtifactSize
	}
	return &MediaArtifactStore{
		dir:      projectDir,
		maxBytes: maxBytes,
	}
}

func (s *MediaArtifactStore) Put(ctx context.Context, reader io.Reader, meta entity.MediaArtifactMeta) (entity.MediaArtifact, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaArtifact{}, err
	}
	if reader == nil {
		return entity.MediaArtifact{}, fmt.Errorf("%w: reader is required", ErrArtifactInvalid)
	}
	normalized, err := normalizeMediaMetaInput(meta)
	if err != nil {
		return entity.MediaArtifact{}, err
	}

	artifactsDir := filepath.Join(s.dir, "artifacts")
	if err := os.MkdirAll(artifactsDir, 0o755); err != nil {
		return entity.MediaArtifact{}, err
	}
	if err := ensureNonReparseDir(artifactsDir); err != nil {
		return entity.MediaArtifact{}, err
	}

	staging, err := os.MkdirTemp(artifactsDir, ".media-*")
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	defer os.RemoveAll(staging)

	blobPath := filepath.Join(staging, normalized.BlobFile)
	hexHash, written, err := streamHashWriteFile(ctx, reader, blobPath, s.maxBytes)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	if written == 0 {
		return entity.MediaArtifact{}, fmt.Errorf("%w: empty media stream", ErrArtifactInvalid)
	}
	if meta.SizeBytes > 0 && written != meta.SizeBytes {
		return entity.MediaArtifact{}, fmt.Errorf("%w: size mismatch: got %d bytes, meta declared %d", ErrArtifactInvalid, written, meta.SizeBytes)
	}
	normalized.SizeBytes = written
	if err := writeJSONAtomic(filepath.Join(staging, "meta.json"), normalized); err != nil {
		return entity.MediaArtifact{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	finalDir := s.artifactDir(hexHash)
	if info, statErr := os.Lstat(finalDir); statErr == nil {
		if !info.IsDir() {
			return entity.MediaArtifact{}, fmt.Errorf("%w: %s is not a directory", ErrArtifactCorrupt, finalDir)
		}
		return s.verifyExistingWithKindLocked(ctx, hexHash, normalized.MediaKind)
	} else if !os.IsNotExist(statErr) {
		return entity.MediaArtifact{}, statErr
	}

	if err := os.Rename(staging, finalDir); err != nil {
		if _, statErr := os.Lstat(finalDir); statErr == nil {
			return s.verifyExistingWithKindLocked(ctx, hexHash, normalized.MediaKind)
		}
		return entity.MediaArtifact{}, err
	}
	return mediaArtifactFromMeta(hexHash, normalized), nil
}

func (s *MediaArtifactStore) Stat(ctx context.Context, id string) (entity.MediaArtifact, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaArtifact{}, err
	}
	hexHash, err := parseArtifactID(id)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	artifact, _, err := s.statLocked(hexHash)
	return artifact, err
}

func (s *MediaArtifactStore) ResolveBlobPath(ctx context.Context, id string) (entity.MediaArtifact, string, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaArtifact{}, "", err
	}
	hexHash, err := parseArtifactID(id)
	if err != nil {
		return entity.MediaArtifact{}, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statLocked(hexHash)
}

func (s *MediaArtifactStore) Open(ctx context.Context, id string) (entity.MediaArtifact, io.ReadCloser, error) {
	artifact, blobPath, err := s.ResolveBlobPath(ctx, id)
	if err != nil {
		return entity.MediaArtifact{}, nil, err
	}
	file, err := os.Open(blobPath)
	if err != nil {
		if os.IsNotExist(err) {
			return entity.MediaArtifact{}, nil, fmt.Errorf("%w: %s", ErrArtifactNotFound, id)
		}
		return entity.MediaArtifact{}, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return entity.MediaArtifact{}, nil, fmt.Errorf("%w: %v", ErrArtifactCorrupt, err)
	}
	if !info.Mode().IsRegular() || info.Size() != artifact.SizeBytes {
		_ = file.Close()
		return entity.MediaArtifact{}, nil, fmt.Errorf("%w: blob size mismatch for %s", ErrArtifactCorrupt, id)
	}
	return artifact, file, nil
}

func (s *MediaArtifactStore) Verify(ctx context.Context, id string) (entity.MediaArtifact, error) {
	if err := ctx.Err(); err != nil {
		return entity.MediaArtifact{}, err
	}
	hexHash, err := parseArtifactID(id)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.verifyExistingLocked(ctx, hexHash)
}

func (s *MediaArtifactStore) Exists(ctx context.Context, id string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	hexHash, err := parseArtifactID(id)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if payloadInfo, statErr := os.Lstat(filepath.Join(s.artifactDir(hexHash), "payload.json")); statErr == nil && !payloadInfo.IsDir() {
		return false, nil
	}
	_, _, err = s.statLocked(hexHash)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrArtifactNotFound) {
		return false, nil
	}
	return false, err
}

func (s *MediaArtifactStore) statLocked(hexHash string) (entity.MediaArtifact, string, error) {
	artifactsDir := filepath.Join(s.dir, "artifacts")
	if _, statErr := os.Lstat(artifactsDir); statErr == nil {
		if err := ensureNonReparseDir(artifactsDir); err != nil {
			return entity.MediaArtifact{}, "", err
		}
	} else if os.IsNotExist(statErr) {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: %s", ErrArtifactNotFound, artifactIDPrefix+hexHash)
	} else {
		return entity.MediaArtifact{}, "", statErr
	}

	dir := s.artifactDir(hexHash)
	info, err := os.Lstat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return entity.MediaArtifact{}, "", fmt.Errorf("%w: %s", ErrArtifactNotFound, artifactIDPrefix+hexHash)
		}
		return entity.MediaArtifact{}, "", err
	}
	if !info.IsDir() {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: %s is not a directory", ErrArtifactCorrupt, dir)
	}
	if reparse, repErr := paths.IsReparsePoint(dir); repErr != nil || reparse {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: artifact directory is a reparse point", ErrArtifactCorrupt)
	}

	meta, err := s.loadMediaMetaLocked(hexHash)
	if err != nil {
		return entity.MediaArtifact{}, "", err
	}
	blobPath := filepath.Join(dir, meta.BlobFile)
	blobInfo, err := os.Lstat(blobPath)
	if err != nil {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: missing media blob %s: %v", ErrArtifactCorrupt, meta.BlobFile, err)
	}
	if reparse, repErr := paths.IsReparsePoint(blobPath); repErr != nil || reparse {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: media blob is a reparse point", ErrArtifactCorrupt)
	}
	if !blobInfo.Mode().IsRegular() {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: media blob is not a regular file", ErrArtifactCorrupt)
	}
	if blobInfo.Size() != meta.SizeBytes {
		return entity.MediaArtifact{}, "", fmt.Errorf("%w: blob size %d does not match meta size %d", ErrArtifactCorrupt, blobInfo.Size(), meta.SizeBytes)
	}
	absBlob, err := filepath.Abs(blobPath)
	if err != nil {
		return entity.MediaArtifact{}, "", err
	}
	return mediaArtifactFromMeta(hexHash, meta), absBlob, nil
}

func (s *MediaArtifactStore) verifyExistingWithKindLocked(ctx context.Context, hexHash string, wantKind valueobject.MediaKind) (entity.MediaArtifact, error) {
	existing, err := s.verifyExistingLocked(ctx, hexHash)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	if existing.MediaKind != wantKind {
		return entity.MediaArtifact{}, fmt.Errorf("%w: media kind %q conflicts with existing %q", ErrArtifactInvalid, wantKind, existing.MediaKind)
	}
	return existing, nil
}

func (s *MediaArtifactStore) verifyExistingLocked(ctx context.Context, hexHash string) (entity.MediaArtifact, error) {
	artifact, blobPath, err := s.statLocked(hexHash)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	actualHash, written, err := hashFileStream(ctx, blobPath)
	if err != nil {
		return entity.MediaArtifact{}, err
	}
	if written != artifact.SizeBytes || actualHash != hexHash {
		return entity.MediaArtifact{}, fmt.Errorf("%w: media payload hash mismatch for %s", ErrArtifactCorrupt, artifact.ID)
	}
	return artifact, nil
}

func (s *MediaArtifactStore) loadMediaMetaLocked(hexHash string) (entity.MediaArtifactMeta, error) {
	dir := s.artifactDir(hexHash)
	if _, err := os.Lstat(filepath.Join(dir, "payload.json")); err == nil {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: %s is a structured JSON artifact", ErrArtifactCorrupt, artifactIDPrefix+hexHash)
	}
	var meta entity.MediaArtifactMeta
	found, err := readJSONFile(filepath.Join(dir, "meta.json"), &meta)
	if err != nil {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: %v", ErrArtifactCorrupt, err)
	}
	if !found {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: missing meta.json for %s", ErrArtifactCorrupt, hexHash)
	}
	if err := validateStoredMediaMeta(meta); err != nil {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: %v", ErrArtifactCorrupt, err)
	}
	return meta, nil
}

func (s *MediaArtifactStore) artifactDir(hexHash string) string {
	return filepath.Join(s.dir, "artifacts", hexHash)
}

func normalizeMediaMetaInput(meta entity.MediaArtifactMeta) (entity.MediaArtifactMeta, error) {
	if meta.Storage != "" && meta.Storage != entity.MediaArtifactStorageKind {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: invalid storage %q", ErrArtifactInvalid, meta.Storage)
	}
	ext, err := valueobject.ValidateMediaKindExtension(meta.MediaKind, meta.Extension)
	if err != nil {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: %v", ErrArtifactInvalid, err)
	}
	if err := valueobject.ValidateID(meta.NodeID); err != nil {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: nodeId: %v", ErrArtifactInvalid, err)
	}
	if strings.TrimSpace(meta.CreatedAt) == "" {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: createdAt is empty", ErrArtifactInvalid)
	}
	if meta.SourceRunID != "" {
		if err := valueobject.ValidateID(meta.SourceRunID); err != nil {
			return entity.MediaArtifactMeta{}, fmt.Errorf("%w: sourceRunId: %v", ErrArtifactInvalid, err)
		}
	}
	if meta.SourceTaskID != "" {
		if err := valueobject.ValidateID(meta.SourceTaskID); err != nil {
			return entity.MediaArtifactMeta{}, fmt.Errorf("%w: sourceTaskId: %v", ErrArtifactInvalid, err)
		}
	}
	if meta.SizeBytes < 0 {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: sizeBytes must be non-negative", ErrArtifactInvalid)
	}
	expectedBlob := "blob." + ext
	if meta.BlobFile != "" && meta.BlobFile != expectedBlob {
		return entity.MediaArtifactMeta{}, fmt.Errorf("%w: blobFile must be %s", ErrArtifactInvalid, expectedBlob)
	}
	mimeType := strings.TrimSpace(meta.MIMEType)
	if mimeType == "" {
		mimeType = valueobject.DefaultMediaMIMEType(ext)
	}
	return entity.MediaArtifactMeta{
		Storage:      entity.MediaArtifactStorageKind,
		MediaKind:    meta.MediaKind,
		Extension:    ext,
		BlobFile:     expectedBlob,
		MIMEType:     mimeType,
		SizeBytes:    meta.SizeBytes,
		NodeID:       meta.NodeID,
		CreatedAt:    meta.CreatedAt,
		SourceRunID:  meta.SourceRunID,
		SourceTaskID: meta.SourceTaskID,
	}, nil
}

func validateStoredMediaMeta(meta entity.MediaArtifactMeta) error {
	if meta.Storage != entity.MediaArtifactStorageKind {
		return fmt.Errorf("storage %q is not %q", meta.Storage, entity.MediaArtifactStorageKind)
	}
	ext, err := valueobject.ValidateMediaKindExtension(meta.MediaKind, meta.Extension)
	if err != nil {
		return err
	}
	if meta.BlobFile != "blob."+ext {
		return fmt.Errorf("unexpected blobFile %q", meta.BlobFile)
	}
	if meta.SizeBytes <= 0 {
		return fmt.Errorf("invalid sizeBytes %d", meta.SizeBytes)
	}
	if err := valueobject.ValidateID(meta.NodeID); err != nil {
		return err
	}
	if strings.TrimSpace(meta.CreatedAt) == "" {
		return errors.New("createdAt is empty")
	}
	return nil
}

func mediaArtifactFromMeta(hexHash string, meta entity.MediaArtifactMeta) entity.MediaArtifact {
	return entity.MediaArtifact{
		ID:           artifactIDPrefix + hexHash,
		MediaKind:    meta.MediaKind,
		Extension:    meta.Extension,
		BlobFile:     meta.BlobFile,
		MIMEType:     meta.MIMEType,
		SizeBytes:    meta.SizeBytes,
		NodeID:       meta.NodeID,
		Path:         "artifacts/" + hexHash + "/" + meta.BlobFile,
		CreatedAt:    meta.CreatedAt,
		SourceRunID:  meta.SourceRunID,
		SourceTaskID: meta.SourceTaskID,
	}
}

func streamHashWriteFile(ctx context.Context, reader io.Reader, dstPath string, maxBytes int64) (string, int64, error) {
	file, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return "", 0, err
	}
	closed := false
	defer func() {
		if !closed {
			_ = file.Close()
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, mediaStreamBufferSize)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		n, readErr := reader.Read(buf)
		if n > 0 {
			if written+int64(n) > maxBytes {
				return "", 0, fmt.Errorf("%w: exceeds %d bytes", ErrMediaTooLarge, maxBytes)
			}
			if _, writeErr := file.Write(buf[:n]); writeErr != nil {
				return "", 0, writeErr
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
	if err := file.Sync(); err != nil {
		return "", 0, err
	}
	if err := file.Close(); err != nil {
		return "", 0, err
	}
	closed = true
	return hex.EncodeToString(hasher.Sum(nil)), written, nil
}

func hashFileStream(ctx context.Context, path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %v", ErrArtifactCorrupt, err)
	}
	defer file.Close()

	hasher := sha256.New()
	buf := make([]byte, mediaStreamBufferSize)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			_, _ = hasher.Write(buf[:n])
			total += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, fmt.Errorf("%w: %v", ErrArtifactCorrupt, readErr)
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), total, nil
}

func ensureNonReparseDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrArtifactCorrupt, dir)
	}
	reparse, err := paths.IsReparsePoint(dir)
	if err != nil {
		return fmt.Errorf("%w: inspect %s: %v", ErrArtifactCorrupt, dir, err)
	}
	if reparse {
		return fmt.Errorf("%w: %s is a reparse point", ErrArtifactCorrupt, dir)
	}
	return nil
}
