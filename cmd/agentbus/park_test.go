package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
)

type parkCalls struct {
	work, intent, status int
	role, report, by     string
	who                  bus.AgentIdent
	state, msg           string
}

func parkTestDeps(agent string, c *parkCalls, work dispatchsvc.ParkWork, workErr, intentErr error) parkDeps {
	ident := bus.AgentIdent{PID: 42, PIDStart: 7, Session: "s1"}
	return parkDeps{
		Getenv: func(k string) string {
			if k == "AGENT_BUS_AGENT" {
				return agent
			}
			return ""
		},
		Work:  func(_ context.Context, role string) (dispatchsvc.ParkWork, error) { c.work++; return work, workErr },
		Ident: func(context.Context) bus.AgentIdent { return ident },
		Intent: func(_ context.Context, role, report string, who bus.AgentIdent, by, build string) (bus.Park, error) {
			c.intent++
			c.role, c.report, c.by, c.who = role, report, by, who
			return bus.Park{Report: report}, intentErr
		},
		Status: func(_ context.Context, agent, state, msg string, who bus.AgentIdent) error {
			c.status++
			c.state, c.msg = state, msg
			return nil
		},
		Build: "v0.36.0",
	}
}

// cleaning-up-agents §4.2: the agent parks itself: check 3 (its own git) is
// run here, checks 1, 2, 4 and 5 by ParkIntent's script, with its own
// identity as status reads it; then it declares idle "parked".
func TestParkRecordsTheIntent(t *testing.T) {
	var c parkCalls
	var out, errb bytes.Buffer
	code := runPark(context.Background(), parkTestDeps("coder", &c, dispatchsvc.ParkWork{}, nil, nil), []string{"coder", "--report", "1796000000000-0"}, &out, &errb)
	if code != 0 || c.work != 1 || c.intent != 1 || c.status != 1 {
		t.Fatalf("code %d, calls %+v, stderr %s", code, c, errb.String())
	}
	if c.role != "coder" || c.report != "1796000000000-0" || c.by != bus.ParkBySelf || c.who.PID != 42 || c.state != "idle" || c.msg != "parked" {
		t.Fatalf("calls %+v", c)
	}
	if !strings.Contains(out.String(), "end your turn") {
		t.Fatalf("stdout %q", out.String())
	}
}

// Refused on the first check that fails, nothing written (§4.2).
func TestParkRefusals(t *testing.T) {
	lose := dispatchsvc.ParkWork{Dirty: []string{"/wt/x"}, Unpushed: []string{"coder/x"}, Stashes: []string{"On coder/x: wip"}}
	for name, c := range map[string]struct {
		agent     string
		args      []string
		work      dispatchsvc.ParkWork
		workErr   error
		intentErr error
		says      []string
		intent    bool
	}{
		"another agent":       {agent: "coder2", args: []string{"coder", "-r", "1-0"}, says: []string{"parks itself"}},
		"no identity":         {agent: "", args: []string{"coder", "-r", "1-0"}, says: []string{"parks itself"}},
		"no report":           {agent: "coder", args: []string{"coder"}, says: []string{"--report"}},
		"no role":             {agent: "coder", args: []string{"-r", "1-0"}, says: []string{"usage"}},
		"master":              {agent: "master", args: []string{"master", "-r", "1-0"}, says: []string{"master is never parked"}},
		"losable work":        {agent: "coder", args: []string{"coder", "-r", "1-0"}, work: lose, says: []string{"/wt/x", "coder/x", "On coder/x: wip"}},
		"work unknown":        {agent: "coder", args: []string{"coder", "-r", "1-0"}, workErr: errors.New("losable work unknown: boom"), says: []string{"boom"}},
		"an accepted request": {agent: "coder", args: []string{"coder", "-r", "1-0"}, intentErr: fmt.Errorf("%w: accepted t-acc", bus.ErrParkRefused), says: []string{"t-acc"}, intent: true},
		"not its report":      {agent: "coder", args: []string{"coder", "-r", "1-0"}, intentErr: bus.ErrParkNotOwnReport, says: []string{"hand-off"}, intent: true},
		"not verified":        {agent: "coder", args: []string{"coder", "-r", "1-0"}, intentErr: bus.ErrParkNotVerified, says: []string{"own client"}, intent: true},
		"no resume":           {agent: "coder", args: []string{"coder", "-r", "1-0"}, intentErr: bus.ErrParkNoResume, says: []string{"retire"}, intent: true},
	} {
		var calls parkCalls
		var out, errb bytes.Buffer
		code := runPark(context.Background(), parkTestDeps(c.agent, &calls, c.work, c.workErr, c.intentErr), c.args, &out, &errb)
		if code == 0 || calls.status != 0 || (calls.intent == 1) != c.intent {
			t.Errorf("%s: code %d, calls %+v", name, code, calls)
		}
		for _, s := range c.says {
			if !strings.Contains(errb.String(), s) {
				t.Errorf("%s: stderr %q lacks %q", name, errb.String(), s)
			}
		}
	}
}
