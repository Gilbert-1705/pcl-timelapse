package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// tailEvery is how often a frame is kept while the camera films after a print.
const tailEvery = 2 * time.Second

// tail keeps frames for a while after a print ended, so the diagnosis shows
// what the printer does then: where the head parks, whether it moves again.
// They are stored with the print under diagnose/ende/, named after the
// seconds since the end.
type tail struct {
	s       *session
	outcome string
	ended   time.Time
	until   time.Time
	dir     string
	last    time.Time
	kept    int
}

func newTail(s *session, outcome string, ended time.Time, window time.Duration) (*tail, error) {
	dir := filepath.Join(s.dir, "diagnose", "ende")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}

	return &tail{s: s, outcome: outcome, ended: ended, until: ended.Add(window), dir: dir}, nil
}

// add keeps one frame every tailEvery.
func (t *tail) add(f frame) error {
	if !t.last.IsZero() && f.at.Sub(t.last) < tailEvery {
		return nil
	}

	// The size check of every other camera picture holds here too.
	if err := checkJPEG(f.jpeg); err != nil {
		return fmt.Errorf("a frame after the print is not usable: %w", err)
	}

	after := max(f.at.Sub(t.ended), 0)
	file := filepath.Join(t.dir, fmt.Sprintf("%04d_%03ds.jpg", t.kept+1, int(after.Seconds())))

	if err := os.WriteFile(file, f.jpeg, 0o640); err != nil {
		return err
	}

	t.last = f.at
	t.kept++

	return nil
}
