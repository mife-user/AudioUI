package ffmpeg

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
)

const (
	defaultAudioProcessTimeout = 2 * time.Minute
	minPCMSampleRate           = 4000
	maxPCMSampleRate           = 48000
	maxPCMStreamBytes          = 256 * 1024 * 1024 // ~4.5h of 8kHz mono s16le
	pcmReadBufferBytes         = 32 * 1024
)

// TranscodeWAV16kMono converts an audio file into a 16kHz mono 16-bit PCM WAV file
// for offline ASR tools such as whisper.cpp.
func (i *Inspector) TranscodeWAV16kMono(ctx context.Context, inputPath, outputPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	toolchain, err := i.locator.Locate()
	if err != nil {
		return err
	}
	absInput, err := i.validateInputPath(inputPath)
	if err != nil {
		return fmt.Errorf("%w: %v", port.ErrAudioAlignFailed, err)
	}
	absOutput, err := i.validateWAVOutputPath(outputPath)
	if err != nil {
		return fmt.Errorf("%w: %v", port.ErrAudioAlignFailed, err)
	}

	outDir := filepath.Dir(absOutput)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("%w: create output dir: %v", port.ErrAudioAlignFailed, err)
	}
	if err := rejectReparseAncestors(outDir); err != nil {
		return fmt.Errorf("%w: %v", port.ErrAudioAlignFailed, err)
	}

	tmpFile, err := os.CreateTemp(outDir, ".wav16k-*.wav")
	if err != nil {
		return fmt.Errorf("%w: create temp wav: %v", port.ErrAudioAlignFailed, err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	runCtx, cancel := withDefaultTimeout(ctx, defaultAudioProcessTimeout)
	defer cancel()

	_, err = i.runCommand(
		runCtx,
		toolchain.FFmpegPath,
		"-v", "error",
		"-nostdin",
		"-protocol_whitelist", "file",
		"-y",
		"-i", absInput,
		"-vn",
		"-ac", "1",
		"-ar", "16000",
		"-c:a", "pcm_s16le",
		tmpPath,
	)
	if err != nil {
		return fmt.Errorf("%w: transcode wav16k: %v", port.ErrAudioAlignFailed, err)
	}
	stat, err := os.Stat(tmpPath)
	if err != nil || stat.Size() == 0 {
		return fmt.Errorf("%w: transcoded wav file is empty", port.ErrAudioAlignFailed)
	}
	if err := os.Rename(tmpPath, absOutput); err != nil {
		return fmt.Errorf("%w: finalize wav output: %v", port.ErrAudioAlignFailed, err)
	}
	return nil
}

// StreamMonoPCM16 decodes an audio file into mono signed 16-bit little-endian PCM
// at the requested sampleRate and streams chunks to consume without buffering the entire track.
func (i *Inspector) StreamMonoPCM16(
	ctx context.Context,
	inputPath string,
	sampleRate int,
	consume func(samples []int16) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if consume == nil {
		return fmt.Errorf("%w: pcm consumer callback is required", port.ErrAudioAlignFailed)
	}
	if sampleRate < minPCMSampleRate || sampleRate > maxPCMSampleRate {
		return fmt.Errorf("%w: sampleRate %d out of range [%d, %d]", port.ErrAudioAlignFailed, sampleRate, minPCMSampleRate, maxPCMSampleRate)
	}
	toolchain, err := i.locator.Locate()
	if err != nil {
		return err
	}
	absInput, err := i.validateInputPath(inputPath)
	if err != nil {
		return fmt.Errorf("%w: %v", port.ErrAudioAlignFailed, err)
	}

	runCtx, cancel := withDefaultTimeout(ctx, defaultAudioProcessTimeout)
	defer cancel()

	cmd := exec.CommandContext(
		runCtx,
		toolchain.FFmpegPath,
		"-v", "error",
		"-nostdin",
		"-protocol_whitelist", "file",
		"-i", absInput,
		"-vn",
		"-ac", "1",
		"-ar", strconv.Itoa(sampleRate),
		"-f", "s16le",
		"pipe:1",
	)
	configureCommand(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("%w: open ffmpeg stdout pipe: %v", port.ErrAudioAlignFailed, err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: maxProbeOutputBytes}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: start ffmpeg pcm stream: %v", port.ErrAudioAlignFailed, err)
	}

	rawBuf := make([]byte, pcmReadBufferBytes)
	sampleBuf := make([]int16, 0, pcmReadBufferBytes/2+1)
	var carry byte
	hasCarry := false
	var totalBytes int64
	var consumeErr error

	for {
		n, readErr := stdout.Read(rawBuf)
		if n > 0 {
			totalBytes += int64(n)
			if totalBytes > maxPCMStreamBytes {
				consumeErr = fmt.Errorf("%w: decoded PCM stream exceeds %d bytes", port.ErrMediaTooLarge, maxPCMStreamBytes)
				cancel()
				break
			}
			chunk := rawBuf[:n]
			sampleBuf = sampleBuf[:0]
			offset := 0
			if hasCarry {
				sampleBuf = append(sampleBuf, int16(binary.LittleEndian.Uint16([]byte{carry, chunk[0]})))
				hasCarry = false
				offset = 1
			}
			for offset+1 < len(chunk) {
				sampleBuf = append(sampleBuf, int16(binary.LittleEndian.Uint16(chunk[offset:offset+2])))
				offset += 2
			}
			if offset < len(chunk) {
				carry = chunk[offset]
				hasCarry = true
			}
			if len(sampleBuf) > 0 {
				if err := consume(sampleBuf); err != nil {
					consumeErr = err
					cancel()
					break
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			consumeErr = fmt.Errorf("%w: read ffmpeg pcm stream: %v", port.ErrAudioAlignFailed, readErr)
			cancel()
			break
		}
	}

	// Drain remaining pipe on error so cmd.Wait never deadlocks on a full OS pipe.
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()

	if consumeErr != nil {
		return consumeErr
	}
	if waitErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return fmt.Errorf("%w: ffmpeg pcm decode failed: %v: %s", port.ErrAudioAlignFailed, waitErr, detail)
		}
		return fmt.Errorf("%w: ffmpeg pcm decode failed: %v", port.ErrAudioAlignFailed, waitErr)
	}
	return nil
}

func (i *Inspector) validateWAVOutputPath(raw string) (string, error) {
	abs, err := validateSafeLocalPath(raw)
	if err != nil {
		return "", err
	}
	if err := i.checkAllowedRoot(abs); err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(abs), ".wav") {
		return "", fmt.Errorf("output extension %q must be .wav", filepath.Ext(abs))
	}
	if err := rejectReparseAncestors(filepath.Dir(abs)); err != nil {
		return "", err
	}
	if info, statErr := os.Lstat(abs); statErr == nil && info.IsDir() {
		return "", fmt.Errorf("output path %s is a directory", abs)
	}
	return abs, nil
}
