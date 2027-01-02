package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-chat-simple-design §4.3: the card is the confirmation of an ordinary merge.

// mergeCard is master's chat with the keyboard, PR 309's card on it for an hour.
// change edits the queue first, nil none.
func mergeCard(t *testing.T, change func(*bus.MergeQueueRecord)) (Model, *mergeFake, func(time.Duration)) {
	t.Helper()
	wait := handClock(t)
	m, f := yesShell(t)
	m.cfg.settings.EnterSends = true
	setEnterSends(true)
	t.Cleanup(func() { setEnterSends(false) })
	if change != nil {
		change(&m.cfg.st.mergeQ)
		m = yesPoll(t, m, shellNow)
	}
	wait(time.Second)
	m = openChat(t, m, "master")
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "Merge PR #309 into dev?") {
		t.Fatalf("fixture: no card of PR 309:\n%s", screen(m))
	}
	wait(time.Hour)
	return m, f, wait
}

func wantCardYes(t *testing.T, m Model, f *mergeFake, how string) {
	t.Helper()
	if len(f.calls) != 1 || f.calls[0] != "charlie "+mrGreen || m.ui.merge != nil {
		t.Fatalf("%s: calls %v, want one yes at %s; dialog %v, flash %q", how, f.calls, mrGreen, m.ui.merge != nil, m.ui.flash)
	}
	if strings.Contains(strings.Join(chatCardText(m), "\n"), "#309") || m.ui.compose.focus != chatCompose {
		t.Fatalf("%s: the card stays, or has the keyboard (%v):\n%s", how, m.ui.compose.focus, screen(m))
	}
}

// ↓ then one Enter is the yes at the head drawn, with no other question; ↓ alone,
// many times, is none. What a habit types after it (y, e, s, Enter) is dropped.
func TestChatCardMergeIsOneEnter(t *testing.T) {
	m, f, wait := mergeCard(t, nil)
	p := strings.Join(chatCardText(m), "\n")
	for _, want := range []string{"request priority", "approved by foureyes, reviewer-codex", shortHead(mrGreen), "[ Merge ]", "[ Details ]", "[ Later ]"} {
		if !strings.Contains(p, want) {
			t.Errorf("the card has no %q:\n%s", want, p)
		}
	}
	for range 12 {
		if m = tap(t, m, kDown); len(f.calls) != 0 || m.ui.merge != nil {
			t.Fatalf("↓ sent %v", f.calls)
		}
	}
	m = tap(t, m, kEnter)
	wantCardYes(t, m, f, "↓, Enter")
	if !strings.Contains(m.ui.flash, "PR 309 went to master") {
		t.Errorf("flash %q", m.ui.flash)
	}
	for _, k := range []any{'y', 'e', 's', kEnter} {
		wait(mergeAfter - time.Millisecond)
		m = keys(t, m, k)
	}
	if v := m.ui.compose.area.value(); v != "" || len(f.calls) != 1 || len(f.sent) != 0 {
		t.Fatalf("after the yes: input %q, calls %v, sent %q", v, f.calls, f.sent)
	}
	wait(mergeAfter + time.Millisecond)
	if m = keys(t, m, 'y'); m.ui.compose.area.value() != "y" {
		t.Fatalf("a letter later is not typed: %q", m.ui.compose.area.value())
	}
}

// A click on Merge is the yes, once the same card has been there half a second:
// a new head, or the same PR's first moments, starts it again.
func TestChatCardMergeIsOneClick(t *testing.T) {
	m, f, wait := mergeCard(t, nil)
	wantCardYes(t, cardClick(t, m, "Merge ]"), f, "a click")

	m, f, wait = mergeCard(t, nil)
	moved := strings.Repeat("d", 40)
	m.cfg.st.mergeQ.Items[0].Head = moved
	m = yesPoll(t, m, shellNow.Add(time.Second))
	wait(cardArm - time.Millisecond)
	if m = cardClick(t, m, "Merge ]"); len(f.calls) != 0 || !strings.Contains(m.ui.flash, "just came") {
		t.Fatalf("a click right after a push: %v, flash %q", f.calls, m.ui.flash)
	}
	wait(time.Millisecond)
	if m = cardClick(t, m, "Merge ]"); len(f.calls) != 1 || f.calls[0] != "charlie "+moved {
		t.Fatalf("a click later: %v, flash %q", f.calls, m.ui.flash)
	}
}

// What changed before the press, or between the press and the act, gets no yes, the
// keyboard is back in the input and the footer says what changed (§4.3).
func TestChatCardMergeThatChanged(t *testing.T) {
	type rec = bus.MergeQueueRecord
	gone := "it left the queue, or its head moved"
	for name, c := range map[string]struct {
		change func(*rec)
		flash  string
	}{
		"a new head":             {func(q *rec) { q.Items[0].Head = strings.Repeat("d", 40) }, gone},
		"left the queue":         {func(q *rec) { q.Items = nil }, gone},
		"another PR at its head": {func(q *rec) { q.Items[0].Number = 310 }, "what you were on changed"},
		"another PR at its head, a guardrail change": {func(q *rec) { q.Items[0].Number, q.Items[0].Guardrail = 310, []string{"roles.toml"} }, "what you were on changed"},
		"no longer ready": {func(q *rec) {
			q.Items[0].Ready, q.Items[0].Mergeable, q.Items[0].Reasons = false, false, []string{"CI red: unit"}
		}, "CI red: unit"},
		"a guardrail change": {func(q *rec) { q.Items[0].Guardrail = []string{"roles.toml"} }, "this PR changes a guardrail path now"},
		"not classified":     {func(q *rec) { q.Items[0].Classified = false }, "this PR changes a guardrail path now"},
	} {
		for _, when := range []string{"before the press", "before it acts"} {
			t.Run(name+", "+when, func(t *testing.T) {
				m, f, wait := mergeCard(t, nil)
				m = tap(t, m, kDown)
				var act tea.Cmd
				if when == "before it acts" {
					m.View()
					wait(time.Second)
					if m, act = pressCmd(t, m, kEnter); act == nil {
						t.Fatalf("fixture: Enter started nothing: %q", m.ui.flash)
					}
				}
				c.change(&m.cfg.st.mergeQ)
				m = yesPoll(t, m, shellNow.Add(time.Second))
				if !strings.Contains(m.ui.flash, c.flash) || !strings.Contains(m.ui.flash, "nothing was sent") || m.ui.compose.focus != chatCompose {
					t.Errorf("flash %q, want %q; keyboard %v", m.ui.flash, c.flash, m.ui.compose.focus)
				}
				if act != nil {
					m = fireAnswer(t, m, []tea.Cmd{act})
				} else {
					m = tap(t, m, kEnter)
				}
				if len(f.calls) != 0 || m.ui.merge != nil {
					t.Fatalf("sent %v, dialog %v", f.calls, m.ui.merge != nil)
				}
			})
		}
	}
}

// A queue that is not current gets no yes: its last pass failed or is too old, or
// this busmon could not read it. The footer says so.
func TestChatCardMergeOfAStaleQueue(t *testing.T) {
	old := shellNow.Add(-bus.MergeQueueFresh - time.Minute).UnixMilli()
	for name, c := range map[string]struct {
		change func(*shared)
		flash  string
	}{
		"its last pass failed": {func(st *shared) { st.mergeQ.Reason, st.mergeQ.AttemptedAt = "gh timed out", st.mergeQ.ItemsAt+1 }, "gh timed out"},
		"too old":              {func(st *shared) { st.mergeQ.ItemsAt, st.mergeQ.AttemptedAt = old, old }, "the merge queue was last read"},
		"not read":             {func(st *shared) { st.mergeQErr = "the merge queue could not be read" }, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			m, f, _ := mergeCard(t, nil)
			m = tap(t, m, kDown)
			c.change(m.cfg.st)
			m = yesPoll(t, m, shellNow)
			if cardPicked(m) != "Merge" {
				t.Fatalf("fixture: on %q, flash %q", cardPicked(m), m.ui.flash)
			}
			if m = tap(t, m, kEnter); len(f.calls) != 0 || !strings.Contains(m.ui.flash, c.flash) || !strings.Contains(m.ui.flash, "nothing was sent") {
				t.Fatalf("sent %v, flash %q", f.calls, m.ui.flash)
			}
		})
	}
}

// A guardrail change keeps its typed word: its button opens the dialog, and while
// its card is drawn it never becomes an ordinary one's, whose Enter would be the yes.
func TestChatCardMergeOfAGuardrail(t *testing.T) {
	guardrail := func(q *bus.MergeQueueRecord) { q.Items[0].Guardrail = []string{"roles.toml"} }
	m, f, _ := mergeCard(t, guardrail)
	m = tap(t, m, kDown)
	if cardPicked(m) != "Merge…" {
		t.Fatalf("on %q", cardPicked(m))
	}
	if m = tap(t, m, kEnter); m.ui.merge == nil || len(f.calls) != 0 || !strings.Contains(screen(m), "Type the word guardrail") {
		t.Fatalf("no dialog: calls %v, flash %q\n%s", f.calls, m.ui.flash, screen(m))
	}
	m, f, _ = mergeCard(t, guardrail)
	m = tap(t, m, kDown)
	m.cfg.st.mergeQ.Items[0].Guardrail = nil
	m = yesPoll(t, m, shellNow.Add(time.Second))
	if p := strings.Join(chatCardText(m), "\n"); cardPicked(m) != "Merge…" || !strings.Contains(p, "changes a guardrail") {
		t.Fatalf("it became an ordinary one's under the finger: on %q, flash %q\n%s", cardPicked(m), m.ui.flash, p)
	}
	if m = tap(t, m, kEnter); len(f.calls) != 0 || m.ui.merge == nil {
		t.Fatalf("sent %v, dialog %v", f.calls, m.ui.merge != nil)
	}
}

// Later goes to the next PR, whose card needs its own ↓; an Enter held on the first
// never reaches it.
func TestChatCardMergeIsNeverTheNextPRs(t *testing.T) {
	two := func(q *bus.MergeQueueRecord) {
		it := q.Items[0]
		it.Number, it.Head, it.Branch, it.Subjects, it.ApprovedAt = 310, strings.Repeat("d", 40), "feat/other", []string{"other"}, it.ApprovedAt+60_000
		q.Items = append(q.Items, it)
	}
	m, f, _ := mergeCard(t, two)
	m = tap(t, m, kDown, kRight, kRight, kEnter)
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "#310") {
		t.Fatalf("Later shows:\n%s", p)
	}
	if m = tap(t, m, kEnter); len(f.calls) != 0 {
		t.Fatalf("Later, Enter sent %v", f.calls)
	}
	m, f, wait := mergeCard(t, two)
	m = tap(t, m, kDown, kEnter)
	for range 60 {
		m.View()
		wait(33 * time.Millisecond)
		var cmd tea.Cmd
		m, cmd = pressCmd(t, m, kEnter)
		m = fireAnswer(t, m, []tea.Cmd{cmd})
	}
	if len(f.calls) != 1 || f.calls[0] != "charlie "+mrGreen {
		t.Fatalf("a held Enter sent %v", f.calls)
	}
}

// An agent's busmon gives no yes from the card either, and no writer sends none.
func TestChatCardMergeChecksWhoAsks(t *testing.T) {
	m, f, _ := mergeCard(t, nil)
	m.cfg.getenv = func(k string) string { return map[string]string{"AGENT_BUS_AGENT": "coder"}[k] }
	if m = tap(t, m, kDown, kEnter); len(f.calls) != 0 || !strings.Contains(m.ui.flash, "not coder's") {
		t.Fatalf("sent %v, flash %q", f.calls, m.ui.flash)
	}
}

// The short head is on every card of a merge that is drawn, whatever its room: with
// none for it there is no card. What makes the yes less sure stays before the title.
func TestChatCardMergeAlwaysShowsItsHead(t *testing.T) {
	m, _, _ := mergeCard(t, func(q *bus.MergeQueueRecord) {
		q.Items[0].Title = strings.Repeat("a long title ", 30)
		q.Items[0].Ready, q.Items[0].Reasons = false, []string{"CI not read: gh timed out"}
	})
	c := m.ui.compose
	d, _ := m.chatCardOf(c)
	drawn, cut := 0, 0
	for w := 8; w < 100; w++ {
		for room := 1; room < 30; room++ {
			rows := cardRowsOf(d, w, room, 0)
			if rows == nil {
				continue
			}
			drawn++
			var all strings.Builder
			for _, r := range rows {
				all.WriteString(r.line.text() + "\n")
			}
			if len(rows) > room || !strings.Contains(all.String(), shortHead(mrGreen)) {
				t.Fatalf("%d cells, %d rows: %d rows, or no head:\n%s", w, room, len(rows), all.String())
			}
			if strings.Contains(all.String(), "a long title") && !strings.Contains(all.String(), "CI not") {
				t.Fatalf("%d cells, %d rows: the title is there and not why the yes is less sure:\n%s", w, room, all.String())
			}
			if !strings.Contains(all.String(), "a long title") {
				cut++
			}
		}
	}
	if drawn == 0 || cut == 0 {
		t.Fatalf("fixture: %d cards drawn, %d without the title", drawn, cut)
	}
}

// foureyes on chat-simple-3: the half second starts again when the pause popup over the
// card closes, for the click after it as for Enter.
func TestChatCardIsArmedAgainAfterThePausePopup(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "")
	m.snap.pause = shellFixture(m.now).pause
	m = tap(t, m, kCtrlR, kEnter)
	if m.ui.pausePopup == nil {
		t.Fatalf("fixture: no popup, flash %q", m.ui.flash)
	}
	handClock(t)
	passes(t, time.Hour)
	m = keys(t, m, kEsc)
	m.snap.pause = nil
	if m.ui.pausePopup != nil || chatCardText(m) == nil {
		t.Fatalf("fixture: the popup stays, or no card:\n%s", screen(m))
	}
	if m = cardClick(t, m, "1. Sample of 60"); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "just came") {
		t.Fatalf("a click as the popup closes sent %q, flash %q", sentOf(fw), m.ui.flash)
	}
	passes(t, cardArm)
	if m = cardClick(t, m, "1. Sample of 60"); len(answersOf(fw)) != 1 {
		t.Fatalf("a click later sent %q, flash %q", sentOf(fw), m.ui.flash)
	}
}

// foureyes on chat-simple-3: a click within an Enter's short wait takes the Enter back,
// on a question and on a merge; the click itself does nothing.
func TestChatCardEnterThenAClickIsNoPress(t *testing.T) {
	enterClick := func(t *testing.T, m Model) Model {
		m.View()
		passes(t, time.Second)
		m, act := pressCmd(t, m, kEnter)
		if act == nil {
			t.Fatalf("fixture: Enter started nothing: %q", m.ui.flash)
		}
		r, _ := m.chatCardRect(m.ui.compose)
		next, cmd := m.Update(tea.MouseClickMsg{X: r.X + 2, Y: r.Y, Button: tea.MouseRight}) // no button's, and the keyboard stays
		m = fireAnswer(t, next.(Model), []tea.Cmd{cmd})
		if m.ui.compose.focus != chatDecision {
			t.Fatal("fixture: the click took the keyboard from the card")
		}
		return fireAnswer(t, m, []tea.Cmd{act})
	}
	fw := &fakeWriter{}
	if m := enterClick(t, tap(t, decisionChat(t, fw, ""), kCtrlR)); len(sentOf(fw)) != 0 {
		t.Fatalf("a question: sent %q, flash %q", sentOf(fw), m.ui.flash)
	}
	m, f, _ := mergeCard(t, nil)
	if m = enterClick(t, tap(t, m, kDown)); len(f.calls) != 0 {
		t.Fatalf("a merge: sent %v", f.calls)
	}
}

// foureyes on chat-simple-3: Send anyway answers only the card the pause stopped.
func TestChatCardPauseRetryIsForItsOwnCard(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "")
	m.snap.pause = shellFixture(m.now).pause
	m = tap(t, m, kCtrlR, kEnter)
	if m.ui.pausePopup == nil {
		t.Fatalf("fixture: no popup, flash %q", m.ui.flash)
	}
	m = withAsks(t, m, chatAsk("a2", "coder", time.Now().Add(-time.Minute), "Another one?"))
	m.snap.pause = shellFixture(m.now).pause
	if m = tap(t, m, 's'); len(sentOf(fw)) != 0 || m.ui.pausePopup != nil || !strings.Contains(m.ui.flash, "nothing was sent") {
		t.Fatalf("sent %q, popup %v, flash %q", sentOf(fw), m.ui.pausePopup != nil, m.ui.flash)
	}
}
