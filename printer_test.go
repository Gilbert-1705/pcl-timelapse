package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
)

// namedFleet is a server with the printers a test gives it.
type namedFleet struct {
	fakeFleet
	printers []deviceapi.Device
	unread   bool // the list cannot be read
}

func (f *namedFleet) List(_ context.Context, p deviceapi.ListParams) (deviceapi.Page, error) {
	if f.unread {
		return deviceapi.Page{}, errNotHere
	}

	from := min(p.Offset, len(f.printers))
	to := min(from+p.Limit, len(f.printers))

	return deviceapi.Page{Items: f.printers[from:to], Total: len(f.printers), Limit: p.Limit, Offset: p.Offset}, nil
}

// startPrint gives a recorder with the printer setting the start of a print on
// device and answers its status afterwards.
func startPrint(t *testing.T, fleet *namedFleet, setting, device string) (*recorder, Status) {
	t.Helper()

	fleet.z.Store(0.2)

	hostSide, moduleSide := net.Pipe()
	host, _ := wirerpc.NewConn(hostSide, wirerpc.Options{Role: wirerpc.RoleHost, Methods: deviceapi.Handlers(fleet)})
	module, _ := wirerpc.NewConn(moduleSide, wirerpc.Options{Role: wirerpc.RoleChild, Methods: wirerpc.Methods{}})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)

	go func() { _ = host.Serve(ctx) }()
	go func() { _ = module.Serve(ctx) }()

	settings := usableSettings()
	settings.CameraURL, settings.Printer = "http://127.0.0.1/snapshot.jpg", setting

	// Without ffmpeg the recorder stops right after it has picked the printer.
	settings.FFmpeg = "/nonexistent/ffmpeg"

	if err := settings.check(); err != nil {
		t.Fatal(err)
	}

	rec := newRecorder()
	rec.conn, rec.settings, rec.dataDir = module, settings, t.TempDir()

	t.Cleanup(func() { cancel(); rec.wait() })

	rec.bind(ctx)

	job := jobEvent{deviceID: device}
	job.job.JobID = "J1"
	rec.onJob(ctx, job)

	return rec, statusOf(rec)
}

// Whoever may rename a printer can give it another printer's ID as its name.
// The setting still means the printer with that ID, wherever it is in the list.
func TestAnExactPrinterIDComesBeforeAName(t *testing.T) {
	mine, other := deviceapi.Device{ID: "P1", Name: "Core One"}, deviceapi.Device{ID: "P2", Name: "P1"}

	for _, printers := range [][]deviceapi.Device{{mine, other}, {other, mine}} {
		rec, status := startPrint(t, &namedFleet{printers: printers}, "P1", "P2")

		if status.DeviceID != "P1" || rec.active != nil {
			t.Errorf("a print on P2: following %q, recording %v", status.DeviceID, rec.active != nil)
		}
	}
}

// Two printers with the name in the setting: neither is recorded, because the
// pictures of the wrong one would go to people who may not see the right one.
func TestTwoPrintersOfTheSameNameAreNotGuessedBetween(t *testing.T) {
	fleet := &namedFleet{printers: []deviceapi.Device{{ID: "P1", Name: "MK4 left"}, {ID: "P2", Name: "mk4 LEFT"}}}

	rec, status := startPrint(t, fleet, "MK4 left", "P2")

	if status.DeviceID != "" || rec.active != nil {
		t.Fatalf("following %q, recording %v", status.DeviceID, rec.active != nil)
	}

	if !strings.Contains(status.LastError, "2 printers have the name") ||
		strings.Contains(status.LastError, "P1") || strings.Contains(status.LastError, "MK4 left") {
		t.Fatalf("the tab says %q", status.LastError)
	}

	// Renamed: the next print is recorded without a restart.
	fleet.printers[1].Name = "MK4 right"

	job := jobEvent{deviceID: "P1"}
	job.job.JobID = "J2"
	rec.onJob(t.Context(), job)

	if status = statusOf(rec); status.DeviceID != "P1" || rec.active == nil || strings.Contains(status.LastError, "2 printers") {
		t.Fatalf("after the renaming: %+v", status)
	}
}

func TestMatchPrinters(t *testing.T) {
	printers := []deviceapi.Device{
		{ID: "P1", Name: "Core One"}, {ID: "P2", Name: " MK4 "}, {ID: "P3", Name: "Old", Retired: true},
		{ID: "P4", Name: "P3"}, {ID: "P5", Name: "Twin"}, {ID: "P6", Name: "twin"}, {ID: "P7", Name: "Twin", Retired: true},
	}

	for want, ids := range map[string]string{
		"": "P1 P2 P4 P5 P6", "P1": "P1", "core one": "P1", "MK4": "P2", "Twin": "P5 P6",
		"Old": "", "nobody": "",
		"P3": "", // a removed printer's ID is not taken over by a name
	} {
		var got []string
		for _, d := range matchPrinters(printers, want) {
			got = append(got, d.ID)
		}

		if strings.Join(got, " ") != ids {
			t.Errorf("%q means %v, want %q", want, got, ids)
		}
	}
}

// A recording carried on after a restart belongs to a printer, and only people
// who may observe that printer are told about the print.
func TestACarriedOnRecordingIsBoundToItsPrinter(t *testing.T) {
	fleet := &namedFleet{printers: []deviceapi.Device{{ID: "P1", Name: "Core One"}, {ID: "P2", Name: "MK4"}}}
	rec, _ := startPrint(t, fleet, "", "P1")

	// The same recorder as after a restart: two printers, no setting.
	rec.setStatus(func(s *Status) { s.DeviceID, s.DeviceName = "", "" })
	rec.begin(t.Context(), rec.active)

	if status := statusOf(rec); status.DeviceID != "P1" {
		t.Fatalf("following %q", status.DeviceID)
	}
}

func TestWithoutAPrinterTheStatusTellsNothingOfAPrint(t *testing.T) {
	rec := newRecorder()
	rec.status = Status{Configured: true, Storage: "local", Recording: true, Job: "secret-part.bgcode", LastVideo: "x/y.mp4"}

	answer := httptest.NewRecorder()
	rec.routes().ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "/status", nil))

	if body := answer.Body.String(); strings.Contains(body, "secret-part") || strings.Contains(body, "y.mp4") ||
		!strings.Contains(body, `"configured":true`) {
		t.Fatalf("status: %s", body)
	}
}

// A print that ended while the server was down is finished after the start.
// Its name reaches the tab only if its own printer is the one followed.
func TestAFailedLeftoverNamesThePrintOnlyToItsPrinter(t *testing.T) {
	for _, c := range []struct {
		followed string
		told     bool
	}{{"", false}, {"P2", false}, {"P1", true}} {
		fleet := &namedFleet{printers: []deviceapi.Device{{ID: "P1", Name: "Core One"}, {ID: "P2", Name: "MK4"}}}
		rec, _ := startPrint(t, fleet, "", "P1")

		s := rec.active
		if s == nil {
			t.Fatal("nothing is recorded")
		}

		rec.active = nil
		rec.setStatus(func(st *Status) { *st = Status{Configured: true, Storage: "local", DeviceID: c.followed} })

		// No frame was kept, so there is nothing to store.
		rec.finish(t.Context(), s, "finished")

		for end := time.Now().Add(10 * time.Second); statusOf(rec).Rendering > 0 && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}

		// The fake server calls every print Würfel.bgcode.
		if got := statusOf(rec); strings.Contains(got.LastError, "Würfel") != c.told {
			t.Errorf("following %q: the tab says %q", c.followed, got.LastError)
		}
	}
}

// A setting that means no printer is not an empty setting: nothing is recorded
// until it means one again, and that is noticed without a restart.
func TestASettingWithoutItsPrinterRecordsNothing(t *testing.T) {
	other := deviceapi.Device{ID: "P2", Name: "MK4"}

	for what, c := range map[string]struct {
		setting  string
		printers []deviceapi.Device
	}{
		"renamed":      {"Core One", []deviceapi.Device{{ID: "P1", Name: "Core Two"}, other}},
		"retired ID":   {"P1", []deviceapi.Device{{ID: "P1", Name: "Core One", Retired: true}, other}},
		"unknown name": {"nobody", []deviceapi.Device{other}},
	} {
		fleet := &namedFleet{printers: c.printers}
		rec, status := startPrint(t, fleet, c.setting, "P2")

		if status.DeviceID != "" || rec.active != nil {
			t.Errorf("%s: following %q, recording %v", what, status.DeviceID, rec.active != nil)
		}

		if !strings.Contains(status.LastError, "no printer has the ID or the name") || strings.Contains(status.LastError, c.setting) {
			t.Errorf("%s: the tab says %q", what, status.LastError)
		}

		fleet.printers = []deviceapi.Device{{ID: "P1", Name: c.setting}, other}

		job := jobEvent{deviceID: "P1"}
		job.job.JobID = "J2"
		rec.onJob(t.Context(), job)

		if status = statusOf(rec); status.DeviceID != "P1" || rec.active == nil || strings.Contains(status.LastError, "no printer has") {
			t.Errorf("%s, put right: %+v", what, status)
		}
	}
}

// A changed setting restarts the extension. A recording of another printer is
// not carried on then, because the rights are asked for the printer followed.
func TestAfterARestartOnlyTheRightPrintersRecordingCarriesOn(t *testing.T) {
	two := []deviceapi.Device{{ID: "P1", Name: "Core One"}, {ID: "P2", Name: "MK4"}}
	twins := []deviceapi.Device{{ID: "P1", Name: "MK4"}, {ID: "P2", Name: "MK4"}}

	for what, c := range map[string]struct {
		setting   string
		printers  []deviceapi.Device
		unread    bool
		carriesOn bool
	}{
		"another printer":              {setting: "P2", printers: two},
		"two printers of that name":    {setting: "MK4", printers: twins},
		"no printer of that name":      {setting: "nobody", printers: two},
		"a name, printers unread":      {setting: "Core One", printers: two, unread: true},
		"the same printer":             {setting: "P1", printers: two, carriesOn: true},
		"the same printer by name":     {setting: "core one", printers: two, carriesOn: true},
		"the same ID, printers unread": {setting: "P1", printers: two, unread: true, carriesOn: true},
		"no setting":                   {printers: two, carriesOn: true},
	} {
		fleet := &namedFleet{printers: two}
		rec, _ := startPrint(t, fleet, "", "P1")

		if rec.active == nil {
			t.Fatal("nothing is recorded")
		}

		fleet.printers, fleet.unread = c.printers, c.unread
		rec.settings.Printer, rec.active = c.setting, nil
		rec.access = &fakeAccess{observers: map[string]string{"user:beta": "P2"}}
		rec.setStatus(func(s *Status) { *s = Status{Configured: true, Storage: "local"} })

		rec.bind(t.Context())
		rec.recover(t.Context())

		if (rec.active != nil) != c.carriesOn || (len(rec.leftovers) == 1) == c.carriesOn {
			t.Errorf("%s: recording %v, %d to finish", what, rec.active != nil, len(rec.leftovers))
		}

		if rec.active != nil {
			if got := statusOf(rec).DeviceID; got != "P1" {
				t.Errorf("%s: following %q", what, got)
			}

			// Without ffmpeg the camera did not start, so say what it would.
			rec.setStatus(func(s *Status) { s.Recording, s.Job = true, "Würfel.bgcode" })
			rec.setPreview([]byte{0xff, 0xd8, 0xff, 0xd9})
		}

		// user:beta may observe P2 only, the print is on P1.
		if w := serve(t, rec, "user:beta", "/status", "device=P2"); strings.Contains(w.Body.String(), "Würfel") {
			t.Errorf("%s: status %s", what, w.Body.String())
		}

		if w := serve(t, rec, "user:beta", "/preview", ""); w.Code != http.StatusNoContent {
			t.Errorf("%s: preview %d", what, w.Code)
		}
	}
}

// The server answers at most 200 printers at a time.
func TestPrintersBeyondTheFirstPageAreFound(t *testing.T) {
	var printers []deviceapi.Device
	for n := range 450 {
		printers = append(printers, deviceapi.Device{ID: fmt.Sprintf("X%d", n), Name: fmt.Sprintf("Farm %d", n)})
	}

	printers[10].Name, printers[410].Name = "Twin", "Twin"
	fleet := &namedFleet{printers: printers}

	if _, status := startPrint(t, fleet, "Farm 420", "X1"); status.DeviceID != "X420" {
		t.Errorf("a printer on the third page: following %q, %q", status.DeviceID, status.LastError)
	}

	if _, status := startPrint(t, fleet, "Twin", "X10"); status.DeviceID != "" || !strings.Contains(status.LastError, "2 printers have the name") {
		t.Errorf("the same name on two pages: following %q, %q", status.DeviceID, status.LastError)
	}
}
