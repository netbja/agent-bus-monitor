package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// busmon-three-tabs §11 step 2: the three tabs on screen.

// nowShell is the fixture with nowSnap's board (a request in each section).
func nowShell(t *testing.T, w, h int) Model {
	t.Helper()
	m := fixtureShell(t, w, h)
	return step(t, m, pollMsg{snap: nowSnap(shellNow), at: shellNow})
}

// §3: 1, 2 and 3 pick the Board, Plan and Activity at every tier; ← and →
// step the tabs and wrap from Plan and Activity, and move the Board's
// columns on the Board (busmon-kanban §5); the narrow tier's 4 is Agents;
// r and F2 open the Board with the filter all.
func TestThreeTabsKeys(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{140, 40}, {100, 30}} {
		m := nowShell(t, size[0], size[1])
		for i, want := range []PanelID{PanelNow, PanelPlan, PanelActivity} {
			if m = keys(t, m, rune('1'+i)); m.ui.focus != want || m.layout.Active != want {
				t.Fatalf("%v: %d focused %v active %v, want %v", size, i+1, m.ui.focus, m.layout.Active, want)
			}
		}
		m = keys(t, m, '2')
		for _, want := range []PanelID{PanelActivity, PanelNow} {
			if m = keys(t, m, kRight); m.ui.focus != want {
				t.Fatalf("%v: → focused %v, want %v", size, m.ui.focus, want)
			}
		}
		if m = keys(t, m, kRight); m.ui.focus != PanelNow || m.ui.now.col != boardInProgress {
			t.Fatalf("%v: → on the Board focused %v column %v, want the Board's In progress", size, m.ui.focus, m.ui.now.col)
		}
		if m = keys(t, m, kLeft, kLeft); m.ui.focus != PanelNow || m.ui.now.col != boardForYou {
			t.Fatalf("%v: ← ← on the Board focused %v column %v, want For you (nothing past the edge)", size, m.ui.focus, m.ui.now.col)
		}
		if m = keys(t, m, '2', kLeft); m.ui.focus != PanelNow {
			t.Fatalf("%v: ← from Plan focused %v, want the Board", size, m.ui.focus)
		}
		m = keys(t, m, '3')
		if m = keys(t, m, '4'); m.ui.focus != PanelActivity {
			t.Fatalf("%v: 4 moved the focus to %v: no fourth tab", size, m.ui.focus)
		}
		for _, k := range []any{'r', tea.Key{Code: tea.KeyF2}} {
			n := keys(t, keys(t, m, '3'), k)
			if n.ui.focus != PanelNow || n.ui.now.filter != "all" || n.rd.open() {
				t.Fatalf("%v: %v focused %v filter %q", size, k, n.ui.focus, n.ui.now.filter)
			}
		}
	}
	m := nowShell(t, 60, 20)
	for i, want := range []PanelID{PanelNow, PanelPlan, PanelActivity, PanelAgents} { // 4 is Agents, no 5 (busmon-future §4.3)
		if m = keys(t, m, rune('1'+i)); m.layout.Active != want {
			t.Fatalf("narrow %d shows %v, want %v", i+1, m.layout.Active, want)
		}
	}
	if !strings.Contains(m.grid().plain(), "1 Board") {
		t.Fatalf("the narrow tab bar:\n%s", m.grid().plain())
	}
}

// §4.4, §4.5: enter opens the row's drawer under it, v its full page, esc
// closes the page, esc again the drawer; enter on the open row opens its
// page too (now-tab-readability: "full history on Enter"); enter on a
// heading folds its section; ! on an ask row opens that ask.
func TestNowDrawer(t *testing.T) {
	pinLocal(t)
	m := keys(t, nowShell(t, 160, 45), '1')
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	if m.ui.now.drawer != "task:spec-review" || m.rd.open() {
		t.Fatalf("enter: drawer %q page %v", m.ui.now.drawer, m.rd.top())
	}
	plain := m.grid().plain()
	for _, want := range []string{"c reply " + GlyphNone + " i reply here " + GlyphNone + " v page " + GlyphNone + " enter close"} { // the keys line (step 1b §4)
		if !strings.Contains(plain, want) {
			t.Errorf("the drawer lacks %q:\n%s", want, plain)
		}
	}
	if m = keys(t, m, 'v'); m.rd.top() == nil || m.rd.top().kind != ovRequest || m.rd.top().key != "req:spec-review" {
		t.Fatalf("v: page %+v", m.rd.top())
	}
	if m = keys(t, m, kEsc); m.rd.open() || m.ui.now.drawer != "task:spec-review" {
		t.Fatalf("esc: page %v drawer %q", m.rd.top(), m.ui.now.drawer)
	}
	if m = keys(t, m, kEsc); m.ui.now.drawer != "" || m.lists.now.Selected() != "task:spec-review" {
		t.Fatalf("esc again: drawer %q selected %q", m.ui.now.drawer, m.lists.now.Selected())
	}
	// enter twice: the drawer, then closed again (step 1b §4: v is the page)
	if m = keys(t, m, kEnter, kEnter); m.rd.open() || m.ui.now.drawer != "" {
		t.Fatalf("enter twice: drawer %q page %v", m.ui.now.drawer, m.rd.open())
	}
	// Ctrl+O in the box on an ask row: the answer's compose window, the
	// typed text in it, never lost (reviewer-codex)
	ask := m.snap.asks[0].ID
	m.selectCardKey("ask:" + ask)
	m = keys(t, m, kEnter, 'i')
	m = typeText(t, m, "dev")
	if m = keys(t, m, kCtrlO); m.ui.compose == nil || m.ui.compose.kind != composeAnswer || m.ui.compose.askID != ask || string(m.ui.compose.area.text) != "dev" {
		t.Fatalf("ctrl+o on an ask row: compose %+v", m.ui.compose)
	}
	m = keys(t, m, kEsc) // the window closes, its draft kept as For you's
	// ! on an ask row: that ask's page
	m.selectCardKey("ask:" + ask)
	if m = keys(t, m, '!'); m.rd.top() == nil || m.rd.top().kind != ovAsk || m.rd.top().key != ask {
		t.Fatalf("! on the ask row: page %+v", m.rd.top())
	}
}

// §4.4, the directive: answering from Now records the same as from For you.
// The same ask answered in free text from the drawer's box and from For
// you's compose window leaves the same fields on the bus: its reply (human,
// typed, said, qid) and its audit line; ! on the row opens the ask whose
// digits answer through answer(n), as For you's do.
func TestNowAnswerRecordsAsForYou(t *testing.T) {
	b, r := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { bus.DeleteProject(ctx, r, p) })
	const person = "charlie"
	ask := func() string {
		id, _, err := b.Ask(ctx, bus.AskDef{From: "master", Title: "Which base?", Questions: []bus.AskQuestion{{
			ID: "q1", Header: "Base", Question: "Which base?", Options: []bus.AskOption{{Label: "dev"}, {Label: "main"}}}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	shell := func() Model {
		st := newShared(person, busmonSettings{})
		for tick := 1; tick <= 2; tick++ {
			pollOnce(ctx, b, st, tick*requestPoll+1)
		}
		m := newShell(shellConfig{project: p, self: person, w: b, ctx: ctx, st: st})
		m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 45})
		return step(t, m, pollMsg{snap: takeSnapshot(st, time.Now()), at: time.Now()})
	}
	reply := func(askID string) map[string]string {
		t.Helper()
		entries, err := r.XRange(ctx, bus.StreamKey(p, "cmd"), "-", "+").Result()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Values["ref"] == askID && e.Values["qid"] != nil {
				out := map[string]string{}
				for k, v := range e.Values {
					out[k] = fmt.Sprint(v)
				}
				return out
			}
		}
		t.Fatalf("no reply to %s", askID)
		return nil
	}
	audit := func(askID string) map[string]string {
		t.Helper()
		entries, err := r.XRange(ctx, bus.AuditKey(p), "-", "+").Result()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.Contains(fmt.Sprint(e.Values), "ask "+askID) {
				out := map[string]string{}
				for k, v := range e.Values {
					out[k] = fmt.Sprint(v)
				}
				return out
			}
		}
		t.Fatalf("no audit line for %s", askID)
		return nil
	}
	same := func(what string, a, b map[string]string, differ ...string) {
		t.Helper()
		if ka, kb := slices.Sorted(maps.Keys(a)), slices.Sorted(maps.Keys(b)); !slices.Equal(ka, kb) {
			t.Fatalf("%s: fields %v from Now, %v from For you", what, ka, kb)
		}
		for k := range a {
			if !slices.Contains(differ, k) && a[k] != b[k] {
				t.Errorf("%s: %s = %q from Now, %q from For you", what, k, a[k], b[k])
			}
		}
	}

	// from Now: the drawer's box
	viaNow := ask()
	m := keys(t, shell(), '1')
	m.selectCardKey("ask:" + viaNow)
	m = keys(t, m, kEnter, 'i')
	m = typeText(t, m, "the dev branch")
	m, cmd := pressCmd(t, m, kEnter)
	run(t, m, cmd)
	// from For you: !, o (Other), the compose window, Ctrl+S
	r.Del(ctx, bus.AsksKey(p)) // one open ask at a time: ! opens the oldest
	viaForYou := ask()
	m = keys(t, shell(), '!', 'o')
	m = typeText(t, m, "the dev branch")
	m, cmd = pressCmd(t, m, kCtrlS)
	run(t, m, cmd)

	a, f := reply(viaNow), reply(viaForYou)
	same("the reply", a, f, "ref", "command")
	for _, k := range []string{"human", "typed", "qid"} {
		if a[k] == "" {
			t.Errorf("the reply from Now has no %s: %v", k, a)
		}
	}
	same("the audit line", audit(viaNow), audit(viaForYou), "target", "ref", "at", "ts", "prev", "hash") // prev and hash chain the lines

	// ! on the row: the ask's page, where a digit answers through answer(n)
	r.Del(ctx, bus.AsksKey(p))
	viaDigit := ask()
	m = keys(t, shell(), '1')
	m.selectCardKey("ask:" + viaDigit)
	if m = keys(t, m, '!'); m.rd.top() == nil || m.rd.top().kind != ovAsk || m.rd.top().key != viaDigit {
		t.Fatalf("! on the row: page %+v", m.rd.top())
	}
	m, cmd = pressCmd(t, m, '1')
	run(t, m, cmd)
	if d := reply(viaDigit); d["human"] != a["human"] || d["typed"] != a["typed"] || d["qid"] != "q1" {
		t.Fatalf("the option's reply %v", d)
	}
}

// busmon-three-tabs §9: the Requests row's own and progress line live in
// Now's drawer: the sender's own idea in plain sight (status-summary §4.3),
// and under one accepted request its progress (progress-line §3); none for
// a blocked one.
func TestNowDrawerOwnAndProgress(t *testing.T) {
	pinLocal(t)
	m := reqShell(t, 140, 40, nil)
	solo := inHandReq("solo", "coder", 10*time.Minute)
	solo.Own = "flaky test"
	stuck := inHandReq("stuck", "coder", 10*time.Minute)
	stuck.State = "blocked"
	snap := m.snap
	snap.requests = append(append([]request{}, snap.requests...), solo, stuck, doneReq("old", "coder", time.Hour, 2*time.Hour))
	m.snap = snap
	m.refresh()
	drawer := func(task string) string {
		r, ok := m.nowRowByKey("task:" + task)
		if !ok {
			t.Fatalf("no Now row for %s", task)
		}
		var b strings.Builder
		for _, l := range m.nowDrawer(r, 140) {
			b.WriteString(l.text() + "\n")
		}
		return b.String()
	}
	if d := drawer("solo"); !strings.Contains(d, "own: flaky test") || !strings.Contains(d, "started") {
		t.Fatalf("solo's drawer lacks its own or its progress:\n%s", d)
	}
	if d := drawer("stuck"); strings.Contains(d, "started") || strings.Contains(d, "own:") {
		t.Fatalf("a blocked request's drawer:\n%s", d)
	}
}
