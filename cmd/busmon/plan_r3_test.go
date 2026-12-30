package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The person's "Re: Plan tab, r3" (items 1, 2, 3 and 5).

// planShellWith is planShellOf with the shared state set by set first.
func planShellWith(t *testing.T, p planState, w, h int, set func(st *shared)) Model {
	t.Helper()
	st := &shared{agents: map[string]*agentState{}, person: "charlie"}
	st.plan = p
	if st.plan.in.Board == nil {
		st.plan.in.Board = map[string]bus.BoardEntry{}
	}
	if st.plan.ledger == nil { // the snapshot's verdicts are the ledger (planTimeline)
		st.plan.ledger = st.plan.in.Verdicts
	}
	if set != nil {
		set(st)
	}
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
}

// releasesFixture: two past minor releases (one patched), their plan files
// (v0.27 has none), two decided ideas and one still to discuss.
func releasesFixture(st *shared) {
	st.releases = releaseData{
		read: true,
		tags: []releaseTag{{Name: "v0.28.1", Date: "2026-11-10"}, {Name: "v0.28.0", Date: "2026-11-08"}, {Name: "v0.27.0", Date: "2026-11-01"}},
		plans: map[string]plan.File{"v0.28": {Plan: "v0.28", Goal: "the inbox, again",
			Groups: []plan.Group{{ID: "ui", Title: "busmon"}},
			Tasks:  []plan.Task{{ID: "inbox-row", Title: "the inbox row", Owner: "coder", Group: "ui"}, {ID: "inbox-keys", Title: "the inbox keys", Owner: "coder", Group: "ui"}}}},
	}
	st.ideas = []bus.Idea{
		{ID: "i1", IdeaDef: bus.IdeaDef{Title: "a quiet update"}, State: bus.IdeaDecided},
		{ID: "i2", IdeaDef: bus.IdeaDef{Title: "project switch"}, State: bus.IdeaDecided},
		{ID: "i3", IdeaDef: bus.IdeaDef{Title: "still open"}, State: bus.IdeaToDiscuss},
	}
}

// Item 1: the Plan takes the lower zone's full height; no Activity frame is
// drawn under it, however short the plan.
func TestPlanTabFullHeight(t *testing.T) {
	for _, w := range []int{160, 100} {
		m := keys(t, planShellOf(t, shortPlan(), w, 40), '2')
		l := m.layout
		if l.Lower.Y+l.Lower.H != l.Input.Y {
			t.Fatalf("%d: the Plan ends at %d, the input line at %d", w, l.Lower.Y+l.Lower.H, l.Input.Y)
		}
		lines := strings.Split(m.grid().plain(), "\n")
		for y := l.Lower.Y + 1; y < l.Lower.Y+l.Lower.H; y++ {
			if strings.Contains(lines[y], "Activity") {
				t.Fatalf("%d: Activity under the Plan on row %d:\n%s", w, y, m.grid().plain())
			}
		}
		if slices.Contains(l.Visible, PanelActivity) {
			t.Fatalf("%d: Activity still in the focus order %v", w, l.Visible)
		}
	}
}

// Item 1: what arrived while Activity was not shown is counted on its tab,
// "1 Activity · 3 new"; showing Activity reads them.
func TestTabBarActivityNew(t *testing.T) {
	m := keys(t, planShellOf(t, shortPlan(), 160, 40), '2')
	tabRow := func(m Model) string { return strings.Split(m.grid().plain(), "\n")[m.layout.Lower.Y] }
	if strings.Contains(tabRow(m), "new") {
		t.Fatalf("nothing new yet: %q", tabRow(m))
	}
	var evs []bus.Event
	for i := range 3 {
		evs = append(evs, bus.Event{Kind: "report", Agent: "coder", ID: fmt.Sprintf("%d-%d", shellNow.UnixMilli(), i), Message: "news"})
	}
	m = step(t, m, tailMsg{events: evs})
	if !strings.Contains(tabRow(m), "3 Activity "+GlyphNone+" 3 new") {
		t.Fatalf("the tab bar %q", tabRow(m))
	}
	m = keys(t, m, '3', '2')
	if strings.Contains(tabRow(m), "new") {
		t.Fatalf("read on Activity, still new: %q", tabRow(m))
	}
}

// Item 1 (reviewer-codex): lines that came while Activity was covered (the
// idle view, a page over it) are not seen: they count on its tab once
// another tab is chosen.
func TestTabBarActivityNewWhileCovered(t *testing.T) {
	news := func(m Model, from int) Model {
		var evs []bus.Event
		for i := range 2 {
			evs = append(evs, bus.Event{Kind: "report", Agent: "coder", ID: fmt.Sprintf("%d-%d", shellNow.UnixMilli(), from+i), Message: "news"})
		}
		return step(t, m, tailMsg{events: evs})
	}
	tabRow := func(m Model) string { return strings.Split(m.grid().plain(), "\n")[m.layout.Lower.Y] }
	m := planShellOf(t, shortPlan(), 160, 40) // Activity shown
	m.ui.idle = true
	m = news(m, 0)
	m.ui.idle = false
	m.focusTab(PanelPlan)
	m.refresh()
	if !strings.Contains(tabRow(m), "2 new") {
		t.Fatalf("idle: the tab bar %q", tabRow(m))
	}
	m = keys(t, planShellOf(t, shortPlan(), 160, 40), '?') // a page over Activity
	m = news(m, 10)
	m.rd.pages = nil // the page left for another tab without Activity drawn in between
	m.focusTab(PanelPlan)
	m.refresh()
	if !strings.Contains(tabRow(m), "2 new") {
		t.Fatalf("under a page: the tab bar %q", tabRow(m))
	}
}

// Item 2: one blank row between the tab bar and the version line; master's
// line comes first, right under the tab bar (busmon-future §4.1).
func TestPlanTabBlankUnderTabBar(t *testing.T) {
	for _, w := range []int{110, 100} {
		m := keys(t, planShellOf(t, shortPlan(), w, 40), '2')
		r := m.layout.rect(PanelPlan)
		lines := strings.Split(m.grid().plain(), "\n")
		inner := func(y int) string { return strings.TrimSpace(string([]rune(lines[y])[r.X+1 : r.X+r.W-1])) }
		if !strings.HasPrefix(inner(r.Y+1), "master") || inner(r.Y+2) != "" || !strings.Contains(inner(r.Y+3), "1 of 2 done") { // the summary line (redesign build plan §5.1)
			t.Fatalf("%d: rows %q, %q, %q", w, inner(r.Y+1), inner(r.Y+2), inner(r.Y+3))
		}
	}
}

// Item 3, then busmon-agy-p2-8: the Plan tab's keys are said once, in the
// global footer as Now's and Activity's; the frame (its strip, its bottom
// border) carries none, below 120 columns too.
func TestPlanTabHintsOnce(t *testing.T) {
	for _, w := range []int{110, 100} {
		m := keys(t, planShellOf(t, shortPlan(), w, 40), '2')
		r := m.layout.rect(PanelPlan)
		lines := strings.Split(m.grid().plain(), "\n")
		frame := strings.Join(lines[r.Y:r.Y+r.H], "\n")
		for _, k := range []string{"enter page", "priority", "open all", "f filter", "V releases"} {
			if strings.Contains(frame, k) {
				t.Errorf("%d: %q in the Plan frame:\n%s", w, k, frame)
			}
		}
		if footer := lines[len(lines)-1]; strings.Contains(footer, "open all") || strings.Count(footer, "enter") != 1 {
			t.Errorf("%d: the footer %q", w, footer)
		}
		if d := detailAt(m.grid().plain(), r); !strings.Contains(d[0], glyphHorizontal) {
			t.Errorf("%d: strip %q", w, d)
		}
	}
}

// Item 5, as V's overlay (r7 §B10.6): next with its decided ideas, the
// current plan highlighted, then the past releases with their date and
// their plan's tasks; over the Plan, drawn after it; closed, nothing.
func TestPlanReleasesColumn(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2', 'V')
	l := m.layout
	if l.Side.W == 0 || l.Side.X <= l.Lower.X || l.Side.X+l.Side.W >= l.Lower.X+l.Lower.W || l.Side.Y <= l.Lower.Y || l.Side.Y+l.Side.H >= l.Lower.Y+l.Lower.H {
		t.Fatalf("side %+v lower %+v", l.Side, l.Lower)
	}
	if i := slices.Index(l.Visible, PanelReleases); i != len(l.Visible)-1 || l.Visible[i-1] != PanelPlan {
		t.Fatalf("visible %v", l.Visible)
	}
	text := sideText(m)
	for _, want := range []string{"Releases", "next", "2 decided", "a quiet update", "project switch", "v0.29", "1 of 2 done", "v0.28.1", "2026-11-10", "v0.28.0", "2 tasks", "v0.27.0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("no %q in\n%s", want, text)
		}
	}
	for _, row := range strings.Split(text, "\n") {
		if strings.Contains(row, "v0.28.1") && strings.Contains(row, "tasks") {
			t.Fatalf("a patch release counts its minor's tasks: %q", row)
		}
	}
	if strings.Contains(text, "tasks done") { // a plan file says what was planned, not what was done (reviewer-codex)
		t.Fatalf("a past release claims its tasks done:\n%s", text)
	}
	if strings.Contains(text, "still open") {
		t.Fatalf("an idea to discuss is listed:\n%s", text)
	}
	order := []string{"next", "v0.29", "v0.28.1", "v0.28.0", "v0.27.0"}
	for i := 1; i < len(order); i++ {
		if strings.Index(text, order[i-1]) > strings.Index(text, order[i]) {
			t.Fatalf("%s after %s:\n%s", order[i-1], order[i], text)
		}
	}
	cur := m.lists.releases.items[slices.IndexFunc(m.lists.releases.items, func(it ListItem) bool { return it.Key == releaseCurrent })]
	if cur.Line[0].Role != RoleAccent || !cur.Line[0].Bold {
		t.Fatalf("the current release is not highlighted: %+v", cur.Line)
	}
	if m := keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2'); m.layout.Side.W != 0 || slices.Contains(m.layout.Visible, PanelReleases) {
		t.Fatalf("closed: side %+v", m.layout.Side)
	}
}

// sideText is the release list's cells, row by row.
func sideText(m Model) string {
	s := m.layout.Side
	lines := strings.Split(m.grid().plain(), "\n")
	var out []string
	for y := s.Y; y < s.Y+s.H; y++ {
		out = append(out, string([]rune(lines[y])[s.X:s.X+s.W]))
	}
	return strings.Join(out, "\n")
}

// Item 5, r7 §B10.6: V opens the list at every width and V again closes
// it; the Plan tab only.
func TestPlanReleasesToggle(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 110, 40, releasesFixture), '2', 'V')
	if m.layout.Side.W == 0 || !strings.Contains(sideText(m), "v0.28.0") {
		t.Fatalf("V at 110: side %+v", m.layout.Side)
	}
	m = keys(t, m, 'V')
	if m.layout.Side.W != 0 {
		t.Fatalf("V again: side %+v", m.layout.Side)
	}
	m = keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2', 'V')
	if m.layout.Side.W == 0 {
		t.Fatalf("V at 160: side %+v", m.layout.Side)
	}
	m = keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '1', 'V')
	if m.layout.Side.W != 0 {
		t.Fatalf("on Now: side %+v", m.layout.Side)
	}
}

// Item 5: Enter on a release opens its plan, read only: a past one from
// its plan file, the next one its decided ideas; + changes nothing.
func TestPlanReleasesOpen(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2', 'V')
	if m.ui.focus != PanelReleases {
		t.Fatalf("V on the Plan: focus %v", m.ui.focus)
	}
	for m.lists.releases.Selected() != releaseTagKey+"v0.28.0" {
		before := m.lists.releases.Selected()
		m = keys(t, m, 'j')
		if m.lists.releases.Selected() == before {
			t.Fatalf("v0.28.0 not reached, at %q", before)
		}
	}
	m = keys(t, m, tea.Key{Code: tea.KeyEnter})
	p := m.rd.top()
	if p == nil || p.kind != ovRelease {
		t.Fatalf("enter opened %+v", p)
	}
	body := plainLines(p.body)
	for _, want := range []string{"the inbox, again", "busmon", "inbox-row", "the inbox keys"} {
		if !strings.Contains(body, want) {
			t.Fatalf("no %q in\n%s", want, body)
		}
	}
	if !strings.Contains(p.title, "v0.28.0") || !strings.Contains(p.title, "read only") {
		t.Fatalf("title %q", p.title)
	}
	m = keys(t, m, '+')
	if m.rd.top().kind != ovRelease || !strings.Contains(m.ui.flash, "only a tracked request") { // refused, as on any page but a request's
		t.Fatalf("+ on a release page: %+v %q", m.rd.top().kind, m.ui.flash)
	}
	// v0.27.0 has no plan file: the page says so.
	m = keys(t, m, tea.Key{Code: tea.KeyEscape}, 'j', tea.Key{Code: tea.KeyEnter})
	if body := plainLines(m.rd.top().body); !strings.Contains(body, "no plan file") {
		t.Fatalf("v0.27.0:\n%s", body)
	}
	// next: its decided ideas.
	m = keys(t, m, tea.Key{Code: tea.KeyEscape}, 'g', tea.Key{Code: tea.KeyEnter})
	if body := plainLines(m.rd.top().body); !strings.Contains(body, "a quiet update") || strings.Contains(body, "still open") {
		t.Fatalf("next:\n%s", body)
	}
}

// plainLines is lines' text, one per row.
func plainLines(lines []Line) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.text())
		b.WriteByte('\n')
	}
	return b.String()
}

// Item 5's source: the checkout's release tags, newest first, with their
// date, and docs/plans/*.json by plan name; a file that does not parse is
// left out, never an error.
func TestReadReleases(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	id := []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid"}
	at := func(d string) []string {
		return append(slices.Clone(id), "GIT_COMMITTER_DATE="+d+"T12:00:00Z", "GIT_AUTHOR_DATE="+d+"T12:00:00Z")
	}
	run(nil, "init", "-q")
	if err := os.MkdirAll(filepath.Join(dir, "docs", "plans"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, "docs", "plans", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("v0.1.json", `{"plan":"v0.1","goal":"first","tasks":[{"id":"a","title":"A","owner":"coder"},{"id":"b","title":"B","owner":"coder","extra":1}]}`)
	write("broken.json", `{"plan":`)
	run(at("2026-01-02"), "add", ".")
	run(at("2026-01-02"), "commit", "-q", "-m", "one")
	run(at("2026-01-02"), "tag", "-a", "-m", "v0.1.0", "v0.1.0")
	run(at("2026-02-03"), "commit", "-q", "--allow-empty", "-m", "two")
	run(at("2026-02-03"), "tag", "-a", "-m", "v0.2.0", "v0.2.0")
	run(at("2026-02-03"), "tag", "not-a-release")
	d, err := readReleases(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []releaseTag{{Name: "v0.2.0", Date: "2026-02-03"}, {Name: "v0.1.0", Date: "2026-01-02"}}; !slices.Equal(d.tags, want) {
		t.Fatalf("tags %+v", d.tags)
	}
	if f, ok := d.plans["v0.1"]; !ok || len(f.Tasks) != 2 || f.Goal != "first" || len(d.plans) != 1 {
		t.Fatalf("plans %+v", d.plans)
	}
}

// foureyes: the poll reads the checkout through releasesOf on a requests
// tick, then not again before releasesEvery; a failed read keeps the tags
// it had and says so.
func TestPollReadsReleases(t *testing.T) {
	calls, fail := 0, false
	st := &shared{person: "charlie", agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}}
	st.releasesOf = func(context.Context) (releaseData, error) {
		calls++
		if fail {
			return releaseData{}, errors.New("git gone")
		}
		return releaseData{read: true, tags: []releaseTag{{Name: "v0.1.0", Date: "2026-01-02"}}}, nil
	}
	f := &fakeReader{calls: map[string]int{}}
	pollOnce(t.Context(), f, st, 1)
	if calls != 1 || len(st.releases.tags) != 1 || st.releases.err {
		t.Fatalf("first requests tick: %d calls, %+v", calls, st.releases)
	}
	pollOnce(t.Context(), f, st, 1+requestPoll)
	if calls != 1 {
		t.Fatalf("read again within %v: %d calls", releasesEvery, calls)
	}
	fail = true
	readReleasesDue(t.Context(), st, st.releasesAt.Add(releasesEvery-time.Second))
	if calls != 1 {
		t.Fatalf("read a second early: %d calls", calls)
	}
	readReleasesDue(t.Context(), st, st.releasesAt.Add(releasesEvery))
	if calls != 2 || !st.releases.err || !st.releases.read || len(st.releases.tags) != 1 {
		t.Fatalf("a failed read: %d calls, %+v", calls, st.releases)
	}
}

// foureyes: busmon's start gives the shared state the checkout's readers;
// a project with no template has none.
func TestLocalReadersWired(t *testing.T) {
	dir := t.TempDir()
	root, projects := filepath.Join(dir, "repo"), filepath.Join(dir, "projects")
	for _, d := range []string{filepath.Join(root, "docs", "plans"), projects} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(projects, "demo.toml"), []byte("working_dir = \""+root+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "plans", "v0.1.json"), []byte(`{"plan":"v0.1","goal":"g","tasks":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	env := map[string]string{"AGENTBUS_PROJECTS_DIR": projects}
	getenv := func(k string) string { return env[k] }
	st := projectShared(t.Context(), nil, "demo", "charlie", busmonSettings{}, getenv) // as main builds it
	if st.releasesOf == nil || st.notesOf == nil || st.trustOf == nil || st.ideasOf == nil {
		t.Fatalf("readers: releases %v notes %v trust %v", st.releasesOf != nil, st.notesOf != nil, st.trustOf != nil)
	}
	d, err := st.releasesOf(t.Context())
	if err != nil || !d.read || d.plans["v0.1"].Goal != "g" {
		t.Fatalf("read %+v %v", d, err)
	}
	if other := projectShared(t.Context(), nil, "other", "charlie", busmonSettings{}, getenv); other.releasesOf != nil || other.notesOf != nil {
		t.Fatal("a project with no template has a checkout reader")
	}
}

// foureyes: the column hidden under the focus gives it back to the Plan.
func TestReleasesFocusFallsBack(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2', 'V')
	if m.ui.focus != PanelReleases {
		t.Fatalf("focus %v", m.ui.focus)
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}) // a resize keeps it open, over the Plan
	if m.layout.Side.W == 0 || m.ui.focus != PanelReleases {
		t.Fatalf("120 columns: side %+v, focus %v", m.layout.Side, m.ui.focus)
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 9}) // no room for it: closed, the focus on the Plan
	if m.layout.Side.W != 0 || m.ui.focus != PanelPlan || m.ui.releases {
		t.Fatalf("9 rows: side %+v, focus %v, open %v", m.layout.Side, m.ui.focus, m.ui.releases)
	}
}

// foureyes: next lists five decided ideas, then "+N more".
func TestReleasesIdeasCapped(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 160, 40, func(st *shared) {
		releasesFixture(st)
		st.ideas = nil
		for i := range 7 {
			st.ideas = append(st.ideas, bus.Idea{ID: fmt.Sprintf("i%d", i), IdeaDef: bus.IdeaDef{Title: fmt.Sprintf("idea %d", i)}, State: bus.IdeaDecided})
		}
	}), '2', 'V')
	text := sideText(m)
	if !strings.Contains(text, "7 decided ideas") || !strings.Contains(text, "idea 4") || strings.Contains(text, "idea 5") || !strings.Contains(text, "+2 more") {
		t.Fatalf("seven decided ideas:\n%s", text)
	}
}

// foureyes (non-blocking): only vX.Y.Z is a release tag. V opens the
// release list, V again closes it (r7 §B10.6: no width shows it by itself).
func TestReleaseTagsAndToggleBack(t *testing.T) {
	for tag, want := range map[string]bool{"v0.2.0": true, "v10.20.30": true, "v0.2.0-rc1": false, "v0.2": false, "0.2.0": false, "v0.2.0.1": false} {
		if releaseTagRe.MatchString(tag) != want {
			t.Errorf("%s: release %v", tag, !want)
		}
	}
	m := keys(t, planShellWith(t, shortPlan(), 110, 40, releasesFixture), '2', 'V')
	if !m.releasesShown() || m.layout.Side.W == 0 {
		t.Fatalf("V at 110: %v", m.ui.releases)
	}
	m = keys(t, m, 'V')
	if m.ui.releases || m.layout.Side.W != 0 || m.ui.focus != PanelPlan {
		t.Fatalf("V again at 110: %v, focus %v", m.ui.releases, m.ui.focus)
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	if m.layout.Side.W != 0 {
		t.Fatal("160 columns show the list by themselves")
	}
}
