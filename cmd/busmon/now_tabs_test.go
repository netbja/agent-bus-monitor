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

// §3: 1, 2 and 3 pick Now, Plan and Activity at every tier; ← and → step
// the three and wrap; the narrow tier's 4 and 5 are For you and Agents; r
// and F2 open Now with the filter all.
func TestThreeTabsKeys(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{140, 40}, {100, 30}} {
		m := nowShell(t, size[0], size[1])
		for i, want := range []PanelID{PanelNow, PanelPlan, PanelActivity} {
			if m = keys(t, m, rune('1'+i)); m.ui.focus != want || m.layout.Active != want {
				t.Fatalf("%v: %d focused %v active %v, want %v", size, i+1, m.ui.focus, m.layout.Active, want)
			}
		}
		m = keys(t, m, '1')
		for _, want := range []PanelID{PanelPlan, PanelActivity, PanelNow} {
			if m = keys(t, m, kRight); m.ui.focus != want {
				t.Fatalf("%v: → focused %v, want %v", size, m.ui.focus, want)
			}
		}
		if m = keys(t, m, kLeft); m.ui.focus != PanelActivity {
			t.Fatalf("%v: ← from Now focused %v, want Activity (wrap)", size, m.ui.focus)
		}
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
	if !strings.Contains(m.grid().plain(), "1 Now") {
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
	m.lists.now.Select("task:spec-review")
	m = keys(t, m, kEnter)
	if m.ui.now.drawer != "task:spec-review" || m.rd.open() {
		t.Fatalf("enter: drawer %q page %v", m.ui.now.drawer, m.rd.top())
	}
	plain := m.grid().plain()
	for _, want := range []string{GlyphPrompt + " i reply coder " + GlyphNone + " enter the whole history"} {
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
	// enter twice: the drawer, then the page; esc back to the drawer
	if m = keys(t, m, kEnter, kEnter); m.rd.top() == nil || m.rd.top().kind != ovRequest {
		t.Fatalf("enter twice: page %+v", m.rd.top())
	}
	if m = keys(t, m, kEsc, kEsc); m.ui.now.drawer != "" || m.rd.open() {
		t.Fatalf("esc twice: drawer %q page %v", m.ui.now.drawer, m.rd.open())
	}
	// a heading: enter folds its section, again unfolds it
	m.lists.now.Select(nowSecKey + nowInProgress.String())
	if m = keys(t, m, kEnter); !m.ui.now.folded(nowInProgress) || strings.Contains(m.grid().plain(), "spec-review") {
		t.Fatalf("enter on In progress: folded %v", m.ui.now.folded(nowInProgress))
	}
	if m = keys(t, m, ' '); m.ui.now.folded(nowInProgress) {
		t.Fatal("space on the heading: still folded")
	}
	// Ctrl+O in the box on an ask row: the answer's compose window, the
	// typed text in it, never lost (reviewer-codex)
	ask := m.snap.asks[0].ID
	m.lists.now.Select("ask:" + ask)
	m = keys(t, m, kEnter, 'i')
	m = typeText(t, m, "dev")
	if m = keys(t, m, kCtrlO); m.ui.compose == nil || m.ui.compose.kind != composeAnswer || m.ui.compose.askID != ask || string(m.ui.compose.area.text) != "dev" {
		t.Fatalf("ctrl+o on an ask row: compose %+v", m.ui.compose)
	}
	m = keys(t, m, kEsc) // the window closes, its draft kept as For you's
	// ! on an ask row: that ask's page
	m.lists.now.Select("ask:" + ask)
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
	m.lists.now.Select("ask:" + viaNow)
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
	m.lists.now.Select("ask:" + viaDigit)
	if m = keys(t, m, '!'); m.rd.top() == nil || m.rd.top().kind != ovAsk || m.rd.top().key != viaDigit {
		t.Fatalf("! on the row: page %+v", m.rd.top())
	}
	m, cmd = pressCmd(t, m, '1')
	run(t, m, cmd)
	if d := reply(viaDigit); d["human"] != a["human"] || d["typed"] != a["typed"] || d["qid"] != "q1" {
		t.Fatalf("the option's reply %v", d)
	}
}

// §4.7: a poll that inserts three rows above the selection and moves the
// selected row from In progress to Needs attention keeps the same key
// selected on the same screen line.
func TestNowStableSelection(t *testing.T) {
	pinLocal(t)
	snap := nowSnap(shellNow)
	for i := range 14 {
		task := fmt.Sprintf("work-%02d", i)
		snap.board[task] = bus.BoardEntry{Owner: "coder", State: "accepted", Updated: shellNow.Add(-time.Minute).Unix(),
			Request: &bus.RequestInfo{ID: msID(shellNow.Add(-time.Duration(30+i) * time.Minute)), From: "master", Target: "coder",
				CreatedAt: shellNow.Add(-time.Duration(30+i) * time.Minute).UnixMilli(), AcceptedAt: shellNow.Add(-time.Minute).UnixMilli()}}
	}
	snap.requests = boardRequests(snap.board)
	m := step(t, fixtureShell(t, 140, 30), pollMsg{snap: snap, at: shellNow})
	m = keys(t, m, '1')
	l := &m.lists.now
	key := "" // an In progress row the viewport can hold two lines under its top
	for i, it := range l.items {
		if strings.HasPrefix(it.Key, "task:work-") && i-2 > 0 && i-2 <= len(l.items)-l.rows() {
			key = it.Key
			break
		}
	}
	if key == "" {
		t.Fatalf("no row to hold: %d items, %d rows", len(l.items), l.rows())
	}
	m.lists.now.Select(key)
	m = keys(t, m, kDown, kUp) // a key: the viewport settles on the selection
	l = &m.lists.now
	// The row two lines under the viewport's top: where it lands (Needs
	// attention, near the list's head) the viewport can follow it without
	// reaching the list's ends, which clamp it (§4.7).
	l.top = l.index(key) - 2
	m.refresh()
	line := l.index(key) - l.top
	if line != 2 || l.top == 0 {
		t.Fatalf("the fixture does not scroll: line %d top %d", line, l.top)
	}

	next := nowSnap(shellNow)
	maps.Copy(next.board, snap.board)
	for i := range 3 { // three new rows in Needs attention, above it
		task := fmt.Sprintf("late-%d", i)
		next.board[task] = bus.BoardEntry{Owner: "qa", State: "blocked", Updated: shellNow.Unix(),
			Request: &bus.RequestInfo{ID: msID(shellNow.Add(-time.Duration(i) * time.Minute)), From: "master", Target: "qa",
				CreatedAt: shellNow.Add(-time.Duration(i) * time.Minute).UnixMilli(), BlockedReason: "waits"}}
	}
	task := strings.TrimPrefix(key, "task:")
	moved := next.board[task]
	moved.State = "blocked" // In progress → Needs attention
	next.board[task] = moved
	next.requests = boardRequests(next.board)
	m = step(t, m, pollMsg{snap: next, at: shellNow})
	l = &m.lists.now
	if r, _ := m.nowRowByKey(key); r.Section != nowAttention {
		t.Fatalf("the row is in %v, want Needs attention", r.Section)
	}
	if l.Selected() != key || l.index(key)-l.top != line {
		t.Fatalf("selected %q on line %d, want %q on line %d (index %d top %d, %d items, %d rows)", l.Selected(), l.index(key)-l.top, key, line, l.index(key), l.top, len(l.items), l.rows())
	}
}

// §4.3, the directive: below 130 columns a tab hides its secondary
// columns, stage first, then the action keys (now-tab-readability: they
// replace note; the plain words stay, cut, and the state never is), before
// it cuts a subject; prio is a glyph. At 129 and at 130 a subject is cut
// only once both have gone.
func TestNowBelow130(t *testing.T) {
	long := strings.Repeat("a subject far longer than any column ", 4)
	for _, w := range []int{129, 130} {
		inside := w - 2 - listGutter
		for _, need := range []int{20, 60, len(long)} {
			c := nowColsFor(inside, w, nowWidths{subject: need, state: 12, phrase: 30, act: 14, prio: true})
			cut := c.subject < need
			if cut && (c.stage > 0 || c.act > 0) {
				t.Errorf("%d cols, a subject of %d: cut to %d with stage %d act %d left", w, need, c.subject, c.stage, c.act)
			}
			if c.act == 0 && c.stage > 0 {
				t.Errorf("%d cols: the action keys dropped before stage", w)
			}
			if c.state < 13 || c.phrase < nowPhraseMin-1 && !cut {
				t.Errorf("%d cols, a subject of %d: state %d phrase %d", w, need, c.state, c.phrase)
			}
		}
		if c := nowColsFor(inside, w, nowWidths{subject: 20, state: 12, phrase: 30, act: 14, prio: true}); c.stage == 0 || c.act == 0 {
			t.Errorf("%d cols, a short subject: stage %d act %d dropped though it fits", w, c.stage, c.act)
		}
	}
	// on screen: the prio header is a glyph below 130 columns, a word from it
	pinLocal(t)
	for w, want := range map[int]string{129: GlyphUp + GlyphDownArrow + " ", 130: "prio "} { // the screen's columns
		m := keys(t, nowShell(t, w, 40), '1')
		head := m.lists.now.header.text()
		if !strings.Contains(head, want) {
			t.Errorf("%d columns: header %q lacks %q", w, head, want)
		}
	}
	// a long subject: the row shows it cut, with neither stage nor note
	snap := nowSnap(shellNow)
	snap.board[long] = bus.BoardEntry{Owner: "coder", State: "accepted", Updated: shellNow.Unix(),
		Request: &bus.RequestInfo{ID: msID(shellNow.Add(-time.Hour)), From: "master", Target: "coder",
			CreatedAt: shellNow.Add(-time.Hour).UnixMilli(), AcceptedAt: shellNow.Add(-time.Minute).UnixMilli()}}
	snap.requests = boardRequests(snap.board)
	for _, w := range []int{129, 130} {
		m := keys(t, step(t, fixtureShell(t, w, 40), pollMsg{snap: snap, at: shellNow}), '1')
		head := m.lists.now.header.text()
		if strings.Contains(head, "stage") || strings.Contains(head, "next") {
			t.Errorf("%d: a cut subject, the header still has %q", w, head)
		}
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

// A filter opens every section (§4.6: r lands on every thread), and the
// heading's Enter still folds and unfolds one under it, as its word says; a
// new filter, or its end, starts the sections from their defaults again.
func TestNowFoldUnderAFilter(t *testing.T) {
	pinLocal(t)
	m := keys(t, nowShell(t, 160, 45), 'r')
	heading := nowSecKey + "Waiting"
	m.lists.now.Select(heading)
	if !m.selectedItem(PanelNow).Expanded {
		t.Fatalf("under f all, Waiting is folded: %v", rowKeys(m))
	}
	m = keys(t, m, kEnter)
	if m.lists.now.Selected() != heading || m.selectedItem(PanelNow).Expanded {
		t.Fatalf("enter did not fold Waiting under the filter")
	}
	m = keys(t, m, kEnter)
	if !m.selectedItem(PanelNow).Expanded {
		t.Fatalf("enter did not unfold it again")
	}
	m = keys(t, m, kEnter, kEsc) // folded, then the filter ends: Waiting folded by default
	if m.ui.now.filter != "" || len(m.ui.now.toggled) != 0 {
		t.Fatalf("esc kept filter %q, toggles %v", m.ui.now.filter, m.ui.now.toggled)
	}
	m = keys(t, m, 'r')
	if m.lists.now.Select(heading); !m.selectedItem(PanelNow).Expanded {
		t.Fatal("a new filter kept the fold made under the last one")
	}
}
