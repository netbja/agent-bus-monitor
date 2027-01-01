package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

var kCtrlN = tea.Key{Code: 'n', Mod: tea.ModCtrl} // kCtrlS and kCtrlO: tea_compose_test.go

// composeMode brings the fixture shell's compose window to a state of
// status-summary §4: a question, a note, a question with a chip, a text at
// its limit.
func composeMode(t testing.TB, m Model, state string) Model {
	t.Helper()
	m = typeText(t, keys(t, m, 'I'), "@mas")
	m = keys(t, m, kEnter)
	switch state {
	case "question", "chip":
		m = keys(t, m, kCtrlN)
		if state == "chip" {
			m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "[PR #841]"})
		}
		return typeText(t, m, "is anything left before I merge it?")
	case "note":
		return typeText(t, keys(t, m, kCtrlN, kCtrlN), "back at three")
	case "limit": // 3 120 lines, 59 004 runes: past 90 % of 65 536
		line := strings.Repeat("x", 59004/3120-1)
		body := strings.Repeat(line+"\n", 3119) + strings.Repeat("x", 59004-3119*(len(line)+1))
		m.ui.compose.area.set(body)
		m.layoutCompose()
		return m
	}
	t.Fatalf("state %q", state)
	return m
}

// The compose window's goldens at 80x24 and 140x40 (status-summary §4.5):
// each mode, a chip, and the counter at its limit.
func TestComposeModeGoldens(t *testing.T) {
	pinLocal(t)
	for _, state := range []string{"question", "note", "chip", "limit"} {
		for _, size := range [][2]int{{80, 24}, {140, 40}} {
			t.Run(fmt.Sprintf("%s-%dx%d", state, size[0], size[1]), func(t *testing.T) {
				withPalette(t, "dark", false, 1<<24)
				m := composeMode(t, fixtureShell(t, size[0], size[1]), state)
				m.paint = newPainter(th)
				base := fmt.Sprintf("compose-%s-%dx%d-dark", state, size[0], size[1])
				checkGolden(t, base+".txt", m.grid().plain()+"\n")
				checkGolden(t, base+".ansi", m.View().Content+"\n")
			})
		}
	}
}

// Ctrl+N cycles directive, question, note; the mode resets when the window
// closes; an answer has none.
func TestComposeModeCycles(t *testing.T) {
	m := typeText(t, keys(t, fixtureShell(t, 100, 30), 'I'), "@mas")
	m = keys(t, m, kEnter)
	var got []string
	for range 4 {
		got = append(got, modeWord(m.ui.compose.mode))
		m = keys(t, m, kCtrlN)
	}
	if !slices.Equal(got, []string{"directive", "question", "note", "directive"}) {
		t.Fatalf("%v", got)
	}
	m = keys(t, toPage(t, keys(t, m, kCtrlN)), 'I')
	if m.ui.compose == nil || m.ui.compose.mode != "" {
		t.Fatalf("reopened: %+v", m.ui.compose)
	}
	m.ui.compose.kind = composeAnswer // an answer, an idea, a memory: no mode
	if m = keys(t, m, kCtrlN); m.ui.compose.mode != "" {
		t.Fatalf("an answer took a mode: %q", m.ui.compose.mode)
	}
}

// The chip leads the first line, its id kept apart from the text; backspace
// at the text's start removes it and nothing else; elsewhere it deletes as
// ever.
func TestComposeChipBackspace(t *testing.T) {
	m := typeText(t, keys(t, fixtureShell(t, 100, 30), 'I'), "@mas")
	m = keys(t, m, kEnter)
	m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "[PR #841]"})
	if m.ui.compose.area.lead != Width("[PR #841]")+1 {
		t.Fatalf("the chip's lead: %d", m.ui.compose.area.lead)
	}
	m = typeText(t, m, "ok?")
	if got := m.ui.compose.area.value(); got != "ok?" {
		t.Fatalf("the chip is in the text: %q", got)
	}
	m = keys(t, m, kBackspce)
	if m.ui.compose.chip == nil || m.ui.compose.area.value() != "ok" {
		t.Fatalf("a backspace inside the text: %q %v", m.ui.compose.area.value(), m.ui.compose.chip)
	}
	m = keys(t, m, tea.Key{Code: tea.KeyHome}, kBackspce)
	if m.ui.compose.chip != nil || m.ui.compose.area.value() != "ok" {
		t.Fatalf("backspace at the start: %q %v", m.ui.compose.area.value(), m.ui.compose.chip)
	}
	if m.ui.compose.area.lead != 0 {
		t.Fatalf("the lead stayed: %d", m.ui.compose.area.lead)
	}
}

// The chip's lead moves the first row's columns: the cursor's column counts
// it, a click and an up from the second row land in the text, and the row
// wraps that much earlier.
func TestComposeChipLead(t *testing.T) {
	ta := newField("abcdefgh", 100)
	ta.setLead(4)
	rs := ta.prepare(6)
	if len(rs) != 2 || rs[0] != (row{0, 2}) || rs[1] != (row{2, 8}) { // "ab" after the chip's 4 cells, then the rest
		t.Fatalf("rows %v", rs)
	}
	ta.cur = 1
	if _, col := ta.cursorAt(rs); col != 5 {
		t.Fatalf("cursor column %d", col)
	}
	if got := ta.colIn(rs[0], 2); got != 0 {
		t.Fatalf("a click on the chip: %d", got)
	}
	if got := ta.colIn(rs[0], 5); got != 1 {
		t.Fatalf("a click after it: %d", got)
	}
	ta.cur = 3 // row 1, column 1
	ta.vertical(rs, -1)
	if ta.cur != 0 {
		t.Fatalf("up into the chip's row: %d", ta.cur)
	}
}

// A question sends intent=question and typed (TypedCmdIntent); a note goes
// to master by default with intent=note; the chip's id is the context, its
// label never in the text; a plain directive is TypedCmd as ever.
func TestComposeSendsTheMode(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(testing.TB, Model) Model
		want string
	}{
		{"question with a chip", func(t testing.TB, m Model) Model {
			m = typeText(t, keys(t, m, 'I'), "@coder")
			m = keys(t, m, kEnter, kCtrlN)
			m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "[PR #841]"})
			return typeText(t, m, "done?")
		}, "cmd coder done? intent=question context=pr:841"},
		{"note to master by default", func(t testing.TB, m Model) Model {
			m = keys(t, m, 'I', kEsc, kCtrlN, kCtrlN)
			return typeText(t, m, "back at three")
		}, "cmd master back at three intent=note context="},
		{"directive with a chip", func(t testing.TB, m Model) Model {
			m = typeText(t, keys(t, m, 'I'), "@coder")
			m = keys(t, m, kEnter)
			m.ui.compose.setChip(&contextChip{ctx: "board:parser", label: "[board: parser]"})
			return typeText(t, m, "go")
		}, "cmd coder go intent= context=board:parser"},
		{"plain directive", func(t testing.TB, m Model) Model {
			m = typeText(t, keys(t, m, 'I'), "@coder")
			return typeText(t, keys(t, m, kEnter), "go")
		}, "cmd coder go"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := &fakeWriter{}
			m := fixtureShell(t, 100, 30)
			m.cfg.w = w
			m = c.do(t, m)
			m = sendCompose(t, m)
			if !slices.Contains(w.sent, c.want) {
				t.Fatalf("sent %q, want %q (flash %q)", w.sent, c.want, m.ui.flash)
			}
		})
	}
}

// A chip on a broadcast is refused, never dropped: a notify carries no
// context.
func TestComposeChipBroadcastRefused(t *testing.T) {
	w := &fakeWriter{}
	m := fixtureShell(t, 100, 30)
	m.cfg.w = w
	m = keys(t, m, 'I', kEsc)
	m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "[PR #841]"})
	m = sendCompose(t, typeText(t, m, "hello"))
	if len(w.sent) != 0 || !strings.Contains(m.ui.flash, "a broadcast carries no mode or context") {
		t.Fatalf("sent %q flash %q", w.sent, m.ui.flash)
	}
}

// The chip is the row under the window: its kind and id, ValidContext;
// a row that names nothing gives none.
func TestChipOf(t *testing.T) {
	for _, c := range []struct {
		p        PanelID
		key, ctx string
		label    string
		ok       bool
	}{
		{PanelActivity, "merge:pr:841", "pr:841", "[PR #841]", true},
		{PanelNow, "task:concierge-amend", "task:concierge-amend", "[task: concierge-amend]", true},
		{PanelNow, "ask:1795808071208-0:q1", "ask:1795808071208-0", "[ask 1795808071208-0]", true},
		{PanelNow, "req:parser", "board:parser", "[board: parser]", true},
		{PanelPlan, "plan:t-3", "plan:t-3", "[plan t-3]", true},
		{PanelNow, "thr:1-0", "thread:1-0", "[thread 1-0]", true},
		{PanelActivity, "gate:foureyes:dn6", "challenge:dn6", "[challenge dn6]", true},
		{PanelAgents, "coder", "agent:coder", "[agent coder]", true},
		{PanelActivity, "health:disk", "", "", false},
		{PanelNow, "", "", "", false},
		{PanelNow, "task:Not A Task", "", "", false},
	} {
		got, ok := chipOf(c.p, c.key)
		if ok != c.ok || ok && (got.ctx != c.ctx || got.label != c.label) {
			t.Errorf("%v %q: %+v %v", c.p, c.key, got, ok)
		}
	}
}

// §4.1: Ctrl+O is free in the compose window but for the chip (on the
// input line it opens the window); Ctrl+N is bound there to the mode only;
// Ctrl+T keeps its answer; compose.context_key moves the chip.
func TestComposeKeysForContextAndMode(t *testing.T) {
	t.Cleanup(func() { setContextKey("ctrl+o") })
	count := func(code KeyCode) []Action {
		var out []Action
		for _, b := range composeBindings {
			if b.match != nil && b.match(Key{Code: code}) {
				out = append(out, b.Act)
			}
		}
		return out
	}
	if got := count(keyCtrlO); !slices.Equal(got, []Action{ActComposeContext}) {
		t.Fatalf("Ctrl+O: %v", got)
	}
	if got := count(keyCtrlN); !slices.Equal(got, []Action{ActComposeMode}) {
		t.Fatalf("Ctrl+N: %v", got)
	}
	if got := count(keyCtrlT); !slices.Equal(got, []Action{ActComposeAsk}) {
		t.Fatalf("Ctrl+T: %v", got)
	}
	setContextKey("ctrl+k")
	if got := count(keyCtrlO); len(got) != 0 {
		t.Fatalf("Ctrl+O after ctrl+k: %v", got)
	}
	if got := count(keyCtrlK); !slices.Equal(got, []Action{ActComposeContext}) {
		t.Fatalf("Ctrl+K: %v", got)
	}
	for _, b := range composeBindings {
		if b.Act == ActComposeContext && b.Keys != "Ctrl+K" {
			t.Fatalf("the help shows %q", b.Keys)
		}
	}
	setContextKey("ctrl+q") // not one of contextKeys: Ctrl+O
	if contextKey != keyCtrlO {
		t.Fatalf("an unknown key: %v", contextKey)
	}
}

// 0x0F reaches busmon as Ctrl+O through the raw-mode input path (§4.1):
// in the compose window it attaches the selected row.
func TestCtrlOByteReachesCompose(t *testing.T) {
	ks := decoded(t, "\x0f")
	if len(ks) != 1 || keyOfTea(ks[0]).Code != keyCtrlO {
		t.Fatalf("0x0F decoded as %+v", ks)
	}
	if k := decoded(t, "\x0e"); len(k) != 1 || keyOfTea(k[0]).Code != keyCtrlN {
		t.Fatalf("0x0E decoded as %+v", k)
	}
}

// The counter (§4.4): lines; the runes against the limit only from 90 %.
func TestComposeCounter(t *testing.T) {
	for _, c := range []struct {
		text  string
		limit int
		want  string
		warn  bool
	}{
		{"", 65536, "0 lines", false},
		{"one", 65536, "1 line", false},
		{"a\nb\nc", 65536, "3 lines", false},
		{strings.Repeat("x", 58983), 65536, "1 line " + GlyphNone + " 58 983 / 65 536", true}, // 90 % of 65 536 is 58 982.4
		{strings.Repeat("x", 58982), 65536, "1 line", false},
		{strings.Repeat("a\n", 1200), 2000, "1 201 lines " + GlyphNone + " 2 400 / 2 000", true},
		{"xxxxxxxxx", 10, "1 line " + GlyphNone + " 9 / 10", true}, // exactly 90 %
		{"xxxxxxxx", 10, "1 line", false},
	} {
		got, warn := composeCounter(c.text, c.limit)
		if got != c.want || warn != c.warn {
			t.Errorf("%d runes: %q %v, want %q %v", len(c.text), got, warn, c.want, c.warn)
		}
	}
	if got := groupDigits(1234567); got != "1 234 567" {
		t.Fatalf("%q", got)
	}
}

// sendCompose presses Ctrl+S in the window and runs the send it starts;
// the fixture's pause is lifted first, so its gate holds nothing, and a
// second Ctrl+S passes the open-question hint (master has one).
func sendCompose(t testing.TB, m Model) Model {
	t.Helper()
	m.snap.pause = nil
	m, cmd := pressCmd(t, m, kCtrlS)
	m = run(t, m, cmd)
	if m.ui.compose != nil && strings.Contains(m.ui.flash, "has an open question") {
		m, cmd = pressCmd(t, m, kCtrlS)
		m = run(t, m, cmd)
	}
	return m
}

var _ = bus.IntentNote

// A chip alone is a draft (reviewer-codex): the window open or closed, the
// project switch's guard sees it, and a draft kept after it never
// overwrites it.
func TestComposeChipOnlyDraft(t *testing.T) {
	m := typeText(t, keys(t, fixtureShell(t, 100, 30), 'I'), "@coder")
	m = keys(t, m, kEnter)
	if m.composeHasDraft() || m.switchDraft() {
		t.Fatal("an empty window counted a draft")
	}
	m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "[PR #841]"})
	if !m.composeHasDraft() || !m.switchDraft() {
		t.Fatal("open: a chip alone is no draft")
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != nil || m.draftOf("coder").chip == nil || !m.composeHasDraft() || !m.switchDraft() {
		t.Fatalf("closed: %+v", m.ui.drafts)
	}
	m.keepMessageDraft(composeDraft{to: "@coder", body: "later"})
	if m.draftOf("coder").chip == nil || len(m.ui.heldDrafts) != 1 {
		t.Fatalf("the chip-only draft was overwritten: %+v %+v", m.ui.drafts, m.ui.heldDrafts)
	}
	m = keys(t, m, 'I')
	if c := m.ui.compose; c == nil || c.chip == nil || c.chip.ctx != "pr:841" || c.area.lead == 0 {
		t.Fatalf("reopened: %+v", c)
	}
	if !(composeDraft{}).empty() || (composeDraft{body: " x "}).empty() || (composeDraft{chip: &contextChip{}}).empty() {
		t.Fatal("empty()")
	}
}

// A chip-only window closed with drafts held keeps its own draft: no held
// one is brought forward over it; an orphaned answer made a message keeps
// a chip-only draft to that agent as the earlier one.
func TestComposeChipOnlyDraftKept(t *testing.T) {
	m := keys(t, fixtureShell(t, 100, 30), 'I', kEsc)
	m.ui.heldDrafts = []composeDraft{{body: "held"}}
	m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "[PR #841]"})
	m = keys(t, m, kEsc)
	if m.draftOf("").chip == nil || len(m.ui.heldDrafts) != 1 {
		t.Fatalf("closed: %+v held %+v", m.ui.drafts, m.ui.heldDrafts)
	}
	m.ui.heldDrafts = nil
	keepDraft(&m, composeDraft{to: "@coder", chip: &contextChip{ctx: "pr:841", label: "[PR #841]"}})
	m.answerToMessage(&composeState{kind: composeAnswer, agent: "coder", area: newField("my answer", answerMaxRunes)})
	if len(m.ui.heldDrafts) != 1 || m.ui.heldDrafts[0].chip == nil || m.ui.compose.area.value() != "my answer" {
		t.Fatalf("answer to message: held %+v", m.ui.heldDrafts)
	}
}
