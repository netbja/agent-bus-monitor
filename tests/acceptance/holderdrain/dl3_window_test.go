package holderdrain

import (
	"strings"
	"testing"
	"time"
)

// Step dl3 (docs/superpowers/specs/2027-01-01-drain-line-design.md §5): the two
// keys of the window that reach agents. The rest of it is held by
// tests/acceptance/busmon.

// clickStill is Click once text has kept its place for a second: an alert that
// comes at the start moves the rows under it.
func (p *Panel) clickStill(text string) {
	p.w.t.Helper()
	place := func() int { return strings.Index(p.Text(), text) }
	last, since := place(), time.Now()
	p.w.Until(30*time.Second, text+" keeps its place", func() bool {
		if now := place(); now != last || now < 0 {
			last, since = now, time.Now()
		}
		return time.Since(since) > time.Second
	})
	p.Click(text)
}

// t opens the terminal of the agent chosen.
func TestDl3TheTerminalOfTheOneChosen(t *testing.T) {
	w := NewWorld(t, "dl3")
	w.Team()
	w.Declare("coder", "working")
	w.Declare("docs", "working")
	p := w.Busmon()
	d := w.Drain()
	w.Recorded("master", "moved", "")
	p.Until("two are waited for", `Update .*1 of 3 moved.*waiting for coder, docs`)
	p.clickStill("waiting for")
	p.Until("the window", `Update of the agents`)
	p.Type("\x1b[B") // down: docs
	p.Until("docs is chosen", `▌ ?docs`)
	p.Type("t")
	p.Until("docs' terminal is open", `docs · Ctrl-C goes to the agent`)
	if strings.Contains(p.Text(), "Update of the agents") {
		t.Errorf("busmon is still drawn:\n%s", p.Text())
	}
	p.Type("\x1b[24~") // F12, then d: the way out its last row names
	p.Type("d")
	p.Until("busmon is back", `Update .*1 of 3 moved`)
	w.Declare("coder", "idle")
	w.Declare("docs", "idle")
	d.Ends(0)
}

// s on a failure looks, then asks: pressed twelve times it starts nothing. The
// yes alone does.
func TestDl3StartAgainOnlyAsks(t *testing.T) {
	w := NewWorld(t, "dl3")
	w.Team()
	sessions := w.Sessions(team...)
	w.Fails("coder", 2)
	w.Drain().Ends(1)
	p := w.Busmon()
	p.Until("the failure", `✗ Update .*coder`)
	p.clickStill("✗ Update")
	p.Until("the window", `start again`)
	for range 12 {
		p.Type("s")
	}
	if d := p.Asks(); !strings.Contains(d, "docs") || !strings.Contains(d, "agentbus holder drain "+w.Project) {
		t.Errorf("s opened another question:\n%s", d)
	}
	w.Never(2*time.Second, "s started a drain", func() bool { return len(w.Drains()) > 0 })
	p.Type("y")
	p.Until("coder is still told: it has no terminal", `✗ Update .*2 of 2 moved.*coder: stopped by an earlier update`)
	delete(sessions, "coder")
	w.Drained()
	w.Moved(sessions)
}

// While the window is open busmon asks nothing: the row and the window say that
// a yes is needed, and the question comes once it is closed.
func TestDl3TheQuestionWaitsForTheWindow(t *testing.T) {
	w, p := askedTeam(t, "dl3")
	p.Until("the update runs", `[↻!] Update `)
	p.Palette("drain")
	p.Until("the window", `Update of the agents`)
	w.Drained()
	p.Until("the yes is asked for", needsYes)
	p.staysAsked(12 * time.Second)
	if p.Dialog() != "" {
		t.Errorf("the question is over the window:\n%s", p.Text())
	}
	p.Until("the window says it", `once this window is closed`)
	p.Type("\x1b")
	p.Asks()
	p.Until("it is still asked for", needsYes)
}
