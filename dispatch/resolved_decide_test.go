package dispatch

import (
	"testing"
	"time"
)

// stale-queue-drain §2 (master's ruling on step 1): Decide says when an
// escalation has ended, so the loop sends `resolved`: the agent's own
// progress, an identity change, a pane-cause re-arm. A reset caused only by a
// new message is no end (the agent did nothing): EscEnded false, and the loop
// carries esc_id for a later end.
func TestDecideSaysWhenAnEscalationEnded(t *testing.T) {
	esc := func() Input {
		w := mark(3, "true", 1)
		w.HighID, w.EscID = "1000-0", "500-0"
		return Input{Obligation: owed(), Snap: snap(), In: ready(), Wake: w, SinceWake: 2 * time.Minute, OldestAge: 30 * time.Minute}
	}
	cases := []struct {
		name  string
		edit  func(*Input)
		ended bool
		reset bool
	}{
		{"same obligation, nothing new", func(*Input) {}, false, false},
		{"progress", func(x *Input) { x.Obligation.LastDelivered = "950-0" }, true, true},
		{"identity change", func(x *Input) { x.Snap.PID = 101 }, true, true},
		{"new message only", func(x *Input) { x.Obligation.HighID, x.Obligation.Unread = "2000-0", 2 }, false, true},
		{"new message and progress", func(x *Input) {
			x.Obligation.HighID, x.Obligation.Unread, x.Obligation.LastDelivered = "2000-0", 2, "950-0"
		}, true, true},
		{"pane cause ended (re-arm)", func(x *Input) { x.Wake.EscCause = "agent blocked" }, true, true},
		{"pane cause still there", func(x *Input) {
			x.Wake.EscCause = "agent blocked"
			x.In.State = "blocked"
		}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := esc()
			c.edit(&x)
			d := Decide(testPolicy, x)
			if d.EscEnded != c.ended || d.ResetTries != c.reset {
				t.Fatalf("EscEnded %v ResetTries %v (%s), want %v %v", d.EscEnded, d.ResetTries, d.Reason, c.ended, c.reset)
			}
		})
	}
}
