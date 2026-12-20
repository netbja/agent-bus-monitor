package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// The background half of the turn hooks (background-work-visible step 1):
// Claude Code's Stop and SubagentStop carry background_tasks and
// session_crons (recorded in testdata/hooks); the hook reports them, cleaned,
// as its process's {p}:bgtasks record (holder-drain-auto §3.1 B: the key
// names the pid and start, the record the event's session and the hook's
// monotonic reading); SessionStart forgets it. A task's
// command line and description, a cron's prompt and every raw id stay here:
// of the command, only its program's basename leaves (bus.BgProgram).

// hookTask and hookCron are what the payload carries that the hook reads.
type hookTask struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	AgentType string `json:"agent_type"`
	Command   string `json:"command"` // read for its program's basename only
	Server    string `json:"server"`  // read for its presence only: an MCP server serves the task
}

type hookCron struct {
	ID        string `json:"id"`
	Schedule  string `json:"schedule"`
	Recurring bool   `json:"recurring"`
}

// bgReport is what one hook event reports: the cleaned lists, or drop.
// session is the event's own session_id when it is one (ValidSessionID),
// else ""; mono the hook's CLOCK_MONOTONIC reading in ms, 0 when the clock
// could not be read (holder-drain-auto §3.1 B).
type bgReport struct {
	event   string
	drop    bool
	session string
	mono    int64
	tasks   []bus.BgTask
	crons   []bus.BgCron
}

// String is the report as a test greps it for what must never leave.
func (r bgReport) String() string {
	return fmt.Sprintf("%s drop=%v session=%s mono=%d tasks=%+v crons=%+v", r.event, r.drop, r.session, r.mono, r.tasks, r.crons)
}

// bgReportOf cleans the payload's lists: ids digested, labels known or
// "other", a sub-agent's name kept when it is a name, a cron kept when its
// schedule has cron's shape. stopped is a SubagentStop's own agent_id: the
// list Claude sends with it still shows that sub-agent running, so it is
// left out (reviewer-codex; the recorded claude-subagentstop.json).
func bgReportOf(event, stopped string, tasks []hookTask, crons []hookCron) bgReport {
	r := bgReport{event: event}
	for _, t := range tasks {
		if stopped != "" && t.ID == stopped {
			continue
		}
		bt := bus.BgTask{IDHash: bus.BgIDHash(t.ID), Type: bus.BgLabel(bus.BgTaskTypes, t.Type), Status: bus.BgLabel(bus.BgTaskStatuses, t.Status), Program: bus.BgProgram(t.Command)}
		// A process of the client (dispatch-bg-tasks): a shell, or a monitor
		// no MCP server serves (Claude's Monitor runs a command).
		bt.Proc = bt.Type == "shell" || bt.Type == "monitor" && t.Server == ""
		if bt.Type == "subagent" {
			bt.AgentType = bus.BgAgentType(t.AgentType)
		}
		r.tasks = append(r.tasks, bt)
	}
	for _, c := range crons {
		if bus.BgSchedule(c.Schedule) {
			r.crons = append(r.crons, bus.BgCron{IDHash: bus.BgIDHash(c.ID), Schedule: strings.TrimSpace(c.Schedule), Recurring: c.Recurring})
		}
	}
	return r
}

// turnBg sends a report; tests replace it.
var turnBg = realTurnBg

// realTurnBg dials the broker within ctx, proves the caller's process as
// status does, and writes or drops that process's record (sendBg).
func realTurnBg(ctx context.Context, project, agent string, r bgReport) error {
	client, err := bus.ConnectContext(ctx, "")
	if err != nil {
		return err
	}
	defer client.Close()
	b, err := bus.Open(client, project)
	if err != nil {
		return err
	}
	return sendBg(ctx, b, agent, r, statusIdent(ctx))
}

// sendBg writes r on the key of who's process (pid and start), or drops that
// key (SessionStart: this process's own record, never a duplicate's).
// Unproved, nothing is written or dropped: the record must name the agent's
// own process, and no record is no proof.
func sendBg(ctx context.Context, b *bus.Bus, agent string, r bgReport, who bus.AgentIdent) error {
	if who.PID <= 0 || who.PIDStart == 0 {
		return fmt.Errorf("background tasks of %s: process not proved", agent)
	}
	p := bus.ProcID{PID: who.PID, Start: who.PIDStart}
	if r.drop {
		return b.DropBgTasks(ctx, agent, p)
	}
	return b.WriteBgTasks(ctx, agent, p, bus.BgTasks{Event: r.event, Mono: r.mono, Session: r.session, Tasks: r.tasks, Crons: r.crons})
}

// hookMono is the hook's CLOCK_MONOTONIC reading (termhost.MonoMillis, the
// clock the holder's InputAt uses); tests replace it.
var hookMono = termhost.MonoMillis

// stopReport is bgReportOf with the event's session and the clock's reading:
// an invalid session_id is left out, a failed or non-positive reading is 0.
func stopReport(event, stopped, session string, tasks []hookTask, crons []hookCron) bgReport {
	r := bgReportOf(event, stopped, tasks, crons)
	if bus.ValidSessionID(session) {
		r.session = session
	}
	if m, err := hookMono(); err == nil && m > 0 {
		r.mono = m
	}
	return r
}
