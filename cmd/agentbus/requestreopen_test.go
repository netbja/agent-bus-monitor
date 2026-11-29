package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cleaning-up-agents §8.5: request reopen, by master (its own launch) or
// the person (--as), on a request closed on merge.
func TestRequestReopenCLI(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	defer r.Del(ctx, bus.BoardKey(b.Project()), bus.AuditKey(b.Project()))
	closed := func(task string) {
		t.Helper()
		if _, err := b.Request(ctx, task, "master", "coder", "", "do it", 0); err != nil {
			t.Fatal(err)
		}
		raw := r.HGet(ctx, bus.BoardKey(b.Project()), task).Val()
		raw = strings.Replace(raw, `"state":"requested"`, `"state":"done"`, 1)
		raw = strings.Replace(raw, `"request":{`, `"request":{"closed_on_merge":{"head":"1111111111111111111111111111111111111111","base":"dev","via":"delivery","pr":7,"owner_gone":true,"from":"accepted"},`, 1)
		r.HSet(ctx, bus.BoardKey(b.Project()), task, raw)
	}
	run := func(self string, env map[string]string, args ...string) (string, error) {
		old := requestDeps
		defer func() { requestDeps = old }()
		requestDeps = requestCallerDeps{Getenv: func(k string) string { return env[k] },
			AgentCaller: func(context.Context) (string, error) {
				if env["err"] != "" {
					return env["caller"], errors.New("no broker")
				}
				return env["caller"], nil
			}}
		if env["nocaller"] != "" {
			requestDeps.AgentCaller = nil
		}
		var out bytes.Buffer
		err := runRequest(ctx, b, self, append([]string{"reopen"}, args...), &out)
		return out.String(), err
	}
	// master is proved by its process ancestry (the agent whose verified pid
	// is an ancestor), never by AGENT_BUS_AGENT, which any caller sets
	// (reviewer-codex on 4c-1).
	master := map[string]string{"AGENT_BUS_AGENT": "master", "caller": b.Project() + "/master"}
	closed("rq")
	// Another agent is refused, before anything is written; so is master
	// without a reason, and the person acting from an agent's shell.
	for name, c := range map[string]struct {
		self string
		env  map[string]string
		args []string
	}{
		"coder":                         {"coder", map[string]string{"AGENT_BUS_AGENT": "coder"}, []string{"rq", "--reason", "x"}},
		"no reason":                     {"master", master, []string{"rq"}},
		"as from agent":                 {"coder", map[string]string{"AGENT_BUS_AGENT": "coder"}, []string{"rq", "--reason", "x", "--as", "ada"}},
		"as, agent above":               {"anonymous", map[string]string{"caller": "coder"}, []string{"rq", "--reason", "x", "--as", "ada"}},
		"no task":                       {"master", master, []string{"--reason", "x"}},
		"master's name, not its launch": {"master", map[string]string{"AGENT_BUS_AGENT": "coder", "caller": b.Project() + "/master"}, []string{"rq", "--reason", "x"}},
		"master's launch, another name": {"coder", master, []string{"rq", "--reason", "x"}},
		"coder posing as master":        {"master", map[string]string{"AGENT_BUS_AGENT": "master", "caller": b.Project() + "/coder"}, []string{"rq", "--reason", "x"}},
		"master of another project":     {"master", map[string]string{"AGENT_BUS_AGENT": "master", "caller": "other/master"}, []string{"rq", "--reason", "x"}},
		"no agent above":                {"master", map[string]string{"AGENT_BUS_AGENT": "master"}, []string{"rq", "--reason", "x"}},
		"ancestry unread":               {"master", map[string]string{"AGENT_BUS_AGENT": "master", "err": "1", "caller": b.Project() + "/master"}, []string{"rq", "--reason", "x"}},
		"a bare name, no project":       {"master", map[string]string{"AGENT_BUS_AGENT": "master", "caller": "master"}, []string{"rq", "--reason", "x"}},
		"no ancestry reader":            {"master", map[string]string{"AGENT_BUS_AGENT": "master", "nocaller": "1", "caller": b.Project() + "/master"}, []string{"rq", "--reason", "x"}},
	} {
		if _, err := run(c.self, c.env, c.args...); err == nil {
			t.Errorf("%s: reopened", name)
		}
	}
	if e, _ := b.Board(ctx); e["rq"].State != "done" {
		t.Fatalf("refused, yet written: %+v", e["rq"])
	}
	out, err := run("master", master, "rq", "--reason", "step 2 still runs")
	if err != nil || out != "rq: reopened, back to accepted (its close on merge kept in reopened)\n" {
		t.Fatalf("master: %q %v", out, err)
	}
	as, err := r.XRange(ctx, bus.AuditKey(b.Project()), "-", "+").Result()
	if err != nil || len(as) == 0 || as[len(as)-1].Values["action"] != "reopen" || as[len(as)-1].Values["actor"] != "master" {
		t.Fatalf("no reopen audit line: %v %v", as, err)
	}
	if _, err := run("master", master, "rq", "--reason", "again"); err == nil || !strings.Contains(err.Error(), "closed on merge") {
		t.Fatalf("twice: %v", err)
	}
	closed("rq2")
	if out, err := run("anonymous", nil, "rq2", "--reason", "wrong PR", "--as", "ada"); err != nil || !strings.Contains(out, "back to accepted") {
		t.Fatalf("person: %q %v", out, err)
	}
	e, _ := b.Board(ctx)
	if o := e["rq2"].Request.Reopened; o == nil || o.By != "ada" || !o.Person {
		t.Fatalf("person's reopen %+v", o)
	}
}
