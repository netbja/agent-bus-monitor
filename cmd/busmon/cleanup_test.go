package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/plan"
)

// cleanupFixture is a snapshot whose board holds n requests blocked for 3
// days, and asks open.
func cleanupFixture(t *testing.T, n int, asks ...bus.Ask) snapshot {
	t.Helper()
	st := bnShared(t)
	for i := range n {
		at := shellNow.Add(-72 * time.Hour)
		st.board[fmt.Sprintf("old-%02d", i)] = bus.BoardEntry{Owner: "coder", State: "blocked", Updated: at.Unix(), Request: &bus.RequestInfo{
			ID: msID(at), From: "master", Target: "coder", CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli(), BlockedReason: "x"}}
	}
	st.requests = boardRequests(st.board)
	s := takeSnapshot(st, shellNow)
	s.asks = asks
	return s
}

// cleanupAskOf is master's cleanup ask of n rows.
func cleanupAskOf(id string, n int) bus.Ask {
	a := bus.Ask{ID: id, From: "master", Title: "cleanup", State: "open", CreatedAt: shellNow.Add(-time.Minute).UnixMilli()}
	for i := range n {
		a.Questions = append(a.Questions, bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: fmt.Sprintf("cleanup-r%d", i), Header: fmt.Sprintf("row-%d", i),
			Question: fmt.Sprintf("task %d · Blocked since 3 d · no gate open · close it", i), Options: []bus.AskOption{{Label: "apply", Recommended: true}, {Label: "keep"}}}})
	}
	return a
}

// cleanupShell is the shell at w×h over s, its clock held; past moves it.
func cleanupShell(t *testing.T, w, h int, fw *fakeWriter, s snapshot) (Model, func(time.Duration)) {
	t.Helper()
	old, at := inputClock, time.Unix(1_700_000_000, 0)
	inputClock = func() time.Time { return at }
	t.Cleanup(func() { inputClock = old })
	m := chatShell(t, w, h, fw, t.TempDir())
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	return m, func(d time.Duration) { at = at.Add(d) }
}

// openCleanupIn runs /cleanup as the palette does, past the just-drawn guard.
func openCleanupIn(t *testing.T, m Model, past func(time.Duration)) Model {
	t.Helper()
	m = keys(t, m, '/')
	for _, r := range "cleanup" {
		m = keys(t, m, r)
	}
	m = keys(t, m, kEnter)
	if m.ui.cleanup == nil || !strings.Contains(screen(m), "Cleanup") {
		t.Fatalf("/cleanup opened nothing:\n%s", screen(m))
	}
	past(cardArm)
	return m
}

// Each rule of what qualifies, at its limit, and each row once.
func TestCleanupItemsQualify(t *testing.T) {
	now := shellNow
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	req := func(at time.Time) *request { return &request{Task: "a", Tracked: true, State: "blocked", Updated: at} }
	planOf := func(st plan.State, at time.Time) nowInput {
		in := nowInput{}
		in.now = now
		in.plan = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "p1", Board: "b1"}, State: st}}}
		in.plan.in.Board = map[string]bus.BoardEntry{}
		if !at.IsZero() {
			in.plan.in.Board["b1"] = bus.BoardEntry{Request: &bus.RequestInfo{CreatedAt: at.UnixMilli()}}
		}
		return in
	}
	board := nowInput{}
	board.now = now
	for _, c := range []struct {
		name string
		row  nowRow
		in   nowInput
		want string
	}{
		{"blocked 49 h", nowRow{planIdx: -1, request: req(ago(49)), Records: []nowRecord{{Kind: "request", Word: "blocked", At: ago(1)}}}, board, cleanupBlocked},
		{"blocked 48 h", nowRow{planIdx: -1, request: req(ago(48)), Records: []nowRecord{{Kind: "request", Word: "blocked", At: ago(900)}}}, board, ""},
		{"blocked, no time", nowRow{planIdx: -1, request: req(time.Unix(0, 0)), Records: []nowRecord{{Kind: "request", Word: "blocked"}}}, board, ""},
		{"untracked, blocked", nowRow{planIdx: -1, Records: []nowRecord{{Kind: "board", Word: "blocked", At: ago(49)}}}, board, cleanupBlocked},
		{"accepted long ago", nowRow{planIdx: -1, request: req(ago(900)), Records: []nowRecord{{Kind: "request", Word: "accepted", At: ago(900)}}}, board, ""},
		{"no gate open", nowRow{planIdx: -1, Records: []nowRecord{{Kind: "request", Word: nowUnclosed, At: ago(1)}}}, board, cleanupNoGate},
		{"plan, 8 days", nowRow{planIdx: 0}, planOf(plan.InProgress, ago(8*24)), cleanupStill},
		{"plan, 7 days", nowRow{planIdx: 0}, planOf(plan.InProgress, ago(7*24)), ""},
		{"plan, done", nowRow{planIdx: 0}, planOf(plan.Done, ago(8*24)), ""},
		{"plan, no event", nowRow{planIdx: 0}, planOf(plan.Upcoming, time.Time{}), ""},
		{"blocked and still", nowRow{planIdx: 0, request: req(ago(900)), Records: []nowRecord{{Kind: "request", Word: "blocked"}}}, planOf(plan.Blocked, ago(900)), cleanupBlocked},
	} {
		got := cleanupItems([]nowRow{c.row}, c.in)
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s qualifies: %+v", c.name, got)
		case c.want != "" && (len(got) != 1 || got[0].Why != c.want):
			t.Errorf("%s: %+v, want %q once", c.name, got, c.want)
		}
	}
}

// A plan task still in review whose request is done and merged qualifies at
// once (dev-review §A.3); with no merge on record, its request open or its
// state another, it does not.
func TestCleanupMergedStillInReview(t *testing.T) {
	merged := shellNow.Add(-48 * time.Hour)
	at := merged.UnixMilli()
	old := shellNow.Add(-9 * 24 * time.Hour)
	head := strings.Repeat("a", 40)
	for _, c := range []struct {
		name  string
		st    plan.State
		board string
		req   bus.RequestInfo
		want  string
	}{
		{"merged", plan.InReview, "done", bus.RequestInfo{CreatedAt: at, Merged: &bus.Merged{Head: head, At: at}}, cleanupMerged},
		{"merged 9 days ago, no movement since", plan.InReview, "done", bus.RequestInfo{CreatedAt: old.UnixMilli(), Merged: &bus.Merged{Head: head, At: old.UnixMilli()}}, cleanupMerged},
		{"closed on its merge", plan.InReview, "done", bus.RequestInfo{CreatedAt: at, RespondedAt: at, ClosedOnMerge: &bus.MergeClose{Head: head}}, cleanupMerged},
		{"no merge on record", plan.InReview, "done", bus.RequestInfo{CreatedAt: at, RespondedAt: at}, ""},
		{"its request open", plan.InReview, "accepted", bus.RequestInfo{CreatedAt: at, Merged: &bus.Merged{Head: head, At: at}}, ""},
		{"done in the plan", plan.Done, "done", bus.RequestInfo{CreatedAt: at, Merged: &bus.Merged{Head: head, At: at}}, ""},
		{"blocked in the plan", plan.Blocked, "done", bus.RequestInfo{CreatedAt: at, Merged: &bus.Merged{Head: head, At: at}}, ""},
	} {
		s := cleanupFixture(t, 0)
		s.planState = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "p1", Board: "b1"}, State: c.st}}}
		s.planState.in.Board = map[string]bus.BoardEntry{"b1": {Owner: "coder", State: c.board, Request: &c.req}}
		m, _ := cleanupShell(t, 150, 45, &fakeWriter{}, s)
		got, since := m.nowM.Cleanup, merged
		if c.req.CreatedAt != at {
			since = old
		}
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s qualifies: %+v", c.name, got)
		case c.want != "" && (len(got) != 1 || got[0].Why != c.want || got[0].Name != "p1" || !got[0].Since.Equal(since)):
			t.Errorf("%s: %+v, want p1 once, since its merge", c.name, got)
		case c.want != "" && !strings.Contains(cleanupCount(got), "1 merged but still in review in the plan"):
			t.Errorf("%s: %q", c.name, cleanupCount(got))
		}
	}
}

// 10 items, no "Cleanup proposed"; 11, one, on the Board, in the chat and in
// the count; master's cleanup ask open, that ask alone (§7.7).
func TestCleanupProposed(t *testing.T) {
	mixed := cleanupAskOf("a3", 2)
	mixed.Questions[1].ID = "q2"
	other := cleanupAskOf("a4", 2)
	other.From = "coder"
	for _, c := range []struct {
		name  string
		n     int
		asks  []bus.Ask
		items []string
	}{
		{"10", 10, nil, nil},
		{"11", 11, nil, []string{"cleanup"}},
		{"11 and the ask", 11, []bus.Ask{cleanupAskOf("a1", 3)}, []string{"ask"}},
		{"11 and another ask of master's", 11, []bus.Ask{mixed}, []string{"ask", "cleanup"}},
		{"11 and an agent's", 11, []bus.Ask{other}, []string{"ask", "cleanup"}},
	} {
		m, _ := cleanupShell(t, 150, 45, &fakeWriter{}, cleanupFixture(t, c.n, c.asks...))
		var got []string
		for _, card := range m.inboxOpen() {
			got = append(got, card.kind)
			if card.kind == "cleanup" && card.say != "11 items qualify" {
				t.Errorf("%s: says %q", c.name, card.say)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, c.items) || m.board.forYouCount() != len(c.items) || len(m.board.Unplaced) != 0 {
			t.Errorf("%s: items %q, the count %d, unplaced %q, want %q", c.name, got, m.board.forYouCount(), m.board.Unplaced, c.items)
		}
	}
}

// Both items open the overlay, by Open in the chat T opens at the item, and in
// the chat, which comes back after; none of it sends anything.
func TestCleanupItemsOpenTheOverlay(t *testing.T) {
	for _, c := range []struct {
		key, item, want string
		asks            []bus.Ask
	}{
		{nowCleanupKey, "cleanup:" + nowCleanupKey, "11 items qualify", nil},
		{"ask:a1", "ask:a1", "row-0", []bus.Ask{cleanupAskOf("a1", 3)}},
	} {
		for name, open := range map[string]func(Model) Model{
			"T, open": func(m Model) Model {
				for range len(m.inboxOpen()) { // its entry has no card: the chat at it
					m = keys(t, closeChat(t, m), '1', 'T')
					if cp := m.ui.compose; cp != nil && cp.chat != nil && shownItem(m) == c.item {
						return pressFirst(t, m)
					}
				}
				t.Fatalf("T never went to %s: %+v", c.item, m.inboxOpen())
				return m
			},
			"open": func(m Model) Model { return pressFirst(t, inboxFocusOn(t, openChat(t, m, "master"), c.item)) },
		} {
			fw := &fakeWriter{}
			m, _ := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 11, c.asks...))
			m = open(m)
			if m.ui.cleanup == nil || !strings.Contains(screen(m), c.want) || len(m.rd.pages) != 0 {
				t.Fatalf("%s on %s: no overlay:\n%s", name, c.key, screen(m))
			}
			m = keys(t, m, kDown, kUp, kEsc)
			if m.ui.cleanup != nil || len(sentOf(fw)) != 0 {
				t.Fatalf("%s on %s: after Esc %+v, sent %q", name, c.key, m.ui.cleanup, sentOf(fw))
			}
			if name == "ctrl+r" && (m.ui.compose == nil || m.ui.compose.chat == nil) {
				t.Fatalf("the chat did not come back")
			}
		}
	}
}

// Enter with no table sends one directive to master, whatever else waits
// there; with a table it sends nothing. The next time it says when.
func TestCleanupAsksMasterOnce(t *testing.T) {
	other := cleanupAskOf("a9", 1)
	other.Questions[0].ID = "date"
	fw := &fakeWriter{}
	s := cleanupFixture(t, 12, other)
	s.agents["master"].openAsk = 1
	m, past := cleanupShell(t, 150, 45, fw, s)
	m = openCleanupIn(t, m, past)
	m.openCleanup()
	for range 3 { // the Enter that opened it, held
		if m = decidePress(t, m, kEnter); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "press again") {
			t.Fatalf("Enter at once: sent %q, says %q", sentOf(fw), m.ui.flash)
		}
		past(cardArm - time.Millisecond)
	}
	past(cardArm)
	m = decidePress(t, m, kEnter)
	sent := sentOf(fw)
	if len(sent) != 1 || !strings.Contains(sent[0], "master") || !strings.Contains(sent[0], cleanupDirective+"12 items qualify: 12 blocked over 48 h") {
		t.Fatalf("sent %q, want one directive to master with the count", sent)
	}
	if m.ui.cleanup != nil || m.ui.flashErr {
		t.Fatalf("after the send: %+v, %q", m.ui.cleanup, m.ui.flash)
	}
	s.cmdHistory = append(s.cmdHistory, bus.Event{ID: msID(shellNow.Add(-5 * time.Minute)), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "master", Message: cleanupDirective + "x"})
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	if m = openCleanupIn(t, m, past); !strings.Contains(screen(m), "You asked master 5m") {
		t.Fatalf("no word of the last one:\n%s", screen(m))
	}
	m = step(t, m, pollMsg{snap: cleanupFixture(t, 12, cleanupAskOf("a1", 2)), at: shellNow}) // its ask comes under the open overlay
	if m = decidePress(t, m, kEnter); len(sentOf(fw)) != 1 || !strings.Contains(screen(m), "row-1") {
		t.Fatalf("Enter on the table: sent %q\n%s", sentOf(fw), screen(m))
	}
}

// y, n and e answer the selected row alone, and the next open one is
// selected; the last answer closes the table.
func TestCleanupAnswersRowByRow(t *testing.T) {
	fw := &fakeWriter{left: 1}
	m, past := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 0, cleanupAskOf("a1", 3)))
	m = openCleanupIn(t, m, past)
	m = decidePress(t, m, 'y')
	for range 4 { // y held: the next row is not read yet
		past(cardArm - time.Millisecond)
		if m = decidePress(t, m, 'y'); len(sentOf(fw)) != 1 || !strings.Contains(m.ui.flash, "press again") {
			t.Fatalf("y held: sent %q, says %q", sentOf(fw), m.ui.flash)
		}
	}
	past(cardArm)
	m = decidePress(t, m, 'n')
	m = keys(t, m, 'e')
	if c := m.ui.compose; c == nil || c.kind != composeAnswer || c.qid != "cleanup-r2" || strings.Contains(screen(m), "row-0") {
		t.Fatalf("e: no answer window on the third row:\n%s", screen(m))
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != nil || !m.cleanupOn() || !strings.Contains(screen(m), "row-2") {
		t.Fatalf("Esc in the answer window: the table is not back:\n%s", screen(m))
	}
	m = typeText(t, keys(t, m, 'e'), "move it to Ideas")
	m = decidePress(t, m, kCtrlS)
	want := []string{"answer a1 cleanup-r0 apply", "answer a1 cleanup-r1 keep", "answer a1 cleanup-r2 move it to Ideas"}
	if got := sentOf(fw); !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
	if m.ui.cleanup != nil || m.ui.compose != nil {
		t.Fatalf("every row answered: the table is still open:\n%s", screen(m))
	}
}

// A names the rows it answers and sends nothing before the yes; the rows not
// drawn yet, and those answered since, are left out.
func TestCleanupAllSeen(t *testing.T) {
	ask := cleanupAskOf("a1", 6)
	fw := &fakeWriter{left: 1}
	m, past := cleanupShell(t, 80, 24, fw, cleanupFixture(t, 0, ask))
	m = step(t, m, tea.WindowSizeMsg{Width: 80, Height: 16})
	for i := range ask.Questions { // three lines a row: they do not all fit
		ask.Questions[i].Context = "one line of context"
	}
	m = step(t, m, pollMsg{snap: cleanupFixture(t, 0, ask), at: shellNow})
	m = openCleanupIn(t, m, past)
	drawn := func() (n int) {
		for i := range 6 {
			if strings.Contains(screen(m), fmt.Sprintf("row-%d", i)) {
				n++
			}
		}
		return n
	}
	seen := drawn()
	if seen == 0 || seen == 6 {
		t.Fatalf("fixture: %d rows drawn:\n%s", seen, screen(m))
	}
	m = decidePress(t, m, 'A')
	if len(sentOf(fw)) != 0 || m.ui.dialog == nil || len(m.ui.dialog.Body) != seen+1 || !strings.Contains(m.ui.dialog.Body[seen], fmt.Sprintf("%d row", 6-seen)) {
		t.Fatalf("A: sent %q, dialog %+v", sentOf(fw), m.ui.dialog)
	}
	if m = decidePress(t, m, 'n'); len(sentOf(fw)) != 0 || m.ui.cleanup == nil {
		t.Fatalf("no: sent %q", sentOf(fw))
	}
	m = decidePress(t, m, 'A')
	ask.Questions[0].Answer = &bus.AskAnswer{Choice: "keep", By: "charlie"} // answered elsewhere, the question open
	m = step(t, m, pollMsg{snap: cleanupFixture(t, 0, ask), at: shellNow})
	m = decidePress(t, m, kEnter)
	got := sentOf(fw)
	slices.Sort(got)
	var want []string
	for i := 1; i < seen; i++ {
		want = append(want, fmt.Sprintf("answer a1 cleanup-r%d apply", i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("yes: sent %q, want %q", got, want)
	}
	for range 5 { // scrolled to the end: the others are seen now
		m = keys(t, m, kDown)
	}
	if m = decidePress(t, decidePress(t, m, 'A'), kEnter); len(sentOf(fw)) != 5 || m.ui.cleanup != nil {
		t.Fatalf("A on the rest: sent %q\n%s", sentOf(fw), screen(m))
	}
	// read, then scrolled away: A still names it
	fw = &fakeWriter{left: 1}
	ask = cleanupAskOf("a2", 6)
	for i := range ask.Questions {
		ask.Questions[i].Context = "one line of context"
	}
	m, past = cleanupShell(t, 80, 16, fw, cleanupFixture(t, 0, ask))
	m = openCleanupIn(t, m, past)
	for range 5 {
		m = keys(t, m, kDown)
	}
	if strings.Contains(screen(m), "row-0") {
		t.Fatalf("fixture: the first row is still drawn:\n%s", screen(m))
	}
	if m = decidePress(t, m, 'A'); m.ui.dialog == nil || len(m.ui.dialog.Body) != 6 || !strings.Contains(m.ui.dialog.Body[0], "row-0") {
		t.Fatalf("A at the end: dialog %+v", m.ui.dialog)
	}
}

// What a key must not answer: a row that has just come, one cut by the
// screen, one with no such option, one answered; an ask gone or replaced
// under the question; a view-only busmon.
func TestCleanupSendsNothingItShouldNot(t *testing.T) {
	ask := cleanupAskOf("a1", 2)
	noApply := cleanupAskOf("a1", 2)
	noApply.Questions[0].Options = []bus.AskOption{{Label: "close"}, {Label: "keep"}}
	long := cleanupAskOf("a1", 2)
	long.Questions[0].Question = strings.Repeat("word ", 300)
	for name, c := range map[string]struct {
		ask  bus.Ask
		h    int
		act  func(m Model, past func(time.Duration)) Model
		want string
	}{
		"another ask, just come": {ask, 45, func(m Model, _ func(time.Duration)) Model {
			m = step(t, m, pollMsg{snap: cleanupFixture(t, 0, cleanupAskOf("a2", 2)), at: shellNow})
			return decidePress(t, m, 'y')
		}, "press again"},
		"cut by the screen": {long, 14, func(m Model, _ func(time.Duration)) Model { return decidePress(t, m, 'y') }, "enlarge"},
		"A, all cut":        {long, 14, func(m Model, _ func(time.Duration)) Model { return decidePress(t, m, 'A') }, "no row"},
		"no such option":    {noApply, 45, func(m Model, _ func(time.Duration)) Model { return decidePress(t, m, 'y') }, "e answers it"},
		"replaced under A's question": {ask, 45, func(m Model, _ func(time.Duration)) Model {
			m = decidePress(t, m, 'A')
			m = step(t, m, pollMsg{snap: cleanupFixture(t, 0, cleanupAskOf("a2", 2)), at: shellNow})
			return decidePress(t, m, kEnter)
		}, "changed or closed"},
		"gone under A's question": {ask, 45, func(m Model, _ func(time.Duration)) Model {
			m = decidePress(t, m, 'A')
			m = step(t, m, pollMsg{snap: cleanupFixture(t, 0), at: shellNow})
			return decidePress(t, m, kEnter)
		}, "changed or closed"},
		"a click": {ask, 45, func(m Model, _ func(time.Duration)) Model {
			l := m.cleanupLayout()
			next, cmd := m.Update(clickMsg(l.box.X+4, l.box.Y+1+l.rows[1].y))
			m = fireAnswer(t, next.(Model), []tea.Cmd{cmd})
			if m.ui.cleanup.sel != 1 {
				t.Errorf("a click selected row %d", m.ui.cleanup.sel)
			}
			return m
		}, ""},
	} {
		fw := &fakeWriter{left: 1}
		m, past := cleanupShell(t, 80, c.h, fw, cleanupFixture(t, 0, c.ask))
		m = c.act(openCleanupIn(t, m, past), past)
		if len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, c.want) {
			t.Errorf("%s: sent %q, says %q, want %q", name, sentOf(fw), m.ui.flash, c.want)
		}
	}
	fw := &fakeWriter{}
	m, past := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 0, ask))
	m = openCleanupIn(t, m, past)
	m.cfg.from, m.snap.dispatch = "trading", "down"
	for _, k := range []any{'y', 'n', 'e', 'A'} {
		if m = decidePress(t, m, k); len(sentOf(fw)) != 0 || len(m.rd.sending) != 0 || m.ui.flash != readOnlyLine || m.ui.compose != nil || m.ui.dialog != nil {
			t.Errorf("view only, %v: sent %q", k, sentOf(fw))
		}
	}
}

// A refused answer says so on its row, which stays open for another try.
func TestCleanupRefusedAnswerStaysOnItsRow(t *testing.T) {
	fw := &fakeWriter{left: 1, fail: errors.New("the broker said no")}
	m, past := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 0, cleanupAskOf("a1", 2)))
	m = decidePress(t, openCleanupIn(t, m, past), 'y')
	if s := screen(m); !strings.Contains(s, "row-0  not sent: the broker said no") || !strings.Contains(s, "2 left") {
		t.Fatalf("the refusal is not on the row:\n%s", s)
	}
	fw.fail = nil
	m = decidePress(t, keys(t, m, kUp), 'y')
	if got := sentOf(fw); len(got) == 0 || !strings.Contains(got[len(got)-1], "cleanup-r0 apply") || strings.Contains(screen(m), "not sent") {
		t.Fatalf("the second try: sent %q\n%s", got, screen(m))
	}
}

// A paused project asks first, for a row, for A and for the directive; its
// yes sends what was pressed.
func TestCleanupPausedAsksFirst(t *testing.T) {
	for name, c := range map[string]struct {
		asks []bus.Ask
		keys []any
		n    int
	}{
		"y":     {[]bus.Ask{cleanupAskOf("a1", 3)}, []any{'y'}, 1},
		"A":     {[]bus.Ask{cleanupAskOf("a1", 3)}, []any{'A', kEnter}, 3},
		"enter": {nil, []any{kEnter}, 1},
	} {
		fw := &fakeWriter{left: 1}
		s := cleanupFixture(t, 11, c.asks...)
		s.pause = &bus.PauseRecord{By: "charlie", Until: shellNow.Add(time.Hour).UnixMilli()}
		m, past := cleanupShell(t, 150, 45, fw, s)
		m = openCleanupIn(t, m, past)
		for _, k := range c.keys {
			m = decidePress(t, m, k)
		}
		if m.ui.pausePopup == nil || len(sentOf(fw)) != 0 {
			t.Fatalf("%s: popup %v, sent %q", name, m.ui.pausePopup, sentOf(fw))
		}
		if m = decidePress(t, m, 's'); len(sentOf(fw)) != c.n {
			t.Errorf("%s, send anyway: sent %q, want %d", name, sentOf(fw), c.n)
		}
	}
}

// The overlay as drawn, at the smallest and a usual width: its keys whole on
// the frame, a row's words whole, no line past the box.
func TestCleanupDrawn(t *testing.T) {
	ask := cleanupAskOf("a1", 2)
	ask.Questions[0].Question = "Blocked since 3 d, " + strings.Repeat("waits on the quota reset, ", 5) + "END: nudge coder"
	for _, w := range []int{80, 160} {
		m, past := cleanupShell(t, w, 24, &fakeWriter{}, cleanupFixture(t, 0, ask))
		s := screen(openCleanupIn(t, m, past))
		for _, want := range []string{"Cleanup · 2 left", "y apply · n keep · e edit · A all seen · esc close", "END:", "row-1"} {
			if !strings.Contains(s, want) {
				t.Errorf("at %d: no %q:\n%s", w, want, s)
			}
		}
		m, past = cleanupShell(t, w, 24, &fakeWriter{}, cleanupFixture(t, 40))
		s = screen(openCleanupIn(t, m, past))
		for _, want := range []string{"40 items qualify: 40 blocked over 48 h.", "enter ask master · esc close", "old-00 · blocked 3d", "more", "The plan is not read", "Nothing changes"} {
			if !strings.Contains(s, want) {
				t.Errorf("at %d: no %q:\n%s", w, want, s)
			}
		}
	}
}

// The table opened from the chat, a row edited: the window closed, the table
// is back; the table closed, the same chat is, its text kept.
func TestCleanupFromTheChatComesBackToIt(t *testing.T) {
	m, _ := cleanupShell(t, 150, 45, &fakeWriter{}, cleanupFixture(t, 0, cleanupAskOf("a1", 2)))
	m = typeText(t, openChat(t, m, "master"), "my draft")
	chat := m.ui.compose
	m = keys(t, pressFirst(t, m), 'e')
	if m.ui.compose == nil || m.ui.compose.kind != composeAnswer {
		t.Fatalf("e: no answer window:\n%s", screen(m))
	}
	if m = keys(t, m, kEsc); !m.cleanupOn() {
		t.Fatalf("the table is not back:\n%s", screen(m))
	}
	if m = keys(t, m, kEsc); m.ui.compose != chat || chat.area.value() != "my draft" {
		t.Fatalf("the chat is not back: %+v", m.ui.compose)
	}
}

// y and n need the row whole now, and for the guard's time without a break:
// a window shrunk since, then grown, takes neither at once.
func TestCleanupRowMustBeWholeNow(t *testing.T) {
	ask := cleanupAskOf("a1", 2)
	ask.Questions[0].Question = strings.Repeat("word ", 150)
	size := func(m Model, h int) Model { return step(t, m, tea.WindowSizeMsg{Width: 80, Height: h}) }
	for _, k := range []rune{'y', 'n'} {
		fw := &fakeWriter{left: 1}
		m, past := cleanupShell(t, 80, 45, fw, cleanupFixture(t, 0, ask))
		m = size(openCleanupIn(t, m, past), 12)
		past(time.Hour)
		if m = decidePress(t, m, k); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "enlarge") {
			t.Errorf("%c on a row cut since: sent %q, says %q", k, sentOf(fw), m.ui.flash)
		}
		m = size(m, 45)
		if m = decidePress(t, m, k); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "press again") {
			t.Errorf("%c at once after it grew: sent %q, says %q", k, sentOf(fw), m.ui.flash)
		}
		past(cardArm)
		if m = decidePress(t, m, k); len(sentOf(fw)) != 1 {
			t.Errorf("%c once read: sent %q", k, sentOf(fw))
		}
	}
	// covered by another window, then back
	fw := &fakeWriter{left: 1}
	m, past := cleanupShell(t, 80, 45, fw, cleanupFixture(t, 0, ask))
	m = keys(t, openCleanupIn(t, m, past), 'e')
	past(time.Hour)
	if m = decidePress(t, keys(t, m, kEsc), 'y'); len(sentOf(fw)) != 0 {
		t.Errorf("y at once after the answer window: sent %q", sentOf(fw))
	}
}

// Master's ask comes while the pause's question about the directive is open:
// neither of its two yeses sends the directive, and the table is there.
func TestCleanupAskComesUnderThePauseQuestion(t *testing.T) {
	for _, k := range []rune{'s', 'r'} {
		fw := &fakeWriter{}
		s := cleanupFixture(t, 11)
		s.pause = &bus.PauseRecord{By: "charlie", Until: shellNow.Add(time.Hour).UnixMilli()}
		m, past := cleanupShell(t, 150, 45, fw, s)
		m = decidePress(t, openCleanupIn(t, m, past), kEnter)
		if m.ui.pausePopup == nil {
			t.Fatal("fixture: no pause question")
		}
		s.asks = []bus.Ask{cleanupAskOf("a1", 2)}
		m = step(t, m, pollMsg{snap: s, at: shellNow})
		m, cmd := pressCmd(t, m, k)
		for _, msg := range runAll(t, cmd, 200*time.Millisecond) {
			if _, ok := msg.(resumeMsg); ok {
				m = step(t, m, msg)
			}
		}
		for _, x := range sentOf(fw) {
			if strings.HasPrefix(x, "cmd ") || strings.HasPrefix(x, "human ") {
				t.Errorf("%c sent %q", k, x)
			}
		}
		if m.ui.pausePopup != nil || !strings.Contains(screen(m), "row-1") || !strings.Contains(m.ui.flash, "nothing sent") {
			t.Errorf("%c: no table, says %q:\n%s", k, m.ui.flash, screen(m))
		}
	}
}

// hiddenSizes are the terminals that draw no window: too narrow, too low, and
// no size yet.
var hiddenSizes = [][2]int{{29, 45}, {80, 5}, {0, 0}}

func sized(t *testing.T, m Model, w, h int) Model {
	t.Helper()
	return step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
}

// No key acts on a table the screen does not draw: not while it is hidden,
// however long, nor in the guard's time after it is back.
func TestCleanupHiddenTableTakesNoKey(t *testing.T) {
	for i, sz := range hiddenSizes {
		for _, k := range []any{'y', 'A', 'n', 'e', kEnter}[:5-3*min(i, 1)] { // every key at one size, two at each
			fw := &fakeWriter{left: 1}
			m, past := cleanupShell(t, 80, 45, fw, cleanupFixture(t, 0, cleanupAskOf("a1", 2)))
			m = sized(t, openCleanupIn(t, m, past), sz[0], sz[1])
			past(time.Hour)
			m = decidePress(t, m, k)
			if len(sentOf(fw)) != 0 || m.ui.dialog != nil || m.ui.compose != nil || m.ui.cleanup == nil {
				t.Errorf("%v at %v: sent %q, dialog %v, window %v", k, sz, sentOf(fw), m.ui.dialog, m.ui.compose)
			}
			if m = decidePress(t, sized(t, m, 80, 45), 'y'); len(sentOf(fw)) != 0 {
				t.Errorf("y as soon as it is back from %v: sent %q", sz, sentOf(fw))
			}
			past(cardArm)
			if m = decidePress(t, m, 'y'); len(sentOf(fw)) != 1 {
				t.Errorf("y once read, back from %v: sent %q", sz, sentOf(fw))
			}
		}
	}
}

// Rows that came while the screen drew nothing are not seen: A leaves them out.
func TestCleanupRowsNeverDrawnAreNotSeen(t *testing.T) {
	for _, sz := range hiddenSizes {
		fw := &fakeWriter{left: 1}
		m, past := cleanupShell(t, 80, 45, fw, cleanupFixture(t, 0))
		m = sized(t, openCleanupIn(t, m, past), sz[0], sz[1])
		m = step(t, m, pollMsg{snap: cleanupFixture(t, 0, cleanupAskOf("a1", 2)), at: shellNow})
		if past(time.Hour); m.ui.cleanup.ask != "a1" || len(m.ui.cleanup.seen) != 0 {
			t.Errorf("at %v: ask %q, seen %v", sz, m.ui.cleanup.ask, m.ui.cleanup.seen)
		}
	}
}

// A's question goes when it can no longer be read, and its yes with it: a
// screen that draws nothing, or cuts one of its rows. It needs A again.
func TestCleanupQuestionGoesWithItsScreen(t *testing.T) {
	for i, sz := range append(hiddenSizes, [2]int{80, 11}) {
		for _, k := range []any{'y', kEnter}[:1+(i+1)%2] {
			fw := &fakeWriter{left: 1}
			ask := cleanupAskOf("a1", 4)
			for i := range ask.Questions {
				ask.Questions[i].Question = "x" // the question would fit 29 columns
			}
			m, past := cleanupShell(t, 80, 45, fw, cleanupFixture(t, 0, ask))
			m = decidePress(t, openCleanupIn(t, m, past), 'A')
			if m.ui.dialog == nil {
				t.Fatal("fixture: A asked nothing")
			}
			m = sized(t, m, sz[0], sz[1])
			if m.ui.dialog != nil || !strings.Contains(m.ui.flash, "press A again") {
				t.Errorf("at %v: the question is still open, says %q", sz, m.ui.flash)
			}
			if m.cleanupHidden() { // at the last size the table is there to read
				past(time.Hour)
			}
			if m = decidePress(t, sized(t, m, 80, 45), k); len(sentOf(fw)) != 0 {
				t.Errorf("%v back from %v: sent %q", k, sz, sentOf(fw))
			}
			if m = decidePress(t, decidePress(t, m, 'A'), kEnter); len(sentOf(fw)) != 4 {
				t.Errorf("A again, back from %v: sent %q", sz, sentOf(fw))
			}
		}
	}
}

// With no table, Enter asks master only once what it does is drawn whole, for
// the guard's time.
func TestCleanupHiddenIntroAsksNothing(t *testing.T) {
	for _, sz := range append(hiddenSizes, [2]int{30, 6}) {
		fw := &fakeWriter{}
		m, past := cleanupShell(t, 80, 45, fw, cleanupFixture(t, 11))
		m = sized(t, openCleanupIn(t, m, past), sz[0], sz[1])
		past(time.Hour)
		if m = decidePress(t, m, kEnter); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "enlarge") {
			t.Errorf("Enter at %v: sent %q, says %q", sz, sentOf(fw), m.ui.flash)
		}
		if m = decidePress(t, sized(t, m, 80, 45), kEnter); len(sentOf(fw)) != 0 {
			t.Errorf("Enter as soon as it is back from %v: sent %q", sz, sentOf(fw))
		}
		past(cardArm)
		if m = decidePress(t, m, kEnter); len(sentOf(fw)) != 1 {
			t.Errorf("Enter once read, back from %v: sent %q", sz, sentOf(fw))
		}
	}
}

// The pause's question about a cleanup, answered on a screen that draws
// nothing, sends neither the rows nor the directive.
func TestCleanupPauseAnsweredUnseen(t *testing.T) {
	for _, c := range []struct {
		key  any
		asks []bus.Ask
	}{{'y', []bus.Ask{cleanupAskOf("a1", 2)}}, {kEnter, nil}} {
		for _, sz := range hiddenSizes {
			fw := &fakeWriter{left: 1}
			s := cleanupFixture(t, 0, c.asks...)
			s.pause = &bus.PauseRecord{By: "charlie", Until: shellNow.Add(time.Hour).UnixMilli()}
			m, past := cleanupShell(t, 150, 45, fw, s)
			m = decidePress(t, openCleanupIn(t, m, past), c.key)
			if m.ui.pausePopup == nil {
				t.Fatal("fixture: no pause question")
			}
			if m = decidePress(t, sized(t, m, sz[0], sz[1]), 's'); len(sentOf(fw)) != 0 {
				t.Errorf("%v, sent anyway at %v: %q", c.key, sz, sentOf(fw))
			}
		}
	}
}

// The directive goes on its own: what the person has written, in the chat the
// overlay came from, in the line or in a slot, stays, sent or refused.
func TestCleanupAskTouchesNoDraft(t *testing.T) {
	for _, fail := range []error{nil, errors.New("the broker said no")} {
		fw := &fakeWriter{fail: fail}
		m, past := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 11))
		m.putDraft(composeDraft{to: "@coder", body: "for coder"})
		m.ui.msgDraft = "a line"
		m = typeText(t, openChat(t, m, "master"), "my draft")
		chat := m.ui.compose
		m = pressFirst(t, inboxFocusOn(t, m, "cleanup:"+nowCleanupKey))
		if !m.cleanupOn() {
			t.Fatalf("Open: no overlay:\n%s", screen(m))
		}
		past(cardAfter + cardArm) // an Enter right after the card's is dropped
		m = decidePress(t, m, kEnter)
		if got := sentOf(fw); len(got) != 1 || !strings.HasPrefix(got[0], "human master "+cleanupDirective) {
			t.Fatalf("fail %v: sent %q, want one directive composed in the person's name", fail, got)
		}
		if m.ui.compose != chat || chat.area.value() != "my draft" || m.draftOf("coder").body != "for coder" || m.ui.msgDraft != "a line" {
			t.Errorf("fail %v: chat %+v, coder's draft %q, the line's %q", fail, m.ui.compose, m.draftOf("coder").body, m.ui.msgDraft)
		}
		want := "directive sent to master"
		if fail != nil {
			want = "send failed: the broker said no"
		}
		if m.ui.flash != want || m.ui.flashErr != (fail != nil) {
			t.Errorf("fail %v: says %q", fail, m.ui.flash)
		}
	}
}

// While the directive is on its way another is refused, and a chat message is
// neither held by it nor ended by its result.
func TestCleanupAskInFlight(t *testing.T) {
	fw := &fakeWriter{}
	m, past := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 11))
	m, first := pressCmd(t, openCleanupIn(t, m, past), kEnter)
	m = openCleanupIn(t, m, past)
	if m = decidePress(t, m, kEnter); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "in progress") {
		t.Fatalf("a second Enter: sent %q, says %q", sentOf(fw), m.ui.flash)
	}
	m = typeText(t, openChat(t, toPage(t, keys(t, m, kEsc)), "master"), "hello")
	c := m.ui.compose
	m, chat := pressCmd(t, m, kCtrlS)
	seq := m.ui.chatSend
	if seq == 0 || !m.ui.sending {
		t.Fatalf("the chat's send is held: says %q", m.ui.flash)
	}
	m = fireAnswer(t, m, []tea.Cmd{first})
	if m.ui.chatSend != seq || !m.ui.sending || m.ui.compose != c {
		t.Fatalf("the directive's result ended the chat's send: %d, %v", m.ui.chatSend, m.ui.sending)
	}
	m = fireAnswer(t, m, []tea.Cmd{chat})
	if got := sentOf(fw); m.ui.sending || len(got) != 2 || !strings.HasPrefix(got[0], "human master ") || strings.HasPrefix(got[1], "human ") || !strings.Contains(got[1], "hello") {
		t.Fatalf("sent %q, still sending %v", got, m.ui.sending)
	}
	past(cardArm)
	if m = decidePress(t, openCleanupIn(t, toPage(t, m), past), kEnter); len(sentOf(fw)) != 3 {
		t.Fatalf("once it is over, Enter sent %q, says %q", sentOf(fw), m.ui.flash)
	}
}

// "Send anyway" is for one directive: once sent the next asks again, refused
// its retry does not; another send's word is not spent by it.
func TestCleanupAskSpendsItsOwnPauseWord(t *testing.T) {
	for _, fail := range []error{nil, errors.New("the broker said no")} {
		fw := &fakeWriter{fail: fail}
		s := cleanupFixture(t, 11)
		s.pause = &bus.PauseRecord{By: "charlie", Until: shellNow.Add(time.Hour).UnixMilli()}
		m, past := cleanupShell(t, 150, 45, fw, s)
		m = decidePress(t, decidePress(t, openCleanupIn(t, m, past), kEnter), 's')
		m = decidePress(t, openCleanupIn(t, m, past), kEnter)
		if asks := m.ui.pausePopup != nil; asks != (fail == nil) || len(sentOf(fw)) != map[bool]int{true: 1, false: 2}[asks] {
			t.Errorf("fail %v: the next one asks: %v, sent %q", fail, asks, sentOf(fw))
		}
	}
	m, past := cleanupShell(t, 150, 45, &fakeWriter{}, cleanupFixture(t, 11))
	m.snap.pauseFailed, m.ui.pauseAck = true, "another"
	m = decidePress(t, openCleanupIn(t, m, past), kEnter)
	if m.ui.pauseAck != "another" || !strings.Contains(m.ui.flash, "pause ?") {
		t.Errorf("the other send's word %q, says %q", m.ui.pauseAck, m.ui.flash)
	}
}

// Enter sends nothing on a view-only screen, with no bus or to no master: the
// overlay stays and says why.
func TestCleanupAskRefused(t *testing.T) {
	for want, set := range map[string]func(*Model){
		readOnlyLine:        func(m *Model) { m.cfg.from, m.snap.dispatch = "trading", "down" },
		"unknown recipient": func(m *Model) { delete(m.snap.agents, "master") },
		"no bus":            func(m *Model) { m.cfg.w = nil },
	} {
		fw := &fakeWriter{}
		m, past := cleanupShell(t, 150, 45, fw, cleanupFixture(t, 11))
		m = openCleanupIn(t, m, past)
		set(&m)
		if m = decidePress(t, m, kEnter); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, want) || !m.ui.flashErr || m.ui.cleanup == nil {
			t.Errorf("%s: sent %q, says %q", want, sentOf(fw), m.ui.flash)
		}
	}
}

// Through the real bus: the directive is the person's (human) and not their
// typed words, so a report of master's that waits for an answer still does.
func TestCleanupAskAnswersNoReport(t *testing.T) {
	testredis.Configure(t)
	c, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, project := context.Background(), "cu"+strconv.FormatInt(time.Now().UnixNano(), 36)
	b, _ := bus.Open(bus.OnRedis(c), project)
	t.Cleanup(func() { c.Del(ctx, bus.StreamKey(project, "cmd")) })

	m, past := cleanupShell(t, 150, 45, &fakeWriter{}, cleanupFixture(t, 11))
	m.cfg.w = b
	decidePress(t, openCleanupIn(t, m, past), kEnter)
	var evs []bus.Event
	for end := time.Now().Add(5 * time.Second); len(evs) == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if evs, _, err = b.Recent(ctx, []string{"cmd"}, 10); err != nil {
			t.Fatal(err)
		}
	}
	if len(evs) != 1 {
		t.Fatalf("entries %+v, want one", evs)
	}
	e := evs[0]
	if !e.Human || e.Typed || e.Type != bus.CmdDirective || e.From != m.cfg.self || e.Target != "master" || !strings.HasPrefix(e.Message, cleanupDirective) {
		t.Fatalf("the entry: %+v", e)
	}
	rep := needsRepTo(0, "master", bus.NeedsAnswer, "Which order?", e.From)
	for typed, want := range map[bool]int{false: 0, true: 1} { // typed: the fixture can tell
		e.Typed = typed
		_, f := itemsOf(snapshot{person: e.From}, rep, e)
		if got := answeredByFollow(f.feed, e.From); len(got) != want {
			t.Errorf("typed %v: answered %v, want %d", typed, got, want)
		}
	}
}
