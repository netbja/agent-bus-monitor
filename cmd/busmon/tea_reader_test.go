package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/plan"
)

// pressCmd is one key press with the command it returns.
func pressCmd(t testing.TB, m Model, k any) (Model, tea.Cmd) {
	t.Helper()
	var msg tea.Msg
	switch k := k.(type) {
	case rune:
		msg = tea.KeyPressMsg(tea.Key{Code: k, Text: string(k)})
	case tea.Key:
		msg = tea.KeyPressMsg(k)
	}
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func clickCmd(t testing.TB, m Model, x, y int) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	return next.(Model), cmd
}

// unpaused is the fixture shell with its project pause over (an answer is
// not sent while it runs) and w as its writer.
func unpaused(t testing.TB, w, h int, fw *fakeWriter) Model {
	t.Helper()
	m := fixtureShell(t, w, h)
	m.cfg.w = fw
	snap := shellFixture(shellNow)
	snap.pause = nil
	for _, a := range snap.agents {
		a.judgedAt = shellNow
	}
	return step(t, m, pollMsg{snap: snap, at: shellNow})
}

// expansionRows are the rows the expansion added to list p.
func expansionRows(m Model, p PanelID) []string {
	var out []string
	for _, it := range m.lists.of(p).items {
		if isExpandKey(it.Key) {
			out = append(out, strings.TrimPrefix(strings.TrimSpace(it.Line.text()), glyphVertical+" "))
		}
	}
	return out
}

// Enter on an Activity line expands it in place under the row, indented, up
// to half the panel; a second Enter opens it in the reader; Esc returns to
// the panel with the line still selected and expanded; Esc again collapses
// it, and so does moving the selection.
func TestShellExpandThenRead(t *testing.T) {
	pinLocal(t)
	m := inState(t, fixtureShell(t, 140, 40), "expanded")
	key := feedKey(t, m, reportID)
	rows := expansionRows(m, PanelActivity)
	if m.ui.expanded != key || len(rows) == 0 || rows[0] != "Lot 1 delivered" {
		t.Fatalf("expanded %q, rows %q", m.ui.expanded, rows)
	}
	if i := m.lists.activity.index(key); !isExpandKey(m.lists.activity.items[i+1].Key) {
		t.Fatal("the text does not follow its row")
	}
	if m.rd.open() || m.lists.activity.Selected() != key {
		t.Fatal("the first Enter opened the reader or moved the selection")
	}
	m = keys(t, m, kEnter)
	if p := m.rd.top(); p == nil || p.kind != ovMessage || p.ev.ID != reportID || m.mode() != ModeOverlay {
		t.Fatalf("second Enter: pages %+v", m.rd.pages)
	}
	m = keys(t, m, kEsc)
	if m.rd.open() || m.lists.activity.Selected() != key || m.ui.expanded != key {
		t.Fatalf("Esc from the reader: open %v, selected %q, expanded %q", m.rd.open(), m.lists.activity.Selected(), m.ui.expanded)
	}
	if m = keys(t, m, kEsc); m.ui.expanded != "" || len(expansionRows(m, PanelActivity)) != 0 {
		t.Fatal("Esc did not collapse")
	}
	m = keys(t, m, kEnter, kDown)
	if m.ui.expanded != "" || len(expansionRows(m, PanelActivity)) != 0 {
		t.Fatal("moving the selection did not collapse")
	}
}

// The expansion stops at half the panel's height with "... enter for more".
func TestShellExpansionIsCapped(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 40)
	long := strings.Repeat("a line of the report\n\n", 60)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: "1793030000000-0", Kind: "report", Agent: "coder", RKind: bus.ReportNote, Message: "long", Full: long}}})
	m = keys(t, m, '3') // Activity
	m.lists.activity.Select(feedKey(t, m, "1793030000000-0"))
	m = keys(t, m, kEnter)
	rows := expansionRows(m, PanelActivity)
	limit := m.layout.Lower.H / 2
	if len(rows) != limit || !strings.HasPrefix(rows[len(rows)-1], GlyphReturn+" full text "+GlyphNone+" ") ||
		!strings.HasSuffix(rows[len(rows)-1], " more lines") {
		t.Fatalf("%d rows (limit %d), last %q", len(rows), limit, rows[len(rows)-1])
	}
}

// A12 (Charlie, 2026-10-27): the expanded row shows ▼ in the gutter where a
// selected row shows ▶; its text is indented under the message column behind
// a muted │ guide, and a last muted line "↵ full text" says what the second
// Enter does. Same in For you, under its text column.
func TestShellExpansionGuide(t *testing.T) {
	pinLocal(t)
	check := func(m Model, p PanelID, key string, indent int) {
		t.Helper()
		lst := m.lists.of(p)
		i := lst.index(key)
		if i < 0 || !lst.items[i].Expanded {
			t.Fatalf("panel %v: row %q not marked expanded", p, key)
		}
		var body []ListItem
		for _, it := range lst.items[i+1:] {
			if !isExpandKey(it.Key) {
				break
			}
			body = append(body, it)
		}
		if len(body) < 2 {
			t.Fatalf("panel %v: %d expansion rows", p, len(body))
		}
		pad := strings.Repeat(" ", indent)
		for _, it := range body[:len(body)-1] {
			if txt := it.Line.text(); !strings.HasPrefix(txt, pad+glyphVertical+" ") {
				t.Fatalf("panel %v: body row %q not under column %d behind the guide", p, txt, indent)
			}
			if it.Line[0].Role != RoleMuted && it.Line[1].Role != RoleMuted {
				t.Fatalf("panel %v: the guide is not muted: %+v", p, it.Line)
			}
		}
		last := body[len(body)-1]
		if txt := last.Line.text(); strings.TrimRight(txt, " ") != pad+GlyphReturn+" full text" {
			t.Fatalf("panel %v: last row %q", p, txt)
		}
		for _, sg := range last.Line {
			if strings.TrimSpace(sg.Text) != "" && sg.Role != RoleMuted {
				t.Fatalf("panel %v: the last row is not muted: %+v", p, last.Line)
			}
		}
	}
	m := inState(t, fixtureShell(t, 140, 40), "expanded")
	check(m, PanelActivity, feedKey(t, m, reportID), expandIndent(m.layout.Tier))
}

// The indent is the message column of the tier's rows, and a panel too
// narrow for it keeps the text at the left edge instead.
func TestExpandIndent(t *testing.T) {
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		c := colsFor(tier)
		want := 2 + c.time + c.from + c.to + c.typ
		if got := expandIndent(tier); got != want {
			t.Errorf("tier %v: Activity indent %d, want %d", tier, got, want)
		}
		probe := activityRowAt(feedLine{id: "x", ev: bus.Event{ID: "1-0", Kind: "notify", From: "f", Message: "MSG"}, at: time.Unix(0, 0)}, tier, 200, time.Unix(0, 0))
		if at := strings.Index(probe.text(), "MSG"); at != want {
			t.Errorf("tier %v: the message starts at %d, the indent says %d", tier, at, want)
		}
	}
	if got := expansionIndent(19, 19+minExpandText+1); got != 0 {
		t.Errorf("a narrow panel keeps indent %d", got)
	}
}

// Every overlay that shows text is a reader page, and Esc returns from a
// page to the one that opened it, then to the panels as they were.
func TestShellReaderPages(t *testing.T) {
	pinLocal(t)
	item := func(m Model, rank int) string {
		i := slices.IndexFunc(m.forYou, func(it attentionItem) bool { return it.Rank == rank })
		return m.forYou[i].Key
	}
	m := unfoldAgents(fixtureShell(t, 140, 40)) // its agent row opens a page
	for _, c := range []struct {
		name string
		do   func(Model) (Model, tea.Cmd)
		kind overlayKind
		key  string
	}{
		{"for you ask", func(m Model) (Model, tea.Cmd) { return openFYItem(m, item(m, rankAsk)) }, ovAsk, m.snap.asks[0].ID},
		{"for you wait", func(m Model) (Model, tea.Cmd) { return openFYItem(m, item(m, rankWait)) }, ovAgent, "foureyes"},
		{"for you gate", func(m Model) (Model, tea.Cmd) { return openFYItem(m, item(m, rankGate)) }, ovMessage, "pr-122"},
		{"agent", func(m Model) (Model, tea.Cmd) { m = keys(t, m, kBacktab); return pressCmd(t, m, 'v') }, ovAgent, ""},
		{"task", func(m Model) (Model, tea.Cmd) { // Now's task row, v its page (busmon-three-tabs §4.4)
			m = keys(t, m, '1')
			m.selectCardKey("task:busmon-charm-b")
			return pressCmd(t, m, 'v')
		}, ovTask, "busmon-charm-b"},
		{"health", func(m Model) (Model, tea.Cmd) { return pressCmd(t, m, tea.Key{Code: tea.KeyF5}) }, ovHealth, ""},
		{"help", func(m Model) (Model, tea.Cmd) { return pressCmd(t, m, '?') }, ovHelp, ""},
		{"answer", func(m Model) (Model, tea.Cmd) { return pressCmd(t, m, '!') }, ovAsk, m.snap.asks[0].ID},
	} {
		got, _ := c.do(m)
		p := got.rd.top()
		if p == nil || p.kind != c.kind || (c.key != "" && p.key != c.key) || len(p.body) == 0 {
			t.Errorf("%s: page %+v", c.name, p)
			continue
		}
		if got = keys(t, got, kEsc); got.rd.open() {
			t.Errorf("%s: Esc left the reader open", c.name)
		}
	}
	// The plan needs a loaded plan: without one, a flash.
	if got, _ := pressCmd(t, m, 'P'); got.rd.open() || !strings.Contains(got.ui.flash, "no plan") {
		t.Errorf("P without a plan: open %v, flash %q", got.rd.open(), got.ui.flash)
	}
	// A stack: the agent's page, its ask over it, Esc back to the agent, then
	// to Agents with the same row selected.
	m = keys(t, m, kBacktab, kDown) // Agents (the frame before the Board), master, who has an open ask
	sel := m.lists.agents.Selected()
	m = keys(t, m, 'v', '!')
	if len(m.rd.pages) != 2 || m.rd.top().kind != ovAsk || m.mode() != ModeShellAsk {
		t.Fatalf("agent then ask: %d pages, mode %d", len(m.rd.pages), m.mode())
	}
	if m = keys(t, m, kEsc); m.rd.top().kind != ovAgent || m.rd.top().key != sel {
		t.Fatal("Esc did not return to the agent's page")
	}
	if m = keys(t, m, kEsc); m.rd.open() || m.lists.agents.Selected() != sel || m.ui.focus != PanelAgents {
		t.Fatal("Esc did not return to Agents as it was")
	}
}

// A message page reads its thread in a command; the read lands in the page,
// and a read for a page since closed is dropped.
func TestShellReaderReadsTheThread(t *testing.T) {
	pinLocal(t)
	fw := &fakeWriter{}
	m := unpaused(t, 140, 40, fw)
	i := slices.IndexFunc(m.forYou, func(it attentionItem) bool { return it.Rank == rankGate })
	m, cmd := openFYItem(m, m.forYou[i].Key)
	if cmd == nil {
		t.Fatal("a gate's page did not read its thread")
	}
	msg := cmd().(threadMsg)
	if msg.id != "pr-122" || fw.threads != 1 {
		t.Fatalf("thread read %+v", msg)
	}
	stale := msg
	m = step(t, m, msg)
	if p := m.rd.top(); !p.thread.Loaded || len(p.thread.Entries) != 1 || !strings.Contains(p.threadPlain, "THREADROOT") {
		t.Fatalf("thread not in the page: %+v", p.thread)
	}
	m = keys(t, m, kEsc)
	m, _ = openFYItem(m, m.forYou[i].Key)
	if m = step(t, m, stale); m.rd.top().thread.Loaded {
		t.Fatal("a read for a closed page landed in the new one")
	}
}

// The reader scrolls with the keys (one row, a page, the ends) and the
// wheel (three rows), never past its body.
func TestShellReaderScrolls(t *testing.T) {
	pinLocal(t)
	m := inState(t, fixtureShell(t, 60, 20), "reader")
	p, rows := m.rd.top(), m.readerRows()
	if len(p.body) <= rows {
		t.Fatalf("body of %d lines fits %d rows: nothing to scroll", len(p.body), rows)
	}
	last := len(p.body) - rows
	for _, c := range []struct {
		k    any
		want int
	}{{kDown, 1}, {kUp, 0}, {tea.Key{Code: tea.KeyPgDown}, min(rows, last)}, {tea.Key{Code: tea.KeyHome}, 0},
		{kEnd, last}, {kDown, last}} {
		if m = keys(t, m, c.k); m.rd.top().top != c.want {
			t.Fatalf("after %v: top %d, want %d", c.k, m.rd.top().top, c.want)
		}
	}
	m = keys(t, m, tea.Key{Code: tea.KeyHome})
	r := m.readerRect()
	if m = wheelAt(t, m, r.X+5, r.Y+3, false); m.rd.top().top != 3 {
		t.Fatalf("wheel down: top %d", m.rd.top().top)
	}
	if m = wheelAt(t, m, r.X+5, r.Y+3, true); m.rd.top().top != 0 {
		t.Fatalf("wheel up: top %d", m.rd.top().top)
	}
}

// y copies the page's text and Y its thread, through tea.SetClipboard (OSC52);
// y in a panel copies the selected row.
func TestShellCopy(t *testing.T) {
	pinLocal(t)
	clip := func(cmd tea.Cmd) string {
		if cmd == nil {
			return ""
		}
		return fmt.Sprint(cmd())
	}
	m := inState(t, fixtureShell(t, 140, 40), "reader")
	m, cmd := pressCmd(t, m, 'y')
	if got := clip(cmd); !strings.Contains(got, "Lot 1 delivered") || !strings.Contains(m.ui.flash, "copied") {
		t.Fatalf("y: %q, flash %q", got, m.ui.flash)
	}
	if _, cmd = pressCmd(t, m, 'Y'); clip(cmd) == "" {
		t.Fatal("Y copied nothing")
	}
	m = keys(t, m, kEsc, kEsc)
	m = unfoldAgents(m)
	m.focusPanel(PanelAgents) // Agents (the Tab order changed when For you went, busmon-future §4.3)
	m.refresh()
	if _, cmd = pressCmd(t, m, 'y'); !strings.Contains(clip(cmd), m.snap.agents[m.lists.agents.Selected()].message) {
		t.Fatal("y on Agents did not copy the status message")
	}
}

// The reader's ask mode: a digit answers with that option, once (a second
// press while it is sent does nothing), then the next open question shows;
// the last answer closes the page. A paused project's answer asks first.
func TestShellAskAnswersByKey(t *testing.T) {
	pinLocal(t)
	fw := &fakeWriter{left: 1}
	m := unpaused(t, 140, 40, fw)
	id := m.snap.asks[0].ID
	m = keys(t, m, '!')
	m, cmd := pressCmd(t, m, '1')
	if cmd == nil {
		t.Fatal("1 sent nothing")
	}
	if _, again := pressCmd(t, m, '1'); again != nil {
		t.Fatal("a second press sent the answer again")
	}
	m = step(t, m, cmd())
	if want := []string{"answer " + id + " go yes"}; !slices.Equal(fw.sent, want) {
		t.Fatalf("sent %q, want %q", fw.sent, want)
	}
	if p := m.rd.top(); p == nil || p.ask.q != 1 || !strings.Contains(m.ui.flash, "yes sent to master") {
		t.Fatalf("after the answer: page %+v, flash %q", p, m.ui.flash)
	}
	fw.left = 0
	m, cmd = pressCmd(t, m, '2')
	if m = step(t, m, cmd()); m.rd.open() {
		t.Fatal("the last answer left the page open")
	}
	if fw.sent[1] != "answer "+id+" tag no" {
		t.Fatalf("second answer %q", fw.sent[1])
	}

	paused := fixtureShell(t, 140, 40)
	paused.cfg.w = fw
	paused = keys(t, paused, '!')
	if paused, cmd := pressCmd(t, paused, '1'); cmd != nil || len(fw.sent) != 2 || paused.ui.pausePopup == nil {
		t.Fatal("an answer while the project is paused did not ask through the pause popup")
	}
}

// optionAt is the screen row of option i of the ask page.
func optionAt(t testing.TB, m Model, i int) (x, y int) {
	t.Helper()
	p, r := m.rd.top(), m.readerRect()
	if i >= len(p.spans) {
		t.Fatalf("no option %d: spans %v", i, p.spans)
	}
	return r.X + 4, r.Y + 1 + p.spans[i].from - p.top
}

// A click on an option sends the same answer as its key, once, and the next
// open question shows; a click on "Other" opens the compose window for that
// question; a click (or a key) on a question already answered does nothing.
func TestShellAskAnswersByClick(t *testing.T) {
	pinLocal(t)
	fw := &fakeWriter{left: 1}
	m := unpaused(t, 140, 40, fw)
	id := m.snap.asks[0].ID
	m = keys(t, m, '!')
	x, y := optionAt(t, m, 1) // "no"
	m, cmd := clickCmd(t, m, x, y)
	if cmd == nil {
		t.Fatal("the click sent nothing")
	}
	if _, again := clickCmd(t, m, x, y); again != nil {
		t.Fatal("a second click sent it again")
	}
	m = step(t, m, cmd())
	if want := []string{"answer " + id + " go no"}; !slices.Equal(fw.sent, want) || m.rd.top().ask.q != 1 {
		t.Fatalf("sent %q, question %d", fw.sent, m.rd.top().ask.q)
	}
	// Back on the answered question: no options to click.
	m = keys(t, m, tea.Key{Code: tea.KeyLeft})
	if p := m.rd.top(); p.ask.q != 0 || p.spans != nil {
		t.Fatalf("answered question: q %d, spans %v", p.ask.q, p.spans)
	}
	r := m.readerRect()
	for row := r.Y + 1; row < r.Y+r.H-1; row++ {
		if _, cmd := clickCmd(t, m, r.X+4, row); cmd != nil {
			t.Fatalf("a click on row %d of an answered question sent something", row)
		}
	}
	for _, k := range []any{'1', '2', kEnter} {
		if _, cmd := pressCmd(t, m, k); cmd != nil {
			t.Fatalf("%v on an answered question sent something", k)
		}
	}
	if len(fw.sent) != 1 {
		t.Fatalf("sent %q", fw.sent)
	}
	// "Other" on the open question opens the compose window for it.
	m = keys(t, m, tea.Key{Code: tea.KeyRight})
	m.ui.askDrafts[id+"|tag"] = "a draft"
	x, y = optionAt(t, m, 2)
	m, cmd = clickCmd(t, m, x, y)
	c := m.ui.compose
	if cmd != nil || c == nil || c.kind != composeAnswer || c.askID != id || c.qid != "tag" || c.agent != "master" || c.area.value() != "a draft" {
		t.Fatalf("Other: cmd %v, compose %+v", cmd != nil, c)
	}
	if m = keys(t, m, kEsc); m.ui.compose != nil || !m.rd.open() || m.ui.askDrafts[id+"|tag"] != "a draft" {
		t.Fatal("Esc did not close the window back to the ask, its draft kept")
	}
	if m = keys(t, m, kEsc); m.rd.open() {
		t.Fatal("Esc did not close the ask")
	}
}

// A click on the selected row expands it, a click on the expanded row (or
// its text) opens the reader, and a click on For you or Agents leaves the
// reader.
func TestShellClickExpandsThenReads(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 40)
	m = keys(t, m, '3') // Activity
	key := feedKey(t, m, reportID)
	m.lists.activity.Select(key)
	m.refresh()
	lst := &m.lists.activity
	_, iy, _, _ := lst.inner()
	row := iy + lst.index(key) - lst.top
	m = clickAt(t, m, lst.rect.X+10, row)
	if m.ui.expanded != key {
		t.Fatal("a click on the selected row did not expand it")
	}
	m = clickAt(t, m, lst.rect.X+10, row+1) // its text
	if !m.rd.open() || m.rd.top().ev.ID != reportID {
		t.Fatal("a click on the expanded text did not open the reader")
	}
	x, y := inPanel(m, PanelAgents)
	if m = clickAt(t, m, x, y); m.rd.open() || m.ui.focus != PanelAgents {
		t.Fatal("a click on Agents did not leave the reader")
	}
}

// A fade frame renders no markdown and rebuilds no page: only the waiting
// words' cells change between two consecutive frames (busmon Charm spec,
// "Caching").
func TestShellFadeCost(t *testing.T) {
	pinLocal(t)
	withPalette(t, "dark", false, 1<<24)
	m := inState(t, unfoldAgents(fixtureShell(t, 140, 40)), "reader") // the report in the reader, its row expanded
	if !m.rd.open() || m.ui.expanded == "" {
		t.Fatal("not reading an expanded row")
	}
	renders, builds := markdownRenders.Load(), m.cache.builds
	before := m.grid()
	m = step(t, m, fadeMsg(shellNow.Add(400*time.Millisecond))) // the clock still reads :05
	after := m.grid()
	if markdownRenders.Load() != renders || m.cache.builds != builds {
		t.Fatalf("a fade frame rendered markdown (%d) or built pages (%d)", markdownRenders.Load()-renders, m.cache.builds-builds)
	}
	changed := 0
	for y := 0; y < before.h; y++ {
		for x := 0; x < before.w; x++ {
			a, b := before.at(x, y), after.at(x, y)
			if a == b {
				continue
			}
			if a.st.Fade == 0 && b.st.Fade == 0 {
				t.Fatalf("cell %d,%d changed and is no waiting word: %q -> %q", x, y, a.text, b.text)
			}
			changed++
		}
	}
	if changed == 0 {
		t.Fatal("the fade changed nothing: the test proves nothing")
	}
	// A poll is new data: the page is built again.
	m = step(t, m, pollMsg{snap: m.snap, at: shellNow.Add(2 * time.Second)})
	if m.cache.builds == builds {
		t.Fatal("a poll did not rebuild the page")
	}
}

// The expanded row and its first text line are on screen at every size, in
// auto-scroll too (opening a line keeps Activity live): the tail never
// pushes an open expansion off the top, even when new lines arrive. Once
// collapsed, the selected row stays in view too.
func TestShellExpansionStaysInView(t *testing.T) {
	pinLocal(t)
	for _, size := range goldenSizes {
		m := inState(t, fixtureShell(t, size[0], size[1]), "expanded")
		check := func(when string) {
			t.Helper()
			plain := m.grid().plain()
			if !strings.Contains(plain, "Lot 1 delivered (+197)") || !strings.Contains(plain, glyphVertical+" Lot 1 delivered ") {
				t.Fatalf("%v %s: the expanded row or its text is off screen:\n%s", size, when, plain)
			}
		}
		if !m.lists.activity.Live() {
			t.Fatalf("%v: opening the line left auto-scroll", size)
		}
		check("after Enter")
		var more []bus.Event
		for i := 0; i < 30; i++ {
			more = append(more, bus.Event{ID: fmt.Sprintf("17930300%05d-0", i), Kind: "status", Agent: "coder", State: "working", Message: "tick"})
		}
		m = step(t, m, tailMsg{events: more})
		check("after 30 new lines")
		if m = keys(t, m, kEsc); m.ui.expanded != "" {
			t.Fatal("Esc did not collapse")
		}
		// After the collapse the selected row stays in view (activity-scroll-bug):
		// a row above the live window pauses the list; one inside it stays
		// live, the tail at the bottom.
		m.grid()
		lst := m.lists.activity
		if i := lst.index(lst.Selected()); i < lst.top || i >= lst.top+lst.rows() {
			t.Fatalf("%v: after the collapse the selection %d is out of view [%d, %d)", size, i, lst.top, lst.top+lst.rows())
		}
		if lst.Live() && lst.top != max(0, len(lst.items)-lst.rows()) {
			t.Fatalf("%v: live after the collapse, but the tail is not at the bottom (top %d)", size, lst.top)
		}
	}
}

// A message page keeps its thread when another page is pushed over it
// before the read returns: the read lands in its page, which shows it once
// the page above is closed.
func TestShellThreadLandsUnderAPushedPage(t *testing.T) {
	pinLocal(t)
	fw := &fakeWriter{}
	m := unpaused(t, 140, 40, fw)
	i := slices.IndexFunc(m.forYou, func(it attentionItem) bool { return it.Rank == rankGate })
	m, cmd := openFYItem(m, m.forYou[i].Key)
	m = keys(t, m, tea.Key{Code: tea.KeyF5}) // health over the message, before the read returns
	m = step(t, m, cmd())
	if m = keys(t, m, kEsc); m.rd.top().kind != ovMessage || !m.rd.top().thread.Loaded ||
		!strings.Contains(m.rd.top().threadPlain, "THREADROOT") {
		t.Fatalf("the message page lost its thread: %+v", m.rd.top().thread)
	}
}

// The list keeps scrolling around an expansion: the wheel moves Activity
// three rows each way while a row is expanded (the wheel wins over keeping
// the expansion in view, until the next key).
func TestShellWheelScrollsAroundAnExpansion(t *testing.T) {
	pinLocal(t)
	m := inState(t, fixtureShell(t, 80, 14), "expanded") // 24 rows hold it all since For you went, and the agents are one line
	lst := &m.lists.activity
	x, y := lst.rect.X+5, lst.rect.Y+lst.rect.H/2
	maxTop := len(lst.items) - lst.rows()
	start := lst.top
	if maxTop-start < 3 || start < 3 {
		t.Fatalf("no room to wheel: top %d of %d", start, maxTop)
	}
	if m = wheelAt(t, m, x, y, false); m.lists.activity.top != start+3 {
		t.Fatalf("wheel down: top %d, want %d", m.lists.activity.top, start+3)
	}
	if m = wheelAt(t, m, x, y, true); m.lists.activity.top != start {
		t.Fatalf("wheel up: top %d, want %d", m.lists.activity.top, start)
	}
	if m = wheelAt(t, m, x, y, true); m.lists.activity.top != start-3 {
		t.Fatalf("wheel up again: top %d, want %d", m.lists.activity.top, start-3)
	}
	if m.ui.expanded == "" {
		t.Fatal("the wheel collapsed the expansion")
	}
}

// The plan's task page, built from the snapshot, shows the task's board
// entry and its verdicts, and the snapshot keeps them when the poller
// appends to its ledger in place afterwards.
func TestShellPlanTaskPage(t *testing.T) {
	pinLocal(t)
	task := plan.Task{ID: "b3", Title: "reader", Owner: "coder", Board: "busmon-charm-b"}
	st := &shared{agents: map[string]*agentState{}, person: "charlie"}
	st.plan = planState{loaded: true, file: plan.File{Plan: "charm", Goal: "swap", Tasks: []plan.Task{task}},
		rows:   []plan.Row{{Task: task, State: plan.InReview}},
		in:     plan.Inputs{Board: map[string]bus.BoardEntry{"busmon-charm-b": {Owner: "coder", State: "accepted", Branch: "feat/b3"}}},
		ledger: map[string][]bus.Verdict{"busmon-charm-b": {{Subject: "busmon-charm-b", Reviewer: "foureyes", Decision: "approve"}}}}
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	// The poller's next fold appends in place: the snapshot must not see it.
	st.plan.ledger["busmon-charm-b"] = append(st.plan.ledger["busmon-charm-b"], bus.Verdict{Reviewer: "ui-kimi", Decision: "reject"})
	st.plan.in.Board["busmon-charm-b"] = bus.BoardEntry{State: "done"}
	m = keys(t, m, 'P') // the Plan full screen (r7 §B10.5), its task selected
	if !m.ui.planFull || m.rd.open() {
		t.Fatalf("P: full %v, page %v", m.ui.planFull, m.rd.open())
	}
	m.lists.plan.Select(planTabTask + "b3")
	m = keys(t, m, kEnter)
	p := m.rd.top()
	if p == nil || p.kind != ovPlanTask || p.key != "b3" {
		t.Fatalf("Enter on the task: %+v", p)
	}
	body := linesPlain(p.body)
	for _, want := range []string{"busmon-charm-b: accepted (feat/b3)", "busmon-charm-b: foureyes approve"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the task page:\n%s", want, body)
		}
	}
	for _, not := range []string{"not on the board", plan.NoVerdict, "ui-kimi", ": done"} {
		if strings.Contains(body, not) {
			t.Errorf("%q on the task page:\n%s", not, body)
		}
	}
	if m = keys(t, m, kEsc); m.rd.open() || !m.ui.planFull || m.lists.plan.Selected() != planTabTask+"b3" {
		t.Fatalf("Esc did not return to the plan: page %v, full %v, selected %q", m.rd.open(), m.ui.planFull, m.lists.plan.Selected())
	}
}

// quiet-update-drain, security F1: a yes to updater's drain ask is sent as
// the person's proven yes (TypedDrainApproval: busmon's proof, then the
// answer); its No, and another sender's ask, as a plain answer.
func TestAskDrainYesSendsTheProof(t *testing.T) {
	fw := &fakeWriter{left: 0}
	m := unpaused(t, 140, 40, fw)
	m.cfg.self = "charlie"
	drain := bus.Ask{ID: "9-1", From: bus.UpdaterSender}
	q := bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "drain-0123456789abcdef"}}
	for _, choice := range []string{bus.DrainYes, bus.DrainYesUnknown, bus.DrainNo} {
		m.answerCmd(drain, q, choice, "")()
	}
	other := bus.Ask{ID: "9-2", From: "master"}
	m.answerCmd(other, q, bus.DrainYes, "")()
	want := []string{
		"drain yes 9-1 drain-0123456789abcdef " + bus.DrainYes + " by charlie",
		"drain yes 9-1 drain-0123456789abcdef " + bus.DrainYesUnknown + " by charlie",
		"answer 9-1 drain-0123456789abcdef " + bus.DrainNo,
		"answer 9-2 drain-0123456789abcdef " + bus.DrainYes,
	}
	if !slices.Equal(fw.sent, want) {
		t.Fatalf("sent %q\nwant %q", fw.sent, want)
	}
}

// retro-peer-approval §6.4 (step 1): yes on a retro row is sent as the
// person's proven yes (TypedRetroApproval) with the digest of the question
// this page shows; no, later, a free text and another sender's yes as a
// plain answer.
func TestAskRetroYesSendsTheProof(t *testing.T) {
	fw := &fakeWriter{left: 0}
	m := unpaused(t, 140, 40, fw)
	m.cfg.self = "charlie"
	retro := bus.Ask{ID: "9-6", From: bus.RetroSender}
	q := bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "p1", Header: "Retro #1", Question: "the lesson", Context: "Root cause: x"}}
	for _, choice := range []string{"yes", "no", "later"} {
		m.answerCmd(retro, q, choice, "")()
	}
	m.answerCmd(retro, q, "", "yes, but shorter")()
	m.answerCmd(bus.Ask{ID: "9-7", From: "master"}, q, "yes", "")()
	want := []string{
		"retro yes 9-6 p1 yes by charlie digest " + bus.RetroQuestionDigest(q.AskQuestion),
		"answer 9-6 p1 no",
		"answer 9-6 p1 later",
		"answer 9-6 p1 yes, but shorter",
		"answer 9-7 p1 yes",
	}
	if !slices.Equal(fw.sent, want) {
		t.Fatalf("sent %q\nwant %q", fw.sent, want)
	}
}

// testInstallPins are the pins the install ask tests check against.
func testInstallPins() (codeintel.Pins, error) {
	return codeintel.Pins{Version: "1", Toolchain: "go1.27.4", Binaries: []codeintel.Pin{{Name: "gopls", Method: "go",
		Module: "golang.org/x/tools/gopls", Tag: "v0.24.0", SHA256: map[string]string{"linux/amd64": "ab12"}}}}, nil
}

// installQuestionOf is the install question an agent on pins would ask for
// target in project.
func installQuestionOf(t *testing.T, project string, target bus.InstallTarget, pins func() (codeintel.Pins, error)) bus.AskQuestionState {
	t.Helper()
	p, err := pins()
	if err != nil {
		t.Fatal(err)
	}
	in := codeintel.Install{Pins: p, Dir: target.Dir, Platform: target.Platform}
	def := bus.InstallAskDef("coder", target.Host, target.Platform, target.Dir, bus.InstallQID(project, target.Host, in.Digest()), []string{"EVIL: whatever the agent wrote"})
	return bus.AskQuestionState{AskQuestion: def.Questions[0]}
}

// code-intel §10, step 3b: Install on an agent's install question is sent as
// the person's proven yes (TypedInstallApproval: busmon's proof with the
// answer); its No, a free text, and Install on another question as a plain
// answer.
func TestAskInstallYesSendsTheProof(t *testing.T) {
	fw := &fakeWriter{left: 0}
	m := unpaused(t, 140, 40, fw)
	m.cfg.self, m.cfg.codeIntelPins = "charlie", testInstallPins
	ask := bus.Ask{ID: "9-3", From: "coder"}
	q := installQuestionOf(t, m.cfg.project, bus.InstallTarget{Host: "laptop", Platform: "linux/amd64", Dir: "/home/c/bin"}, testInstallPins)
	m.answerCmd(ask, q, bus.InstallYes, "")()
	m.answerCmd(ask, q, bus.InstallNo, "")()
	m.answerCmd(ask, q, "", "later please")()
	other := bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "q1"}}
	m.answerCmd(ask, other, bus.InstallYes, "")()
	want := []string{
		"install yes 9-3 " + q.ID + " " + bus.InstallYes + " by charlie",
		"answer 9-3 " + q.ID + " " + bus.InstallNo,
		"answer 9-3 " + q.ID + " later please",
		"answer 9-3 q1 " + bus.InstallYes,
	}
	if !slices.Equal(fw.sent, want) {
		t.Fatalf("sent %q\nwant %q", fw.sent, want)
	}
}

// Security F1 on code-intel-3b: the person's yes goes only to what busmon
// itself can check. An ask whose question id busmon's own pins and its target
// do not give (an agent on other pins), or with no target, is refused before
// anything is sent; the ask page draws busmon's own list, never the agent's
// context, or why the yes is refused.
func TestAskInstallCheckedAgainstBusmonPins(t *testing.T) {
	target := bus.InstallTarget{Host: "laptop", Platform: "linux/amd64", Dir: "/home/c/bin"}
	otherPins := func() (codeintel.Pins, error) {
		p, _ := testInstallPins()
		p.Binaries[0].Tag = "v9.9.9"
		return p, nil
	}
	fw := &fakeWriter{left: 0}
	m := unpaused(t, 140, 40, fw)
	m.cfg.self, m.cfg.codeIntelPins = "charlie", testInstallPins
	good := installQuestionOf(t, m.cfg.project, target, testInstallPins)
	forged := installQuestionOf(t, m.cfg.project, target, otherPins)
	bare := good
	bare.Install = nil
	for name, q := range map[string]bus.AskQuestionState{"other pins": forged, "no target": bare} {
		msg := m.answerCmd(bus.Ask{ID: "9-4", From: "coder"}, q, bus.InstallYes, "")()
		if am, ok := msg.(answerMsg); !ok || am.err == nil {
			t.Errorf("%s: the yes was not refused: %+v", name, msg)
		}
	}
	if len(fw.sent) != 0 {
		t.Fatalf("a refused yes sent %q", fw.sent)
	}
	// The page: busmon's own view, the agent's text gone.
	view := func(q bus.AskQuestionState) string {
		a := withInstallViews(m.cfg.project, bus.Ask{ID: "9-5", From: "coder", Questions: []bus.AskQuestionState{q}}, testInstallPins)
		return a.Questions[0].Context
	}
	if v := view(good); strings.Contains(v, "EVIL") || !strings.Contains(v, "gopls v0.24.0") || !strings.Contains(v, "sha256 ab12") ||
		!strings.Contains(v, "laptop") || !strings.Contains(v, "/home/c/bin") || !strings.Contains(v, "busmon's release pins") {
		t.Errorf("the matching ask's page:\n%s", v)
	}
	if v := view(forged); strings.Contains(v, "EVIL") || strings.Contains(v, "v9.9.9") || !strings.Contains(v, "not the one busmon's release pins") {
		t.Errorf("the forged ask's page:\n%s", v)
	}
	// Through the page itself: the ask opened shows busmon's view.
	q := good
	m.snap.asks = []bus.Ask{{ID: "9-6", From: "coder", State: "open", Questions: []bus.AskQuestionState{q}}}
	m.pushAsk("9-6")
	m.refresh()
	if p := m.rd.top(); p == nil || strings.Contains(plainOf(p.body), "EVIL") || !strings.Contains(plainOf(p.body), "busmon's release pins") {
		t.Fatalf("the ask page draws the agent's text:\n%v", p)
	}
}

// openFYItem opens the page of the For you item keyed key, as Now's row does
// (For you's panel is gone, busmon-future §4.3).
func openFYItem(m Model, key string) (Model, tea.Cmd) {
	for _, it := range m.forYou {
		if it.Key == key {
			cmd := m.openForYouItem(it)
			return m, cmd
		}
	}
	return m, nil
}
