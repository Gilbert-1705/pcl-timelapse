package main

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func usableSettings() Settings {
	return Settings{Storage: "local", CaptureFPS: 2, VideoFPS: 30, LayerSettle: "12s", MaxPerLayer: 240}
}

// A tiny capture_fps once passed the check. The time between two frames then
// overflowed to a negative duration and the snapshot camera's ticker panicked.
func TestCaptureFPSHasARangeThatGivesAUsableInterval(t *testing.T) {
	for _, fps := range []float64{0, -1, 1e-10, 0.0999, 10.01, 1e300, math.Inf(1), math.NaN()} {
		s := usableSettings()
		s.CaptureFPS = fps

		err := s.check()
		if !errors.Is(err, errSettings) || !strings.Contains(err.Error(), "capture_fps") {
			t.Errorf("capture_fps %v: %v", fps, err)
		}
	}

	for _, performance := range []string{performanceNormal, performanceLow} {
		for _, fps := range []float64{0.1, 0.5, 2, 10} {
			s := usableSettings()
			s.CaptureFPS, s.Performance, s.CameraURL = fps, performance, "http://camera.example/snapshot.jpg"

			if err := s.check(); err != nil {
				t.Errorf("capture_fps %v: %v", fps, err)
				continue
			}

			source, err := sourceFor(s)
			if err != nil {
				t.Fatal(err)
			}

			if snapshot, ok := source.(snapshotSource); !ok || snapshot.every <= 0 {
				t.Errorf("capture_fps %v (%s): source %+v", fps, performance, source)
			}
		}
	}
}

// Without an upper end a long layer is never thinned out and fills the disk.
func TestMaxFramesPerLayerHasBothEnds(t *testing.T) {
	for frames, usable := range map[int]bool{-1: false, 7: false, 8: true, 240: true, 2000: true, 2001: false, math.MaxInt: false} {
		s := usableSettings()
		s.MaxPerLayer = frames

		if err := s.check(); (err == nil) != usable {
			t.Errorf("max_frames_per_layer %d: %v", frames, err)
		}
	}
}
