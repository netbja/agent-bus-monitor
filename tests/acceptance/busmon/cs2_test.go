package busmon

import (
	"fmt"
	"testing"
	"time"
)

// cs2 (2026-12-31-busmon-chat-simple-design.md §3.4): a report is read once its
// last row was on screen in the open chat for 2 seconds and the person then pressed
// a key or clicked in the chat.

// staysUnread fails when the envelope reads anything but want within d.
func staysUnread(t *testing.T, s *Screen, d time.Duration, why, want string) {
	t.Helper()
	if s.WaitFor(d, func(string) bool { return envelope(s) != want }) {
		t.Fatalf("%s: the envelope reads %q, want %q still:\n%s", why, envelope(s), want, s.Text())
	}
}

// TestCs2AReportIsReadByAnActAfterItsEnd: shown to its end it stays unread while
// nobody acts, however long; then one act in the chat reads it: a letter, an arrow,
// a click. An act elsewhere does not.
func TestCs2AReportIsReadByAnActAfterItsEnd(t *testing.T) {
	req := forPR(t, "cs2")
	for _, how := range []string{"letter", "arrow", "click", "elsewhere"} {
		t.Run(how, func(t *testing.T) {
			w := chatWorld(t, req)
			w.ReportToPerson("master", "report-head\nreport-end")
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			wantEnvelope(t, s, "a report", "✉ 1")
			opensChat(t, s)
			if how != "elsewhere" && how != "click" {
				s.Press("i")
			}
			r := awaitChatRow(t, s, "report-end")
			staysUnread(t, s, 5*time.Second, "nobody acts", "✉ 1")
			switch how {
			case "letter":
				s.Press("k")
			case "arrow":
				s.Press(KeyPgUp)
			case "click":
				s.Click(r.X+1, r.Y)
			case "elsewhere":
				s.Press("3") // the page's: the chat is beside it, without the keyboard
				s.Click(5, 20)
				staysUnread(t, s, 2*time.Second, "an act outside the chat", "✉ 1")
				return
			}
			wantEnvelope(t, s, how+" in the chat", "")
		})
	}
}

// TestCs2NotTheNextLetter: a report that comes while the person types is not read
// by their next letters, within 2 seconds of its last row; it is by one after.
func TestCs2NotTheNextLetter(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs2"))
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	s.Type("a")
	time.Sleep(2500 * time.Millisecond) // the chat has been open for long
	w.ReportToPerson("master", "report-head\nreport-end")
	awaitChatRow(t, s, "report-end")
	for range 10 { // straight to the terminal: Type waits for the screen
		if _, err := s.pty.Write([]byte("b")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	staysUnread(t, s, 3*time.Second, "letters typed within 2 s of the report", "✉ 1")
	s.Type("c")
	wantEnvelope(t, s, "a letter 2 s after it", "")
}

// TestCs2OneThatNeedsThePersonStays: a report with needs is not read by being
// shown to its end, whatever the person then does in the chat.
func TestCs2OneThatNeedsThePersonStays(t *testing.T) {
	req := forPR(t, "cs2")
	for _, needs := range []string{"read", "answer"} {
		t.Run(needs, func(t *testing.T) {
			w := chatWorld(t, req)
			if _, err := w.Bus.ReportNeeds(bgCtx(), "master", "report", "report-needs", []string{person}, needs); err != nil {
				t.Fatal(err)
			}
			apart()
			w.ReportToPerson("master", "report-plain")
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			wantEnvelope(t, s, "two reports", "✉ 2")
			chatKeys(t, s)
			awaitChatRow(t, s, "report-plain")
			time.Sleep(3500 * time.Millisecond)
			s.Press("k")
			wantEnvelope(t, s, "a letter after both", "✉ 1")
			staysUnread(t, s, 2*time.Second, "the one with needs", "✉ 1")
		})
	}
}

// TestCs2OnlyAtItsEnd: a report whose last row is not on screen is not read: one
// folded, until it is unfolded; one whose end is under the pane's bottom, until the
// person scrolls to it.
func TestCs2OnlyAtItsEnd(t *testing.T) {
	req := forPR(t, "cs2")
	t.Run("folded", func(t *testing.T) {
		w := chatWorld(t, req)
		w.ReportToPerson("master", numbered("row", 24))
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		awaitChatRow(t, s, "more lines")
		time.Sleep(3500 * time.Millisecond)
		s.Press("k")
		staysUnread(t, s, 2*time.Second, "folded", "✉ 1")
		s.Press("\x7f")
		selects(t, s, "row-01")
		s.Press(KeyEnter)
		awaitChatRow(t, s, "row-24")
		wantEnvelope(t, s, "unfolded", "")
	})
	t.Run("under the bottom", func(t *testing.T) {
		w := chatWorld(t, req)
		for i := range 4 {
			w.toPerson("master", numbered(fmt.Sprintf("old%d", i), 15))
		}
		s := w.Launch(refCols, 40)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		awaitChatRow(t, s, "old3-15")
		for range 2 {
			s.Press(KeyPgUp)
		}
		s.Until(3*time.Second, "the newest is off the screen", func() bool { _, ok := chatRowWith(s, "old3-15"); return !ok })
		w.ReportToPerson("master", numbered("row", 10))
		wantEnvelope(t, s, "a report under the bottom", "✉ 1")
		time.Sleep(3 * time.Second)
		s.Press("k")
		staysUnread(t, s, 2*time.Second, "its end is not on screen", "✉ 1")
		for range 4 {
			s.Press(KeyPgDn)
		}
		awaitChatRow(t, s, "row-10")
		time.Sleep(2500 * time.Millisecond)
		s.Press("k")
		wantEnvelope(t, s, "scrolled to its end", "")
	})
}
