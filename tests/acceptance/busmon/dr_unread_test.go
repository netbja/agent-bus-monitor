package busmon

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The person's review of dev, item C: the envelope and Activity's filter
// (docs/superpowers/specs/2026-12-22-dev-review-design.md §C).

// envelope is the header's envelope and count, as drawn ("" when none).
func envelope(s *Screen) string {
	return regexp.MustCompile(`✉\s*\d+`).FindString(s.Line(0) + " " + s.Line(1))
}

// wantEnvelope waits for the envelope to read want.
func wantEnvelope(t *testing.T, s *Screen, why, want string) {
	t.Helper()
	if !s.WaitFor(5*time.Second, func(string) bool { return envelope(s) == want }) {
		t.Fatalf("%s: the envelope reads %q, want %q:\n%s", why, envelope(s), want, s.Text())
	}
}

// apart keeps the next entry out of this one's millisecond: busmon keeps its
// read marks by stream id alone, and two entries of one millisecond in two
// streams (a report, a message) have the same id, so the same mark.
func apart() { time.Sleep(5 * time.Millisecond) }

// toPerson is a plain message from an agent to the person.
func (w *World) toPerson(from, text string) {
	w.t.Helper()
	if _, err := w.Bus.Cmd(bgCtx(), from, person, "directive", "", text); err != nil {
		w.t.Fatal(err)
	}
}

// TestDrCEnvelopeCountsOnlyThePerson: one space between the envelope and its
// count, wide and narrow. A report between two agents never counts, though
// its author waits; one to the person does.
func TestDrCEnvelopeCountsOnlyThePerson(t *testing.T) {
	req := forPR(t, "drC")
	for _, cols := range []int{refCols, 100} { // the header's wide tier, and below it
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			s := w.Launch(cols, 45)
			s.Settle(500*time.Millisecond, 5*time.Second)
			if _, err := w.Bus.ReportTo(bgCtx(), "coder", "report", "between agents only", []string{"master"}); err != nil {
				t.Fatal(err)
			}
			apart()
			w.PromptSeen("coder", "waiting", "waits for an answer")
			s.Until(10*time.Second, "busmon knows that coder waits", func() bool { return regexp.MustCompile(`◆ ?1`).MatchString(s.Line(0) + s.Line(1)) })
			time.Sleep(2500 * time.Millisecond) // two more polls: the count that must not come would be here
			if got := envelope(s); got != "" {
				t.Errorf("a report between agents gives the envelope %q, want none", got)
			}
			w.ReportToPerson("coder2", "for the person")
			wantEnvelope(t, s, "one report to the person", "✉ 1")
		})
	}
}

// TestDrCEnvelopeOpensTheChatAtTheFirstUnread: a click on the envelope opens
// the chat with the oldest unread entry on screen, forty newer ones under it,
// and sets no filter on Activity. All are reports: a sender's newer entry
// supersedes their older plain message (cmd/busmon/unread.go), never a report.
func TestDrCEnvelopeOpensTheChatAtTheFirstUnread(t *testing.T) {
	req := forPR(t, "drC")
	for _, how := range []string{"click", "u"} {
		t.Run(how, func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			s := w.Launch(refCols, refRows)
			s.Settle(500*time.Millisecond, 5*time.Second)
			w.ReportToPerson("master", "oldest-unread-head: read me first")
			for i := 1; i <= 40; i++ {
				apart()
				w.ReportToPerson("master", fmt.Sprintf("newer-line-%02d", i))
			}
			wantEnvelope(t, s, "41 reports to the person", "✉ 41")
			if how == "u" {
				s.Press("u")
			} else {
				s.ClickText("✉")
			}
			s.Until(5*time.Second, "the chat opens with the oldest unread entry on screen", func() bool {
				left := chatLeft(s)
				for _, p := range s.FindAll("oldest-unread-head") {
					if left > 0 && p[0] > left {
						return true
					}
				}
				return false
			})
			time.Sleep(1500 * time.Millisecond)
			if got := envelope(s); got != "✉ 41" {
				t.Errorf("opening the chat read reports nobody unfolded: the envelope reads %q, want ✉ 41", got)
			}
			s.Press(KeyEsc)
			s.Press("3")
			s.Settle(500*time.Millisecond, 3*time.Second)
			if _, _, on := filterAt(s); on {
				t.Errorf("the envelope left a filter on Activity:\n%s", s.Text())
			}
		})
	}
}

// TestDrCEnvelopeOpensItsSendersChat: the chat opened is the one of the agent
// that wrote the oldest unread entry, master or not (§C 3).
func TestDrCEnvelopeOpensItsSendersChat(t *testing.T) {
	w := NewWorld(t, forPR(t, "drC"))
	w.Set("waiting.popup_after", `"0"`)
	s := w.Launch(refCols, refRows)
	s.Settle(500*time.Millisecond, 5*time.Second)
	w.Status("coder2", "idle", "here")
	apart()
	w.ReportToPerson("coder2", "oldest-from-coder2: read me first")
	apart()
	w.ReportToPerson("master", "newer-from-master")
	wantEnvelope(t, s, "two reports to the person", "✉ 2")
	s.ClickText("✉")
	s.Until(5*time.Second, "coder2's chat opens on its report", func() bool {
		left := chatLeft(s)
		for _, p := range s.FindAll("oldest-from-coder2") {
			if left > 0 && p[0] > left {
				return true
			}
		}
		return false
	})
}

// TestDrCReportReadOnceUnfolded: a report folded in the open chat stays
// unread; unfolding it, by a click or by Enter, marks it read (the person's
// answer A of 2026-12-22). A plain message shown is read at once, as before.
// Both when a message follows the report and when the report is master's last
// entry, which opening the chat with c reads on dev.
func TestDrCReportReadOnceUnfolded(t *testing.T) {
	req := forPR(t, "drC")
	for _, c := range []struct {
		how  string
		last bool // the report is master's last entry
	}{{"click", false}, {"enter", false}, {"click", true}, {"enter", true}} {
		t.Run(fmt.Sprintf("%s/last=%v", c.how, c.last), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			s := w.Launch(refCols, refRows)
			s.Settle(500*time.Millisecond, 5*time.Second)
			text := "report-head-x: the state\n\n## Done\n- hidden-until-unfolded"
			if inForce(t, "cs1") { // a short one is whole: only a long one folds
				text = "report-head-x: the state\n" + numbered("row", 24) + "\nhidden-until-unfolded"
			}
			w.ReportToPerson("master", text)
			if c.last {
				wantEnvelope(t, s, "a report", "✉ 1")
			} else {
				apart()
				w.toPerson("master", "plain-line-x") // after the report: a newer entry supersedes a plain message
				wantEnvelope(t, s, "a report and a message", "✉ 2")
			}
			s.Press("c")
			s.WaitText(5*time.Second, "report-head-x")
			s.Until(5*time.Second, "the chat is open", func() bool { return chatLeft(s) > 0 })
			wantEnvelope(t, s, "the chat is open, the report folded", "✉ 1")
			time.Sleep(1500 * time.Millisecond)
			if got := envelope(s); got != "✉ 1" {
				t.Fatalf("a folded report on screen was marked read: the envelope reads %q", got)
			}
			switch {
			case c.how == "click":
				left := chatLeft(s)
				for _, p := range s.FindAll("report-head-x") {
					if p[0] > left {
						s.Click(p[0], p[1])
						break
					}
				}
			default:
				// The composer holds a Tab for a moment and reads a key that
				// comes meanwhile as a paste: wait for History's own hint.
				if inForce(t, "uxB3") {
					s.Press("i") // beside the page, c gives the chat no keyboard
				}
				s.Press(KeyTab) // History on the newest entry
				s.WaitText(5*time.Second, "back to compose")
				if !c.last {
					s.Press(KeyUp) // up to the report
				}
				s.Press(KeyEnter) // expand
			}
			s.WaitText(5*time.Second, "hidden-until-unfolded")
			wantEnvelope(t, s, "the report is unfolded", "")
		})
	}
}

// filterAt is where the Activity tab names its filter.
func filterAt(s *Screen) (x, y int, ok bool) { return s.Find("filter: is:unread") }

// TestDrCFilterIsShownAndCleared: while a filter is on, Activity shows
// "filter: is:unread  ×" in the accent; a click on it, on either end, or Esc
// clears it.
func TestDrCFilterIsShownAndCleared(t *testing.T) {
	w := NewWorld(t, forPR(t, "drC"))
	w.Set("waiting.popup_after", `"0"`)
	s := w.Launch(refCols, refRows)
	s.Settle(500*time.Millisecond, 5*time.Second)
	w.ReportToPerson("coder", "something to filter")
	s.Press("3")
	for _, how := range []string{"text", "cross", "esc"} {
		s.Press("f")
		s.Type("is:unread")
		s.Press(KeyEnter)
		s.Until(3*time.Second, "Activity shows its filter with a cross", func() bool {
			return strings.Contains(s.Text(), "filter: is:unread  ×")
		})
		x, y, _ := filterAt(s)
		if h := Hue(s.Fg(x, y)); h == "grey" || h == "none" {
			t.Errorf("the filter is drawn %s (%v): want the accent", h, s.Fg(x, y))
		}
		switch how {
		case "text":
			s.Click(x+len("filter: "), y)
		case "cross":
			s.Click(x+len("filter: is:unread  "), y)
		case "esc":
			s.Press(KeyEsc)
		}
		s.Until(3*time.Second, how+" clears the filter", func() bool { _, _, on := filterAt(s); return !on })
		if !strings.Contains(s.Text(), "something to filter") {
			t.Errorf("%s: Activity's entries are gone with the filter", how)
		}
	}
}
