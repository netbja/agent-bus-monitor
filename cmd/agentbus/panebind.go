package main

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// closeBoundPane closes snap.Pane, role's terminal as {p}:agents names it,
// only once the project's holder proves that terminal is role's own (security
// F1, pane-close-binds-pid): alive, in project, named role, and the program
// the holder spawned there is snap's process or an ancestor of it, each with
// the start time recorded (the holder's for its program, the snapshot's for
// the process). {p}:agents is written by any agent with broker credentials,
// so a pane read there alone never closes a terminal. A read that fails, or a
// proof that does not hold, closes nothing.
func closeBoundPane(ctx context.Context, d swapDeps, project, role string, snap bus.AgentSnapshot) error {
	refuse := func(format string, a ...any) error {
		return fmt.Errorf("terminal %q is not proven %s's own: %s; nothing closed", snap.Pane, role, fmt.Sprintf(format, a...))
	}
	switch {
	case snap.Pane == "":
		return refuse("its snapshot names no terminal")
	case snap.PID <= 0 || snap.PIDStart == 0:
		return refuse("its snapshot has no verified process")
	case d.Terms == nil:
		return refuse("no holder to read its terminals")
	}
	terms, err := d.Terms(ctx, project)
	if err != nil {
		return refuse("the holder's terminals could not be read (%v)", err)
	}
	for _, t := range terms {
		if string(t.ID) != snap.Pane {
			continue
		}
		if why := termHosts(t, d, project, role, snap); why != "" {
			return refuse("%s", why)
		}
		return d.ClosePane(ctx, snap.Pane)
	}
	return refuse("it is not on the project's holder")
}

// termHosts is "" when t is role's own terminal in project and hosts snap's
// process, else why not.
func termHosts(t termhost.Term, d swapDeps, project, role string, snap bus.AgentSnapshot) string {
	switch {
	case !t.Alive:
		return "it has ended"
	case t.Project != project:
		return "it is of project " + t.Project
	case t.Name != role:
		return "it is named " + t.Name
	case t.PID == snap.PID:
		if t.PIDStart != snap.PIDStart {
			return fmt.Sprintf("pid %d has start %d there, %d in the snapshot", t.PID, t.PIDStart, snap.PIDStart)
		}
		return ""
	}
	if d.Ancestor == nil {
		return fmt.Sprintf("its program (pid %d) is not an ancestor of pid %d (no process table)", t.PID, snap.PID)
	}
	if _, ok := d.Ancestor([]int{t.PID}, snap.PID); !ok {
		return fmt.Sprintf("its program (pid %d) is not an ancestor of pid %d", t.PID, snap.PID)
	}
	if d.ProcStart == nil {
		return "no process table to read start times"
	}
	for _, p := range []struct {
		pid  int
		want uint64
		of   string
	}{{t.PID, t.PIDStart, "the holder's record"}, {snap.PID, snap.PIDStart, "the snapshot"}} {
		s, err := d.ProcStart(p.pid)
		if err != nil {
			return fmt.Sprintf("the start of pid %d could not be read (%v)", p.pid, err)
		}
		if s != p.want {
			return fmt.Sprintf("pid %d has start %d now, %d in %s", p.pid, s, p.want, p.of)
		}
	}
	return ""
}

// callerIsRole is nil when process pid runs under role's own terminal on
// project's holder (reviewer-codex on retro-yes-parser): termHosts' proof
// with pid as the process, its start read now. AGENT_BUS_AGENT is the
// caller's to set and {p}:agents any agent's to write; the holder's record of
// what it spawned is neither. A read that fails refuses.
func callerIsRole(ctx context.Context, d swapDeps, project, role string, pid int) error {
	refuse := func(format string, a ...any) error {
		return fmt.Errorf("this process is not proven %s's: %s", role, fmt.Sprintf(format, a...))
	}
	if d.ProcStart == nil || d.Terms == nil {
		return refuse("no holder or process table to prove it")
	}
	start, err := d.ProcStart(pid)
	if err != nil {
		return refuse("its start could not be read (%v)", err)
	}
	terms, err := d.Terms(ctx, project)
	if err != nil {
		return refuse("the holder's terminals could not be read (%v)", err)
	}
	self := bus.AgentSnapshot{PID: pid, PIDStart: start}
	for _, t := range terms {
		if t.Name == role && t.Project == project && termHosts(t, d, project, role, self) == "" {
			return nil
		}
	}
	return refuse("no live terminal of %s named %s runs it", project, role)
}
