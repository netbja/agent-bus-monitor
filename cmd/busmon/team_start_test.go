package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/lifecycle"
)

// team-start-proposal (master 1797695028946-0, reboot-resume §4 narrowed):
// when the holder answers and no agent of the project has a terminal, busmon
// proposes once to start the team, agentbus up <p> --resume, on the
// person's yes; busmon.propose_team_start turns it off.

var teamNow = time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC)

// teamWorld is busmon on project demo whose holder answered with no
// terminal for coder or master: the team is down. edit changes the shared
// state the poller would have read before the first snapshot.
func teamWorld(t *testing.T, env map[string]string, edit func(*shared)) (*restartWorld, *shared) {
	t.Helper()
	st := &shared{agents: map[string]*agentState{
		"coder":  {state: "idle", stateAt: teamNow.Add(-time.Hour), registered: true, host: hostFacts{termsRead: true}},
		"master": {state: "idle", stateAt: teamNow.Add(-time.Hour), registered: true, host: hostFacts{termsRead: true}},
	}}
	if edit != nil {
		edit(st)
	}
	w := &restartWorld{done: make(chan error, 1)}
	m := fixtureShell(t, 140, 40)
	m.cfg.project = "demo"
	m.cfg.getenv = func(k string) string { return env[k] }
	m.cfg.ancestor = func(context.Context) (string, error) { return "", nil }
	m.cfg.sleepLog = func(p string) string { return "/state/agentbus/" + p + "/suspend.log" }
	m.cfg.sleepRunner = func(args []string, log string) (<-chan error, error) {
		w.runs = append(w.runs, args)
		w.logs = append(w.logs, log)
		return w.done, nil
	}
	m.cfg.settings.ProposeTeamStart = true
	w.m = m
	w.poll(t, st)
	return w, st
}

// poll delivers a snapshot of st, as the poller's tick does.
func (w *restartWorld) poll(t *testing.T, st *shared) {
	t.Helper()
	w.m = step(t, w.m, pollMsg{snap: takeSnapshot(st, teamNow), at: teamNow})
}

func teamProposed(m Model) bool { return strings.HasPrefix(dialogText(m), "Start the team of demo?") }

// Team down, the option on: the dialog names what it runs; Start runs
// agentbus up demo --resume in the project's log, nothing before the yes.
func TestTeamStartProposedWhenDown(t *testing.T) {
	w, _ := teamWorld(t, nil, nil)
	want := "Start the team of demo? The holder runs but no agent of demo has a terminal. agentbus up demo --resume, as from your shell"
	if dialogText(w.m) != want {
		t.Fatalf("dialog %q, want %q", dialogText(w.m), want)
	}
	if d := w.m.ui.dialog; d.Yes != "Start" || d.No != "Not now" || d.focusYes {
		t.Errorf("buttons %q/%q, yes focused %v: want Start / Not now, the safe one focused", d.Yes, d.No, d.focusYes)
	}
	if len(w.runs) != 0 {
		t.Fatalf("ran before the yes: %v", w.runs)
	}
	w.press(t, 'y')
	if len(w.runs) != 1 || strings.Join(w.runs[0], " ") != "up demo --resume" || w.logs[0] != "/state/agentbus/demo/suspend.log" {
		t.Fatalf("runs %v logs %v, want one up demo --resume in demo's log", w.runs, w.logs)
	}
	if a := teamAlert(w.m); a != "" {
		t.Errorf("after Start the alert row says %q", a)
	}
}

// One live terminal is a team up: nothing proposed.
func TestTeamStartNotProposedWhenUp(t *testing.T) {
	w, _ := teamWorld(t, nil, func(st *shared) { st.agents["coder"].host.live = true })
	if dialogText(w.m) != "" {
		t.Fatalf("proposed with coder's terminal live: %q", dialogText(w.m))
	}
}

// The option off: nothing proposed, nothing in the alerts.
func TestTeamStartOptionOff(t *testing.T) {
	w, st := teamWorld(t, nil, func(st *shared) { st.agents["coder"].host.live = true })
	w.m.cfg.settings.ProposeTeamStart = false
	st.agents["coder"].host.live = false
	w.poll(t, st)
	if dialogText(w.m) != "" || teamAlert(w.m) != "" {
		t.Fatalf("option off: dialog %q, alert %q", dialogText(w.m), teamAlert(w.m))
	}
}

// teamAlert is the alert row's team line, "" when none.
func teamAlert(m Model) string {
	for _, l := range m.alerts() {
		if s := plainOf(l); strings.Contains(s, "team down") {
			return s
		}
	}
	return ""
}

// Not now runs nothing and is not asked again while the team stays down:
// the alert row keeps the command, as text. Once the team was seen up, a
// new down is a new episode, asked again.
func TestTeamStartNotNowIsOnePerEpisode(t *testing.T) {
	w, st := teamWorld(t, nil, nil)
	if !teamProposed(w.m) {
		t.Fatal("not proposed")
	}
	if a := teamAlert(w.m); a != "" {
		t.Fatalf("the alert row says %q while the question is open", a)
	}
	w.press(t, 'n')
	if len(w.runs) != 0 || w.m.ui.dialog != nil {
		t.Fatalf("Not now: runs %v, dialog %q", w.runs, dialogText(w.m))
	}
	w.poll(t, st)
	if dialogText(w.m) != "" {
		t.Fatalf("asked again in the same episode: %q", dialogText(w.m))
	}
	if a := teamAlert(w.m); !strings.Contains(a, "agentbus up demo --resume") {
		t.Errorf("after Not now the alert row says %q, want the command", a)
	}
	w.m.cfg.settings.ProposeTeamStart = false // turned off live: the alert row drops it too
	w.poll(t, st)
	if a := teamAlert(w.m); a != "" {
		t.Errorf("option off after Not now: the alert row says %q", a)
	}
	w.m.cfg.settings.ProposeTeamStart = true
	st.agents["master"].host.live = true
	w.poll(t, st)
	if dialogText(w.m) != "" || teamAlert(w.m) != "" {
		t.Fatalf("team up: dialog %q, alert %q", dialogText(w.m), teamAlert(w.m))
	}
	st.agents["master"].host.live = false
	w.poll(t, st)
	if !teamProposed(w.m) {
		t.Fatalf("a new down after the team was up is not asked: %q", dialogText(w.m))
	}
}

// The person stopped it (agentbus down) or suspended it: run.json says so,
// and nothing is proposed against that choice (a suspend keeps Z).
func TestTeamStartNotProposedAfterADeliberateStop(t *testing.T) {
	for _, cause := range []string{lifecycle.CauseDown, lifecycle.CauseSuspend} {
		w, _ := teamWorld(t, nil, func(st *shared) { st.runStop = cause })
		if dialogText(w.m) != "" || teamAlert(w.m) != "" {
			t.Errorf("stopped by %s: dialog %q, alert %q", cause, dialogText(w.m), teamAlert(w.m))
		}
	}
}

// No holder answered (another host, the holder down): a missing terminal
// proves nothing, nothing is proposed; nor with no agent known at all.
func TestTeamStartNeedsTheHolderAndAnAgent(t *testing.T) {
	w, _ := teamWorld(t, nil, func(st *shared) {
		for _, a := range st.agents {
			a.host.termsRead = false
		}
	})
	if dialogText(w.m) != "" {
		t.Fatalf("proposed with no holder answer: %q", dialogText(w.m))
	}
	w, _ = teamWorld(t, nil, func(st *shared) { st.agents = map[string]*agentState{} })
	if dialogText(w.m) != "" {
		t.Fatalf("proposed with no agent: %q", dialogText(w.m))
	}
}

// A busmon an agent started runs nothing for the person: no proposal, and
// read-only (a stopped project reached by a switch, S's case) none either.
func TestTeamStartRefusedForAnAgentAndReadOnly(t *testing.T) {
	w, _ := teamWorld(t, map[string]string{"AGENT_BUS_AGENT": "coder"}, nil)
	if dialogText(w.m) != "" {
		t.Fatalf("an agent's busmon proposes: %q", dialogText(w.m))
	}
	w.press(t, 'y')
	if len(w.runs) != 0 {
		t.Fatalf("an agent's busmon ran %v", w.runs)
	}
	w, st := teamWorld(t, nil, func(st *shared) { st.agents["coder"].host.live = true })
	w.m.cfg.from, st.dispatch = "trading", "down"
	st.agents["coder"].host.live = false
	w.poll(t, st)
	if teamProposed(w.m) {
		t.Fatal("proposed on a read-only project")
	}
}

// Another dialog open: the proposal waits for it to close, never replaces it.
func TestTeamStartWaitsForAnOpenDialog(t *testing.T) {
	w, st := teamWorld(t, nil, func(st *shared) { st.agents["coder"].host.live = true })
	w.m.openConfirm(&confirmDialog{Title: "Other question", Yes: "Yes", No: "No"})
	st.agents["coder"].host.live = false
	w.poll(t, st)
	if !strings.HasPrefix(dialogText(w.m), "Other question") {
		t.Fatalf("the open dialog was replaced: %q", dialogText(w.m))
	}
	w.press(t, 'n')
	w.poll(t, st)
	if !teamProposed(w.m) {
		t.Fatalf("not proposed once the other dialog closed: %q", dialogText(w.m))
	}
}

// localRunStop reads run.json: the cause of a stop the person made (down,
// suspend), "" for a clean shutdown by signal, a running record, or no file.
func TestLocalRunStopReadsTheRunRecord(t *testing.T) {
	for _, c := range []struct {
		name  string
		write func(dir string) error
		want  string
	}{
		{"down", func(d string) error { return lifecycle.Stopping(d, "b1", lifecycle.CauseDown, teamNow) }, lifecycle.CauseDown},
		{"suspend", func(d string) error { return lifecycle.Stopping(d, "b1", lifecycle.CauseSuspend, teamNow) }, lifecycle.CauseSuspend},
		{"signal", func(d string) error { // only over a running record of the same boot
			if err := lifecycle.Started(d, "b1", teamNow); err != nil {
				return err
			}
			return lifecycle.Signalled(d, "b1", teamNow)
		}, ""},
		{"running, a cause left", func(d string) error { // only a stop counts, whatever the file says
			return os.WriteFile(filepath.Join(d, lifecycle.RunFile), []byte(`{"boot":"b1","state":"running","cause":"down","at":"x"}`), 0o600)
		}, ""},
		{"running", func(d string) error { return lifecycle.Started(d, "b1", teamNow) }, ""},
		{"no file", func(string) error { return nil }, ""},
	} {
		dir := t.TempDir()
		if err := c.write(dir); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if rec, err := lifecycle.ReadRun(dir); c.name == "signal" && (err != nil || rec.Cause != lifecycle.CauseSignal) {
			t.Fatalf("fixture: run.json %+v %v, want stopped by signal", rec, err)
		}
		if got := runStopIn(dir); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// busmon.propose_team_start: a busmon setting of the Attention group, on by
// default, the file's false read, a row on the page, applied live.
func TestProposeTeamStartSetting(t *testing.T) {
	k, ok := config.Lookup("busmon.propose_team_start")
	if !ok || k.Kind != config.Bool || k.Default != true || k.ReadBy != "busmon" || k.Group() != config.GroupAttention || k.Applies() != config.AppliesLive {
		t.Fatalf("registered %v: %+v group %q applies %v", ok, k, k.Group(), k.Applies())
	}
	if got := loadBusmonSettings(settingsDir(t, "", "", nil), settingsFlags{}); !got.ProposeTeamStart {
		t.Fatal("not on by default")
	}
	off := settingsDir(t, "[busmon]\npropose_team_start = false\n", "", nil)
	if got := loadBusmonSettings(off, settingsFlags{}); got.ProposeTeamStart {
		t.Fatal("the file's false not read")
	}
	if settingLabels["busmon.propose_team_start"] == "" || settingHelps["busmon.propose_team_start"] == "" {
		t.Fatal("no label or help on the page")
	}
	mm := &Model{cfg: shellConfig{getenv: off}}
	mm.cfg.settings.ProposeTeamStart = true
	if w := mm.applySettings("busmon.propose_team_start"); w != "applied and saved" || mm.cfg.settings.ProposeTeamStart {
		t.Fatalf("apply: %q %v", w, mm.cfg.settings.ProposeTeamStart)
	}
}
