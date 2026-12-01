package dispatch

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// to are the dispatcher's cmd entries to target.
func (w *popWorld) to(target string) []string {
	var out []string
	for _, m := range entries(w.t, w.r, w.b, "cmd") {
		if m.Values["from"] == dispatchFrom && m.Values["target"] == target {
			out = append(out, m.Values["command"].(string))
		}
	}
	return out
}

// cleaning-up-agents §4.3: the pass stops each intent not parked whose role is
// registered; a dropped intent tells the agent once (its process runs), a
// failure tells master once; a parked record or an unregistered role is not
// judged.
func TestParkPassTellsOncePerIntent(t *testing.T) {
	w := newPopWorld(t, "boot")
	ctx := context.Background()
	key := bus.ParkKey(w.b.Project())
	w.r.HSet(ctx, key, "security", parkRecord(testPID, testStart, ""))
	w.r.HSet(ctx, key, "ghost", parkRecord(7, 7, "")) // not registered
	var judged []string
	result := ParkStop{Dropped: []string{"request late is accepted"}, Tell: true}
	w.l.cfg.ParkStop = func(_ context.Context, token, role string, p bus.Park) ParkStop {
		judged = append(judged, role+"@"+token)
		return result
	}
	park := func() {
		snaps, _ := w.b.Agents(ctx)
		if err := w.l.parkPass(ctx, snaps); err != nil {
			t.Fatal(err)
		}
	}
	park()
	park()
	if len(judged) != 2 || judged[0] != "security@pop-holder" {
		t.Fatalf("judged %v, want security twice, never ghost", judged)
	}
	if got := w.to("security"); len(got) != 1 || !strings.Contains(got[0], "park dropped: request late is accepted") {
		t.Fatalf("to security %q, want one drop notice", got)
	}
	result = ParkStop{Failed: "closing pane w1:p3: deadline"}
	park()
	park()
	if got := w.to("master"); len(got) != 1 || !strings.Contains(got[0], "could not park security: closing pane w1:p3: deadline") {
		t.Fatalf("to master %q, want one failure", got)
	}
	judged = nil
	w.r.HSet(ctx, key, "security", parkRecord(testPID, testStart, `,"stopping":true,"parked":true`))
	park()
	if len(judged) != 0 {
		t.Fatalf("a parked record was judged: %v", judged)
	}
}

// A drop of a process no longer running (Tell false) tells nobody.
func TestParkPassTellsNobodyOfADeadProcess(t *testing.T) {
	w := newPopWorld(t, "boot")
	ctx := context.Background()
	w.r.HSet(ctx, bus.ParkKey(w.b.Project()), "security", parkRecord(testPID, testStart, ""))
	w.l.cfg.ParkStop = func(context.Context, string, string, bus.Park) ParkStop {
		return ParkStop{Dropped: []string{"1 pending (delivered, not acknowledged)"}}
	}
	snaps, _ := w.b.Agents(ctx)
	if err := w.l.parkPass(ctx, snaps); err != nil {
		t.Fatal(err)
	}
	if got := append(w.to("security"), w.to("master")...); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
}
