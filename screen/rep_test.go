package screen

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/agentstate"
)

// REP (CSI n b) repeats the character printed last, whatever its bytes.
func TestRepeatCharacter(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"multibyte after ascii", "abg\r\n─\x1b[4b|", "abg\n─────|"},
		{"multibyte first", "─\x1b[4b|", "─────|"},
		{"ascii", "x\x1b[4b|", "xxxxx|"},
		{"ascii after multibyte", "─x\x1b[2b|", "─xxx|"},
		{"no parameter is one", "─\x1b[b|", "──|"},
		{"zero is one", "─\x1b[0b|", "──|"},
		{"after a style", "g\x1b[31m─\x1b[1m\x1b[3b|", "g────|"},
		{"after a cursor move", "g─\x1b[2;1H\x1b[3b|", "g─\n───|"},
		{"twice", "─\x1b[2b\x1b[2b|", "─────|"},
		{"wide", "g日\x1b[2b|", "g日日日|"},
		{"a cluster", "ge\u0301\x1b[2b|", "ge\u0301e\u0301e\u0301|"},
		{"nothing before", "\x1b[4b|", "|"},
		{"after a reset", "─\x1bc\x1b[4b|", "|"},
		{"a private b is not REP", "─\x1b[?4b|", "─|"},
		{"an OSC's b is not REP", "─\x1b]8;;http://b\x07b\x1b]8;;\x07|", "─b|"},
	} {
		for cut := 0; cut <= len(c.in); cut++ { // whole (0), then cut at every byte
			if c.name == "a cluster" && cut > 0 {
				break // x/vt drops a combining mark cut from its base, REP or not
			}
			s := New(20, 3, 0)
			s.Write([]byte(c.in[:cut]))
			s.Write([]byte(c.in[cut:]))
			got := strings.TrimRight(s.Snapshot(0).Plain(), " \n")
			s.Close()
			if got != c.want {
				t.Fatalf("%s, cut %d: %q, want %q", c.name, cut, got, c.want)
			}
		}
	}
}

// A copy is never cut between two of x/vt's writes, which would drop its mark.
func TestRepeatNeverCutsACopy(t *testing.T) {
	s := New(80, 24, 0)
	defer s.Close()
	// The whole screen, more than one writeChunk; \r sets the copies off its multiple of 3.
	s.Write([]byte("\re\u0301\x1b[1919b"))
	for y, line := range s.Snapshot(0).Lines {
		for x, c := range line {
			if c.Text != "e\u0301" {
				t.Fatalf("cell %d,%d: %q", x, y, c.Text)
			}
		}
	}
}

// A cluster longer than the run kept repeats from its base, never as bare marks.
func TestRepeatLongClusterKeepsItsBase(t *testing.T) {
	s := New(20, 3, 0)
	defer s.Close()
	s.Write([]byte("─e" + strings.Repeat("\u0301", 100) + "\x1b[3b|"))
	line := s.Snapshot(0).Lines[0]
	for x := 1; x <= 4; x++ {
		if !strings.HasPrefix(line[x].Text, "e\u0301") {
			t.Fatalf("cell %d: %q", x, line[x].Text)
		}
	}
	if line[5].Text != "|" {
		t.Fatalf("after the copies: %q", line[5].Text)
	}
}

// REP draws what the same stream with its copies written out draws, however
// long the run before it.
func TestRepeatDrawsTheCopies(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	chars := []string{"a", "─", "日", "e\u0301", "👩🏽‍🚀", "🇫🇷"}
	for i := range 500 {
		var rep, long strings.Builder
		for range 1 + r.IntN(3) { // under one writeChunk: no cluster of the run is cut
			c := chars[r.IntN(len(chars))]
			run, n := 1+r.IntN(20), 1+r.IntN(30)
			if r.IntN(2) == 0 { // the run opens with others
				o := strings.Repeat(chars[r.IntN(len(chars))], r.IntN(30))
				rep.WriteString(o)
				long.WriteString(o)
			}
			fmt.Fprintf(&rep, "%s\x1b[%db", strings.Repeat(c, run), n)
			long.WriteString(strings.Repeat(c, run+n))
		}
		draw := func(in string) (string, int, int) {
			s := New(37, 9, 0)
			defer s.Close()
			s.Write([]byte(in))
			snap := s.Snapshot(0)
			return snap.ANSI(), snap.CursorX, snap.CursorY
		}
		g, gx, gy := draw(rep.String())
		w, wx, wy := draw(long.String())
		if g != w || gx != wx || gy != wy {
			t.Fatalf("stream %d %q:\n%s\ncursor %d,%d, want\n%s\ncursor %d,%d", i, rep.String(), g, gx, gy, w, wx, wy)
		}
	}
}

// A count past the screen draws a screenful, never the count.
func TestRepeatIsBounded(t *testing.T) {
	var f repFilter
	drawn := 0
	f.expand([]byte("─\x1b[65535b"), 60, func(p []byte) error {
		drawn += utf8.RuneCount(p)
		return nil
	})
	if drawn > 70 {
		t.Fatalf("%d characters for a 60-cell screen", drawn)
	}
	// Nor does the run kept grow with the text: many characters, or one endless cluster.
	for _, in := range []string{strings.Repeat("─", 5000), "e" + strings.Repeat("\u0301", 5000)} {
		f.expand([]byte(in), 60, func([]byte) error { return nil })
		if len(f.run) == 0 || len(f.run) > repRunMax {
			t.Fatalf("%d bytes kept of a run of %d", len(f.run), len(in))
		}
	}
}

// One read of the holder's full of REPs asks for hundreds of megabytes: they
// go to x/vt as they are made, never held.
func TestRepeatHoldsNoExpansion(t *testing.T) {
	in := []byte("e" + strings.Repeat("\u0301", 31))
	for len(in) < 32<<10 {
		in = append(in, "\x1b[65535b"...)
	}
	var f repFilter
	largest, total := 0, 0
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f.expand(in, 2000, func(p []byte) error {
		largest, total = max(largest, len(p)), total+len(p)
		return nil
	})
	runtime.ReadMemStats(&after)
	if total < 100<<20 {
		t.Fatalf("%d bytes out: the REPs were not expanded", total)
	}
	if largest > writeChunk {
		t.Errorf("a piece of %d bytes, more than %d", largest, writeChunk)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 4<<20 {
		t.Errorf("%d bytes allocated for %d written", got, total)
	}
}

// x/vt's error (a closed screen) ends the expansion.
func TestRepeatStopsOnAnError(t *testing.T) {
	var f repFilter
	calls, closed := 0, errors.New("closed")
	err := f.expand([]byte("─\x1b[60000b"), 60000, func([]byte) error { calls++; return closed })
	if err != closed || calls != 1 {
		t.Fatalf("%v after %d writes", err, calls)
	}
}

var ruleRun = regexp.MustCompile(`─{4,}`)

// Every captured Claude screen, its rules drawn with REP as 2.1.352 and later
// draw them once the terminal said it repeats, judges as the capture does.
func TestClaudeRulesDrawnWithRepeat(t *testing.T) {
	sig := agentstate.Signatures()["claude"]
	files, err := filepath.Glob(filepath.Join("..", "agentstate", "testdata", "screens", "claude-*.txt"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no captures: %v", err)
	}
	rules := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		captured := string(b)
		stream := ruleRun.ReplaceAllStringFunc(replayable(captured), func(r string) string {
			rules++
			return fmt.Sprintf("─\x1b[%db", utf8.RuneCountInString(r)-1)
		})
		want, got := replay(captured, replayable(captured)), replay(captured, stream)
		if got.Plain() != want.Plain() {
			t.Errorf("%s: the screens differ:\n%s", filepath.Base(f), got.Plain())
		}
		if g, w := judge(sig, got.ANSI()), judge(sig, want.ANSI()); g != w {
			t.Errorf("%s: judged %v, the capture %v", filepath.Base(f), g, w)
		}
	}
	if rules == 0 {
		t.Fatal("no rule in the captures")
	}
}
