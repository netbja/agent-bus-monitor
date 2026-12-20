package main

import (
	"context"
	"strings"
	"testing"
)

// busmon-start-services (the person, 2026-12-15): busmon opened on a project
// whose services are down offers S at once, as a switch to a stopped project
// does, without a switch and without read-only: the person starts them from
// busmon instead of typing agentbus up first. Through takeSnapshot and the
// view.
func startupWorld(t *testing.T, env map[string]string, dispatch string) *restartWorld {
	t.Helper()
	w := &restartWorld{done: make(chan error, 1)}
	st := newShared("charlie", busmonSettings{})
	st.dispatch = dispatch
	m := step(t, fixtureShell(t, 140, 40), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if m.cfg.from != "" {
		t.Fatalf("fixture opened by a switch (from %q)", m.cfg.from)
	}
	m.cfg.getenv = func(k string) string { return env[k] }
	m.cfg.ancestor = func(context.Context) (string, error) { return "", nil }
	m.cfg.sleepLog = func(p string) string { return "/state/agentbus/" + p + "/services.log" }
	m.cfg.sleepRunner = func(args []string, log string) (<-chan error, error) {
		w.runs = append(w.runs, args)
		w.logs = append(w.logs, log)
		return w.done, nil
	}
	w.m = m
	return w
}

func underHeader(m Model) string {
	return strings.Split(m.grid().plain(), "\n")[m.layout.Header.H]
}

func TestStartupOffersStartWhenServicesDown(t *testing.T) {
	for _, d := range []string{"down", "stopped", "failed", "gave-up"} {
		w := startupWorld(t, nil, d)
		row := underHeader(w.m)
		if !strings.Contains(row, "services down") || !strings.Contains(row, "S start services") {
			t.Errorf("dispatch %s: the row under the header %q does not offer S", d, row)
		}
		if strings.Contains(row, "read-only") || strings.Contains(row, "back to") || w.m.readOnly() {
			t.Errorf("dispatch %s: opened directly, the project is not read-only: row %q, readOnly %v", d, row, w.m.readOnly())
		}
	}
	for _, d := range []string{"ready", ""} { // running, or not known yet: no offer
		w := startupWorld(t, nil, d)
		if row := underHeader(w.m); strings.Contains(row, "start services") {
			t.Errorf("dispatch %q: offered S: %q", d, row)
		}
	}
}

func TestStartupStartAsksThenRuns(t *testing.T) {
	w := startupWorld(t, nil, "down")
	w.press(t, 'S')
	if len(w.runs) != 0 {
		t.Fatal("ran before y")
	}
	if !strings.Contains(dialogText(w.m), "agentbus --project agent-bus-monitor service start") {
		t.Fatalf("question %q", dialogText(w.m))
	}
	w.press(t, 'y')
	if len(w.runs) != 1 || strings.Join(w.runs[0], " ") != "--project agent-bus-monitor service start" {
		t.Fatalf("runs %v", w.runs)
	}
	if len(w.logs) != 1 || w.logs[0] != "/state/agentbus/agent-bus-monitor/services.log" {
		t.Fatalf("logs %v", w.logs)
	}
	// one run at a time: a second S while it runs asks nothing
	w.m.ui.flash = ""
	w.press(t, 'S')
	if !strings.Contains(w.m.ui.flash, "already running") {
		t.Fatalf("second S: flash %q", w.m.ui.flash)
	}
	w.press(t, 'y')
	if len(w.runs) != 1 {
		t.Fatalf("second S ran: %v", w.runs)
	}
}

// In an agent's environment busmon asks nothing and runs nothing.
func TestStartupStartRefusedForAnAgent(t *testing.T) {
	w := startupWorld(t, map[string]string{"AGENT_BUS_AGENT": "coder"}, "down")
	w.press(t, 'S')
	if w.m.ui.sleepAsk != nil || !strings.Contains(w.m.ui.flash, "not coder's") {
		t.Fatalf("asked %v, flash %q", w.m.ui.sleepAsk != nil, w.m.ui.flash)
	}
	w.press(t, 'y')
	if len(w.runs) != 0 {
		t.Fatalf("ran %v", w.runs)
	}
}

// A paused project opened directly with its services down names S, as a
// switched one does, but not read-only.
func TestStartupPausedServicesDown(t *testing.T) {
	st := newShared("charlie", busmonSettings{})
	st.dispatch, st.pause = "down", pausedRecord()
	m := step(t, fixtureShell(t, 140, 40), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	row, _ := bannerRow(m)
	if !strings.Contains(row, "PAUSED") || !strings.Contains(row, "S start services") || strings.Contains(row, "read-only") {
		t.Errorf("banner %q", row)
	}
}
