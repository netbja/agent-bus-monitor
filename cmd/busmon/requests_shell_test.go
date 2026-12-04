package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// reqShell is the fixture shell on the Requests tab, its facts the spec's
// fixture (reqFixture): the cmd stream, the request, the gates, each
// target's cursor and the held reviewer.
func reqShell(t *testing.T, w, h int, fw *fakeWriter) Model {
	t.Helper()
	in := reqFixture(shellNow)
	cfg := shellConfig{project: "agent-bus-monitor", self: "charlie"}
	if fw != nil {
		cfg.w = fw
	}
	m := newShell(cfg)
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	snap := shellFixture(shellNow)
	snap.asks, snap.pause, snap.personGates = nil, nil, nil
	snap.cmdHistory, snap.requests, snap.threads = in.cmds, in.reqs, nil
	agents := map[string]*agentState{}
	for _, n := range []string{"master", "sentinel", "coder", "foureyes", "ui-kimi", "reviewer-codex"} {
		a := &agentState{state: "idle", stateAt: shellNow, judgedAt: shellNow, registered: true}
		if d, ok := in.delivery[n]; ok {
			a.delivered, a.deliveryOK = d.lastDelivered, true
		}
		a.gates, a.held = in.gates[n], in.held[n]
		agents[n] = a
	}
	snap.agents = agents
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	m.ui.now.filter = "all" // r, F2: every thread (busmon-three-tabs §9)
	m.focusTab(PanelNow)
	m.refresh()
	return m
}

func rowKeys(m Model) []string {
	var out []string
	for _, it := range m.lists.now.items {
		if it.Selectable {
			out = append(out, it.Key)
		}
	}
	return out
}

func hasKey(m Model, prefix string) string {
	for _, k := range rowKeys(m) {
		if strings.HasPrefix(k, prefix) {
			return k
		}
	}
	return ""
}
