package screen

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

// A count past the screen draws a screenful, never the count.
func TestRepeatIsBounded(t *testing.T) {
	var f repFilter
	if got := utf8.RuneCount(f.filter([]byte("─\x1b[65535b"), 60)); got > 70 {
		t.Fatalf("%d characters for a 60-cell screen", got)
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
