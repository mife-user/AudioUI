package ffmpeg

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInspectorAudioTranscodeAndStreamPCM(t *testing.T) {
	locator := NewLocator("")
	tc, err := locator.Locate()
	if err != nil {
		t.Skipf("ffmpeg not available locally: %v", err)
	}

	root := t.TempDir()
	srcMP3 := filepath.Join(root, "tone.mp3")
	cmd := exec.CommandContext(
		context.Background(),
		tc.FFmpegPath,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.6",
		"-c:a", "libmp3lame", "-q:a", "4",
		srcMP3,
	)
	configureCommand(cmd)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		t.Fatalf("generate test mp3 failed: %v (%s)", runErr, string(out))
	}

	inspector := NewInspectorWith(locator, root)

	wavOut := filepath.Join(root, "converted.wav")
	if err := inspector.TranscodeWAV16kMono(context.Background(), srcMP3, wavOut); err != nil {
		t.Fatalf("TranscodeWAV16kMono() error = %v", err)
	}
	info, err := inspector.Probe(context.Background(), wavOut)
	if err != nil {
		t.Fatalf("Probe(wavOut) error = %v", err)
	}
	if info.Audio == nil || info.Audio.SampleRate != 16000 || info.Audio.Channels != 1 {
		t.Fatalf("unexpected wav16k stream: %+v", info.Audio)
	}

	var totalSamples int
	var maxAbs int16
	err = inspector.StreamMonoPCM16(context.Background(), srcMP3, 8000, func(samples []int16) error {
		totalSamples += len(samples)
		for _, s := range samples {
			if s < 0 {
				s = -s
			}
			if s > maxAbs {
				maxAbs = s
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamMonoPCM16() error = %v", err)
	}
	if totalSamples < 4000 || totalSamples > 6000 {
		t.Fatalf("totalSamples = %d, want ~4800 for 0.6s @ 8kHz", totalSamples)
	}
	if maxAbs < 1000 {
		t.Fatalf("expected non-silent sine tone, maxAbs = %d", maxAbs)
	}

	// Reject paths outside allowedRoots.
	otherDir := t.TempDir()
	otherOut := filepath.Join(otherDir, "escape.wav")
	if err := inspector.TranscodeWAV16kMono(context.Background(), srcMP3, otherOut); err == nil {
		t.Fatalf("expected allowedRoots rejection for %s", otherOut)
	}
	outsideIn := filepath.Join(otherDir, "outside.mp3")
	if err := os.WriteFile(outsideIn, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := inspector.StreamMonoPCM16(context.Background(), outsideIn, 8000, func([]int16) error { return nil }); err == nil {
		t.Fatalf("expected allowedRoots rejection for %s", outsideIn)
	}
}
