package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Placeholders only. None of them may ever be in a log line.
var cameraSecrets = []string{"viewer-name", "not-a-password"}

func holdsACameraSecret(text string) bool {
	for _, secret := range cameraSecrets {
		if strings.Contains(text, secret) {
			return true
		}
	}

	return false
}

// SEC-0033: net/http puts the whole address into its errors, the query and the
// username included.
func TestASnapshotErrorNamesOnlyTheCamerasHost(t *testing.T) {
	const query = "?user=viewer-name&password=not-a-password"

	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		select {
		case <-req.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()

	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "http://192.0.2.1/other"+query, http.StatusFound)
	}))
	defer redirecting.Close()

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "/%zz"+query)
		w.WriteHeader(http.StatusFound)
	}))
	defer broken.Close()

	withUser := func(address string) string {
		return strings.Replace(address, "http://", "http://viewer-name:not-a-password@", 1)
	}

	for what, c := range map[string]struct{ address, cause string }{
		"unreachable, query":    {"http://127.0.0.1:1/snap.jpg" + query, "refused"},
		"unreachable, userinfo": {"http://viewer-name:not-a-password@127.0.0.1:1/snap.jpg", "refused"},
		"timeout, query":        {slow.URL + "/snap.jpg" + query, "exceeded"},
		"timeout, userinfo":     {withUser(slow.URL) + "/snap.jpg", "exceeded"},
		"redirect, query":       {redirecting.URL + "/snap.jpg" + query, errRedirect.Error()},
		"redirect, userinfo":    {withUser(redirecting.URL) + "/snap.jpg", errRedirect.Error()},
		"broken redirect":       {broken.URL + "/snap.jpg" + query, "Location"},
		"path":                  {"http://127.0.0.1:1/user=viewer-name&password=not-a-password", "refused"},
	} {
		_, err := fetchJPEG(context.Background(), cameraClient(300*time.Millisecond), c.address)
		if err == nil {
			t.Errorf("%s: no error", what)
			continue
		}

		text := err.Error()
		if holdsACameraSecret(text) || strings.Contains(text, "192.0.2.1") {
			t.Errorf("%s: %s", what, text)
		}

		if !strings.Contains(text, "http://127.0.0.1:") || !strings.Contains(text, c.cause) {
			t.Errorf("%s: the message does not help: %s", what, text)
		}
	}
}

func TestCredentialsInTheAddressStayOutOfFFmpegsLines(t *testing.T) {
	for _, address := range []string{
		"rtsp://192.0.2.50/live?user=viewer-name&password=not-a-password",
		"rtsp://192.0.2.50/live?user=viewer-name&password=x y not-a-password",
		"rtsp://192.0.2.50/live?viewer-name:not-a-password",
		"rtsp://192.0.2.50/user=viewer-name&password=not-a-password&channel=1&stream=0.sdp?real_stream",
		"rtsp://192.0.2.50/user=viewer-name_password=not-a-password_channel=1",
	} {
		var out bytes.Buffer

		log := &redactedLog{out: &out, prefix: "ffmpeg: ", secrets: secretsOf(address)}
		_, _ = log.Write([]byte("Error opening input file " + address + ".\n[in#0] " + address + ": Connection refused\n"))
		log.Flush()

		if holdsACameraSecret(out.String()) || !strings.Contains(out.String(), "rtsp://192.0.2.50/") {
			t.Errorf("%s:\n%s", address, out.String())
		}
	}

	// What ffmpeg says besides addresses is left alone.
	for _, line := range []string{"Stream #0:0: Video: h264, 25 fps", "what now? nothing", "[h264 @ 0x55] Invalid level prefix"} {
		if got := redact(line, nil); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

func TestFFmpegsOwnErrorHidesTheQuery(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}

	address := "rtsp://127.0.0.1:1/live?user=viewer-name&password=not-a-password"

	var out bytes.Buffer

	log := &redactedLog{out: &out, prefix: "ffmpeg: ", secrets: secretsOf(address)}
	cmd := exec.Command(ffmpeg, ffmpegSource{ffmpeg: ffmpeg, url: address, fps: 1}.captureArgs()...)
	cmd.Stderr = log
	_ = cmd.Run()

	log.Flush()

	if out.Len() == 0 || holdsACameraSecret(out.String()) {
		t.Fatalf("ffmpeg's log:\n%s", out.String())
	}
}
