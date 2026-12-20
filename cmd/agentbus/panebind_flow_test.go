package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// forgePane rewrites role's {p}:agents entry, as any agent with broker
// credentials can, so its pane names master's live terminal (pid 9090 on the
// fake holder); the process stays role's own, so every other check holds.
func forgePane(t *testing.T, w *swapWorld, role string, who bus.AgentIdent) {
	t.Helper()
	ctx := context.Background()
	w.mu.Lock()
	w.procs[9090] = 90
	w.mu.Unlock()
	w.hold("p-master", "master", 9090, 90)
	who.Pane = "p-master"
	if _, err := w.b.Status(ctx, role, "idle", "", who); err != nil {
		t.Fatal(err)
	}
	snaps, err := w.b.Agents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snaps[role].Pane != "p-master" {
		t.Fatalf("the forged pane did not land: %+v", snaps[role])
	}
}

func closedPanes(w *swapWorld) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, c := range w.calls {
		if pane, ok := strings.CutPrefix(c, "close "); ok {
			out = append(out, pane)
		}
	}
	return out
}

// security F1, the regression: a forged {p}:agents + {p}:park pair naming
// master's terminal closes nothing; the stop fails (master is told) and the
// record is not marked parked.
func TestParkStopNeverClosesAnotherRolesTerminal(t *testing.T) {
	w, d, p := parkWorld(t)
	forgePane(t, w, "security", bus.AgentIdent{PID: 6161, PIDStart: 61, Session: "session-0001"})
	r := parkStop(context.Background(), w.b, d, "tok", "security", p)
	if r.Parked || !strings.Contains(r.Failed, "named master") || len(closedPanes(w)) != 0 {
		t.Fatalf("forged pair: %+v closed %v", r, closedPanes(w))
	}
	if got := parkOf(t, w); got == nil || got.Parked {
		t.Fatalf("record %+v, want not parked", got)
	}
}

// The pop's end (the dispatcher's) and retire --forget trust the same pane:
// neither closes master's terminal, and the pop stays registered.
func TestPopEndNeverClosesAnotherRolesTerminal(t *testing.T) {
	w, d, _, _, _ := popEndWorld(t)
	forgePane(t, w, "security", bus.AgentIdent{PID: 6161, PIDStart: 61, Client: "codex", Provider: "openai", Tier: "pop"})
	snaps, _ := w.b.Agents(context.Background())
	r := popEnd(context.Background(), w.b, d, "tok", "security", snaps["security"].TS, "master")
	if r.Ended || !strings.Contains(r.Failed, "named master") || len(closedPanes(w)) != 0 || !w.registered(t, "security") {
		t.Fatalf("popEnd %+v closed %v", r, closedPanes(w))
	}
}

func TestRetireNeverClosesAnotherRolesTerminal(t *testing.T) {
	w, d := newSwapWorld(t)
	forgePane(t, w, "foureyes", bus.AgentIdent{PID: 4242, PIDStart: 7, Client: "codex", Provider: "openai"})
	var out, errw bytes.Buffer
	code := runRetire(context.Background(), w.b, d, "master", []string{"foureyes", "--reason", "done"}, &out, &errw)
	if code == 0 || !strings.Contains(errw.String(), "named master") || len(closedPanes(w)) != 0 {
		t.Fatalf("retire: %d %q closed %v", code, errw.String(), closedPanes(w))
	}
}

// swap closes the same pane before its relaunch: nothing closed, nothing
// spawned.
func TestSwapNeverClosesAnotherRolesTerminal(t *testing.T) {
	w, d := newSwapWorld(t)
	forgePane(t, w, "foureyes", bus.AgentIdent{PID: 4242, PIDStart: 7, Client: "codex", Provider: "openai"})
	code, out := w.swap(d, "foureyes", "--profile", "opus", "--now")
	if code == 0 || !strings.Contains(out, "named master") || len(w.calls) != 0 {
		t.Fatalf("swap: %d %q calls %v", code, out, w.calls)
	}
}
