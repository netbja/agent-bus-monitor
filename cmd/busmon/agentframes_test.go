package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// agentFramesShell is the fixture at w x h with foureyes' page open on a
// terminal of 80 numbered lines, read once.
func agentFramesShell(t *testing.T, w, h int) Model {
	t.Helper()
	m := unfoldAgents(fixtureShell(t, w, h)) // the reader's geometry under Agents, as before the Board's fold
	host := fake.New()
	tm := startTerm(t, host, m.cfg.project, "foureyes")
	var ls []string
	for i := 1; i <= 80; i++ {
		ls = append(ls, fmt.Sprintf("row %02d", i))
	}
	host.SetScreen(tm.ID, ls...)
	m.cfg.terms = host
	m.snap.agents["foureyes"].obsPrompt = false // a declared wait: a prompt's page draws the question's few rows instead
	msg, ok := m.pushAgent("foureyes")().(termViewMsg)
	if !ok || !msg.view.found {
		t.Fatalf("read %+v", msg)
	}
	next, _ := m.Update(msg)
	return next.(Model)
}

// plainRowOf is the index of the first screen row holding s, -1 when none.
func plainRowOf(rows []string, s string) int {
	for i, r := range rows {
		if strings.Contains(r, s) {
			return i
		}
	}
	return -1
}

// The agent page is two frames (agent-detail-frames §1): the terminal on
// top, about 60 % of the rows, its last line on the frame's last row; Info
// under it with the status message and the facts.
func TestAgentPageIsTwoFrames(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {200, 60}} {
		m := agentFramesShell(t, size[0], size[1])
		rows := strings.Split(m.grid().plain(), "\n")
		last, info := plainRowOf(rows, "row 80"), plainRowOf(rows, " Info ")
		if last < 0 || info != last+2 { // the screen's bottom border, then Info's top border
			t.Fatalf("%v: row 80 at %d, Info at %d:\n%s", size, last, info, strings.Join(rows, "\n"))
		}
		r := m.readerRect()
		if top := info - r.Y; top < r.H*55/100 || top > r.H*65/100 {
			t.Errorf("%v: the screen frame is %d of %d rows", size, top, r.H)
		}
		if plainRowOf(rows[info:], "Status message") < 0 || plainRowOf(rows[:info], "Status message") >= 0 {
			t.Errorf("%v: the status message is not in Info", size)
		}
		if plainRowOf(rows[:info], "t attaches") < 0 {
			t.Errorf("%v: the screen frame does not say t attaches", size)
		}
	}
}

// Each frame scrolls on its own: Info has the focus first; f gives it to
// the screen (the person's Q2: w is the page's answer), whose k shows the
// line before at its bottom, and j back; the other frame never moves.
func TestAgentFramesScrollApart(t *testing.T) {
	m := agentFramesShell(t, 120, 40)
	p := m.rd.top()
	if p.focusScreen {
		t.Fatal("the screen has the focus at open")
	}
	m, _ = pressCmd(t, m, 'j')
	if p = m.rd.top(); p.top != 1 || p.screenUp != 0 {
		t.Fatalf("j in Info: top %d, screen %d", p.top, p.screenUp)
	}
	m, _ = pressCmd(t, m, 'f')
	if p = m.rd.top(); !p.focusScreen {
		t.Fatal("f does not give the screen the focus")
	}
	m, _ = pressCmd(t, m, 'k')
	rows := strings.Split(m.grid().plain(), "\n")
	if last, info := plainRowOf(rows, "row 79"), plainRowOf(rows, " Info "); last < 0 || info != last+2 || plainRowOf(rows, "row 80") >= 0 {
		t.Fatalf("k on the screen: row 79 at %d, Info at %d:\n%s", last, info, strings.Join(rows, "\n"))
	}
	if p = m.rd.top(); p.top != 1 {
		t.Fatalf("Info moved with the screen: top %d", p.top)
	}
	m, _ = pressCmd(t, m, 'j')
	m, _ = pressCmd(t, m, 'j') // past the tail: it stays there
	if p = m.rd.top(); p.screenUp != 0 {
		t.Fatalf("j back: screen %d", p.screenUp)
	}
	m, _ = pressCmd(t, m, 'f')
	if p = m.rd.top(); p.focusScreen {
		t.Fatal("f again does not give Info the focus")
	}
}

// The goldens of the two frames, dark, at 80x24, 120x40 and 200x60.
func TestAgentFramesGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		withPalette(t, "dark", false, 1<<24)
		m := agentFramesShell(t, size[0], size[1])
		m.paint = newPainter(th)
		checkGolden(t, fmt.Sprintf("agent-frames-%dx%d-dark.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// A page too short for both frames is one body, its Screen section first,
// as before (80x17 with Info opened by z: the reader has 8 rows; 80x24
// held 8 until For you went, busmon-future §4.3).
func TestAgentPageTooShortIsOneBody(t *testing.T) {
	m := agentFramesShell(t, 80, 17)
	m, _ = pressCmd(t, m, 'z') // Info opened: the two frames do not fit in 8 rows
	if m.framesFit(m.rd.top()) {
		t.Fatalf("80x17 fits both frames (reader %+v)", m.readerRect())
	}
	plain := m.grid().plain()
	if !strings.Contains(plain, "Screen") || !strings.Contains(plain, "row 51") || strings.Contains(plain, "row 50") || strings.Contains(plain, " Info ") {
		t.Fatalf("not one body with its Screen first:\n%s", plain)
	}
	if p := m.rd.top(); p.screen != nil {
		t.Fatal("a screen frame kept where none fits")
	}
}

// Tab keeps choosing links (Q2); a link it chooses is Info's, which takes
// the focus. The footer names f frame.
func TestAgentFramesTabChoosesALinkInInfo(t *testing.T) {
	m, _ := linkShell(t, 120, 40) // master's last report names #841
	m.pop()
	host := fake.New()
	tm := startTerm(t, host, m.cfg.project, "master")
	host.SetScreen(tm.ID, "master> waiting")
	m.cfg.terms = host
	msg, ok := m.pushAgent("master")().(termViewMsg)
	if !ok || !msg.view.found {
		t.Fatalf("read %+v", msg)
	}
	next, _ := m.Update(msg)
	m = next.(Model)
	if _, _, ok := m.agentFrames(m.rd.top()); !ok {
		t.Fatal("no frames")
	}
	m, _ = pressCmd(t, m, 'f')
	m, _ = pressCmd(t, m, tea.Key{Code: tea.KeyTab})
	p := m.rd.top()
	if p.link != 1 || p.focusScreen {
		t.Fatalf("tab: link %d, screen focused %v (links %+v)", p.link, p.focusScreen, p.links)
	}
	if !strings.Contains(m.grid().plain(), "f frame") {
		t.Fatalf("the footer does not name f frame:\n%s", m.grid().plain())
	}
}

// A terminal wider than the frame (Q1): its size in the title, read-only;
// each clipped row ends in a dim ›; with the screen focused → and ← pan it,
// and new output brings it back to the left edge.
func TestAgentFramesClipAndPan(t *testing.T) {
	m := fixtureShell(t, 120, 40)
	host := fake.New()
	tm := startTerm(t, host, m.cfg.project, "foureyes")
	wide := "ab" + strings.Repeat("-", 200) + "END"
	host.SetScreen(tm.ID, "short line", wide)
	host.SetSize(tm.ID, 220, 50)
	m.cfg.terms = host
	read := func(m Model) Model {
		msg, ok := m.termRead(m.rd.top().serial)().(termViewMsg)
		if !ok {
			t.Fatal("no read")
		}
		next, _ := m.Update(msg)
		return next.(Model)
	}
	msg, _ := m.pushAgent("foureyes")().(termViewMsg)
	next, _ := m.Update(msg)
	m = next.(Model)
	rows := strings.Split(m.grid().plain(), "\n")
	if plainRowOf(rows, "read-only "+GlyphNone+" 220x50") < 0 {
		t.Fatalf("no size in the title:\n%s", strings.Join(rows, "\n"))
	}
	r := rows[plainRowOf(rows, "ab---")]
	if !strings.Contains(r, clipMark) || strings.Contains(r, "END") {
		t.Fatalf("the wide row is not clipped with %s: %q", clipMark, r)
	}
	if strings.Contains(rows[plainRowOf(rows, "short line")], clipMark) {
		t.Fatal("a row that fits is marked")
	}
	m, _ = pressCmd(t, m, 'f')
	m, _ = pressCmd(t, m, tea.Key{Code: tea.KeyRight})
	if p := m.rd.top(); p.screenLeft != screenPan {
		t.Fatalf("→ pans %d", p.screenLeft)
	}
	if rows = strings.Split(m.grid().plain(), "\n"); plainRowOf(rows, "ab---") >= 0 {
		t.Fatal("→ did not move the row")
	}
	for i := 0; i < 40; i++ {
		m, _ = pressCmd(t, m, tea.Key{Code: tea.KeyRight})
	}
	if rows = strings.Split(m.grid().plain(), "\n"); plainRowOf(rows, "END") < 0 {
		t.Fatalf("panned to the end, the row's end is not shown:\n%s", strings.Join(rows, "\n"))
	}
	m, _ = pressCmd(t, m, tea.Key{Code: tea.KeyLeft})
	if p := m.rd.top(); p.screenLeft >= 220 {
		t.Fatalf("← did not pan back: %d", p.screenLeft)
	}
	// The same output read again keeps the pan; new output resets it.
	m = read(m)
	if m.rd.top().screenLeft == 0 {
		t.Fatal("an unchanged read reset the pan")
	}
	host.SetScreen(tm.ID, "short line", wide, "new")
	if m = read(m); m.rd.top().screenLeft != 0 {
		t.Fatal("new output kept the pan")
	}
}

// ←/→ act on the focused frame (Q2, reviewer-codex): with Info focused they
// do nothing, never a step to another item; n still steps.
func TestAgentFramesArrowsStayOnInfo(t *testing.T) {
	m := unfoldAgents(fixtureShell(t, 120, 40)) // n steps the listed rows
	host := fake.New()
	tm := startTerm(t, host, m.cfg.project, "foureyes")
	host.SetScreen(tm.ID, strings.Repeat("w", 300)) // wider than the frame: a pan would show
	m.cfg.terms = host
	msg, _ := m.pushAgent("foureyes")().(termViewMsg)
	next, _ := m.Update(msg)
	m = next.(Model)
	m.rd.top().fromList, m.rd.top().fromKeys, m.rd.top().fromKey = true, []string{"foureyes", "master"}, "foureyes"
	for _, k := range []rune{tea.KeyRight, tea.KeyLeft} {
		m, _ = pressCmd(t, m, tea.Key{Code: k})
		if p := m.rd.top(); p.key != "foureyes" || p.screenLeft != 0 {
			t.Fatalf("an arrow on Info moved the page: %s, pan %d", p.key, p.screenLeft)
		}
	}
	m, _ = pressCmd(t, m, 'n')
	if p := m.rd.top(); p.key != "master" {
		t.Fatalf("n no longer steps: %s", p.key)
	}
}

// A blocked agent's screen in its frame is redacted, as the one-body page
// redacts it (agent-screen-blocked §3; foureyes on agent-detail-frames-1).
func TestAgentFramesRedactABlockedScreen(t *testing.T) {
	m := fixtureShell(t, 120, 40)
	if !promptBlocked(m.snap.agents["sentinel"]) {
		t.Fatal("the fixture's sentinel is not blocked on a prompt")
	}
	host := fake.New()
	tm := startTerm(t, host, m.cfg.project, "sentinel")
	early := []string{"an earlier line, out of the last six"}
	for i := 0; i < 8; i++ {
		early = append(early, fmt.Sprintf("line %d", i))
	}
	host.SetScreen(tm.ID, append(early, "", "Allow this command?", "export GH=ghp_abcdefghijklmnopqrst")...)
	m.cfg.terms = host
	msg, _ := m.pushAgent("sentinel")().(termViewMsg)
	next, _ := m.Update(msg)
	m = next.(Model)
	if _, _, ok := m.agentFrames(m.rd.top()); !ok {
		t.Fatal("no frames")
	}
	if plain := m.grid().plain(); strings.Contains(plain, "ghp_abc") || !strings.Contains(plain, "Allow this command?") ||
		strings.Contains(plain, "an earlier line") || strings.Contains(plain, "line 3") || !strings.Contains(plain, "line 4") {
		t.Fatalf("the blocked screen is not redacted:\n%s", plain)
	}
}

// The one-body page (too short for both frames) shows the read's last 30
// lines before the facts, as before (foureyes).
func TestAgentPageTooShortShowsThirtyLines(t *testing.T) {
	m := agentFramesShell(t, 80, 17)
	m, _ = pressCmd(t, m, 'z')
	n := 0
	for _, l := range m.rd.top().body {
		if strings.HasPrefix(lineText(l), "row ") {
			n++
		}
	}
	if n != termPageRows {
		t.Fatalf("%d screen lines in the body, want %d", n, termPageRows)
	}
}

// Below 30 rows Info folds to one line under the screen frame (the person's
// Q3): the state, its flags and the status; the screen takes the keys; the
// footer says z info; z opens Info (here the one-body page, 8 rows hold no
// two frames), z folds it again. From 30 rows nothing folds and z does
// nothing.
func TestAgentFramesFoldBelowThirtyRows(t *testing.T) {
	m := agentFramesShell(t, 80, 17)
	p := m.rd.top()
	if !m.infoFolded(p) {
		t.Fatal("Info not folded at 17 rows")
	}
	r := m.readerRect()
	rows := strings.Split(m.grid().plain(), "\n")
	if last := plainRowOf(rows, "row 80"); last != r.Y+r.H-3 { // the screen's last text row, its border, then the line
		t.Fatalf("row 80 at %d, want %d:\n%s", last, r.Y+r.H-3, strings.Join(rows, "\n"))
	}
	line := rows[r.Y+r.H-1]
	if !strings.Contains(line, "waiting") || !strings.Contains(line, "need a decision on the width rule") {
		t.Fatalf("the folded line: %q", line)
	}
	footer := rows[len(rows)-1]
	if !strings.Contains(footer, "z info") || strings.Contains(footer, "f frame") {
		t.Fatalf("footer %q", footer)
	}
	m, _ = pressCmd(t, m, 'k') // the screen has the keys
	if rows = strings.Split(m.grid().plain(), "\n"); plainRowOf(rows, "row 79") != r.Y+r.H-3 {
		t.Fatalf("k did not scroll the screen:\n%s", strings.Join(rows, "\n"))
	}
	m, _ = pressCmd(t, m, 'z')
	plain := m.grid().plain()
	if p = m.rd.top(); !p.infoOpen || m.infoFolded(p) || p.screen != nil || !strings.Contains(plain, "Screen") || strings.Contains(plain, "z info") {
		t.Fatalf("z did not open Info:\n%s", plain)
	}
	m, _ = pressCmd(t, m, 'z')
	if p = m.rd.top(); !m.infoFolded(p) {
		t.Fatal("z again did not fold it")
	}
	tall := agentFramesShell(t, 120, 40)
	if tall.infoFolded(tall.rd.top()) || strings.Contains(tall.grid().plain(), "z info") {
		t.Fatal("folded at 40 rows")
	}
	tall, _ = pressCmd(t, tall, 'z')
	if tall.rd.top().infoOpen {
		t.Fatal("z acted at 40 rows")
	}
}
