package main

import (
	"context"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// freshDamage gives a test its own damage log and puts the old one back.
func freshDamage(t *testing.T) *damageLog {
	t.Helper()

	old := streamDamage
	streamDamage = &damageLog{now: time.Now}

	t.Cleanup(func() { streamDamage = old })

	return streamDamage
}

func TestDecodeErrorsAreRecognised(t *testing.T) {
	// Lines as ffmpeg logged them on a print with a damaged stream.
	for _, line := range []string{
		"[h264 @ 0x561f44ad5bc0] cabac decode of qscale diff failed at 31 27",
		"[h264 @ 0x561f44ad5bc0] error while decoding MB 31 27, bytestream 1809",
		"[h264 @ 0x561f44ad5bc0] left block unavailable for requested intra4x4 mode -1",
		"[h264 @ 0x55cc04975e80] concealing 1520 DC, 1520 AC, 1520 MV errors in P frame",
		"[hevc @ 0x5600] Could not find ref with POC 12 (reference picture missing)",
		// CAVLC (H.264 baseline profile), as a camera on a weak link sent it.
		"[h264 @ 0x7f80] Invalid level prefix",
		"[h264 @ 0x7f80] corrupted macroblock 51 19 (total_coeff=-1)",
		"[h264 @ 0x7f80] negative number of zero coeffs at 12 30",
		"[h264 @ 0x7f80] mb_type 40 in P slice too large at 7 22",
		"[h264 @ 0x7f80] P sub_mb_type 9 out of range at 30 11",
		"[h264 @ 0x7f80] cbp too large (52) at 3 41",
		"[h264 @ 0x7f80] mb_skip_run 4000 is invalid",
		"[h264 @ 0x7f80] ref 37 overflow",
	} {
		if !decodeError.MatchString(line) {
			t.Errorf("not recognised: %q", line)
		}
	}

	for _, line := range []string{
		"[rtsp @ 0x5600] method SETUP failed: 461 Unsupported transport",
		"rtsp://xxxxx@192.0.2.50/live: Connection refused",
		"[mjpeg @ 0x5600] ff_frame_thread_encoder_init failed",
		"[rtsp @ 0x5600] max delay reached. need to consume packet",
		"[h264 @ 0x5600] Reinit context to 1920x1088, pix_fmt: yuvj420p",
	} {
		if decodeError.MatchString(line) {
			t.Errorf("recognised wrongly: %q", line)
		}
	}
}

func TestDamageCoversTheFramesAroundAnError(t *testing.T) {
	d := freshDamage(t)
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	d.mark(at)

	for _, c := range []struct {
		offset time.Duration
		want   bool
	}{
		{-2 * time.Second, false},
		{-damageBefore, true},
		{0, true},
		{damageAfter, true},
		{damageAfter + time.Millisecond, false},
		{time.Minute, false},
	} {
		if got := d.damaged(at.Add(c.offset)); got != c.want {
			t.Errorf("frame at %v: damaged %v, want %v", c.offset, got, c.want)
		}
	}

	// Many lines of one damaged picture count once.
	d.mark(at.Add(10 * time.Millisecond))

	if len(d.at) != 1 {
		t.Fatalf("one picture noted %d times", len(d.at))
	}

	for i := range damageKept + 10 {
		d.mark(at.Add(time.Duration(i+1) * time.Second))
	}

	if len(d.at) != damageKept {
		t.Fatalf("the log keeps %d errors, want %d", len(d.at), damageKept)
	}
}

func TestDamagedFramesAreLeftOutOfALayer(t *testing.T) {
	d := freshDamage(t)
	dir := t.TempDir()
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	var closing []buffered

	for i := range 12 {
		file := filepath.Join(dir, frameName(i))
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}

		closing = append(closing, buffered{at: start.Add(time.Duration(i) * time.Second), file: file})
	}

	d.mark(start.Add(3 * time.Second)) // frames 2 to 7 are around it

	s := &session{}
	kept := s.dropDamaged(closing)

	if len(kept) != 6 {
		t.Fatalf("kept %d frames, want 6", len(kept))
	}

	for _, b := range kept {
		if d.damaged(b.at) {
			t.Fatalf("a damaged frame was kept: %v", b.at)
		}
	}

	for i := 2; i <= 7; i++ {
		if _, err := os.Stat(closing[i].file); !os.IsNotExist(err) {
			t.Fatalf("the damaged frame %d is still on disk", i)
		}
	}

	// A layer with only damaged frames keeps them: one picture is better
	// than a gap in the video.
	all := closing[2:8]
	if got := s.dropDamaged(all); len(got) != len(all) {
		t.Fatalf("an all-damaged layer lost frames: %d of %d", len(got), len(all))
	}

	// Both layers count towards the hint on the cause, a clean one does not.
	clean := closing[9:]
	s.dropDamaged(clean)

	if s.damagedLayers != 2 {
		t.Fatalf("counted %d damaged layers, want 2", s.damagedLayers)
	}
}

// TestFFmpegReportsADamagedStream feeds ffmpeg an H.264 stream with damaged
// bytes, through the capture as the module runs it, and expects the errors
// to be noted.
func TestFFmpegReportsADamagedStream(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}

	d := freshDamage(t)
	dir := t.TempDir()
	clean := filepath.Join(dir, "clean.h264")

	encode := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=10",
		"-t", "4", "-c:v", "libx264", "-g", "20", "-bsf:v", "h264_mp4toannexb", "-f", "h264", clean)
	if out, err := encode.CombinedOutput(); err != nil {
		t.Skipf("no H.264 encoder: %v %s", err, out)
	}

	data, err := os.ReadFile(clean)
	if err != nil {
		t.Fatal(err)
	}

	rng := rand.New(rand.NewSource(3))
	for range 40 {
		data[1000+rng.Intn(len(data)-1000)] ^= 0xff
	}

	broken := filepath.Join(dir, "broken.h264")
	if err = os.WriteFile(broken, data, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	frames := make(chan frame, 1000)
	_ = ffmpegSource{ffmpeg: ffmpeg, url: broken, fps: 10}.run(ctx, frames)

	if len(d.at) == 0 {
		t.Fatal("ffmpeg's decoding errors were not noted")
	}

	t.Logf("%d frames, %d errors noted", len(frames), len(d.at))
}
