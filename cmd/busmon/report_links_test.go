package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// status-summary §5.2: one function finds the ids, each a run of its own.
func TestLinkIDs(t *testing.T) {
	task := func(s string) bool { return s == "busmon-charm-b" }
	links := func(segs []Seg) (out []string) {
		for _, s := range segs {
			if s.Link != "" {
				out = append(out, s.Link+"="+s.Text)
			}
		}
		return out
	}
	for _, c := range []struct {
		text string
		want []string
	}{
		{"merged #841, next busmon-charm-b (ask 1795815392807-0).",
			[]string{"pr:841=#841", "task:busmon-charm-b=busmon-charm-b", "id:1795815392807-0=1795815392807-0"}},
		{"abc#841 x1795815392807-0 1795815392807-0x busmon-charm-bx", nil}, // glued to a word: no id
		{"#841: done", []string{"pr:841=#841"}},
		{"grok-adapter is no task here", nil},  // a name the board does not hold
		{"1795815392807 alone, #1234567", nil}, // no sequence; seven digits
		{"PR #12 and #34", []string{"pr:12=#12", "pr:34=#34"}},
	} {
		segs := linkIDs(c.text, task)
		if got := links(segs); !slices.Equal(got, c.want) {
			t.Errorf("%q: links %v, want %v", c.text, got, c.want)
		}
		var whole strings.Builder
		for _, s := range segs {
			whole.WriteString(s.Text)
			if s.Link != "" && s.Role != RoleAccent || s.Link == "" && s.Role != RoleText {
				t.Errorf("%q: run %q in role %v", c.text, s.Text, s.Role)
			}
		}
		if whole.String() != c.text {
			t.Errorf("%q: the runs make %q", c.text, whole.String())
		}
	}
	if got := links(linkIDs("busmon-charm-b", nil)); got != nil {
		t.Errorf("no board: a name is no link, got %v", got)
	}
}

// linkLines keeps each run's style, leaves muted runs (a code span, a list
// marker) alone, and does not change the lines it is given.
func TestLinkLinesKeepsStyle(t *testing.T) {
	in := []Line{{S(RoleMuted, "- "), {Text: "see #841 now", Role: RoleText, Bold: true}, S(RoleMuted, "#842")}}
	out := linkLines(in, nil)
	if len(in[0]) != 3 || in[0][1].Text != "see #841 now" {
		t.Fatalf("the input changed: %+v", in)
	}
	got := out[0]
	if len(got) != 5 || got[2].Text != "#841" || got[2].Link != "pr:841" || !got[2].Bold || got[2].Role != RoleAccent {
		t.Fatalf("the link run: %+v", got)
	}
	if !got[1].Bold || got[1].Role != RoleText || got[4].Link != "" {
		t.Fatalf("the other runs: %+v", got)
	}
}

// §5.3: the last line starting "↳ " is the sources line; nowhere else.
func TestSplitSources(t *testing.T) {
	body, src := splitSources("Two PRs wait.\n\n↳ status 22:31, board, #841\n")
	if body != "Two PRs wait.\n" || !slices.Equal(src, []string{"status 22:31", "board", "#841"}) {
		t.Fatalf("got %q %q", body, src)
	}
	for _, text := range []string{"↳ status, board\nthen more", "no sources", "↳ ", "a ↳ b"} {
		if b, s := splitSources(text); s != nil || b != text {
			t.Errorf("%q: split %q %q", text, b, s)
		}
	}
	if _, s := splitSources("↳ board"); !slices.Equal(s, []string{"board"}) {
		t.Errorf("a text that is only its sources line: %q", s)
	}
	one := sourcesLines([]string{"board"}, false, nil)
	if len(one) != 1 || one[0][0].Text != "↳ 1 source" || one[0][0].Role != RoleMuted {
		t.Errorf("folded, one: %+v", one)
	}
	open := sourcesLines([]string{"status 22:31", "#841"}, true, nil)
	if len(open) != 3 || open[0][0].Text != "↳ 2 sources" || lineText(open[1]) != "  status 22:31" || open[2][1].Link != "pr:841" {
		t.Errorf("open: %+v", open)
	}
	for _, l := range open {
		for _, s := range l {
			if s.Link == "" && s.Role != RoleMuted {
				t.Errorf("an open source's run %q is not dim", s.Text)
			}
		}
	}
}

// linkShell is the fixture shell with #841 in the merge queue and a report
// from master naming a PR, a board task, the open ask and an entry of the
// window, its sources line last; the report's page open.
func linkShell(t *testing.T, w, h int) (Model, bus.Event) {
	t.Helper()
	pinLocal(t)
	m := fixtureShell(t, w, h)
	snap := shellFixture(shellNow)
	for _, a := range snap.agents {
		a.judgedAt = shellNow
	}
	snap.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 841, Head: "abc1234", Branch: "coder/x", Title: "the x change"}}}
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	askID := snap.asks[0].ID
	entry := windowEntry(t, m)
	at := shellNow.Add(-30 * time.Second)
	rep := bus.Event{Kind: "report", ID: fmt.Sprintf("%d-0", at.UnixMilli()), Agent: "master", RKind: bus.ReportNote,
		Message: "#841 is approved by both",
		Full: "#841 is approved by both; busmon-charm-b is next.\n\nYour question " + askID + " is open; coder said " + entry + ".\n" +
			"↳ status 22:31, board, #841"}
	m = step(t, m, tailMsg{events: []bus.Event{rep}})
	m.pushMessage(rep, at)
	return m, rep
}

// windowEntry is the id of a status line of the Activity window.
func windowEntry(t *testing.T, m Model) string {
	t.Helper()
	for _, fl := range m.feed.feed {
		if fl.ev.Kind == "status" && fl.ev.ID != "" {
			return fl.ev.ID
		}
	}
	t.Fatal("no status line in the window")
	return ""
}

func TestReportPageLinks(t *testing.T) {
	m, rep := linkShell(t, 140, 40)
	p := m.rd.top()
	var refs []string
	for _, l := range p.links {
		refs = append(refs, l.ref)
	}
	askID, entry := m.snap.asks[0].ID, windowEntry(t, m)
	want := []string{"pr:841", "task:busmon-charm-b", "id:" + askID, "id:" + entry}
	if !slices.Equal(refs, want) { // folded, the sources line holds no link; the id row none
		t.Fatalf("links %v, want %v", refs, want)
	}

	// Enter with no link chosen opens nothing.
	m = pressRun(t, m, kEnter)
	if top := m.rd.top(); top == nil || top.kind != ovMessage || len(m.rd.pages) != 1 {
		t.Fatalf("enter with no link chosen opened a page: %+v", m.rd.pages)
	}
	// tab chooses the first, drawn reversed; enter opens the PR's merge page.
	m = pressRun(t, m, kTab)
	p = m.rd.top()
	if p.link != 1 || !p.body[p.links[0].line][p.links[0].seg].Reverse {
		t.Fatalf("tab: link %d, not drawn reversed", p.link)
	}
	if strings.Contains(footerRow(m), "tab link") == false {
		t.Errorf("the footer does not offer tab: %q", footerRow(m))
	}
	m = pressRun(t, m, kEnter)
	if top := m.rd.top(); top.kind != ovMerge || top.key != "abc1234" {
		t.Fatalf("enter on #841: %+v", top)
	}
	m = pressRun(t, m, kEsc)
	// tab again: the task; shift-tab from the first wraps to the last.
	m = pressRun(t, m, kTab, kEnter)
	if top := m.rd.top(); top.kind != ovTask || top.key != "busmon-charm-b" {
		t.Fatalf("enter on the task: %+v", top)
	}
	m = pressRun(t, m, kEsc, kTab, kEnter)
	if top := m.rd.top(); top.kind != ovAsk || top.key != askID {
		t.Fatalf("enter on the ask: %+v", top)
	}
	m = pressRun(t, m, kEsc)
	m.rd.top().link = 1
	m = pressRun(t, m, kBacktab)
	if m.rd.top().link != 4 {
		t.Fatalf("shift-tab from the first: link %d", m.rd.top().link)
	}
	m = pressRun(t, m, kEnter)
	if top := m.rd.top(); top.kind != ovMessage || top.ev.ID != entry {
		t.Fatalf("enter on the entry: %+v", top)
	}
	_ = rep
}

// A click on a link opens its page; a click beside it does not.
func TestReportLinkClick(t *testing.T) {
	m, _ := linkShell(t, 140, 40)
	p, r := m.rd.top(), m.readerRect()
	l := p.links[0]
	y := r.Y + 1 + l.line - p.top
	next, cmd := m.Update(tea.MouseClickMsg{X: r.X + 2 + l.x + l.w, Y: y, Button: tea.MouseLeft})
	m = run(t, next.(Model), cmd)
	if len(m.rd.pages) != 1 {
		t.Fatalf("a click beside the link opened %+v", m.rd.top())
	}
	next, cmd = m.Update(tea.MouseClickMsg{X: r.X + 2 + l.x, Y: y, Button: tea.MouseLeft})
	m = run(t, next.(Model), cmd)
	if top := m.rd.top(); top.kind != ovMerge {
		t.Fatalf("a click on #841: %+v", top)
	}
}

// A link with no page here says so, and opens nothing.
func TestOpenLinkWithNoPage(t *testing.T) {
	m, _ := linkShell(t, 140, 40)
	for ref, flash := range map[string]string{
		"pr:999":             "#999 is not in the merge queue",
		"task:gone":          "gone is not on the board",
		"id:1795815392807-0": "1795815392807-0 is not in the Activity window: agentbus thread 1795815392807-0",
	} {
		if cmd := m.openLink(ref); cmd != nil || len(m.rd.pages) != 1 || m.ui.flash != flash {
			t.Errorf("%s: flash %q, pages %d", ref, m.ui.flash, len(m.rd.pages))
		}
	}
}

// §5.3: the sources line is dim and folded; s unfolds it, its ids links.
func TestReportSourcesFold(t *testing.T) {
	m, _ := linkShell(t, 140, 40)
	plain := m.grid().plain()
	if !strings.Contains(plain, "↳ 3 sources") || strings.Contains(plain, "status 22:31") {
		t.Fatalf("folded:\n%s", plain)
	}
	if !strings.Contains(footerRow(m), "s sources") {
		t.Errorf("the footer does not offer s: %q", footerRow(m))
	}
	n := len(m.rd.top().links)
	m = pressRun(t, m, tea.Key{Code: 's', Text: "s"})
	plain = m.grid().plain()
	if !strings.Contains(plain, "↳ 3 sources") || !strings.Contains(plain, "  status 22:31") || !strings.Contains(plain, "  board") {
		t.Fatalf("open:\n%s", plain)
	}
	if got := len(m.rd.top().links); got != n+1 || m.rd.top().links[n].ref != "pr:841" {
		t.Fatalf("open: links %d, want %d with #841 last", got, n+1)
	}
	m = pressRun(t, m, tea.Key{Code: 's', Text: "s"})
	if strings.Contains(m.grid().plain(), "status 22:31") {
		t.Fatal("s again does not fold")
	}
}

// §6 step 5: a report with links and a sources line, at 80x24 and 140x40.
func TestReportLinksGoldens(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {140, 40}} {
		withPalette(t, "dark", false, 1<<24)
		m, _ := linkShell(t, size[0], size[1])
		m = pressRun(t, m, kTab)
		m.paint = newPainter(th)
		checkGolden(t, fmt.Sprintf("report-links-%dx%d-dark.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// An agent's page shows its last report with the same links, the sources
// line folded (its own page unfolds it).
func TestAgentPageReportLinks(t *testing.T) {
	m, _ := linkShell(t, 140, 40)
	m.pop()
	m.pushAgent("master")
	p := m.rd.top()
	if p == nil || p.kind != ovAgent {
		t.Fatalf("no agent page: %+v", p)
	}
	if len(p.links) == 0 || p.links[0].ref != "pr:841" {
		t.Fatalf("links %+v", p.links)
	}
	var folded bool
	for _, l := range p.body {
		if txt := lineText(l); txt == "↳ 3 sources" {
			folded = l[0].Role == RoleMuted
		} else if strings.Contains(txt, "status 22:31") {
			t.Fatalf("the sources line is not folded: %q", txt)
		}
	}
	if !folded {
		t.Fatal("no dim folded sources line")
	}
	m = pressRun(t, m, kTab, kEnter)
	if top := m.rd.top(); top.kind != ovMerge {
		t.Fatalf("enter on #841 from the agent's page: %+v", top)
	}
}

// tab brings the chosen link's line into view, from below and from above.
func TestLinkStepScrolls(t *testing.T) {
	m, _ := linkShell(t, 80, 18) // 24 rows hold every link since For you went (busmon-future §4.3)
	m = unfoldAgents(m)          // the reader under Agents: the Board's fold would give it every row
	m = pressRun(t, m, tea.Key{Code: 's', Text: "s"}) // the sources open: a link on the last line
	p := m.rd.top()
	rows := m.pageRows(p)
	if len(p.body) <= rows {
		t.Fatalf("the page fits (%d lines, %d rows): no scroll to test", len(p.body), rows)
	}
	seen := func(l pageLink) bool { p := m.rd.top(); return l.line >= p.top && l.line < p.top+rows }
	p.top = len(p.body) // clamped to the last screen
	m.clampPage(p)
	if seen(p.links[0]) {
		t.Fatal("the first link is in view at the end: no scroll to test")
	}
	m = pressRun(t, m, kTab)
	if !seen(m.rd.top().links[0]) {
		t.Fatalf("tab: the first link's line %d is out of view (top %d)", m.rd.top().links[0].line, m.rd.top().top)
	}
	p = m.rd.top()
	p.top = 0
	last := p.links[len(p.links)-1]
	if seen(last) {
		t.Fatal("the last link is in view at the top: no scroll to test")
	}
	m = pressRun(t, m, kBacktab)
	if !seen(last) {
		t.Fatalf("shift-tab to the last: line %d out of view (top %d)", last.line, m.rd.top().top)
	}
}

// §5.2 names a report's text: a directive naming #841, a task and a
// sources-like last line links nothing and folds nothing (reviewer-codex).
func TestOnlyReportsLink(t *testing.T) {
	m, _ := linkShell(t, 140, 40)
	m.pop()
	at := shellNow.Add(-20 * time.Second)
	d := bus.Event{Kind: "cmd", ID: fmt.Sprintf("%d-0", at.UnixMilli()), From: "master", Target: "coder", Type: bus.CmdDirective,
		Message: "merge #841 then busmon-charm-b\n↳ status 22:31, board"}
	m.pushMessage(d, at)
	p := m.rd.top()
	if len(p.links) != 0 {
		t.Fatalf("a directive's page has links: %+v", p.links)
	}
	if plain := m.grid().plain(); strings.Contains(plain, "2 sources") || !strings.Contains(plain, "status 22:31, board") {
		t.Fatalf("a directive's last line was folded:\n%s", plain)
	}
	if m.pageOffers(ActSources) || m.pageOffers(ActLinkNext) {
		t.Fatal("a directive's page offers s or tab")
	}
}
