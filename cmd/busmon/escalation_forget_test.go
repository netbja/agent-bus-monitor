package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// stale-queue-drain step 0 (spec §1, §5 step 0): the cause of the person's
// stale "security" alert of 2026-12-12, proved through takeSnapshot and the
// view before any code. An escalated agent that then speaks hides its
// escalation ("the agent spoke since"); once the dispatcher forgets it (its
// snapshot deleted, HDEL {p}:agents), nothing hides that escalation any more,
// and its twelve-hour-old text comes back as an alert. Step 1 (§2) adds the
// `resolved` cmd that ends it.
func TestForgottenAgentEscalationComesBack(t *testing.T) {
	pinLocal(t)
	now := shellNow
	esc := msID(now.Add(-12 * time.Hour))
	const text = "security: agent unknown, escalating; 3 waiting, oldest 1797066677494-0"
	st := newShared("charlie", busmonSettings{})
	st.pilot = "master"
	st.agents["master"] = &agentState{state: "working", stateAt: now, lastSeen: now, registered: true}
	st.agents["security"] = &agentState{state: "idle", stateAt: now.Add(-10 * time.Hour), lastSeen: now.Add(-10 * time.Hour), registered: true}
	st.cmdHistory = []bus.Event{{ID: esc, Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "security", Message: text}}

	shown := func() []string {
		t.Helper()
		m := step(t, fixtureShell(t, 160, 45), pollMsg{snap: takeSnapshot(st, now), at: now})
		var hits []string
		for _, a := range m.alerts() {
			if s := a.text(); strings.Contains(s, "security: agent unknown") {
				hits = append(hits, s)
			}
		}
		return hits
	}

	if hits := shown(); len(hits) != 0 {
		t.Fatalf("security spoke after its escalation, yet the alert shows: %q", hits)
	}
	delete(st.agents, "security") // the dispatcher's forget: retire … forgot
	hits := shown()
	if len(hits) != 1 || !strings.Contains(hits[0], "3 waiting") {
		t.Fatalf("after the forget the 12h-old escalation should come back once (today's behaviour, spec §1): %q", hits)
	}
}
