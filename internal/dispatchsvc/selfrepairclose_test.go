package dispatchsvc

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// repairHost is a fake holder for the act world with master's live terminal
// and coder's dead one; coder's snapshot names pane.
func repairHost(t *testing.T, w *actWorld, pane func(master, coder termhost.TermID) termhost.TermID) (h *fake.Host, master, coder termhost.TermID) {
	t.Helper()
	ctx := context.Background()
	h = fake.New()
	m, err := h.Start(ctx, termhost.Spec{Project: "demo", Name: "master"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := h.Start(ctx, termhost.Spec{Project: "demo", Name: "coder"})
	if err != nil {
		t.Fatal(err)
	}
	w.c.oldHost = h
	s := srReads(srT0).Snaps["coder"]
	s.Pane = string(pane(m.ID, c.ID))
	w.mu.Lock()
	w.snaps["coder"] = s
	w.mu.Unlock()
	return h, m.ID, c.ID
}

func termAlive(t *testing.T, h *fake.Host, id termhost.TermID) bool {
	t.Helper()
	ts, err := h.List(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, tm := range ts {
		if tm.ID == id {
			return tm.Alive
		}
	}
	t.Fatalf("%s not listed", id)
	return false
}

// After its proof, self-repair closes the dead agent's own terminal.
func TestSelfRepairClosesTheDeadAgentsOwnTerminal(t *testing.T) {
	w := newActWorld(t)
	h, master, coder := repairHost(t, w, func(_, coder termhost.TermID) termhost.TermID { return coder })
	w.passes(4)
	if got := strings.Join(w.ledger(), " "); got != "begin relaunched" {
		t.Fatalf("ledger %q", got)
	}
	if termAlive(t, h, coder) || !termAlive(t, h, master) {
		t.Fatalf("coder's terminal alive %v, master's %v", termAlive(t, h, coder), termAlive(t, h, master))
	}
}

// security F1b, the regression: a forged agents[coder].pane naming master's
// terminal is never closed by self-repair; the relaunch stands, and master
// is told the old terminal was not closed, and why.
func TestSelfRepairNeverClosesAnotherRolesTerminal(t *testing.T) {
	w := newActWorld(t)
	h, master, coder := repairHost(t, w, func(master, _ termhost.TermID) termhost.TermID { return master })
	w.passes(4)
	if got := strings.Join(w.ledger(), " "); got != "begin relaunched" {
		t.Fatalf("ledger %q", got)
	}
	if !termAlive(t, h, master) || !termAlive(t, h, coder) {
		t.Fatalf("master's terminal alive %v, coder's %v", termAlive(t, h, master), termAlive(t, h, coder))
	}
	msgs := w.toMaster()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "coder relaunched") || !strings.Contains(msgs[0], "named master; nothing closed") {
		t.Fatalf("master told %q", msgs)
	}
}
