package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/screen"
)

const barTestText = "THE BAR"

// twoTerms is the person's terminal with the bar (rows) and the terminal
// the program believes in (rows-1), both fed the same output.
type twoTerms struct {
	bar        *attachBar
	outer, ref screen.Screen
	rows       int
}

func newTwoTerms(cols, rows int) *twoTerms {
	w := &twoTerms{bar: newAttachBar(cols, rows, barTestText), outer: screen.New(cols, rows, 5000), ref: screen.New(cols, rows-1, 5000), rows: rows}
	w.outer.Write(w.bar.draw())
	return w
}

func (w *twoTerms) feed(p []byte) {
	w.ref.Write(p)
	w.outer.Write(w.bar.feed(p))
}

// diff says how the outer terminal differs from the program's: "" when its
// rows, styles, cursor and history are the same and the bar is on the last.
func (w *twoTerms) diff() string {
	a, b := w.ref.Snapshot(5000), w.outer.Snapshot(5000)
	switch {
	case a.CursorX != b.CursorX || a.CursorY != b.CursorY:
		return fmt.Sprintf("cursor %d,%d, want %d,%d", b.CursorX, b.CursorY, a.CursorX, a.CursorY)
	case !reflect.DeepEqual(a.Scrollback, b.Scrollback):
		return fmt.Sprintf("history of %d lines, want %d", len(b.Scrollback), len(a.Scrollback))
	}
	for y := range a.Lines {
		if !reflect.DeepEqual(a.Lines[y], b.Lines[y]) {
			return fmt.Sprintf("row %d is %q, want %q", y+1, rowText(b, y), rowText(a, y))
		}
	}
	if got := rowText(b, w.rows-1); got != barTestText && !w.bar.screen().saved {
		return fmt.Sprintf("the bar's row is %q", got)
	}
	return ""
}

func (w *twoTerms) close() { w.outer.Close(); w.ref.Close() }

func rowText(s screen.Snapshot, y int) string {
	return screen.Snapshot{Lines: s.Lines[y : y+1]}.Plain()
}

// inlineOutput is a client that draws as Claude Code does: the margins reset
// as it starts, then its history scrolls and its input is drawn again under it.
func inlineOutput(n int) []byte {
	rule := strings.Repeat("─", 100)
	input := "\x1b[2m" + rule + "\x1b[0m\r\n❯ \r\n" + rule + "\r\n  ctx 44%"
	var b strings.Builder
	b.WriteString("\x1b7\x1b[r\x1b8\x1b[?25l" + input)
	for i := range n {
		fmt.Fprintf(&b, "\r\x1b[3A\x1b[J\x1b[32m● line %d of the output\x1b[0m\r\n%s", i, input)
	}
	return []byte(b.String())
}

// recordedOutput is what a client wrote in a term recording.
func recordedOutput(t *testing.T, path string) (out []byte) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var l struct {
			K string `json:"k"`
			D []byte `json:"d"`
		}
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.K == "out" {
			out = append(out, l.D...)
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: no output", path)
	}
	return out
}

// The program's screen is what it would be on a terminal one row shorter,
// its history included, whatever the size of the frames; the bar stays.
func TestAttachBarKeepsTheProgramsScreen(t *testing.T) {
	for name, out := range map[string][]byte{
		"codex":  recordedOutput(t, "../../agentstate/testdata/raw/codex/f12-at-input.jsonl"),
		"inline": inlineOutput(120),
	} {
		for _, size := range []int{1, 7, 997} {
			w := newTwoTerms(120, 40)
			for i := 0; i < len(out); i += size {
				w.feed(out[i:min(i+size, len(out))])
			}
			if d := w.diff(); d != "" {
				t.Errorf("%s in frames of %d: %s", name, size, d)
			}
			if name == "inline" && len(w.ref.Snapshot(5000).Scrollback) < 50 {
				t.Errorf("%s did not scroll", name)
			}
			w.close()
		}
	}
}

// Random output, outside the limits the spec names (§4.1): a restore with no
// save, an erase of the screen before the restore, a line left waiting to
// wrap, a cursor under the region. x/vt mishandles a region past
// its last row, and CSI L and M in a region: they were tried against xterm.js instead.
func TestAttachBarRandomOutput(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 1))
		n := func(k int) int { return 1 + r.IntN(k) }
		ops := []func() string{
			func() string { return fmt.Sprintf("text %d", n(999)) }, func() string { return "é─❯" }, func() string { return "\r\n" }, func() string { return "\n" },
			func() string { return fmt.Sprintf("\x1b[%d;%dH", n(30), n(60)) }, func() string { return fmt.Sprintf("\x1b[%dd", n(30)) },
			func() string { return fmt.Sprintf("\x1b[%dA", n(25)) }, func() string { return "\x1b[1B" }, // x/vt goes down past the margin, terminals stop at it
			func() string { return "\x1b[J" }, func() string { return "\x1b[2J" }, func() string { return "\x1b[1J" }, func() string { return "\x1b[K" },
			func() string { return "\x1b[r" }, func() string { return fmt.Sprintf("\x1b[%d;%dr", n(8), 10+n(13)) },
			func() string { return "\x1bM" },
			func() string { return "\x1b7" }, func() string { return "\x1b8" }, func() string { return "\x1b(B" }, func() string { return fmt.Sprintf("\x1b[%dm", 30+n(7)) }, func() string { return "\x1b[0m" },
		}
		w := newTwoTerms(80, 24)
		var trail []string
		for range 120 {
			op := ops[r.IntN(len(ops))]()
			if op == "\x1b8" && !w.bar.screen().saved || op == "\x1b[2J" && w.bar.screen().saved {
				continue
			}
			trail = append(trail, op)
			w.feed([]byte(op))
			if d := w.diff(); d != "" {
				t.Errorf("seed %d: %s after %q", seed, d, trail[max(0, len(trail)-8):])
				break
			}
			if s := w.ref.Snapshot(0); s.CursorX >= 78 || s.CursorY+1 >= w.bar.screen().bot && w.bar.screen().bot < 23 {
				break
			}
		}
		w.close()
		if t.Failed() {
			return
		}
	}
}

// Each rewrite of §4.1, on a terminal of 40 rows: what the program writes,
// what the terminal gets, and whether the bar is drawn after it.
func TestAttachBarRewrites(t *testing.T) {
	// the bar's row erased: the terminal keeps the normal screen, or what 2J clears
	const erase = "\x1b7\x1b[?6l\x1b[40;1H\x1b[0m\x1b[2K\x1b8"
	for in, want := range map[string]struct {
		out   string
		drawn bool
		first string // what the terminal gets before it
	}{
		"\x1b[r":                 {"\x1b[1;39r", false, ""},
		"\x1b[5r":                {"\x1b[5;39r", false, ""},
		"\x1b[5;20r":             {"\x1b[5;20r", false, ""},
		"\x1b[1;40r":             {"\x1b[1;39r", false, ""},
		"\x1b[39;40r":            {"", false, ""},
		"\x1b[?1049r":            {"\x1b[?1049r", false, ""}, // restores private modes: no region
		"\x1b[999;999H":          {"\x1b[39;999H", false, ""},
		"\x1b[40f":               {"\x1b[39;1f", false, ""},
		"\x1b[39;3H":             {"\x1b[39;3H", false, ""},
		"\x1b[H":                 {"\x1b[H", false, ""},
		"\x1b[50d":               {"\x1b[39d", false, ""},
		"\x1b[J":                 {"\x1b[J", true, ""},
		"\x1b[0J":                {"\x1b[0J", true, ""},
		"\x1b[?J":                {"\x1b[?J", true, ""},
		"\x1b[2J":                {"\x1b[2J", true, erase},
		"\x1b[1J":                {"\x1b[1J", false, ""},
		"\x1b[3J":                {"\x1b[3J", false, ""},
		"\x1b[?1049h":            {"\x1b[?1049h", true, erase},
		"\x1b[?25;1047h":         {"\x1b[?25;1047h", true, erase},
		"\x1b[?47l":              {"\x1b[?47l", true, ""},
		"\x1bc":                  {"\x1bc", true, ""},
		"\x1b[!p":                {"\x1b[!p", true, ""},
		"\x1b#8":                 {"\x1b#8", true, ""},
		"\x1b[?3h":               {"\x1b[?3h", true, ""},
		"\x1b]2;a [2J title\a":   {"\x1b]2;a [2J title\a", false, ""},
		"\x1b]2;x\x1b\\y":        {"\x1b]2;x\x1b\\y", false, ""},
		"\x1b[12\x18J":           {"\x1b[12\x18J", false, ""}, // given up: J is text
		"\x1b[38;2;1;2;3mhi é\n": {"\x1b[38;2;1;2;3mhi é\n", false, ""},
	} {
		b := newAttachBar(120, 40, barTestText)
		b.draw()
		got := string(b.feed([]byte(in)))
		out, bar, drawn := strings.Cut(strings.TrimPrefix(got, want.first), "\x1b7")
		if out != want.out || drawn != want.drawn || drawn && !strings.Contains(bar, "\x1b[40;1H") {
			t.Errorf("%q: %q, want %q, the bar drawn %v", in, got, want.out, want.drawn)
		}
	}
}

// The bar is never drawn between the program's save of the cursor and its
// restore, inside a sequence, or inside a character, and it is after.
func TestAttachBarWaits(t *testing.T) {
	const bar = "\x1b[40;1H"
	for _, erase := range []string{"\x1b[2J", "\x1b[?2J"} { // some terminals keep the erased screen in their history: the bar goes first
		b := newAttachBar(120, 40, "one")
		b.draw()
		if got := strings.Split(string(b.feed([]byte(erase))), erase); len(got) != 2 || !strings.Contains(got[0], bar) || strings.Contains(got[0], "one") || !strings.Contains(got[1], "one") {
			t.Errorf("%q: %q", erase, got)
		}
	}
	for name, c := range map[string]struct{ before, after string }{
		"ESC 7":               {"\x1b7", "\x1b8"},
		"CSI s":               {"\x1b[s", "\x1b[u"},
		"?1048":               {"\x1b[?1048h", "\x1b[?1048l"},
		"a string":            {"\x1b]2;tit", "le\a"},
		"a 3-byte character":  {"\xe2\x94", "\x80"},
		"a very long CSI":     {"\x1b[" + strings.Repeat("1;", 200), "m"},
		"a reset ends a save": {"\x1b7", "\x1bc"},
	} {
		b := newAttachBar(120, 40, "one")
		b.draw()
		got := string(b.feed([]byte(c.before)))
		b.set("two")
		if d := string(b.draw()); d != "" || strings.Contains(got, bar) {
			t.Errorf("%s: drawn inside: %q %q", name, got, d)
		}
		if got = string(b.feed([]byte(c.after))); !strings.HasPrefix(got, c.after) || strings.Count(got, bar) != 1 || !strings.Contains(got, "two") {
			t.Errorf("%s: then %q", name, got)
		}
	}
	// A sequence cut by the frame is held: a drawing goes before it, whole.
	for _, cut := range []string{"\x1b", "\x1b[", "\x1b[3", "\x1b("} {
		b := newAttachBar(120, 40, "one")
		b.draw()
		first := string(b.feed([]byte("a" + cut)))
		b.set("two")
		if d := string(b.draw()); first != "a" || !strings.Contains(d, "two") {
			t.Errorf("cut at %q: %q then %q", cut, first, d)
		}
	}
	// The flag is each screen's: an old program saves, then switches.
	w := newTwoTerms(80, 12)
	defer w.close()
	w.feed([]byte("\x1b7\x1b[?47h\x1b[H"))
	for i := range 20 {
		w.feed(fmt.Appendf(nil, "\r\nline %d", i))
	}
	if d := w.diff(); d != "" {
		t.Error("save, then the other screen: " + d)
	}
	w.feed([]byte("\x1b7\x1b[?47l\x1b8"))
	if d := w.diff(); d != "" {
		t.Error("back: " + d)
	}
}

// Origin mode and the character set are the program's again after a drawing.
func TestAttachBarGivesBackTheModes(t *testing.T) {
	w := newTwoTerms(80, 24)
	defer w.close()
	w.feed([]byte("\x1b[5;15r\x1b[?6h\x1b(0\x1b[2;3Hq\x1b[Jq\x1b[1;1Hq"))
	if d := w.diff(); d != "" {
		t.Fatal(d)
	}
}

// What the bar says: the way out first, never cut.
func TestAttachBarText(t *testing.T) {
	s := barState{agent: "architect", prefix: "f12"}
	with := func(f func(*barState)) barState { c := s; f(&c); return c }
	for want, st := range map[string]barState{
		"  F12 then d  leave · architect · Ctrl-C goes to the agent":                   s,
		"  F12 …  d leave · F12 send F12 to architect · another key: back":             with(func(b *barState) { b.pending = true }),
		"  F12 then d  leave · 12 keys held: F12 r sends, F12 x drops":                 with(func(b *barState) { b.holding, b.held = true, 12 }),
		"  F12 …  d leave · r send the 12 keys held · x drop them · another key: back": with(func(b *barState) { b.pending, b.holding, b.held = true, true, 12 }),
		"  F12 then d  leave · architect · f12 is not verified for kimi":               with(func(b *barState) { b.warn = "f12 is not verified for kimi" }),
		"  Ctrl-] then d  leave · architect · Ctrl-C goes to the agent":                with(func(b *barState) { b.prefix = "ctrl+]" }),
	} {
		scr := screen.New(100, 12, 0)
		scr.Write(newAttachBar(100, 12, st.text()).draw())
		if got := rowText(scr.Snapshot(0), 11); got != want {
			t.Errorf("%q, want %q", got, want)
		}
		scr.Close()
	}
	scr := screen.New(barMinCols, 12, 0)
	defer scr.Close()
	scr.Write(newAttachBar(barMinCols, 12, s.text()).draw())
	if got := rowText(scr.Snapshot(0), 11); !strings.HasPrefix(got, "  F12 then d  leave · ") || !strings.HasSuffix(got, "…") {
		t.Errorf("at %d columns: %q", barMinCols, got)
	}
}

// After a change of size on the alternate screen, the normal one's cursor may
// come back on the bar's row: it is put above it, once.
func TestAttachBarCursorAfterAResize(t *testing.T) {
	b := newAttachBar(80, 30, "bar")
	b.draw()
	const leave, fix = "\x1b[?1049l", "\x1b8\x1b[A\x1b[B\x1b7"
	b.feed([]byte("\x1b[?1049h"))
	if got := string(b.feed([]byte(leave))); strings.Contains(got, fix) {
		t.Errorf("no change of size: %q", got)
	}
	b.resize(80, 20) // on the normal screen: the holder's paint puts the cursor
	b.feed([]byte("\x1b[?1049h"))
	if got := string(b.feed([]byte(leave))); strings.Contains(got, fix) {
		t.Errorf("a change before it: %q", got)
	}
	b.feed([]byte("\x1b[?1049h"))
	b.resize(80, 14)
	if got := string(b.feed([]byte(leave))); !strings.HasPrefix(got, leave+"\x1b7") || !strings.Contains(got, fix) {
		t.Errorf("a change on the alternate screen: %q", got)
	}
	b.feed([]byte("\x1b[?1049h"))
	if got := string(b.feed([]byte(leave))); strings.Contains(got, fix) {
		t.Errorf("twice: %q", got)
	}
	// the same through a terminal too small for the bar, where nothing is rewritten
	b.feed([]byte("\x1b[?1049h"))
	b.hide()
	b.resize(80, 8)
	if got := string(b.feed([]byte("\x1b[2J\x1b[99;1Hx"))); got != "\x1b[2J\x1b[99;1Hx" {
		t.Errorf("rewritten without a bar: %q", got)
	}
	b.show()
	b.resize(80, 12)
	if got := string(b.feed([]byte(leave))); !strings.HasPrefix(got, leave+"\x1b7") || !strings.Contains(got, fix) {
		t.Errorf("through a small terminal: %q", got)
	}
}

// The bar goes and comes in the middle of a sequence: each byte of it reaches
// the terminal once, the bar never inside.
func TestAttachBarHiddenInASequence(t *testing.T) {
	b := newAttachBar(80, 30, "bar")
	b.draw()
	b.feed([]byte("\x1b[3"))
	if got := string(b.hide()) + string(b.feed([]byte("1mx\x1b[4"))); got != "\x1b7\x1b[r\x1b8\x1b[31mx" {
		t.Errorf("hidden: %q", got)
	}
	b.show()
	b.resize(80, 30)
	if got := string(b.draw()) + string(b.feed([]byte("2my"))); !strings.HasPrefix(got, "\x1b7") || !strings.HasSuffix(got, "\x1b8\x1b[42my") {
		t.Errorf("shown: %q", got)
	}
}

// A change of size takes the bar away while the program is in the middle of
// something: its margins go where that breaks nothing of the program's
// (reviewer-codex on PR 1472).
func TestAttachBarGoesAtASafePlace(t *testing.T) {
	const free = "\x1b7\x1b[r\x1b8"
	for name, c := range map[string]struct{ before, after, want string }{
		"nothing open":          {"x", "y", free + "y"},
		"a saved cursor, ESC 7": {"\x1b[2;5H\x1b7\x1b[4;1H", "ab\x1b8c", "ab\x1b8" + free + "c"},
		"a saved cursor, CSI s": {"\x1b[s", "a\x1b[u", "a\x1b[u" + free},
		"an OSC":                {"\x1b]2;ti", "tle\ax", "tle\a" + free + "x"},
		"an OSC ended by ST":    {"\x1b]2;ti", "tle\x1b\\x", "tle\x1b\\" + free + "x"},
		"a DCS":                 {"\x1bPq", "a\ab\x1b\\", "a\ab\x1b\\" + free},
		"a CSI":                 {"\x1b[3", "1mx", free + "\x1b[31mx"},
		"a character":           {"\xe2\x94", "\x80x", "\x80" + free + "x"},
		"saved, then a paint":   {"\x1b7", "\x1b[0m\x1b[H\x1b[2J", "\x1b[0m\x1b[H\x1b[r\x1b[2J"},
		"its own margins":       {"\x1b7", "\x1b[2;5r\x1b8x", "\x1b[2;5r\x1b8x"},
	} {
		for _, each := range []bool{false, true} { // whole, and byte by byte
			var out bytes.Buffer
			v := &attachView{out: &out, first: make(chan struct{}), bar: newAttachBar(80, 30, "bar")}
			v.bar.draw()
			v.output([]byte(c.before))
			out.Reset()
			v.fit(80, 8, false)
			if each {
				for i := range len(c.after) {
					v.output([]byte(c.after[i : i+1]))
				}
			} else {
				v.output([]byte(c.after))
			}
			if out.String() != c.want {
				t.Errorf("%s, byte by byte %v: %q, want %q", name, each, out.String(), c.want)
			}
		}
	}
}

// The saved cursor itself, on a terminal: saved at row 2, restored there.
func TestAttachBarGoesWithACursorSaved(t *testing.T) {
	scr := screen.New(80, 30, 0)
	defer scr.Close()
	v := &attachView{out: scr, first: make(chan struct{}), bar: newAttachBar(80, 30, "bar")}
	v.output([]byte("\x1b[2;5H\x1b7\x1b[4;1H"))
	scr.Resize(80, 8)
	v.fit(80, 8, false)
	v.output([]byte("\x1b8"))
	if s := scr.Snapshot(0); s.CursorY != 1 || s.CursorX != 4 {
		t.Errorf("restored at row %d, column %d, want 2, 5", s.CursorY+1, s.CursorX+1)
	}
}

// Once the terminal is restored, nothing more is written: a late frame would
// set margins in the person's shell (§4.6).
func TestAttachViewWritesNothingAfterItsClose(t *testing.T) {
	var out bytes.Buffer
	v := &attachView{out: &out, first: make(chan struct{}), bar: newAttachBar(80, 30, "bar")}
	v.output([]byte("x"))
	v.close()
	n := out.Len()
	v.output([]byte("\x1b[2J\x1b[r"))
	v.title("t")
	v.say(func(b *barState) { b.pending = true })
	v.fit(80, 40, true)
	v.close()
	if out.Len() != n {
		t.Errorf("written after the close: %q", out.String()[n:])
	}
}

// The bar goes and comes back while a sequence is open, cut at each of its
// bytes: the sequence reaches the terminal whole, once, rewritten as any
// other, and the bar is there after it (reviewer-codex on PR 1472).
func TestAttachBarBackInASequence(t *testing.T) {
	for seq, want := range map[string]string{
		"\x1b[31m": "", "\x1b(0": "", "\x1b[2J": "", "\x1b[?1049h": "", "\x1b7": "", "\x1b]2;t\a": "", "\x1b]2;t\x1b\\": "", "\x1bPq\x1b\\": "",
		"\x1b[3\x18": "", "\xe2\x94\x80": "", "\x1b[5;20r": "",
		"\x1b[99;7H": "\x1b[29;7H", "\x1b[30;7f": "\x1b[29;7f", "\x1b[40d": "\x1b[29d", "\x1b[r": "\x1b[1;29r",
	} {
		if want == "" {
			want = seq
		}
		for cut := 1; cut < len(seq); cut++ {
			for _, twice := range []bool{false, true} {
				for _, each := range []bool{false, true} {
					var out bytes.Buffer
					v := &attachView{out: &out, first: make(chan struct{}), bar: newAttachBar(80, 30, "bar")}
					v.bar.draw()
					v.output([]byte(seq[:cut]))
					v.fit(80, 8, false)
					v.fit(80, 30, true)
					if twice {
						v.fit(80, 8, false)
						v.fit(80, 30, true)
					}
					for rest := seq[cut:] + "x\x1b8"; len(rest) > 0; {
						n := len(rest)
						if each {
							n = 1
						}
						v.output([]byte(rest[:n]))
						rest = rest[n:]
					}
					got := strings.ReplaceAll(out.String(), barFree, "") // ours, it holds a CSI r
					if !strings.Contains(got, want) || strings.Count(got, "x") != 1 || !strings.Contains(got, "\x1b[30;1H") || want != seq && strings.Contains(got, seq) {
						t.Errorf("%q cut at %d, twice %v, byte by byte %v: %q", seq, cut, twice, each, got)
					}
				}
			}
		}
	}
}

// The same on a terminal: a move to the last row, begun before the bar comes
// back, does not write on the bar. Nor does the return to a normal screen
// whose cursor is there: read in the bytes, for x/vt moves past the margins.
func TestAttachBarBackInACursorMove(t *testing.T) {
	for _, c := range []struct{ before, seq string }{{"", "\x1b[999;1H"}, {"\x1b[?1049h", "\x1b[?1049l"}} {
		for cut := 1; cut < len(c.seq); cut++ {
			var out bytes.Buffer
			scr := screen.New(80, 30, 0)
			v := &attachView{out: io.MultiWriter(&out, scr), first: make(chan struct{}), bar: newAttachBar(80, 30, "bar")}
			v.output([]byte("\x1b[29;1H" + c.before + c.seq[:cut]))
			scr.Resize(80, 8)
			v.fit(80, 8, false)
			scr.Resize(80, 12)
			v.fit(80, 12, true)
			v.output([]byte(c.seq[cut:] + "text"))
			lines := strings.Split(scr.Snapshot(0).Plain(), "\n")
			if c.before == "" && (len(lines) != 12 || lines[11] != "bar") {
				t.Errorf("%q cut at %d:\n%s", c.seq, cut, strings.Join(lines, "\n"))
			}
			if c.before != "" && !strings.Contains(out.String(), "\x1b[?1049l\x1b7\x1b[1;11r\x1b8\x1b[A\x1b[B") {
				t.Errorf("%q cut at %d: %q", c.seq, cut, out.String())
			}
			scr.Close()
		}
	}
}

// Without the bar the program's bytes are the terminal's, one by one or not.
func TestAttachBarOffPassesTheSameBytes(t *testing.T) {
	const in = "a\x1b[999;1Hb\x1b[2J\x1b[r\x1b[?1049h\x1b7c\x1b8\x1b[?1049l\x1b]2;t\a\xe2\x94\x80\x1b[3\x18\x1b\x1b[40d\x1bcz"
	for _, n := range []int{1, 2, 3, len(in)} {
		b := newAttachBar(80, 8, "bar")
		b.off = true
		var got []byte
		for p := []byte(in); len(p) > 0; p = p[min(n, len(p)):] {
			got = append(got, b.feed(p[:min(n, len(p))])...)
		}
		if string(got) != in {
			t.Errorf("by %d: %q", n, got)
		}
	}
}
