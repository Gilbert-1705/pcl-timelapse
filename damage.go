package main

import (
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"
)

// A camera stream can arrive damaged, mostly over a weak WLAN. ffmpeg then
// conceals the missing parts with what it has, and until the next keyframe the
// pictures carry grey blocks and smears. ffmpeg logs the errors but still
// hands out the pictures, and its options to drop them do not catch the
// frames that only inherit the damage. So the extension notes when ffmpeg
// reports a decoding error and does not pick frames that arrived around it,
// as long as the layer has clean ones.
const (
	damageBefore = 1 * time.Second // a frame can leave ffmpeg shortly before its error is logged
	damageAfter  = 4 * time.Second // the damage lasts until the next keyframe
	damageKept   = 256             // errors remembered at most

	// damageHintAfter is how many damaged layers of one print make the
	// module say once where the damage most likely comes from.
	damageHintAfter = 3
)

// decodeError matches ffmpeg's messages about a damaged H.264 or H.265 picture.
// The second line covers CAVLC, the entropy coding of the H.264 baseline
// profile that many cameras send: its errors use other words than CABAC's.
var decodeError = regexp.MustCompile(`(?i)error while decoding|decode of .* failed|concealing \d+|` +
	`block unavailable|reference picture missing|missing reference|non-existing pps|no frame!|` +
	`out of range intra|corrupt|invalid nal|cabac|mmco|` +
	`invalid level prefix|negative number of zero coeffs|mb_type \d+ in [IPB] slice too large|` +
	`sub_mb_type \d+ out of range|cbp too large|mb_skip_run -?\d+ is invalid|ref \d+ overflow`)

// damageLog keeps when ffmpeg reported damaged pictures.
type damageLog struct {
	mu  sync.Mutex
	now func() time.Time
	at  []time.Time
}

// streamDamage is the log of the camera stream. The module records one camera.
var streamDamage = &damageLog{now: time.Now}

// note looks at one line ffmpeg logged.
func (d *damageLog) note(line string) {
	if decodeError.MatchString(line) {
		d.mark(d.now())
	}
}

func (d *damageLog) mark(at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if n := len(d.at); n > 0 && at.Sub(d.at[n-1]) < 100*time.Millisecond {
		return // one damaged picture logs many lines
	}

	d.at = append(d.at, at)
	if len(d.at) > damageKept {
		d.at = append([]time.Time(nil), d.at[len(d.at)-damageKept:]...)
	}
}

// damaged answers whether a frame that arrived at t may carry damage.
func (d *damageLog) damaged(t time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	for i := len(d.at) - 1; i >= 0; i-- {
		m := d.at[i]
		if !t.Before(m.Add(-damageBefore)) && !t.After(m.Add(damageAfter)) {
			return true
		}

		if m.Add(damageAfter).Before(t) {
			break // the errors are in order; the older ones end before t too
		}
	}

	return false
}

// dropDamaged removes the frames of a closing layer that arrived around a
// decoding error, unless that would leave nothing to pick from.
func (s *session) dropDamaged(closing []buffered) []buffered {
	clean := make([]buffered, 0, len(closing))

	for _, b := range closing {
		if !streamDamage.damaged(b.at) {
			clean = append(clean, b)
		}
	}

	if len(clean) == len(closing) {
		return closing
	}

	s.noteDamagedLayer()

	if len(clean) == 0 {
		return closing
	}

	for _, b := range closing {
		if streamDamage.damaged(b.at) {
			_ = os.Remove(b.file)
		}
	}

	fmt.Fprintf(os.Stderr, "%s: %d of %d frames of layer %d left out, the stream was damaged\n",
		name, len(closing)-len(clean), len(closing), s.meta.Layers)

	return clean
}

// noteDamagedLayer counts a layer with damaged frames and, once enough
// layers of the print were hit, says once where that most likely comes from.
// The stream reaches ffmpeg over TCP, so the network on the way to the
// computer does not damage it; the camera or its own link does.
func (s *session) noteDamagedLayer() {
	s.damagedLayers++

	if s.damagedLayers != damageHintAfter {
		return
	}

	fmt.Fprintf(os.Stderr, "%s: hint: the camera stream keeps arriving damaged (%d layers so far). "+
		"This usually comes from the camera itself or its connection (for example weak Wi-Fi), "+
		"not from this computer. Frames around each error are left out.\n",
		name, s.damagedLayers)
}
