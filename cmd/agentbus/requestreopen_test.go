package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cleaning-up-agents §8.5: request reopen, by master (its own launch) or
// the person (--as), on a request closed on merge.
func TestRequestReopenCLI(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	defer r.Del(ctx, bus.BoardKey(b.Project()))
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
			AgentCaller: func(context.Context) (string, error) { return env["caller"], nil }}
		var out bytes.Buffer
		err := runRequest(ctx, b, self, append([]string{"reopen"}, args...), &out)
		return out.String(), err
	}
	master := map[string]string{"AGENT_BUS_AGENT": "master"}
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
		"master's name, not its launch": {"master", map[string]string{"AGENT_BUS_AGENT": "coder"}, []string{"rq", "--reason", "x"}},
		"master's launch, another name": {"coder", master, []string{"rq", "--reason", "x"}},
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
