package persistence

import (
	"errors"

	"audio-ui/internal/domain/port"
)

var (
	ErrCorruptConfig              = errors.New("CONFIG_CORRUPT")
	ErrInvalidConfig              = errors.New("CONFIG_INVALID")
	ErrCorruptProject             = errors.New("PROJECT_CORRUPT")
	ErrInvalidProject             = errors.New("PROJECT_INVALID")
	ErrProjectNotFound            = errors.New("PROJECT_NOT_FOUND")
	ErrProjectExists              = errors.New("PROJECT_EXISTS")
	ErrUnsupportedVersion         = port.ErrUnsupportedVersion
	ErrCorruptRuns                = errors.New("RUNS_CORRUPT")
	ErrInvalidRun                 = errors.New("RUN_INVALID")
	ErrRunNotFound                = errors.New("RUN_NOT_FOUND")
	ErrCorruptPending             = errors.New("PENDING_CORRUPT")
	ErrInvalidPending             = errors.New("PENDING_INVALID")
	ErrPendingNotFound            = port.ErrPendingNotFound
	ErrPendingTooLarge            = errors.New("PENDING_PAYLOAD_TOO_LARGE")
	ErrCorruptPendingTransaction  = errors.New("PENDING_TRANSACTION_CORRUPT")
	ErrPendingTransactionConflict = errors.New("PENDING_TRANSACTION_CONFLICT")
	ErrPendingConflict            = errors.New("PENDING_CONFLICT")
	ErrArtifactNotFound           = port.ErrArtifactNotFound
	ErrArtifactCorrupt            = port.ErrArtifactCorrupt
	ErrArtifactBinaryNotReadable  = port.ErrArtifactBinaryNotReadable
	ErrArtifactInvalid            = errors.New("ARTIFACT_INVALID")
	ErrMediaTooLarge              = port.ErrMediaTooLarge
	ErrCorruptMediaTasks          = errors.New("MEDIA_TASKS_CORRUPT")
	ErrInvalidMediaTask           = errors.New("MEDIA_TASK_INVALID")
	ErrMediaTaskNotFound          = port.ErrMediaTaskNotFound
)
