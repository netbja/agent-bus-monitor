package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/lifecycle"
	"github.com/netbja/agent-bus-monitor/service"
)

// team-start-proposal (master 1797695028946-0; reboot-resume §4, narrowed:
// no {p}:reboot, no verdict, no counter): when the project's holder answers
// and no agent of it has a terminal, busmon proposes once to start the
// team, agentbus up <p> --resume, as the person would from their shell.
// Never without their yes; busmon.propose_team_start turns it off. Unlike
// services.start_at_login, which starts dispatch and missions at login with
// no agent and no person, this starts the agents, on the person's word.

// runStopIn is the cause of a stop the person made in dir's run.json
// (lifecycle.CauseDown, lifecycle.CauseSuspend); "" for anything else: a
// clean shutdown by signal, a running record, no file or an unreadable one.
func runStopIn(dir string) string {
	rec, err := lifecycle.ReadRun(dir)
	if err != nil || rec.State != lifecycle.Stopped {
		return ""
	}
	if rec.Cause == lifecycle.CauseDown || rec.Cause == lifecycle.CauseSuspend {
		return rec.Cause
	}
	return ""
}

// localRunStopOf reads project's run.json on this machine; nil when its
// state directory cannot be named.
func localRunStopOf(project string, getenv func(string) string) func() string {
	p, err := service.PathsFrom(getenv)
	if err != nil {
		return nil
	}
	dir := p.StateDir(project)
	return func() string { return runStopIn(dir) }
}

// readRunStop refreshes st.runStop from its reader.
func readRunStop(st *shared) {
	if st.runStopOf == nil {
		return
	}
	cause := st.runStopOf()
	st.mu.Lock()
	st.runStop = cause
	st.mu.Unlock()
}

// teamUp: an agent of the project has a live terminal on its holder.
func teamUp(s snapshot) bool {
	for _, a := range s.agents {
		if a != nil && a.host.live {
			return true
		}
	}
	return false
}

// teamDown: the holder answered (a missing terminal means one, item 22),
// an agent is known and none has a terminal, and the person did not stop
// the project (agentbus down, suspend: run.json).
func teamDown(s snapshot) bool {
	if s.runStop != "" || teamUp(s) {
		return false
	}
	for n, a := range s.agents {
		if a != nil && n != s.person && a.host.termsRead {
			return true
		}
	}
	return false
}

// teamStartArgs is the proposal's run: up as the person runs it.
func (m Model) teamStartArgs() []string { return []string{"up", m.cfg.project, "--resume"} }

// teamStartCommand is the run as the person would type it.
func (m Model) teamStartCommand() string { return "agentbus up " + m.cfg.project + " --resume" }

// teamDeclined: the person said Not now in this episode and the team is
// still down; the alert row keeps the command.
func (m Model) teamDeclined() bool {
	return m.ui.teamAsked && m.ui.teamNotNow && m.cfg.settings.ProposeTeamStart && teamDown(m.snap)
}

// proposeTeamStart runs at each refresh: a team seen up ends the episode;
// a team down, the option on, is asked once, when nothing else holds the
// screen (a dialog, an input, a page), never for an agent's busmon or a
// read-only one.
func (m *Model) proposeTeamStart() {
	if teamUp(m.snap) {
		m.ui.teamAsked, m.ui.teamNotNow = false, false
		return
	}
	if m.ui.teamAsked || !m.cfg.settings.ProposeTeamStart || !teamDown(m.snap) {
		return
	}
	if !m.screenFree() || m.ui.sleepRun != nil || m.readOnly() {
		return
	}
	args := m.teamStartArgs()
	m.ui.teamAsked = true // an agent's busmon is not asked again either
	if why := agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "starting the team", m.teamStartCommand()); why != "" {
		return
	}
	m.ui.sleepAsk = &sleepAsk{verb: "start team", args: args}
	m.openConfirm(&confirmDialog{Title: "Start the team of " + m.cfg.project + "?",
		Body: []string{"The holder runs but no agent of " + m.cfg.project + " has a terminal.", m.teamStartCommand() + ", as from your shell"},
		Yes:  "Start", No: "Not now",
		OnYes: func(m *Model) tea.Cmd { return m.runSleepAsk() },
		OnNo: func(m *Model) tea.Cmd {
			m.ui.sleepAsk, m.ui.teamNotNow = nil, true
			m.ui.flash, m.ui.flashErr = "not started: "+m.teamStartCommand()+" when you want it", false
			return nil
		}})
}

// screenFree: nothing holds the screen, so a proposal takes no key meant
// for something else: the shell's panels (no page, input, compose window or
// chat, tour), no dialog and no popup (typing's list).
func (m *Model) screenFree() bool {
	u := &m.ui
	if u.dialog != nil || u.about != nil || u.wt != nil || u.pausePopup != nil || u.merge != nil || u.promote != nil ||
		u.acl != nil || u.base != nil || m.cleanupOn() || u.reminder != nil || u.askChoose != nil || u.del != nil {
		return false
	}
	return m.mode() == ModeShell
}
