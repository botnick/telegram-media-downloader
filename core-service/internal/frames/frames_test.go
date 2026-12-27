package frames

import (
	"context"
	"errors"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFramesOfAVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	path := filepath.Join(t.TempDir(), "v.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=s=1600x900:d=9:r=10", "-pix_fmt", "yuv420p", path).CombinedOutput(); err != nil {
		t.Skipf("no test video: %v %s", err, out)
	}
	f, err := Open(t.Context(), ffmpeg, path, 9, Pick{1280, 2, 300})
	if err != nil {
		t.Fatal(err)
	}
	var at []float64
	for {
		img, second, err := f.Next()
		if err != nil {
			break
		}
		if img.Rect.Dx() != 1280 || img.Rect.Dy() != 720 {
			t.Fatalf("size %v", img.Rect)
		}
		at = append(at, second)
	}
	f.Close()
	if len(at) != 5 || at[0] != 0 || math.Abs(at[4]-8) > 0.2 {
		t.Errorf("frames at %v", at)
	}
	sound := filepath.Join(t.TempDir(), "s.wav")
	if exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=d=1", sound).Run() == nil {
		if f, err = Open(t.Context(), ffmpeg, sound, 1, Pick{1280, 2, 300}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.Next(); !errors.Is(err, ErrNoPicture) {
			t.Errorf("sound only: %v", err)
		}
		f.Close()
	}
	ctx, cancel := context.WithCancel(t.Context())
	if f, err = Open(ctx, ffmpeg, path, 9, Pick{1280, 2, 300}); err != nil {
		t.Fatal(err)
	}
	cancel()
	for err == nil {
		_, _, err = f.Next()
	}
	f.Close()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
