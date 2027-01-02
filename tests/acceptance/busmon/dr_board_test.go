package busmon

import (
	"fmt"
	"image/color"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The person's review of dev, items A (the Board) and B (a click selects):
// docs/superpowers/specs/2026-12-22-dev-review-design.md §A.1, §B.

// colText is column c's cells on row y, one rune per cell.
func colText(s *Screen, c Column, y int) string {
	l := []rune(s.Line(y))
	if c.Left >= len(l) {
		return ""
	}
	return string(l[c.Left:min(c.RightEnd, len(l))])
}

// noFrame is text without the frame's glyphs and the bar, trimmed.
func noFrame(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if strings.ContainsRune("╭╮╰╯─│▌", r) {
			return ' '
		}
		return r
	}, text))
}

// boardEntry is a card (two lines) or a group's line (one), at its first row.
type boardEntry struct {
	name string
	y, h int
}

// entriesOf are the named cards and the group lines drawn in c, top first.
func entriesOf(s *Screen, c Column, names []string) []boardEntry {
	var out []boardEntry
	for n, y := range TitlesIn(s, c, names) {
		out = append(out, boardEntry{n, y, 2})
	}
	for y := c.Y + 1; y < s.rows; y++ {
		if m := groupRe.FindStringSubmatch(colText(s, c, y)); m != nil && m[1] != "Queue" {
			out = append(out, boardEntry{"▸ " + m[1], y, 1})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].y < out[j].y })
	return out
}

// checkSpacer: row y of column c has no text and no bar: at most a frame.
func checkSpacer(t *testing.T, s *Screen, c Column, y int, where string) {
	t.Helper()
	text := colText(s, c, y)
	if noFrame(text) != "" || strings.Contains(text, "▌") {
		t.Errorf("%s: row %d %s is not a spacer: %q", c.Name, y, where, text)
	}
}

// TestDrAOneSpacerBetweenEntries: over generated boards, exactly one row with
// no bar and no text is between two entries of a column, one is above the
// first, and each card's two lines have the bar, or the frame's sides.
func TestDrAOneSpacerBetweenEntries(t *testing.T) {
	req := forPR(t, "drA")
	for _, seed := range []int64{1, 2, 3, 4, 5, 6} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			names := append(genBoard(t, w, seed).all(), "s-anchor")
			w.Card("s-anchor", "anchor", "working", 30*time.Hour)
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, "s-anchor")
			time.Sleep(1500 * time.Millisecond) // one more poll: asks and the merge queue
			s.Settle(300*time.Millisecond, 3*time.Second)
			for _, c := range Columns(t, s) {
				es := entriesOf(s, c, names)
				for i, e := range es {
					want := c.Y + 3 // under the header, its rule and one spacer
					if i > 0 {
						want = es[i-1].y + es[i-1].h + 1
					}
					if e.y != want {
						t.Errorf("%s: %s starts on row %d, want %d: one spacer after what is above it", c.Name, e.name, e.y, want)
					}
					checkSpacer(t, s, c, e.y-1, "above "+e.name)
					checkSpacer(t, s, c, e.y+e.h, "under "+e.name)
					framed := strings.Contains(colText(s, c, e.y-1), "╭")
					for y := e.y; e.h == 2 && y < e.y+2; y++ {
						text := colText(s, c, y)
						if framed && (strings.Contains(text, "▌") || strings.Count(text, "│") != 2) {
							t.Errorf("%s: the selected %s's row %d has not the frame's two sides alone: %q", c.Name, e.name, y, text)
						}
						if !framed && !strings.Contains(text, "▌") {
							t.Errorf("%s: %s's row %d has no bar: %q", c.Name, e.name, y, text)
						}
					}
				}
			}
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
}

// boardCells are the glyphs of the columns' cells, from their header down.
func boardCells(t *testing.T, s *Screen) map[[2]int]string {
	t.Helper()
	out := map[[2]int]string{}
	for _, c := range Columns(t, s) {
		for y := c.Y; y < s.rows-4; y++ {
			for x := c.Left; x < c.RightEnd; x++ {
				g := " "
				if cell := s.Cell(x, y); cell != nil && cell.Content != "" {
					g = cell.Content
				}
				out[[2]int{x, y}] = g
			}
		}
	}
	return out
}

// TestDrASelectingMovesNothing: the selected card's rounded frame is on the
// spacers above and below it, its sides on its two lines. Selecting each card
// in turn changes only frame and bar glyphs, on the two cards concerned.
func TestDrASelectingMovesNothing(t *testing.T) {
	w := NewWorld(t, forPR(t, "drA"))
	w.Set("display.animations", "false")
	var names []string
	for i, n := range Names("mv-work", 4) { // ages in hours: no card's text ticks
		w.Card(n, ownerN(i), "working", time.Duration(i+2)*time.Hour)
		names = append(names, n)
	}
	for i, n := range Names("mv-block", 2) {
		w.Card(n, ownerN(20+i), "blocked", time.Duration(i+20)*time.Hour)
		names = append(names, n)
	}
	for i, n := range Names("mv-review", 2) {
		w.InReview(n, ownerN(40+i))
		w.Backdate(n, time.Duration(i+5)*time.Hour)
		names = append(names, n)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, names...)
	time.Sleep(1500 * time.Millisecond)
	cols := Columns(t, s)
	at := func(n string) (Column, int) {
		_, y, col, ok := CardPos(s, cols, n)
		if !ok {
			t.Fatalf("no card %s:\n%s", n, s.Text())
		}
		return cols[col], y
	}
	sel := func(n string) {
		t.Helper()
		ClickCard(t, s, n)
		if c, y := at(n); frameFault(s, c, y) != "" {
			t.Fatalf("%s is selected and its frame is not whole: %s\n%s", n, frameFault(s, c, y), s.Text())
		}
	}
	sel(names[0])
	for i := 1; i < len(names); i++ {
		old, now := names[i-1], names[i]
		oc, oy := at(old)
		nc, ny := at(now)
		before := boardCells(t, s)
		sel(now)
		for p, g := range boardCells(t, s) {
			if g == before[p] {
				continue
			}
			x, y := p[0], p[1]
			inOld := oc.Holds(x) && y >= oy-1 && y <= oy+2
			inNow := nc.Holds(x) && y >= ny-1 && y <= ny+2
			if !inOld && !inNow || !strings.Contains("╭╮╰╯─│▌ ", g) || !strings.Contains("╭╮╰╯─│▌ ", before[p]) {
				t.Errorf("selecting %s after %s changed cell (%d,%d) from %q to %q", now, old, x, y, before[p], g)
			}
		}
		for y := oy - 1; y <= oy+2; y++ { // a spacer between the two is the new one's
			if text := colText(s, oc, y); strings.ContainsAny(text, "╭╮╰╯─│") && (oc.Name != nc.Name || y < ny-1 || y > ny+2) {
				t.Errorf("%s keeps a part of its frame once %s is selected: %q", old, now, text)
			}
		}
	}
}

// TestDrAWholeFrameInAClippedColumn: the selected card has its whole frame
// where the column cuts its cards too: the last one over "↓ n more", and the
// first one of a scrolled column, whose spacer above does not scroll away.
func TestDrAWholeFrameInAClippedColumn(t *testing.T) {
	w := NewWorld(t, forPR(t, "drA"))
	w.Set("display.animations", "false")
	names := Names("cut", 40)
	for i, n := range names {
		w.Card(n, ownerN(i), "working", time.Duration(i+2)*time.Hour)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, names...)
	s.Settle(500*time.Millisecond, 3*time.Second)
	check := func(where string, last bool) {
		t.Helper()
		in := Columns(t, s)["In progress"]
		es := entriesOf(s, in, names)
		if len(es) == 0 || len(es) == len(names) {
			t.Fatalf("setup: In progress draws %d of %d cards, want it cut:\n%s", len(es), len(names), s.Text())
		}
		e := es[0]
		if last {
			e = es[len(es)-1]
		}
		ClickCard(t, s, e.name)
		if why := frameFault(s, in, e.y); why != "" {
			t.Errorf("%s, %s: its frame is not whole: %s", where, e.name, why)
		}
	}
	check("the last card drawn", true)
	before := entriesOf(s, Columns(t, s)["In progress"], names)[0].name
	s.Press(KeyPgDn)
	s.Until(3*time.Second, "PgDn scrolls the column", func() bool {
		es := entriesOf(s, Columns(t, s)["In progress"], names)
		return len(es) > 0 && es[0].name != before
	})
	check("the first card drawn of a scrolled column", false)
}

// barCells are the cells of name's progress bar, on its card's second line.
func barCells(t *testing.T, s *Screen, name string) []*uv.Cell {
	t.Helper()
	x, y, _, ok := CardPos(s, Columns(t, s), name)
	if !ok {
		t.Fatalf("no card %s:\n%s", name, s.Text())
	}
	var out []*uv.Cell
	for end := columnsEnd(s); x < end && len(out) < len(steps); x++ {
		if c := s.Cell(x, y+1); c != nil && (c.Content == "▰" || c.Content == "▱" || inForce(t, "cc1") && strings.Contains("▎▌▊", c.Content) && c.Content != "") {
			out = append(out, c)
		}
	}
	if len(out) != len(steps) {
		t.Fatalf("%s's bar has %d cells, want %d: %q", name, len(out), len(steps), s.Line(y+1))
	}
	return out
}

// lightness is a colour's relative luminance (WCAG 2).
func lightness(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	lin := func(v uint32) float64 {
		x := float64(v) / 0xffff
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

// TestDrAProgressBarStandsStill (§A.1 rule 6): the filled cells of a working
// card's bar go from a light to a dark green, a shade per step, the same in
// every bar, and nothing of the Board changes while no card moves.
func TestDrAProgressBarStandsStill(t *testing.T) {
	req := forPR(t, "drA")
	fill := map[string]int{"bar-one": 1, "bar-three": 3, "bar-full": 8}
	if inForce(t, "cc1") { // the steps done are counted: six is the most a card still in progress has
		fill["bar-full"] = 6
	}
	launch := func(t *testing.T, theme string, env ...string) *Screen {
		w := NewWorld(t, req)
		w.Set("display.theme", `"`+theme+`"`)
		w.Extra = append(w.Extra, env...)
		facts := map[string]map[string]any{
			"bar-three": {"commit": fakeHead},
			"bar-full":  {"closed_on_merge": map[string]any{"head": fakeHead, "base": "dev"}},
		}
		if inForce(t, "cc1") {
			facts["bar-three"] = map[string]any{"commit": fakeHead, "work_branch": ownerN(1) + "/bar-three"}
			facts["bar-full"] = map[string]any{"commit": fakeHead, "work_branch": ownerN(2) + "/bar-full"}
		}
		for i, n := range []string{"bar-one", "bar-three", "bar-full"} {
			w.Accepted(n, ownerN(i))
			if n == "bar-full" && inForce(t, "cc1") {
				for _, r := range []string{"foureyes", "reviewer-codex"} {
					w.Status(r, "idle", "online")
					w.Agentbus(r, "verdict", "--subject", n, "--head", fakeHead, ownerN(i), "approve", "read at the head")
				}
			}
			if facts[n] != nil {
				w.PatchRequest(n, facts[n])
			}
			// An age in hours ticks no text; from 2 h, a request with no
			// reply is stale, and three of them fold into one group.
			w.Backdate(n, time.Hour+time.Duration(5+10*i)*time.Minute)
		}
		s := w.Launch(refCols, refRows)
		s.WaitAny(10*time.Second, "bar-one")
		time.Sleep(1500 * time.Millisecond)
		ClickCard(t, s, "bar-three") // one of the three on the selection's background
		s.Settle(time.Second, 4*time.Second)
		for n, want := range fill {
			got := 0
			for i, c := range barCells(t, s, n) {
				if c.Content == "▰" {
					if got++; got != i+1 {
						t.Errorf("%s: cell %d is filled after an empty one", n, i+1)
					}
				}
			}
			if got != want {
				t.Fatalf("setup: %s's bar has %d filled cells, want %d:\n%s", n, got, want, s.Text())
			}
		}
		return s
	}
	green := func(c color.Color) bool {
		if c == nil {
			return false
		}
		r, g, b, _ := c.RGBA()
		return g > r && g > b
	}
	for _, c := range []struct {
		name, theme string
		env         []string
		back        color.Color // nil: 256 colours, the shades downsampled, so two steps may share one
	}{
		{"dark", "dark", nil, color.RGBA{0x28, 0x2c, 0x34, 0xff}},
		{"light", "light", nil, color.White},
		{"256 colours", "dark", []string{"TERM=xterm-256color", "COLORTERM="}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			back := c.back
			s := launch(t, c.theme, c.env...)
			if n := changesOver(s, Columns(t, s)["In progress"].Y+1, 2*time.Second); n != 0 {
				t.Errorf("the Board changed %d times in 2 s with no card moving: the bar must stand still", n)
			}
			full := barCells(t, s, "bar-full")[:fill["bar-full"]]
			for n, filled := range fill {
				for i, c := range barCells(t, s, n)[:filled] {
					fg := c.Style.Fg
					if fg == nil {
						t.Fatalf("%s: filled cell %d has no colour", n, i+1)
					}
					if !green(fg) {
						t.Errorf("%s: filled cell %d is no green: %v", n, i+1, fg)
					}
					if fg != full[i].Style.Fg {
						t.Errorf("%s: cell %d is %v, and %v in bar-full: a shade is its step's", n, i+1, fg, full[i].Style.Fg)
					}
					if back == nil {
						continue
					}
					on := c.Style.Bg
					if on == nil {
						on = back
					}
					if a, b := lightness(fg), lightness(on); (max(a, b)+0.05)/(min(a, b)+0.05) < 3 {
						t.Errorf("%s: filled cell %d, %v on %v, has less than 3:1", n, i+1, fg, on)
					}
				}
			}
			for i := 1; i < len(full); i++ {
				if a, b := lightness(full[i-1].Style.Fg), lightness(full[i].Style.Fg); b > a || b == a && back != nil {
					t.Errorf("cell %d (%v) is not darker than cell %d (%v)", i+1, full[i].Style.Fg, i, full[i-1].Style.Fg)
				}
			}
			if a, b := lightness(full[0].Style.Fg), lightness(full[len(full)-1].Style.Fg); a < 2*b && len(full) == 8 {
				t.Errorf("from %v to %v is hardly a gradient", full[0].Style.Fg, full[7].Style.Fg)
			}
		})
	}
	t.Run("16 colours: one green", func(t *testing.T) {
		s := launch(t, "dark", "TERM=xterm-16color", "COLORTERM=")
		want := barCells(t, s, "bar-one")[0].Style.Fg
		for n, filled := range fill {
			for i, c := range barCells(t, s, n)[:filled] {
				if !green(c.Style.Fg) || c.Style.Fg != want {
					t.Errorf("%s: filled cell %d is %v, want the palette's one green (the first cell's is %v)", n, i+1, c.Style.Fg, want)
				}
			}
		}
	})
	t.Run("NO_COLOR: the glyphs alone", func(t *testing.T) {
		s := launch(t, "dark", "NO_COLOR=1")
		for n := range fill {
			for i, c := range barCells(t, s, n) {
				if c.Style.Fg != nil {
					t.Errorf("%s: cell %d has a colour, %v", n, i+1, c.Style.Fg)
				}
			}
		}
	})
}

// mergeItem is a merge-queue row approved twice; ready says that only the
// person's yes is missing, else its CI is pending.
func mergeItem(n int, title, branch string, ready bool, subjects ...string) bus.MergeItem {
	ci := "pending"
	if ready {
		ci = "green"
	}
	return bus.MergeItem{Number: n, Title: title, Branch: branch, Head: strings.Repeat(fmt.Sprint(n%10), 40), Subjects: subjects,
		ApprovedAt: time.Now().Add(-time.Hour).UnixMilli(), Approvers: []string{"foureyes", "reviewer-codex"},
		Classified: true, Class: "normal", CI: ci, Conflict: "clean", Ready: ready, Mergeable: ready}
}

// TestDrALineOneIsIdAndAge: a card's first line is its task's id and its age;
// with no task, the agent's name, or "PR n" for a merge. No title, question
// or message is ever on it. Since uxB1 a question on no task and a waiting agent
// are no cards but entries of the For you line. Since uxB2 the first line is the
// task's title (its plan's, else its request's first line), cut, and the id is
// on the first line of a task with no title only.
func TestDrALineOneIsIdAndAge(t *testing.T) {
	w := NewWorld(t, forPR(t, "drA"))
	w.Set("waiting.popup_after", `"0"`)
	w.Request("prose-task", "coder", "Rewrite the whole thing because it is slow")
	if err := w.Bus.AcceptRequest(bgCtx(), "prose-task", "coder"); err != nil {
		t.Fatal(err)
	}
	w.Card("stale-task", "coder2", "blocked", 60*time.Hour)
	w.InReview("merge-task", "coder3")
	w.MergeQueue(mergeItem(101, "A long title about merging", "coder3/merge-task", true, "merge-task"),
		mergeItem(102, "Another long title with no task", "someone/else", true))
	d := askDef("coder4", "Which way", "Which way now?")
	d.Title = "Three points to decide before the release"
	w.Ask(d)
	w.PromptSeen("coder5", "waiting", "may be waiting for you: it asks something")
	want := []string{"prose-task", "stale-task", "merge-task", "PR 102"}
	if inForce(t, "uxB2") {
		want[0] = "Rewrite the whole thing because it is slow"
	}
	if !inForce(t, "uxB1") {
		want = append(want, "coder4", "coder5")
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "prose-task")
	time.Sleep(1500 * time.Millisecond)
	s.Settle(300*time.Millisecond, 3*time.Second)
	seen := map[string]int{}
	ageRe := regexp.MustCompile(`^(.*?)\s+(?:⧗ )?\d+[smhd]$`)
	for _, c := range Columns(t, s) {
		for y := c.Y + 3; y < s.rows-4; y += 3 { // header, rule, spacer, then a card every 3 rows
			line := noFrame(colText(s, c, y))
			if line == "" || line == "empty" {
				break
			}
			m := ageRe.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("%s: row %d is not \"<id> <age>\": %q", c.Name, y, line)
				continue
			}
			first := m[1]
			if start, cut := strings.CutSuffix(first, "…"); cut && len([]rune(start)) >= 3 && inForce(t, "uxB2") {
				for _, n := range want {
					if strings.HasPrefix(n, start) {
						first = n
					}
				}
			}
			seen[first]++
		}
	}
	for _, n := range want {
		if seen[n] != 1 {
			t.Errorf("%q is line 1 of %d cards, want 1", n, seen[n])
		}
		delete(seen, n)
	}
	if len(seen) != 0 {
		t.Errorf("first lines that are neither a task, an agent nor a PR: %v", seen)
	}
	if inForce(t, "uxB1") {
		l, _ := readYou(s)
		for _, n := range []string{"Three points to decide before the release", "coder5"} {
			if _, ok := l.entry(n); !ok {
				t.Errorf("%q has no card and is not on the For you line: %+v", n, l)
			}
		}
	}
	if t.Failed() {
		t.Log(s.Text())
	}
}

// inspectorText is the Task inspector's rows, its frame removed.
func inspectorText(s *Screen) []string {
	x, y, ok := s.Find("Task inspector")
	if !ok {
		return nil
	}
	var out []string
	for y++; y < s.rows; y++ {
		if l := []rune(s.Line(y)); x-2 < len(l) {
			out = append(out, noFrame(string(l[x-2:])))
		}
	}
	return out
}

// lineOf is the first of lines that starts with heading, -1 when none.
func lineOf(lines []string, heading string) int {
	for i, l := range lines {
		if strings.HasPrefix(l, heading) {
			return i
		}
	}
	return -1
}

// doubled is a state word repeated beside itself ("working · working"), "".
func doubled(line string) string {
	ps := strings.Split(line, "·")
	for i := 1; i < len(ps); i++ {
		if p := strings.TrimSpace(ps[i]); p != "" && p == strings.TrimSpace(ps[i-1]) {
			return p
		}
	}
	return ""
}

// TestDrAInspectorByState: "What blocks" only on a blocked card, stale (over
// 48 h in Blocked, r3 §1.1) or not; a card in progress shows its eight steps, then What to do; no state
// word twice, in the inspector or on a card.
func TestDrAInspectorByState(t *testing.T) {
	w := NewWorld(t, forPR(t, "drA"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("i-working", "coder", "working", time.Hour)
	w.Card("i-stale", "coder2", "blocked", 50*time.Hour)
	w.Card("i-blocked", "coder3", "blocked", time.Hour)
	w.Accepted("i-tracked", "coder4")
	w.InReview("i-review", "coder5")
	w.Card("i-asked", "coder6", "working", time.Hour)
	d := askDef("coder6", "i-asked", "Which way now?")
	d.Task = "i-asked"
	w.Ask(d)
	cases := []struct {
		name          string
		blocks, steps bool
	}{
		{"i-working", false, false}, {"i-stale", true, false}, {"i-blocked", true, false},
		{"i-tracked", false, true}, {"i-review", false, false}, {"i-asked", false, false},
	}
	if inForce(t, "cc1") { // a request in progress or in review starts with its bar and its steps
		for i := range cases {
			cases[i].steps = cases[i].name == "i-tracked" || cases[i].name == "i-review"
		}
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "i-working")
	time.Sleep(1500 * time.Millisecond)
	for _, c := range cases {
		ClickCard(t, s, c.name)
		s.Until(3*time.Second, "the inspector is on "+c.name, func() bool { return lineOf(inspectorText(s), c.name) >= 0 })
		lines := inspectorText(s)
		blocks, todo := lineOf(lines, "What blocks"), lineOf(lines, "What to do")
		if (blocks >= 0) != c.blocks {
			t.Errorf("%s: \"What blocks\" drawn: %v, want %v\n%s", c.name, blocks >= 0, c.blocks, strings.Join(lines, "\n"))
		}
		if c.blocks && todo < blocks {
			t.Errorf("%s: \"What to do\" is on line %d, \"What blocks\" on %d: want it after", c.name, todo, blocks)
		}
		if c.steps {
			if inForce(t, "cc1") {
				if _, order := readSteps(s); len(order) != 8 {
					t.Errorf("%s shows %d of the 8 steps: %v", c.name, len(order), order)
				}
			} else if m := stepMarks(t, s); len(m) != len(steps) {
				t.Errorf("%s shows %d of the 8 steps: %v", c.name, len(m), m)
			}
			if last := lineOf(lines, "✓ accepted"); last < 0 || todo < last {
				t.Errorf("%s: What to do (line %d) must follow the steps (line %d)\n%s", c.name, todo, last, strings.Join(lines, "\n"))
			}
		}
		if at := lineOf(lines, "✓ accepted"); !c.steps && at >= 0 && at < todo {
			t.Errorf("%s: its steps (line %d) are over What to do (line %d): only a card in progress starts with them", c.name, at, todo)
		}
		for _, l := range lines {
			if d := doubled(l); d != "" {
				t.Errorf("%s: the inspector says %q twice: %q", c.name, d, l)
			}
		}
		_, y, col, _ := CardPos(s, Columns(t, s), c.name)
		if l := noFrame(colText(s, Columns(t, s)[col], y+1)); doubled(l) != "" {
			t.Errorf("%s: its card says %q twice: %q", c.name, doubled(l), l)
		}
	}
}

// TestDrAColumnsInOrder: For you, In progress, Review, Merge, Blocked. Merge
// holds what is approved and does not need the person; what needs their m is
// in For you. An empty Merge is drawn, narrow. Since uxB1 there is no For you
// column, and what needs their m is in Merge, amber and first.
func TestDrAColumnsInOrder(t *testing.T) {
	req := forPR(t, "drA")
	order := func(s *Screen) []string {
		var cs []Column
		for _, c := range Columns(t, s) {
			cs = append(cs, c)
		}
		sort.Slice(cs, func(i, j int) bool { return cs[i].X < cs[j].X })
		var out []string
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return out
	}
	want := "For you, In progress, Review, Merge, Blocked"
	if inForce(t, "uxB1") {
		want = "In progress, Review, Merge, Blocked"
	}
	for _, full := range []bool{true, false} {
		t.Run(map[bool]string{true: "merges", false: "no merge"}[full], func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			w.Card("o-working", "coder", "working", time.Hour)
			if full {
				w.InReview("o-ready", "coder2")
				w.InReview("o-pending", "coder3")
				w.MergeQueue(mergeItem(101, "Ready", "coder2/o-ready", true, "o-ready"),
					mergeItem(102, "Pending", "coder3/o-pending", false, "o-pending"))
			}
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, "o-working")
			time.Sleep(1500 * time.Millisecond)
			if got := strings.Join(order(s), ", "); got != want {
				t.Fatalf("columns %q, want %q:\n%s", got, want, s.Text())
			}
			cols := Columns(t, s)
			if !full {
				if cols["Merge"].Width() >= cols["In progress"].Width() {
					t.Errorf("empty Merge is %d cells wide, In progress %d: want it narrower", cols["Merge"].Width(), cols["In progress"].Width())
				}
				return
			}
			for name, in := range map[string]string{"o-ready": youCol(t, "Merge"), "o-pending": "Merge"} {
				if _, _, col, _ := CardPos(s, cols, name); col != in {
					t.Errorf("%s is in %q, want %q", name, col, in)
				}
			}
			if inForce(t, "uxB1") {
				entriesLead(t, s, cols, []string{"o-ready"}, []string{"o-pending", "o-working"})
			}
		})
	}
}

// ticking are the parts of a drawing that change by themselves.
var ticking = regexp.MustCompile(`\d+[smhd]\b|\d\d:\d\d(:\d\d)?|\d+ (new|msgs?)`)

func still(text string) string {
	return regexp.MustCompile(` +`).ReplaceAllString(ticking.ReplaceAllString(text, "#"), " ")
}

// attached reports whether busmon tried to open agent's terminal: no holder
// runs in the world, so `agentbus attach` fails and busmon says so.
func attached(s *Screen, agent string) bool {
	return strings.Contains(s.Text(), "attach "+agent)
}

// The three ways a card reads ◆ prompt. In each the dispatcher saw the agent's
// terminal blocked at its client's question; the agent says that it works, or
// that it waits, or names a retro prompt (r3 PR 4).
const (
	promptSeen     = "seen on its screen"
	promptDeclared = "declared"
	promptRetro    = "retro"
)

// promptCard makes task a card that waits for the person, its agent in its terminal.
func promptCard(w *World, task, agent, kind string) {
	w.t.Helper()
	w.Accepted(task, agent)
	switch kind {
	case promptSeen:
		w.PromptSeen(agent, "working", "on "+task)
	case promptDeclared:
		w.PromptSeen(agent, "waiting", "asks for a permission in its terminal")
	case promptRetro:
		w.PromptSeen(agent, "waiting", "retro prompt: y/n/x")
	}
}

// TestDrBClickOnlySelects: a click on a card selects it; another on the card
// already selected changes nothing, one selected from the keyboard too, never
// clicked before. It holds in every column and on both lines of a card, the ◆ mark
// aside, and on ◆ merge as well: no terminal, no page, no dialog. Since uxB2 the
// click on the card already selected opens its window, which names it, and sends
// nothing; Esc closes it and gives the same screen back.
func TestDrBClickOnlySelects(t *testing.T) {
	w := NewWorld(t, forPR(t, "drB"))
	w.Set("waiting.popup_after", `"0"`)
	w.Set("display.animations", "false")
	promptCard(w, "b-seen", "coder", promptSeen)
	promptCard(w, "b-declared", "coder7", promptDeclared)
	promptCard(w, "b-retro", "coder8", promptRetro)
	w.Card("b-asked", "coder2", "working", time.Hour)
	d := askDef("coder2", "b-asked", "Which way now?")
	d.Task = "b-asked"
	w.Ask(d)
	w.Card("b-working", "coder3", "working", time.Hour)
	w.Card("b-blocked", "coder4", "blocked", time.Hour)
	w.InReview("b-review", "coder5")
	w.InReview("b-merge", "coder6")
	w.MergeQueue(mergeItem(101, "Ready", "coder6/b-merge", true, "b-merge"))
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "b-seen")
	time.Sleep(1500 * time.Millisecond)
	names := []string{"b-seen", "b-declared", "b-retro", "b-asked", "b-merge", "b-working", "b-review", "b-blocked"}
	// h and l reach For you, whose cards all have an act for enter; since uxB1
	// those cards are the first of In progress and Merge.
	picked := func() int {
		return slices.IndexFunc(names[:5], func(n string) bool { return lineOf(inspectorText(s), n) >= 0 })
	}
	for _, k := range []string{"h", "h", "h", "h", "l", "l", "l", "l"} {
		if picked() >= 0 {
			break
		}
		s.Press(k)
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	i := picked()
	if i < 0 {
		t.Fatalf("the keyboard selects no card that waits for the person:\n%s", s.Text())
	}
	area, sentBefore := areaOf(t, s), w.LastCmdID()
	// again clicks a cell of the card n, selected: nothing changes; since uxB2
	// its window opens.
	again := func(n string, x, y int, before string) {
		t.Helper()
		s.Click(x, y)
		if !inForce(t, "uxB2") {
			time.Sleep(700 * time.Millisecond)
			if got := still(s.Text()); got != before {
				t.Fatalf("a click on the selected %s (cell %d,%d) did more than select:\n%s", n, x, y, s.Text())
			}
			return
		}
		s.Until(3*time.Second, "a click on the selected "+n+" opens its window", func() bool { return strings.Contains(area.windowText(s), n) })
		if mergeQuestion.MatchString(s.Text()) || attached(s, "coder") {
			t.Fatalf("a click on the selected %s did more than open its window:\n%s", n, s.Text())
		}
		area.closeWindow(t, s)
		s.Until(3*time.Second, "esc gives the Board back as it was", func() bool { return still(s.Text()) == before })
	}
	first := still(s.Text())
	x, y, _, _ := CardPos(s, Columns(t, s), names[i])
	again(names[i], x, y, first)
	for _, n := range names {
		x, y, _, ok := CardPos(s, Columns(t, s), n)
		if !ok {
			t.Fatalf("no card %s:\n%s", n, s.Text())
		}
		ClickCard(t, s, n) // none when n is selected already: since uxB2 it would open n's window
		s.Until(3*time.Second, "one click selects "+n, func() bool { return lineOf(inspectorText(s), n) >= 0 })
		s.Settle(600*time.Millisecond, 3*time.Second)
		before := still(s.Text())
		at := [][2]int{{x, y}, {x, y + 1}} // the title, then the owner on line 2
		if n == "b-merge" {                // a merge starts from the keyboard only
			mx, my, word := markAt(t, s, n)
			if word != "merge" {
				t.Fatalf("%s's mark says %q, want merge", n, word)
			}
			at = append(at, [2]int{mx, my})
		}
		for _, p := range at {
			again(n, p[0], p[1], before)
		}
	}
	nothingSent(t, w, s, sentBefore, "the clicks")
}

// markAt is where name's ◆ mark is drawn, on its card's second line.
func markAt(t *testing.T, s *Screen, name string) (x, y int, word string) {
	t.Helper()
	cols := Columns(t, s)
	_, y, col, ok := CardPos(s, cols, name)
	if !ok {
		t.Fatalf("no card %s:\n%s", name, s.Text())
	}
	text := colText(s, cols[col], y+1)
	i := strings.Index(text, "◆ ")
	if i < 0 {
		t.Fatalf("%s has no ◆ mark: %q", name, text)
	}
	return cols[col].Left + cellCol(text, i), y + 1, strings.Fields(noFrame(text[i:]))[1]
}

// TestDrBPromptMarkOpensTheTerminal: one click on ◆ prompt opens that agent's
// terminal, on the first cell of the mark and on its last, on a card selected
// or not, whichever way the wait is known.
func TestDrBPromptMarkOpensTheTerminal(t *testing.T) {
	req := forPR(t, "drB")
	for _, c := range []struct {
		name     string
		last     bool
		selected bool
		kind     string
	}{{"seen", false, false, promptSeen}, {"seen, last cell", true, false, promptSeen}, {"seen, selected", false, true, promptSeen},
		{"declared", false, false, promptDeclared}, {"retro", false, false, promptRetro}} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			promptCard(w, "b-prompt", "coder", c.kind)
			w.Card("b-other", "coder2", "working", time.Hour)
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, "b-prompt")
			time.Sleep(1500 * time.Millisecond)
			pick := "b-other"
			if c.selected {
				pick = "b-prompt"
			}
			ClickCard(t, s, pick)
			s.Until(3*time.Second, pick+" is selected", func() bool { return lineOf(inspectorText(s), pick) >= 0 })
			x, y, word := markAt(t, s, "b-prompt")
			if word != "prompt" {
				t.Fatalf("the mark says %q, want prompt", word)
			}
			if c.last {
				x += len("◆ prompt") - len("◆") // the t, ◆ being one cell
			}
			s.Click(x, y)
			s.Until(5*time.Second, "the click on ◆ prompt opens coder's terminal", func() bool { return attached(s, "coder") })
		})
	}
}

// TestDrBQuestionMarkOpensTheChat: one click on a question's ◆ mark opens the
// chat at that question, its options drawn, and answers nothing. Since uxB2 it
// opens the card's window, with that question alone.
func TestDrBQuestionMarkOpensTheChat(t *testing.T) {
	w := NewWorld(t, forPR(t, "drB"))
	d := askDef("master", "b-asked", "Which way now?")
	d.Task = "b-asked"
	d.Questions[0].Options[0].Label = "option-left"
	d.Questions[0].Options[1].Label = "option-right"
	// Two other agents ask too, one before and one after: master's chat lists
	// every open question, and opens at the one clicked.
	other := func(agent, option string) {
		o := askDef(agent, agent+"-asks", "And mine?")
		o.Questions[0].Options[0].Label = option
		w.Ask(o)
	}
	w.Card("b-asked", "master", "working", time.Hour)
	other("coder3", "option-before")
	id := w.Ask(d)
	other("coder4", "option-after")
	w.Set("waiting.popup_after", `"0"`)
	w.Card("b-other", "coder2", "working", time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "b-asked")
	time.Sleep(1500 * time.Millisecond)
	ClickCard(t, s, "b-other")
	s.Until(3*time.Second, "b-other is selected", func() bool { return lineOf(inspectorText(s), "b-other") >= 0 })
	area := areaOf(t, s)
	x, y, _ := markAt(t, s, "b-asked")
	s.Click(x, y)
	s.Until(5*time.Second, "the click opens the chat (since uxB2 the window) at the question, with its options", func() bool {
		if inForce(t, "uxB2") {
			text := area.windowText(s)
			return strings.Contains(text, "option-left") && strings.Contains(text, "option-right") &&
				!strings.Contains(text, "option-before") && !strings.Contains(text, "option-after")
		}
		left := chatLeft(s)
		ax, _, okA := s.Find("option-left")
		bx, _, okB := s.Find("option-right")
		_, _, before := s.Find("option-before")
		_, _, after := s.Find("option-after")
		return left > 0 && okA && okB && ax > left && bx > left && !before && !after
	})
	time.Sleep(700 * time.Millisecond)
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Errorf("the click answered the question: %v", a)
	}
}

// TestDrBAnswerMarkOpensTheChat: one click on ◆ answer, master's report that
// waits for the person, opens the chat with that report on screen, another
// agent's older question pending or not. Since uxB1 a report has no card: the
// click is on its entry of the For you line.
func TestDrBAnswerMarkOpensTheChat(t *testing.T) {
	req := forPR(t, "drB")
	for _, pending := range []bool{true, false} {
		t.Run(fmt.Sprintf("a question pending=%v", pending), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			if pending {
				w.Ask(askDef("coder3", "coder3-asks", "And mine?"))
			}
			w.Card("b-other", "coder2", "working", time.Hour)
			if _, err := w.Bus.ReportNeeds(bgCtx(), "master", "report", "left-or-right: which one?", []string{person}, "answer"); err != nil {
				t.Fatal(err)
			}
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, "b-other")
			time.Sleep(1500 * time.Millisecond)
			ClickCard(t, s, "b-other")
			s.Until(3*time.Second, "b-other is selected", func() bool { return lineOf(inspectorText(s), "b-other") >= 0 })
			if inForce(t, "uxB1") {
				if _, _, col, ok := CardPos(s, Columns(t, s), "left-or-right"); ok {
					t.Errorf("the report has a card, in %s: a report is no task", col)
				}
				clickEntry(t, s, "left-or-right")
			} else {
				x, y, word := markAt(t, s, "master")
				if word != "answer" {
					t.Fatalf("setup: master's mark is %q, want answer", word)
				}
				s.Click(x, y)
			}
			s.Until(5*time.Second, "the click opens the chat at master's report", func() bool {
				return strings.Contains(chatText(s), "left-or-right")
			})
		})
	}
}
