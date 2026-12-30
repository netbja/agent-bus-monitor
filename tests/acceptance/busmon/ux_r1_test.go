package busmon

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// uxR1 (the redesign's build plan §6.1): the agents in three views, on every tab.

var r1Agents = []string{"master", "coder", "coder2", "docs", "foureyes", "reviewer-codex", "sentinel", "architect"}

// r1World has two agents at work, two free, three held, each for a reason of its
// own, and one that declared no state.
func r1World(t *testing.T) *World {
	t.Helper()
	w := NewWorld(t, forPR(t, "uxR1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("r-card", "coder", "working", time.Hour)
	w.agentOn("coder", "working", "runs the suite", "anthropic")
	w.agentOn("architect", "working", "draws the views", "anthropic")
	w.agentOn("coder2", "idle", "nothing in hand", "anthropic")
	w.agentOn("docs", "blocked", "needs the release notes", "anthropic")
	w.agentOn("foureyes", "working", "reads a diff", "anthropic")
	w.agentOn("reviewer-codex", "idle", "waits for a diff", "openai")
	if err := w.Bus.FencedQuotaSet(bgCtx(), leaseToken, "hold:openai", fmt.Sprint(time.Now().Add(2*time.Hour).Unix())); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	if err := w.Bus.FencedPutObserved(bgCtx(), leaseToken, map[string]bus.Observation{"foureyes": {State: "blocked", At: now, Since: now - 10_000, PID: os.Getpid()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Bus.ReportTo(bgCtx(), "sentinel", "report", "a report, no state", nil); err != nil {
		t.Fatal(err)
	}
	return w
}

var (
	r1Held    = []string{"docs", "foureyes", "reviewer-codex"}
	r1Working = []string{"architect", "coder"}
	r1Reason  = map[string]string{"docs": "blocked", "foureyes": "terminal", "reviewer-codex": "quota"}
)

// TestUxR1ThreeViews: one line the first time, then E: at work (the held first,
// then those who work, nobody free), then all, then one line again, the same as
// at the start. The counts are the same in the three; a held agent and its
// reason are in the first two; one that declared nothing is never free.
func TestUxR1ThreeViews(t *testing.T) {
	w := r1World(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	first := untilView(t, s, "the first time", viewLine, r1Agents...)
	s.Settle(300*time.Millisecond, 3*time.Second)
	first, _ = readAgents(s, r1Agents...)
	if len(first.Rows) > 0 {
		t.Errorf("one line has the rows %v under it", first.names())
	}
	for _, n := range r1Held {
		i := strings.Index(first.Said, n+": ")
		if i < 0 {
			t.Errorf("one line does not say why %s is held: %q", n, first.Said)
			continue
		}
		rest := first.Said[i:]
		for _, o := range r1Held { // its reason, up to the next one's name
			if j := strings.Index(rest, " "+o+": "); j > 0 {
				rest = rest[:j]
			}
		}
		if !strings.Contains(rest, r1Reason[n]) {
			t.Errorf("one line says %q, want %q in it", rest, r1Reason[n])
		}
	}
	counts := func(a agentsArea) [4]int { return [4]int{a.Working, a.Free, a.Held, a.None} }
	if got, want := counts(first), [4]int{2, 2, 3, 1}; got != want {
		t.Errorf("working, free, held, not measured are %v, want %v: %q", got, want, s.Line(first.Y))
	}
	line := s.Line(first.Y)

	s.Press("E")
	work := untilView(t, s, "E once", viewWork, r1Agents...)
	got := work.names()
	if len(got) != 5 || !sameSet(got[:3], r1Held) || !sameSet(got[3:], r1Working) {
		t.Errorf("at work has %v, want the held %v, then the working %v", got, r1Held, r1Working)
	}
	for _, n := range r1Held {
		if r, _ := work.row(n); !strings.HasPrefix(r.Text, "! held") || !strings.Contains(r.Text, r1Reason[n]) {
			t.Errorf("%s's row is %q, want held and %q", n, r.Text, r1Reason[n])
		}
	}
	s.Press("E")
	all := untilView(t, s, "E twice", viewAll, r1Agents...)
	if got := all.names(); !sameSet(got, r1Agents) {
		t.Errorf("all has %v, want %v", got, r1Agents)
	}
	if r, _ := all.row("sentinel"); strings.Contains(r.Text, "free") || !strings.HasPrefix(r.Text, "?") {
		t.Errorf("an agent that declared nothing is %q, want ? and not free", r.Text)
	}
	if r, _ := all.row("coder2"); !strings.HasPrefix(r.Text, "○ free") {
		t.Errorf("an idle agent is %q, want ○ free", r.Text)
	}
	for name, a := range map[string]agentsArea{viewWork: work, viewAll: all} {
		if counts(a) != counts(first) {
			t.Errorf("%s counts %v, one line %v", name, counts(a), counts(first))
		}
	}
	s.Press("E")
	untilView(t, s, "E three times", viewLine, r1Agents...)
	s.Until(3*time.Second, "the same line as at the start", func() bool { return s.Line(first.Y) == line })
	if t.Failed() {
		t.Log(s.Text())
	}
}

// TestUxR1ViewIsRemembered: a click picks a view, every tab has it, and busmon
// started again too.
func TestUxR1ViewIsRemembered(t *testing.T) {
	w := r1World(t)
	for _, v := range []string{viewAll, viewWork, viewLine} {
		s := w.Launch(refCols, refRows)
		s.WaitAny(10*time.Second, "r-card")
		var a agentsArea
		s.Until(5*time.Second, "the Agents line", func() bool { var ok bool; a, ok = readAgents(s, r1Agents...); return ok })
		s.Click(a.X[v]+1, a.Y)
		want := untilView(t, s, "a click on "+v, v, r1Agents...).names()
		for _, tab := range []string{"2", "3", "1"} {
			s.Press(tab)
			if got := untilView(t, s, "tab "+tab, v, r1Agents...).names(); !slices.Equal(got, want) {
				t.Errorf("tab %s has the rows %v, want %v", tab, got, want)
			}
		}
		time.Sleep(time.Second) // the local file is written
		s.close()
		s = w.Launch(refCols, refRows)
		s.WaitAny(10*time.Second, "r-card")
		untilView(t, s, "started again", v, r1Agents...)
		s.close()
	}
}

// TestUxR1Context: ten cells and the figure, green, amber from the alert the
// dispatcher published, red from dispatch.context_urgent; not measured is ?.
func TestUxR1Context(t *testing.T) {
	w := r1World(t)
	w.Set("dispatch.context_urgent", "70")
	w.contexts(50, map[string]float64{"coder": 49, "architect": 50, "docs": 69, "foureyes": 70})
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	untilView(t, s, "the first time", viewLine, r1Agents...)
	s.Press("E", "E")
	untilView(t, s, "E twice", viewAll, r1Agents...)
	s.Settle(300*time.Millisecond, 3*time.Second)
	a, _ := readAgents(s, r1Agents...)
	for n, want := range map[string]struct{ pct, hue string }{"coder": {"49%", "green"}, "architect": {"50%", "amber"}, "docs": {"69%", "amber"}, "foureyes": {"70%", "red"}} {
		r, ok := a.row(n)
		l := s.Line(r.Y)
		i := strings.Index(l, " "+want.pct)
		if !ok || i < 0 {
			t.Errorf("%s's row has no %s: %q", n, want.pct, l)
			continue
		}
		x := cellCol(l, i) + 1
		// Under its alert the figure may be plain; the bar's first cell never is.
		h, plain := Hue(s.Fg(x, r.Y)), want.hue == "green"
		if h != want.hue && !(plain && (h == "none" || h == "grey")) {
			t.Errorf("%s's %s is %s, want %s", n, want.pct, h, want.hue)
		}
		bar := 0
		for bx := x - 1; bx > 0 && (s.Line(r.Y) != "" && barCell(s, bx, r.Y) || bar == 0 && x-bx < 5); bx-- {
			if barCell(s, bx, r.Y) {
				bar++
			}
		}
		if bar != 10 {
			t.Errorf("%s's bar has %d cells, want 10: %q", n, bar, l)
			continue
		}
		first := x - 1
		for !barCell(s, first, r.Y) {
			first--
		}
		if h := Hue(s.Fg(first-9, r.Y)); plain && h != "green" {
			t.Errorf("%s's bar at %s starts %s, want green", n, want.pct, h)
		}
	}
	if r, _ := a.row("coder2"); !strings.Contains(r.Text, " ? ") && !strings.HasSuffix(r.Text, " ?") || strings.Contains(r.Text, "%") {
		t.Errorf("a context not measured is %q, want ?", r.Text)
	}
	if t.Failed() {
		t.Log(s.Text())
	}
}

// barCell reports whether (x, y) is a cell of a drawn bar, full or empty.
func barCell(s *Screen, x, y int) bool {
	c := s.Cell(x, y)
	return c != nil && c.Content != "" && strings.Contains("━─╸╺█▉▊▋▌▍▎▏░▒▓", c.Content)
}

// TestUxR1More: X adds the client, the messages waiting, the memory, the
// processor and the flags to the rows, each with its figures, and hides them
// again; on one line it adds no row.
func TestUxR1More(t *testing.T) {
	w := r1World(t)
	for i := range 3 {
		w.toAgent("docs", "coder", fmt.Sprintf("one more thing, %d", i))
	}
	if err := w.Bus.Pilot(bgCtx(), "coder", time.Hour); err != nil {
		t.Fatal(err)
	}
	cpu, now := 137, time.Now().UnixMilli()
	if err := w.Bus.FencedPutObserved(bgCtx(), leaseToken, map[string]bus.Observation{"coder": {Busy: true, State: "working", At: now, Since: now - 10_000,
		PID: os.Getpid(), MemBytes: 354 << 20, CPUPct: &cpu}}); err != nil {
		t.Fatal(err)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	one := untilView(t, s, "the first time", viewLine, r1Agents...)
	s.Settle(300*time.Millisecond, 3*time.Second)
	under := s.Line(one.Y + 1)
	s.Press("X")
	s.Settle(500*time.Millisecond, 3*time.Second)
	if a, ok := readAgents(s, r1Agents...); !ok || a.View != viewLine || len(a.Rows) > 0 || s.Line(one.Y+1) != under {
		t.Errorf("X on one line changed what is under it:\n%s", s.Text())
	}
	s.Press("X")
	s.Press("E")
	before := untilView(t, s, "E", viewWork, r1Agents...)
	heads := func() bool {
		l := s.Line(before.Y + 1)
		for _, h := range []string{"client", "waiting", "memory", "cpu", "flags"} {
			if !strings.Contains(l, h) {
				return false
			}
		}
		return true
	}
	if heads() {
		t.Fatalf("the columns are there before X")
	}
	s.Press("X")
	s.Until(3*time.Second, "X adds its five columns", heads)
	a, _ := readAgents(s, r1Agents...)
	if !slices.Equal(a.names(), before.names()) {
		t.Errorf("X changed the rows: %v, were %v", a.names(), before.names())
	}
	r, _ := a.row("coder")
	head, line := s.Line(before.Y+1), s.Line(r.Y)
	for h, re := range map[string]string{"client": `claude`, "waiting": `\b3\b`, "memory": `\b354 ?M`, "cpu": `\b137 ?%`, "flags": `\bpilot\b`} {
		at := cellCol(head, strings.Index(head, h))
		ok := false
		for _, m := range regexp.MustCompile(re).FindAllStringIndex(line, -1) { // under its heading, or against its end
			ok = ok || cellCol(line, m[0]) < at+len(h)+3 && cellCol(line, m[1]) > at-3
		}
		if !ok {
			t.Errorf("under %s coder has no %s:\n%s\n%s", h, re, head, line)
		}
	}
	s.Press("X")
	s.Until(3*time.Second, "X again hides them", func() bool {
		a, ok := readAgents(s, r1Agents...)
		return ok && !heads() && slices.Equal(a.names(), before.names())
	})
}

// TestUxR1OpenInPlace: Up from the page's first row goes to the agents; Enter,
// or a click, opens one under its row, with how full its conversation is, for how
// long it is in its state, its terminal and "Write to it"; Esc
// closes it. Nothing is sent.
func TestUxR1OpenInPlace(t *testing.T) {
	w := r1World(t)
	w.contexts(50, map[string]float64{"coder": 37, "architect": 37, "docs": 37, "foureyes": 37, "reviewer-codex": 37})
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	mark := w.LastCmdID()
	untilView(t, s, "the first time", viewLine, r1Agents...)
	s.Press("E")
	a := untilView(t, s, "E", viewWork, r1Agents...)
	last := a.Rows[len(a.Rows)-1]
	opened := func(y int) bool {
		var near strings.Builder
		for i := 1; i <= 3; i++ {
			near.WriteString(s.Line(y+i) + "\n")
		}
		l := strings.ToLower(near.String())
		return strings.Contains(l, "terminal") && strings.Contains(l, "write to it") && strings.Contains(l, "37%") && stateForRe.MatchString(l)
	}
	ClickCard(t, s, "r-card")
	s.Press(KeyUp, KeyEnter)
	s.Until(3*time.Second, "up from the first card, then Enter, opens "+last.Name, func() bool { return opened(last.Y) })
	s.Press(KeyEsc)
	s.Until(3*time.Second, "Esc closes it", func() bool { return !opened(last.Y) })
	top := a.Rows[0]
	s.Click(cellCol(s.Line(top.Y), strings.Index(s.Line(top.Y), top.Name))+1, top.Y)
	s.Until(3*time.Second, "a click opens "+top.Name, func() bool { return opened(top.Y) })
	b, _ := readAgents(s, r1Agents...)
	if r, ok := b.row(top.Name); !ok || r.Y != top.Y {
		t.Errorf("%s's row left its place when it opened", top.Name)
	}
	nothingSent(t, w, s, mark, "opening agents")
}

// stateForRe is an opened agent's time in its state.
var stateForRe = regexp.MustCompile(`in this state for (?:\d+ ?[smhd]|less than)`)

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
