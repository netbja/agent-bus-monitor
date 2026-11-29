package holder

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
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
	stderr := captureStderr(t, func() {
		term.mu.Lock()
		term.latch("invalid", "a gap")
		term.mu.Unlock()
	})
	if len(got) != 1 || got[0] != "screen invalid at byte 0: a gap" || stderr != "" {
		t.Fatalf("logged %q, stderr %q (never both: foureyes on 4d-3)", got, stderr)
	}
}

// captureStderr is what f writes to os.Stderr.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	f()
	os.Stderr = old
	w.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

// busyTree is a delegated holder's tree whose removal fails.
type busyTree struct{}

func (busyTree) Agent(string, string, string) (cgroot.AgentCgroup, error) {
	return cgroot.AgentCgroup{}, errors.New("unused")
}
func (busyTree) Remove(string) error { return errors.New("busy") }

// The terminal's end carries its role into the journal (AGENT), at the
// cgroup end and at its scope's stop (foureyes, reviewer-codex on 4d-3).
func TestTerminalEndLinesCarryTheRole(t *testing.T) {
	sock, next := fakeJournal(t)
	s := &Server{cfg: Config{Project: "demo", Journal: sock, Cgroups: &Cgroups{Kill: func(string) error { return nil }}}, tree: busyTree{}}
	s.endCgroup("t4", "coder", "/x")
	if got := next(); got["AGENT"] != "coder" || got["PROJECT"] != "demo" || got["MESSAGE"] != "holder: terminal t4: busy" {
		t.Fatalf("cgroup end: %q", got)
	}
	s.cfg.Scopes = &Scopes{Stop: func(...string) error { return errors.New("Access denied") }}
	s.stopTermScope("t5", "foureyes", "u.scope")
	if got := next(); got["AGENT"] != "foureyes" || got["MESSAGE"] != "holder: terminal t5: stopping its scope: Access denied" {
		t.Fatalf("scope stop: %q", got)
	}
}
