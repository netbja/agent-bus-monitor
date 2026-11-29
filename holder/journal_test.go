package holder

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeJournal listens where journald's native socket would be and returns
// each entry's fields as they arrive.
func fakeJournal(t *testing.T) (string, func() map[string]string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "journal.sock")
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return sock, func() map[string]string {
		t.Helper()
		buf := make([]byte, 64<<10)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := c.Read(buf)
		if err != nil {
			t.Fatalf("no journal entry: %v", err)
		}
		return decodeJournal(t, buf[:n])
	}
}

// decodeJournal reads the native protocol: KEY=value lines, or KEY, a line
// break, a 64-bit little-endian length, the value, a line break.
func decodeJournal(t *testing.T, b []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	for len(b) > 0 {
		nl := bytes.IndexByte(b, '\n')
		if nl < 0 {
			t.Fatalf("an entry without its last line break: %q", b)
		}
		line := string(b[:nl])
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
			b = b[nl+1:]
			continue
		}
		b = b[nl+1:]
		if len(b) < 8 {
			t.Fatalf("%s: no length", line)
		}
		n := binary.LittleEndian.Uint64(b[:8])
		b = b[8:]
		if uint64(len(b)) < n+1 || b[n] != '\n' {
			t.Fatalf("%s: a value of %d bytes not ended by a line break", line, n)
		}
		out[line] = string(b[:n])
		b = b[n+1:]
	}
	return out
}

// A line about one terminal goes to journald with AGENT and PROJECT
// (resource-limits §12.6), and nowhere else: the unit's stderr is the
// journal too, so writing both would say it twice. A value with a line
// break stays one field.
func TestTermLogJournal(t *testing.T) {
	sock, next := fakeJournal(t)
	var stderr bytes.Buffer
	s := &Server{cfg: Config{Project: "demo", Journal: sock}, stderr: &stderr}
	s.termLog(nil, "t3", "coder", "no cap B: %s", "a\nb")
	got := next()
	want := map[string]string{"MESSAGE": "holder: terminal t3: no cap B: a\nb", "AGENT": "coder", "PROJECT": "demo",
		"PRIORITY": "6", "SYSLOG_IDENTIFIER": "agentbus-holder"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (entry %q)", k, got[k], v, got)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("also on stderr: %q", stderr.String())
	}
}

// No journal (its socket absent, or none set): the line goes to stderr; a
// writer given (a test's Log) takes it before either.
func TestTermLogFallbacks(t *testing.T) {
	for _, sock := range []string{"", filepath.Join(t.TempDir(), "absent.sock")} {
		var stderr bytes.Buffer
		s := &Server{cfg: Config{Project: "demo", Journal: sock}, stderr: &stderr}
		s.termLog(nil, "t1", "coder", "gone %d", 7)
		if stderr.String() != "holder: terminal t1: gone 7\n" {
			t.Errorf("journal %q: stderr %q", sock, stderr.String())
		}
	}
	sock, _ := fakeJournal(t)
	var w, stderr bytes.Buffer
	s := &Server{cfg: Config{Project: "demo", Journal: sock}, stderr: &stderr}
	s.termLog(&w, "t1", "coder", "x")
	if w.String() != "holder: terminal t1: x\n" || stderr.Len() != 0 {
		t.Errorf("writer %q, stderr %q", w.String(), stderr.String())
	}
}

// A latched screen's line is the terminal's own (logf, termLog's), with its
// offset only: terminal output may hold secrets.
func TestLatchLogsThroughTheTerminal(t *testing.T) {
	var got []string
	term := &terminal{emuState: newEmuState(0), logf: func(format string, a ...any) { got = append(got, fmt.Sprintf(format, a...)) }}
	term.mu.Lock()
	term.latch("invalid", "a gap")
	term.mu.Unlock()
	if len(got) != 1 || got[0] != "screen invalid at byte 0: a gap" {
		t.Fatalf("logged %q", got)
	}
}
