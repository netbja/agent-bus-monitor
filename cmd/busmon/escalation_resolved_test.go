package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// stale-queue-drain §2 (step 1): busmon hides an escalation once a later
// `resolved` names it (ref), whether or not the agent is still registered;
// an escalation for a gone agent with no `resolved` still shows (a pane gone
// with a queue is a real alarm); a `resolved` whose ref names no escalation
// busmon holds is ignored. Through takeSnapshot and the shell's alerts().
func TestResolvedHidesItsEscalation(t *testing.T) {
	pinLocal(t)
	now := shellNow
	esc := msID(now.Add(-12 * time.Hour))
	const text = "security: agent unknown, escalating; 3 waiting, oldest 1797066677494-0"
	escalation := bus.Event{ID: esc, Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "security", Message: text}
	resolved := func(at time.Time, ref string) bus.Event {
		return bus.Event{ID: msID(at), Kind: "cmd", Type: bus.CmdResolved, From: "dispatch", Target: "master", Agent: "security",
			Ref: ref, NoWake: true, Message: "security: escalation " + ref + " resolved"}
	}
	shown := func(cmds ...bus.Event) []string {
		t.Helper()
		st := newShared("charlie", busmonSettings{})
		st.pilot = "master"
		st.agents["master"] = &agentState{state: "working", stateAt: now, lastSeen: now, registered: true}
		st.cmdHistory = cmds // security is not registered: forgotten
		m := step(t, fixtureShell(t, 160, 45), pollMsg{snap: takeSnapshot(st, now), at: now})
		var hits []string
		for _, a := range m.alerts() {
			if s := a.text(); strings.Contains(s, "security: agent unknown") {
				hits = append(hits, s)
			}
		}
		return hits
	}

	if hits := shown(escalation); len(hits) != 1 {
		t.Fatalf("a gone agent's escalation with no resolved must still show once: %q", hits)
	}
	if hits := shown(escalation, resolved(now.Add(-time.Hour), esc)); len(hits) != 0 {
		t.Errorf("a later resolved naming the escalation must hide it: %q", hits)
	}
	if hits := shown(escalation, resolved(now.Add(-time.Hour), msID(now.Add(-20*time.Hour)))); len(hits) != 1 {
		t.Errorf("a resolved naming another escalation must not hide this one: %q", hits)
	}
	if hits := shown(escalation, resolved(now.Add(-13*time.Hour), esc)); len(hits) != 1 {
		t.Errorf("a resolved older than the escalation it names must not hide it: %q", hits)
	}
	forged := resolved(now.Add(-time.Hour), esc)
	forged.From = "coder" // reviewer-codex r2: only the dispatcher's resolved counts
	if hits := shown(escalation, forged); len(hits) != 1 {
		t.Errorf("a resolved not from dispatch must not hide the escalation: %q", hits)
	}
	if hits := shown(escalation, resolved(now.Add(-time.Hour), "")); len(hits) != 1 {
		t.Errorf("a resolved with no ref must not hide anything: %q", hits)
	}
	// A newer escalation after the resolved one is a new alarm.
	newer := escalation
	newer.ID = msID(now.Add(-30 * time.Minute))
	if hits := shown(escalation, resolved(now.Add(-time.Hour), esc), newer); len(hits) != 1 {
		t.Errorf("a newer escalation after a resolved one must show: %q", hits)
	}
}
