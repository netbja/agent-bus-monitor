package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// pasteKeys are ks in one write on a slow machine: each was already waiting when the one
// before was drawn, and a poll's drawing or a stall stands between them. marks are what
// each started, which comes back after them all.
func pasteKeys(t *testing.T, m Model, wait func(time.Duration), ks ...any) (_ Model, marks []tea.Cmd) {
	t.Helper()
	for _, k := range ks {
		var cmd tea.Cmd
		m, cmd = pressCmd(t, m, k)
		marks = append(marks, cmd)
		m.View()
		wait(300 * time.Millisecond)
	}
	return m, marks
}

// Tab and Enter in one write, from the messages: Tab gives the merge's card the keyboard,
// and the Enter that was waiting is a paste's. Nothing is sent, and Enter alone is the yes.
func TestChatCardPasteMergesNothing(t *testing.T) {
	m, f, wait := mergeCard(t, nil)
	if m = tap(t, m, kTab); m.ui.compose.focus != chatHistory {
		t.Fatalf("fixture: the keyboard is at %v, want the messages", m.ui.compose.focus)
	}
	wait(time.Second)
	m, marks := pasteKeys(t, m, wait, kTab, kEnter)
	if m = fireAnswer(t, m, marks); len(f.calls) != 0 || cardPicked(m) != "Merge" || !strings.Contains(m.ui.flash, "paste") {
		t.Fatalf("sent %v, on %q, flash %q", f.calls, cardPicked(m), m.ui.flash)
	}
	wantCardYes(t, tap(t, m, kEnter), f, "Enter alone after it")
}

// An option's digit and Enter in one write answer nothing; Enter alone then does.
func TestChatCardPasteAnswersNothing(t *testing.T) {
	fw := &fakeWriter{}
	m := tap(t, decisionChat(t, fw, ""), kDown)
	if m.ui.compose.focus != chatDecision {
		t.Fatalf("fixture: the keyboard is at %v, want the card", m.ui.compose.focus)
	}
	passes(t, time.Second)
	m, marks := pasteKeys(t, m, func(d time.Duration) { passes(t, d) }, '2', kEnter)
	if m = fireAnswer(t, m, marks); len(answersOf(fw)) != 0 || m.ui.compose.focus != chatDecision || !strings.Contains(m.ui.flash, "paste") {
		t.Fatalf("answered %q, keyboard %v, flash %q", answersOf(fw), m.ui.compose.focus, m.ui.flash)
	}
	if m = tap(t, m, kEnter); len(answersOf(fw)) != 1 || !strings.Contains(answersOf(fw)[0], "All 253") {
		t.Fatalf("Enter alone after it: answered %q, flash %q", answersOf(fw), m.ui.flash)
	}
}

// The same of every key that leaves the card the keyboard: the ↓ that gives it, from the
// input, and an arrow on it. A marked paste leaves the card, and its Enter is none either.
func TestChatCardPasteBehindAnyKey(t *testing.T) {
	for name, c := range map[string]struct {
		on bool // the card has the keyboard first
		ks []any
	}{"↓ from the input": {false, []any{kDown, kEnter}}, "↓ on the card": {true, []any{kDown, kEnter}},
		"→ ← on the card": {true, []any{kRight, kLeft, kEnter}}, "two Enters": {true, []any{kEnter, kEnter}}} {
		t.Run(name, func(t *testing.T) {
			m, f, wait := mergeCard(t, nil)
			if c.on {
				m = tap(t, m, kDown)
			}
			wait(time.Second)
			m, marks := pasteKeys(t, m, wait, c.ks...)
			if m = fireAnswer(t, m, marks); len(f.calls) != 0 || cardPicked(m) != "Merge" || !strings.Contains(m.ui.flash, "paste") {
				t.Fatalf("sent %v, on %q, flash %q", f.calls, cardPicked(m), m.ui.flash)
			}
			wantCardYes(t, tap(t, m, kEnter), f, "Enter alone after it")
		})
	}
	m, f, wait := mergeCard(t, nil)
	m = tap(t, m, kDown)
	next, cmd := m.Update(tea.PasteMsg{Content: "x"})
	wait(300 * time.Millisecond)
	m, marks := pasteKeys(t, next.(Model), wait, kEnter)
	if fireAnswer(t, m, append([]tea.Cmd{cmd}, marks...)); len(f.calls) != 0 {
		t.Fatalf("behind a marked paste: sent %v", f.calls)
	}
}

// The mark is the card's: typing in the input starts none, so it costs no drawing.
func TestChatInputSendsNoMark(t *testing.T) {
	m, _, _ := mergeCard(t, nil)
	for _, r := range "hello" {
		m, _ = pressCmd(t, m, r)
		if ch := m.ui.compose.chat; ch.mark != 0 {
			t.Fatalf("typing in the input started the card's mark %d", ch.mark)
		}
	}
	if m, _ = pressCmd(t, m, kEsc); m.ui.compose != nil && m.ui.compose.chat.mark != 0 {
		t.Fatal("Esc in the input started the card's mark")
	}
}

// The footer's "Enter press" is a button (foureyes): no key comes before its click, and it
// presses the button selected, once, on a merge as on a question. An Enter that comes
// within its short wait makes it no press, as for a key.
func TestChatCardFooterPressIsAPress(t *testing.T) {
	click := func(t *testing.T, m Model) (Model, tea.Cmd) {
		t.Helper()
		for y, row := range strings.Split(screen(m), "\n") {
			if i := strings.Index(row, "Enter press"); i >= 0 {
				return clickCmd(t, m, Width(row[:i])+1, y)
			}
		}
		t.Fatalf("no such hint:\n%s", screen(m))
		return m, nil
	}
	m, f, wait := mergeCard(t, nil)
	m = tap(t, m, kDown)
	wait(time.Second)
	m, cmd := click(t, m)
	wantCardYes(t, fireAnswer(t, m, []tea.Cmd{cmd}), f, "a click on the hint")

	// What the last key was, a paste's or a held one's repeat, is not what the click is
	// (reviewer-codex).
	for name, ks := range map[string][]any{"two arrows in one burst": {kRight, kLeft}, "a refused Enter, whose words the arrows take away": {kRight, kLeft, kEnter, kRight, kLeft}} {
		m, f, wait := mergeCard(t, nil)
		m.ui.burstHinted = true // a session's first burst says its tip over the hint, once
		m = tap(t, m, kDown)
		wait(time.Second)
		var marks []tea.Cmd
		for _, k := range ks {
			m, cmd = pressCmd(t, m, k)
			marks = append(marks, cmd)
		}
		if m = fireAnswer(t, m, marks); len(f.calls) != 0 || cardPicked(m) != "Merge" || !m.ui.keyPasted {
			t.Fatalf("fixture: %s: sent %v, on %q, pasted %v", name, f.calls, cardPicked(m), m.ui.keyPasted)
		}
		wait(time.Second)
		m, cmd = click(t, m)
		wantCardYes(t, fireAnswer(t, m, []tea.Cmd{cmd}), f, "a click after "+name)
	}
	m, f, wait = mergeCard(t, nil)
	held := kDown // it stays on Merge
	held.IsRepeat = true
	if m = tap(t, m, kDown, held); !m.ui.keyRepeat || cardPicked(m) != "Merge" {
		t.Fatalf("fixture: held %v, on %q", m.ui.keyRepeat, cardPicked(m))
	}
	wait(time.Second)
	m, cmd = click(t, m)
	wantCardYes(t, fireAnswer(t, m, []tea.Cmd{cmd}), f, "a click after a held key")

	fw := &fakeWriter{}
	q := tap(t, decisionChat(t, fw, ""), kDown, '2')
	passes(t, time.Second)
	q, cmd = click(t, q)
	if q = fireAnswer(t, q, []tea.Cmd{cmd}); len(answersOf(fw)) != 1 || !strings.Contains(answersOf(fw)[0], "All 253") {
		t.Fatalf("a click on the hint, on a question: answered %q, flash %q", answersOf(fw), q.ui.flash)
	}

	m, f, wait = mergeCard(t, nil)
	m = tap(t, m, kDown)
	wait(time.Second)
	m, cmd = click(t, m)
	m, marks := pasteKeys(t, m, wait, kEnter)
	if fireAnswer(t, m, append([]tea.Cmd{cmd}, marks...)); len(f.calls) != 0 {
		t.Fatalf("a click and an Enter behind it: sent %v", f.calls)
	}
}
