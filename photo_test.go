package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/busapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/event"
	"github.com/prusa3d/prusa-connect/sdk/storageapi"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
)

// printRun is what one short print through the whole module left behind.
type printRun struct {
	files    map[string][]byte
	afterEnd bool // the status said the camera filmed after the print
	status   Status
}

func (p printRun) find(suffix string) []byte {
	for path, body := range p.files {
		if strings.HasSuffix(path, suffix) {
			return body
		}
	}

	return nil
}

func (p printRun) count(part string) int {
	n := 0

	for path := range p.files {
		if strings.Contains(path, part) {
			n++
		}
	}

	return n
}

// printOnce records a print of four layers with mode and endWindow and ends it
// with outcome, through the module protocol, a fake camera and fake storage.
func printOnce(t *testing.T, mode, endWindow, outcome string, wantStored bool) printRun {
	t.Helper()

	if testing.Short() {
		t.Skip("records a print")
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}

	var shots atomic.Int64

	camera := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := shots.Add(1)
		x := []int{250, 280, 300, 540, 270}[n%5]
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(encode(t, scene(x)))
	}))
	defer camera.Close()

	feed := &fakeFeed{jobs: make(chan busapi.Window, 4), telemetry: make(chan busapi.Window, 64)}
	fleet := &fakeFleet{}
	fleet.z.Store(0.2)

	files := &fakeFiles{files: map[string][]byte{}}

	hostMethods := wirerpc.Methods{}
	for _, part := range []wirerpc.Methods{
		busapi.SubscribeHandler(feed), deviceapi.Handlers(fleet), storageapi.Handlers(files),
	} {
		for m, h := range part {
			hostMethods[m] = h
		}
	}

	hostSide, moduleSide := net.Pipe()

	host, err := wirerpc.NewConn(hostSide, wirerpc.Options{Role: wirerpc.RoleHost, Methods: hostMethods})
	if err != nil {
		t.Fatal(err)
	}

	module, err := wirerpc.NewConn(moduleSide, wirerpc.Options{Role: wirerpc.RoleChild, Methods: wirerpc.Methods{}})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	go func() { _ = host.Serve(ctx) }()
	go func() { _ = module.Serve(ctx) }()

	allowAnyCameraPort(t)

	settings := Settings{
		CameraURL: camera.URL, Storage: "local", Folder: "zeitraffer",
		CaptureFPS: 5, VideoFPS: 10, LayerSettle: "2s", MinLayers: 3, MaxPerLayer: 64, FFmpeg: "ffmpeg",
		Timezone: "Europe/Berlin", Mode: mode, EndWindow: endWindow,
	}
	if err = settings.check(); err != nil {
		t.Fatal(err)
	}

	rec := newRecorder()
	rec.start(ctx, module, settings, t.TempDir())

	time.Sleep(500 * time.Millisecond)

	feed.jobs <- busapi.Window{Events: []json.RawMessage{envelope(t, event.TypeDeviceJobStarted,
		map[string]any{"job_id": "J1", "device_job_id": "7", "started": time.Now(), "display_name": "Würfel.bgcode"})}}

	z := 0.2
	for range 4 {
		time.Sleep(3 * time.Second)

		z += 0.2
		fleet.z.Store(z)
		feed.telemetry <- busapi.Window{Telemetry: []json.RawMessage{envelope(t, event.TypeDeviceTelemetrySampled,
			map[string]any{"path": "/axis/z", "value": z})}}
	}

	time.Sleep(3 * time.Second)

	feed.jobs <- busapi.Window{Events: []json.RawMessage{envelope(t, event.TypeDeviceJobSettled,
		map[string]any{"job_id": "J1", "outcome": outcome})}}

	var run printRun

	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		st := statusOf(rec)
		run.afterEnd = run.afterEnd || st.AfterEnd

		if wantStored && st.LastVideo != "" && st.Rendering == 0 && !st.AfterEnd {
			break
		}

		if !wantStored && !st.Recording && !st.AfterEnd && st.Rendering == 0 && time.Now().After(deadline.Add(-25*time.Second)) {
			break
		}

		time.Sleep(200 * time.Millisecond)
	}

	run.status = statusOf(rec)

	files.mu.Lock()
	run.files = make(map[string][]byte, len(files.files))
	for path, body := range files.files {
		run.files[path] = body
	}
	files.mu.Unlock()

	cancel()
	rec.wait()

	return run
}

// Issue #6: mode photo keeps one photo of the finished print and no video.
// With end_window the camera films on after the print, for the diagnosis.
func TestModePhotoKeepsOnePhotoOfTheFinishedPrint(t *testing.T) {
	run := printOnce(t, "photo", "4s", "finished", true)

	photo := run.find("/foto.jpg")
	if len(photo) < 100 || checkJPEG(photo) != nil {
		t.Fatalf("no photo was stored: %v", keys(run.files))
	}

	if run.find("/zeitraffer.mp4") != nil {
		t.Fatal("mode photo stored a video")
	}

	if !bytes.Equal(photo, run.find("/vorschau.jpg")) {
		t.Fatal("the cover is not the photo")
	}

	info := run.find("/info.json")
	for _, want := range []string{`"modus": "photo"`, `"video": false`, `"foto": true`, `"ergebnis": "finished"`} {
		if !bytes.Contains(info, []byte(want)) {
			t.Fatalf("info.json lacks %s: %s", want, info)
		}
	}

	if !run.afterEnd {
		t.Fatal("the status never said that the camera films after the print")
	}

	if n := run.count("/diagnose/ende/"); n < 1 {
		t.Fatalf("no frames after the print were stored: %v", keys(run.files))
	}
}

// A cancelled print gets no photo, and in mode photo nothing at all.
func TestModePhotoKeepsNothingOfACancelledPrint(t *testing.T) {
	run := printOnce(t, "photo", "0s", "cancelled", false)

	if len(run.files) != 0 {
		t.Fatalf("a cancelled print left %v", keys(run.files))
	}

	if run.status.Recording || run.status.AfterEnd || run.status.LastError != "" {
		t.Fatalf("after the print: %+v", run.status)
	}
}

// Mode both keeps the video and the photo.
func TestModeBothKeepsVideoAndPhoto(t *testing.T) {
	run := printOnce(t, "both", "0s", "finished", true)

	video := run.find("/zeitraffer.mp4")
	if len(video) < 1000 || !bytes.Contains(video[:64], []byte("ftyp")) {
		t.Fatalf("no video: %v", keys(run.files))
	}

	if run.find("/foto.jpg") == nil {
		t.Fatalf("no photo: %v", keys(run.files))
	}

	if run.afterEnd || run.count("/diagnose/ende/") != 0 {
		t.Fatal("without end_window the camera filmed after the print")
	}
}

func TestModeAndEndWindowAreChecked(t *testing.T) {
	base := func() Settings {
		return Settings{Storage: "local", CaptureFPS: 2, VideoFPS: 30, LayerSettle: "12s", MaxPerLayer: 64}
	}

	s := base()
	if err := s.check(); err != nil || s.Mode != modeTimelapse || s.endWindow != 0 || !s.wantsVideo() || s.wantsPhoto() {
		t.Fatalf("defaults: %v %+v", err, s)
	}

	for _, mode := range []string{"photo", "BOTH", " timelapse "} {
		s = base()
		s.Mode = mode
		if err := s.check(); err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
	}

	for _, bad := range []Settings{{Mode: "video"}, {EndWindow: "11m"}, {EndWindow: "-1s"}, {EndWindow: "soon"}} {
		s = base()
		s.Mode, s.EndWindow = bad.Mode, bad.EndWindow
		if err := s.check(); err == nil {
			t.Fatalf("mode %q end_window %q were taken", bad.Mode, bad.EndWindow)
		}
	}
}
