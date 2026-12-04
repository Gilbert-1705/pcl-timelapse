package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// stillScene is a fixed picture with fine detail; noisy adds what a camera stream
// adds to it, different in every frame.
func stillScene(w, h int) *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			img.Y[y*img.YStride+x] = uint8(40 + (x/6+y/6)%2*150)
		}
	}

	for i := range img.Cb {
		img.Cb[i], img.Cr[i] = 128, 128
	}

	return img
}

func noisy(t *testing.T, base *image.YCbCr, rng *rand.Rand) []byte {
	t.Helper()

	img := image.NewYCbCr(base.Rect, base.SubsampleRatio)
	copy(img.Cb, base.Cb)
	copy(img.Cr, base.Cr)

	for i, v := range base.Y {
		n := int(v) + int(rng.NormFloat64()*18)
		img.Y[i] = uint8(max(0, min(255, n)))
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func lumaError(t *testing.T, picture []byte, truth *image.YCbCr) float64 {
	t.Helper()

	img, err := jpeg.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}

	ycc := img.(*image.YCbCr)

	var sum float64

	for y := range truth.Rect.Dy() {
		for x := range truth.Rect.Dx() {
			d := float64(ycc.Y[y*ycc.YStride+x]) - float64(truth.Y[y*truth.YStride+x])
			sum += d * d
		}
	}

	return sum / float64(truth.Rect.Dx()*truth.Rect.Dy())
}

// TestStackIsCleanerThanAnyFrame stacks noisy frames of one still scene: the
// photo must be closer to the scene than every single frame.
func TestStackIsCleanerThanAnyFrame(t *testing.T) {
	dir := t.TempDir()
	truth := stillScene(320, 180)
	rng := rand.New(rand.NewSource(7))

	var worstSingle, bestSingle float64 = 0, 1e9

	for n := range stackSize {
		frame := noisy(t, truth, rng)
		if err := os.WriteFile(filepath.Join(dir, frameName(n)), frame, 0o600); err != nil {
			t.Fatal(err)
		}

		e := lumaError(t, frame, truth)
		worstSingle, bestSingle = max(worstSingle, e), min(bestSingle, e)
	}

	photo, err := stackedPhoto(dir)
	if err != nil {
		t.Fatal(err)
	}

	stacked := lumaError(t, photo, truth)
	t.Logf("error: single frames %.1f..%.1f, stack %.1f", bestSingle, worstSingle, stacked)

	if stacked >= bestSingle*0.6 {
		t.Fatalf("the stack (%.1f) is not clearly cleaner than the best single frame (%.1f)", stacked, bestSingle)
	}
}

func TestStackNeedsEnoughFrames(t *testing.T) {
	dir := t.TempDir()
	truth := stillScene(64, 36)
	rng := rand.New(rand.NewSource(1))

	for n := range stackMinimum - 1 {
		if err := os.WriteFile(filepath.Join(dir, frameName(n)), noisy(t, truth, rng), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := stackedPhoto(dir); err != errStackShort {
		t.Fatalf("want errStackShort, got %v", err)
	}

	if _, err := stackedPhoto(filepath.Join(dir, "missing")); err != errStackShort {
		t.Fatalf("a missing folder: want errStackShort, got %v", err)
	}
}

func TestStackRefusesFramesThatDoNotFit(t *testing.T) {
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(2))

	for n, size := range [][2]int{{64, 36}, {64, 36}, {80, 36}} {
		frame := noisy(t, stillScene(size[0], size[1]), rng)
		if err := os.WriteFile(filepath.Join(dir, frameName(n)), frame, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := stackedPhoto(dir); err != errStackShort {
		t.Fatalf("frames of different size: want errStackShort, got %v", err)
	}
}

// TestStillLikeKeepsOnlyAlikeFrames: frames in which the head shows differ
// in their thumbnails and stay out of the stack.
func TestStillLikeKeepsOnlyAlikeFrames(t *testing.T) {
	still := make([]uint8, thumbWidth*thumbHeight)
	for i := range still {
		still[i] = 100
	}

	moved := append([]uint8(nil), still...)
	for i := range len(moved) / 4 {
		moved[i] = 20 // the head over a quarter of the picture
	}

	near := append([]uint8(nil), still...)
	near[0] = 110

	closing := []buffered{{thumb: moved}, {thumb: still}, {thumb: near}, {thumb: moved}, {thumb: still}}

	got := stillLike(closing, 1)
	if len(got) != 3 || got[0] != 1 {
		t.Fatalf("want the picked frame first and the two alike ones, got %v", got)
	}

	for _, i := range got {
		if i == 0 || i == 3 {
			t.Fatalf("a frame with the head was stacked: %v", got)
		}
	}
}
