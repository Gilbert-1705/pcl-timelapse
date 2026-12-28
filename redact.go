package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// ffmpeg writes the camera address into its error messages, credentials
// included, in the escaping of the URL's userinfo ("geheim%20wort%21"). The
// log of Prusa Connect Local must not get them in any spelling, so a line is
// redacted twice before it is written:
//
//  1. every "scheme://userinfo@" becomes "scheme://xxxxx@", whatever the
//     escaping, and
//  2. every known spelling of the password (plain, path, query and userinfo
//     escaping) becomes "xxxxx", for a message that quotes it on its own.
//
// Some cameras take the credentials elsewhere in the address. So everything
// after a "?" goes too, and in the path the value after a name such as
// "password=". A secret in the path without such a name cannot be told from an
// ordinary path and stays (docs/security-notes.md).
//
// Lines are redacted whole: a password split across two writes is held back
// until its line is complete.

// userinfoAt finds the userinfo of an address up to its last "@" before the
// path. A password with an unescaped "@" is covered in full.
var userinfoAt = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s]*@`)

// queryAfter finds the query of an address or of a path. A "?" that ends a
// word is left alone.
var queryAfter = regexp.MustCompile(`\?[^\s]+`)

// namedSecret finds a value behind a name that credentials go by, as in the
// path "/user=admin&password=…&channel=1".
var namedSecret = regexp.MustCompile(`(?i)((?:user|username|usr|login|account|pass|passwd|password|pwd|token|secret|auth|key)=)[^&/?\s]+`)

// redact removes the credentials of an address from one line.
func redact(line string, secrets []string) string {
	line = userinfoAt.ReplaceAllString(line, "${1}xxxxx@")
	for _, secret := range secrets {
		line = strings.ReplaceAll(line, secret, "xxxxx")
	}

	line = queryAfter.ReplaceAllString(line, "?xxxxx")

	return namedSecret.ReplaceAllString(line, "${1}xxxxx")
}

// cameraError is an error of net/http for the log. net/http quotes the whole
// address, so only its scheme and host are kept, and the cause.
func cameraError(err error, address string) error {
	cause := err

	var quoted *url.Error
	if errors.As(err, &quoted) {
		cause = quoted.Err
	}

	where := "the camera"
	if parsed, parseErr := url.Parse(address); parseErr == nil && parsed.Host != "" {
		where = parsed.Scheme + "://" + parsed.Host
	}

	return fmt.Errorf("%s: %s", where, redact(cause.Error(), secretsOf(address)))
}

// minSecret is the shortest spelling of a password that is replaced where it
// stands on its own. A shorter one would turn ordinary words of a message into
// a guessing aid ("failed" with the password "a" becomes "fxxxxxiled"); the
// address itself is redacted by userinfoAt whatever the password's length.
const minSecret = 4

// secretsOf answers the address's query and every spelling of its password and
// userinfo that may appear in a message, at least minSecret long.
func secretsOf(address string) []string {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil
	}

	// The query as a whole, because one with a space in it ends too early for
	// queryAfter.
	forms := []string{parsed.RawQuery}

	if password, set := parsed.User.Password(); set && password != "" {
		forms = append(forms,
			parsed.User.String(),
			strings.TrimPrefix(url.UserPassword("", password).String(), ":"),
			url.PathEscape(password),
			url.QueryEscape(password),
			password,
		)
	}

	out := make([]string, 0, len(forms))
	for _, form := range forms {
		if len(form) >= minSecret && !slices.Contains(out, form) {
			out = append(out, form)
		}
	}

	return out
}

// maxHeldLine bounds a line that never ends; it is redacted and written once
// it is this long.
const maxHeldLine = 64 << 10

// redactedLog is ffmpeg's stderr: it writes whole, redacted lines with a
// prefix to the module's own stderr, which the host logs.
type redactedLog struct {
	mu      sync.Mutex
	out     io.Writer
	prefix  string
	secrets []string
	held    strings.Builder
	onLine  func(string) // sees every redacted line, e.g. to note decoding errors
}

func newRedactedLog(prefix, address string) *redactedLog {
	return &redactedLog{out: os.Stderr, prefix: prefix, secrets: secretsOf(address)}
}

func (l *redactedLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.held.Write(b)
	text := l.held.String()

	last := strings.LastIndexByte(text, '\n')
	if last < 0 && len(text) < maxHeldLine {
		return len(b), nil
	}

	complete, rest := text, ""
	if last >= 0 {
		complete, rest = text[:last], text[last+1:]
	}

	l.held.Reset()
	l.held.WriteString(rest)
	l.emit(complete)

	return len(b), nil
}

// Flush writes what is left once ffmpeg has ended.
func (l *redactedLog) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.emit(l.held.String())
	l.held.Reset()
}

func (l *redactedLog) emit(text string) {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			line = redact(line, l.secrets)
			fmt.Fprintf(l.out, "%s: %s%s\n", name, l.prefix, line)

			if l.onLine != nil {
				l.onLine(line)
			}
		}
	}
}
