package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

// The photo of a finished print is built from several frames of its last
// layer, not from one. The camera sends H.264, and a single decoded frame
// carries its block and noise artefacts. The frames in which nothing moves
// show the same picture with different noise, so their per-pixel median is
// cleaner than any one of them. The head-free frame the layer choice picked
// is the reference; only frames that look like it (in their thumbnails) are
// stacked.
const (
	stackSize    = 8   // frames at most in the stack
	stackMinimum = 3   // fewer and the picked frame is used as it is
	stackMaxDiff = 4.0 // mean thumbnail difference to the picked frame, of 255
	photoQuality = 95  // JPEG quality of the photo

	// stackMemory bounds the decoded frames held at once, so a large camera
	// picture does not take the module over its memory. Fewer frames are
	// stacked when they would not fit.
	stackMemory = 64 << 20
)

// thumbDiff is the mean absolute difference of two thumbnails.
func thumbDiff(a, b []uint8) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 255
	}

	var sum int

	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}

		sum += d
	}

	return float64(sum) / float64(len(a))
}

// stillLike answers the indices of closing that look like closing[best], the
// most alike first, best itself included.
func stillLike(closing []buffered, best int) []int {
	type near struct {
		i    int
		diff float64
	}

	var nears []near

	for i, b := range closing {
		if d := thumbDiff(b.thumb, closing[best].thumb); i == best || d <= stackMaxDiff {
			nears = append(nears, near{i, d})
		}
	}

	sort.SliceStable(nears, func(a, b int) bool { return nears[a].diff < nears[b].diff })

	out := make([]int, 0, stackSize)
	for _, n := range nears[:min(len(nears), stackSize)] {
		out = append(out, n.i)
	}

	return out
}

// keepStack keeps the frames of the layer being closed that look like its
// picked frame, replacing those of the layer before.
func (s *session) keepStack(closing []buffered, best int) error {
	dir := filepath.Join(s.dir, "stack")
	if err := os.RemoveAll(dir); err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}

	for n, i := range stillLike(closing, best) {
		if err := linkOrCopy(closing[i].file, filepath.Join(dir, frameName(n))); err != nil {
			return err
		}
	}

	return nil
}

func frameName(n int) string { return string(rune('a'+n)) + ".jpg" }

func linkOrCopy(from, to string) error {
	if os.Link(from, to) == nil {
		return nil
	}

	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(to)
	if err != nil {
		return err
	}

	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()

		return err
	}

	return out.Close()
}

var errStackShort = errors.New("too few still frames to stack")

// stackedPhoto builds the photo from the frames in dir: their per-pixel
// median, as a JPEG. With fewer than stackMinimum frames, or frames that do
// not fit together, it answers errStackShort and the picked frame is used.
func stackedPhoto(dir string) ([]byte, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
	if len(files) < stackMinimum {
		return nil, errStackShort
	}

	// The files are named in order of likeness, so the most alike stay.
	first, err := os.ReadFile(files[0])
	if err != nil {
		return nil, err
	}

	if err = checkJPEG(first); err != nil {
		return nil, err
	}

	cfg, err := jpeg.DecodeConfig(bytes.NewReader(first))
	if err != nil {
		return nil, err
	}

	if fit := stackMemory / max(1, cfg.Width*cfg.Height*3); fit < len(files) {
		files = files[:max(0, fit)]
	}

	if len(files) < stackMinimum {
		return nil, errStackShort
	}

	var planes []*image.YCbCr

	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}

		img, err := decodeJPEG(data)
		if err != nil {
			return nil, err
		}

		ycc, ok := img.(*image.YCbCr)
		if !ok || (len(planes) > 0 && (ycc.Rect != planes[0].Rect || ycc.SubsampleRatio != planes[0].SubsampleRatio)) {
			return nil, errStackShort
		}

		planes = append(planes, ycc)
	}

	ref := planes[0]
	out := image.NewYCbCr(ref.Rect, ref.SubsampleRatio)

	median := func(pick func(*image.YCbCr) []uint8, into []uint8) {
		values := make([]uint8, len(planes))
		for i := range into {
			for k, p := range planes {
				values[k] = pick(p)[i]
			}

			slices.Sort(values)
			into[i] = values[len(values)/2]
		}
	}

	if !sameStrides(planes, out) {
		return nil, errStackShort
	}

	median(func(p *image.YCbCr) []uint8 { return p.Y }, out.Y)
	median(func(p *image.YCbCr) []uint8 { return p.Cb }, out.Cb)
	median(func(p *image.YCbCr) []uint8 { return p.Cr }, out.Cr)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: photoQuality}); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// sameStrides checks that every plane is laid out like out, so a pixel has
// the same index in all of them.
func sameStrides(planes []*image.YCbCr, out *image.YCbCr) bool {
	for _, p := range planes {
		if p.YStride != out.YStride || p.CStride != out.CStride ||
			len(p.Y) < len(out.Y) || len(p.Cb) < len(out.Cb) || len(p.Cr) < len(out.Cr) {
			return false
		}
	}

	return true
}
