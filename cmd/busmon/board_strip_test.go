package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// board-plan H (the animation directive's E, §8): a card's strip draws its
// last events on its bottom row, newest on the right, one glyph every 3
// cells over a dim rule; the 3 newest whole, older faded 45% toward the rule.

func stripEvents(kinds ...motionKind) []motionEvent {
	var out []motionEvent
	for i, k := range kinds {
		out = append(out, mev(fmt.Sprint(i+1), k))
	}
	return out
}

func TestStripStaticLayout(t *testing.T) {
	withRendering(t, finedraw.ModeFine)
	ev := stripEvents(motionStatus, motionDirective, motionApprove, motionChallenge, motionMove)
	l := cardStripLine(ev, 20, false, transition{}, false, motionT0)
	want := strings.Repeat(glyphHorizontal, 6) + GlyphNone + "──" + GlyphPrompt + "──" + GlyphDone + "──" + GlyphChallenge + "──" + GlyphMove + "─"
	if got := l.text(); got != want || l.Width() != 20 {
		t.Fatalf("strip %q (%d cells), want %q", got, l.Width(), want)
	}
	roles := map[string]Role{}
	fade := map[string]int{}
	for _, s := range l {
		roles[s.Text], fade[s.Text] = s.Role, s.Fade
	}
	if roles[GlyphChallenge] != RoleError || roles[GlyphDone] != RoleText || roles[GlyphNone] != RoleDim || roles[glyphHorizontal] != RoleDim {
		t.Fatalf("roles %v", roles)
	}
	if fade[GlyphMove] != 0 || fade[GlyphChallenge] != 0 || fade[GlyphDone] != 0 || fade[GlyphPrompt] != 55 || fade[GlyphNone] != 55 {
		t.Fatalf("the 3 newest whole, older faded: %v", fade)
	}
	// green only when the card is ready (in Merge)
	for _, s := range cardStripLine(ev, 20, true, transition{}, false, motionT0) {
		if s.Text == GlyphDone && s.Role != RoleOK {
			t.Fatalf("approve on a ready card: %+v", s)
		}
	}
	// never wraps: a narrow card draws fewer, the newest kept
	narrow := cardStripLine(ev, 8, false, transition{}, false, motionT0)
	if want := GlyphDone + "──" + GlyphChallenge + "──" + GlyphMove + "─"; narrow.text() != want {
		t.Fatalf("narrow %q, want %q (the 3 newest that fit)", narrow.text(), want)
	}
	if l := cardStripLine(nil, 20, false, transition{}, false, motionT0); l != nil {
		t.Fatalf("no history, a strip: %q", l.text())
	}
	withRendering(t, finedraw.ModeASCII)
	if got := cardStripLine(ev[3:], 8, false, transition{}, false, motionT0).text(); !strings.Contains(got, "x") || !strings.Contains(got, "*") {
		t.Fatalf("ascii %q", got)
	}
}

// The slide (1.2 s): the strip moves left 3 cells in 3 steps, the newest
// glyph entering from the right, lifted toward the text colour and settling
// in 8 steps.
func TestStripSlidesIn(t *testing.T) {
	withRendering(t, finedraw.ModeFine)
	ev := stripEvents(motionDirective, motionApprove)
	tr := transition{EventID: "2", Start: motionT0, Strip: true}
	at := func(p float64) Line {
		return cardStripLine(ev, 12, false, tr, true, motionT0.Add(time.Duration(p*float64(motionTimings.Strip))))
	}
	end := cardStripLine(ev, 12, false, transition{}, false, motionT0).text()
	if got := at(0).text(); strings.Contains(got, GlyphDone) || !strings.HasSuffix(got, GlyphPrompt+"──") {
		t.Fatalf("p=0: the newest has not entered, the old one 2 cells right of its end place: %q", got)
	}
	if got := at(0.4).text(); !strings.HasSuffix(got, GlyphDone) {
		t.Fatalf("p=0.4: %q", got)
	}
	if got := at(0.7).text(); got != end {
		t.Fatalf("p=0.7 %q, want the end place %q", got, end)
	}
	lift := func(l Line) int {
		for _, s := range l {
			if s.Text == GlyphDone {
				return s.Lift
			}
		}
		return -1
	}
	if a, b := lift(at(0.4)), lift(at(0.95)); !(a > b && b > 0) {
		t.Fatalf("lift %d then %d: it settles", a, b)
	}
	if got := at(1); got.text() != end || lift(got) != 0 {
		t.Fatalf("p=1: %q lift %d", got.text(), lift(got))
	}
}

// Through busmon: a backfilled event draws a static strip on its card; a
// live one arms the frame, the strip slides, and once it ends no frame is
// left; off or NO_COLOR draws the end state with no frame.
func TestStripInBusmon(t *testing.T) {
	pinLocal(t)
	at := func(d time.Duration) string { return fmt.Sprintf("%d-0", shellNow.Add(d).UnixMilli()) }
	setup := func(t *testing.T, noColor bool) Model {
		saved := th
		t.Cleanup(func() { th = saved })
		th, _ = ResolveTheme("dark", "", "", noColor, 1<<24)
		withRendering(t, finedraw.ModeFine)
		m, _ := boardShell(t, 236, 60, nil)
		m.motion.clock = func() time.Time { return shellNow }
		m.cfg.settings.Animations = true
		return m
	}
	tail := func(m Model, backfill bool, evs ...bus.Event) (Model, tea.Cmd) {
		mm, cmd := m.Update(tailMsg{events: evs, backfill: backfill})
		return mm.(Model), cmd
	}
	ev := func(id, typ, msg string) bus.Event {
		return bus.Event{ID: id, Kind: "cmd", Type: typ, From: "foureyes", Target: "coder", Task: hostileTask, Message: msg}
	}
	strip := GlyphPrompt + "──" + GlyphChallenge + "─"

	m := setup(t, false)
	if strings.Contains(m.grid().plain(), strip) {
		t.Fatal("a strip before any event")
	}
	m, _ = tail(m, true, ev(at(-3*time.Second), "directive", "go"), ev(at(-2*time.Second), "verdict", "reject: no"))
	if !strings.Contains(m.grid().plain(), strip) || m.motion.armed {
		t.Fatalf("backfilled: no static strip, or a frame armed:\n%s", m.grid().plain())
	}

	var cmd tea.Cmd
	m, cmd = tail(m, false, ev(at(-time.Second), "verdict", "approve: ok"))
	if !m.motion.armed || cmd == nil {
		t.Fatal("a live event on a drawn card armed no frame")
	}
	if strings.Contains(m.grid().plain(), GlyphChallenge+"──"+GlyphDone+"─") {
		t.Fatal("p=0 already draws the end state")
	}
	m.motion.clock = func() time.Time { return shellNow.Add(motionTimings.Strip) }
	mm, cmd := m.Update(motionTickMsg{gen: m.motion.gen, at: shellNow.Add(motionTimings.Strip)})
	m = mm.(Model)
	if !strings.Contains(m.grid().plain(), GlyphChallenge+"──"+GlyphDone+"─") {
		t.Fatalf("the slide's end is not drawn:\n%s", m.grid().plain())
	}
	if m.motion.armed {
		t.Fatalf("a frame armed at rest (cmd %v)", cmd != nil)
	}

	for _, c := range []struct {
		name    string
		noColor bool
	}{{"off", false}, {"NO_COLOR", true}} {
		t.Run(c.name, func(t *testing.T) {
			m := setup(t, c.noColor)
			m.cfg.settings.Animations = c.name != "off"
			m, _ = tail(m, false, ev(at(-time.Second), "challenge", "look"))
			if m.motion.armed || !strings.Contains(m.grid().plain(), GlyphChallenge+"─") {
				t.Fatalf("%s: armed %v, end state missing", c.name, m.motion.armed)
			}
		})
	}
}

// foureyes r1: the strip's place and colour as busmon draws them. Through
// boardShell: an approval on a card in Merge and on one in Review; on the
// screen each card's strip is the row right under its keys row, its title
// row is still its title, and the ✓ is green in Merge only.
func TestStripRowAndColourInBusmon(t *testing.T) {
	pinLocal(t)
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", false, 1<<24)
	withRendering(t, finedraw.ModeFine)
	m, _ := boardShell(t, 236, 60, func(s *snapshot) { // spec-review's head approved and queued: its card is Merge's, in Review
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Subjects: []string{"spec-review"}}}}
	})
	m.motion.clock = func() time.Time { return shellNow }
	merge := ""
	for _, it := range m.board.Cols[boardReview] {
		for _, c := range it.Cards {
			if strings.HasPrefix(c.Row.Key, "task:") && c.Stage == placeMerge && merge == "" {
				merge = strings.TrimPrefix(c.Row.Key, "task:")
			}
		}
	}
	if merge == "" {
		t.Fatal("no task card in Merge in the fixture")
	}
	var evs []bus.Event
	for i, task := range []string{hostileTask, merge} {
		evs = append(evs, bus.Event{ID: fmt.Sprintf("%d-0", shellNow.Add(time.Duration(i-5)*time.Second).UnixMilli()), Kind: "cmd", Type: "verdict",
			From: "foureyes", Target: "coder", Task: task, Message: "approve: ok"})
	}
	mm, _ := m.Update(tailMsg{events: evs, backfill: true})
	m = mm.(Model)
	g := m.grid()
	find := func(y int, s string) int { // the x where the row's cells spell s, -1 if none
		cs := strings.Split(s, "")
	row:
		for x := 0; x+len(cs) <= g.w; x++ {
			for i, c := range cs {
				if g.at(x+i, y).text != c {
					continue row
				}
			}
			return x
		}
		return -1
	}
	for _, c := range []struct {
		key  string
		col  boardCol
		role Role
	}{{"task:" + hostileTask, boardReview, RoleText}, {"task:" + merge, boardReview, RoleOK}} {
		var cv boardColView
		for _, v := range m.boardV.cols {
			if v.col == c.col {
				cv = v
			}
		}
		title, strip, last := -1, -1, -1
		for j, r := range cv.rows {
			if r.key != c.key {
				continue
			}
			if title < 0 && r.edge != edgeTop { // the first row inside its box: the top border is no title (board-v3-plan §3.2)
				title = j
			}
			if r.strip {
				strip = j
			}
			last = j
		}
		if title < 0 || strip != last || strip == title || !cv.rows[strip-1].bar {
			t.Fatalf("%s: title row %d, strip row %d, last row %d", c.key, title, strip, last)
		}
		hy, hx := -1, -1
		for y := 0; y < g.h && hy < 0; y++ {
			if x := find(y, c.col.String()); x >= 0 {
				hy, hx = y, x
			}
		}
		if hy < 0 {
			t.Fatalf("no %v header on screen", c.col)
		}
		head := strings.Fields(cv.rows[title].line.text())[0]
		if ty := hy + 2 + title - cv.top; find(ty, head) < hx {
			t.Errorf("%s: its title row %q no longer reads %q", c.key, g.rowText(ty), head)
		}
		sy := hy + 2 + strip - cv.top
		cell := g.at(hx+cv.w-2, sy)
		if cell.text != GlyphDone || cell.st.Role != c.role {
			t.Errorf("%s: the strip's ✓ at row %d is %q role %v, want role %v:\n%s", c.key, sy, cell.text, cell.st.Role, c.role, g.rowText(sy))
		}
	}
}
