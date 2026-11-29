package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// cleaning-up-agents §8.5: request reopen, by master (its own process) or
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
	// master's snapshot, verified on this host's boot.
	if err := r.HSet(ctx, bus.AgentsKey(b.Project()), "master", `{"state":"idle","ts":1700000000000,"pid":4242,"pid_start":77,"boot_id":"boot-here"}`).Err(); err != nil {
		t.Fatal(err)
	}
	defer r.HDel(ctx, bus.AgentsKey(b.Project()), "master")
	run := func(self string, env map[string]string, args ...string) (string, error) {
		old, oldHost := requestDeps, reopenHost
		defer func() { requestDeps, reopenHost = old, oldHost }()
		requestDeps = requestCallerDeps{Getenv: func(k string) string { return env[k] },
			AgentCaller: func(context.Context) (string, error) { return env["caller"], nil }}
		reopenHost = func() ([]dispatch.ProcID, string, error) {
			chain := []dispatch.ProcID{{PID: 900, Start: 1}}
			switch env["chain"] {
			case "master":
				chain = append(chain, dispatch.ProcID{PID: 4242, Start: 77})
			case "restarted": // master's pid, another start: another process
				chain = append(chain, dispatch.ProcID{PID: 4242, Start: 78})
			case "otherpid": // master's start, another pid
				chain = append(chain, dispatch.ProcID{PID: 4243, Start: 77})
			}
			boot := "boot-here"
			if env["boot"] != "" {
				boot = env["boot"]
			}
			if env["err"] != "" {
				return nil, "", errors.New("no process table")
			}
			return chain, boot, nil
		}
		var out bytes.Buffer
		err := runRequest(ctx, b, self, append([]string{"reopen"}, args...), &out)
		return out.String(), err
	}
	// master is proved by its own process on this host (its verified pid,
	// start and boot id), never by AGENT_BUS_AGENT, which any caller sets
	// (reviewer-codex on 4c-1).
	master := map[string]string{"AGENT_BUS_AGENT": "master", "chain": "master"}
	with := func(k, v string) map[string]string {
		m := map[string]string{"AGENT_BUS_AGENT": "master", "chain": "master"}
		m[k] = v
		return m
	}
	closed("rq")
	// Another agent is refused, before anything is written; so is master
	// without a reason, and the person acting from an agent's shell.
	for name, c := range map[string]struct {
		self string
		env  map[string]string
		args []string
	}{
		"coder":                               {"coder", map[string]string{"AGENT_BUS_AGENT": "coder"}, []string{"rq", "--reason", "x"}},
		"no reason":                           {"master", master, []string{"rq"}},
		"as from agent":                       {"coder", map[string]string{"AGENT_BUS_AGENT": "coder"}, []string{"rq", "--reason", "x", "--as", "ada"}},
		"as, agent above":                     {"anonymous", map[string]string{"caller": "coder"}, []string{"rq", "--reason", "x", "--as", "ada"}},
		"no task":                             {"master", master, []string{"--reason", "x"}},
		"master's name, not its launch":       {"master", with("AGENT_BUS_AGENT", "coder"), []string{"rq", "--reason", "x"}},
		"master's launch, another name":       {"coder", master, []string{"rq", "--reason", "x"}},
		"master not above (a coder, env set)": {"master", with("chain", ""), []string{"rq", "--reason", "x"}},
		"master's pid, another start":         {"master", with("chain", "restarted"), []string{"rq", "--reason", "x"}},
		"master's start, another pid":         {"master", with("chain", "otherpid"), []string{"rq", "--reason", "x"}},
		"another host, same pid and start":    {"master", with("boot", "boot-elsewhere"), []string{"rq", "--reason", "x"}},
		"ancestry unread":                     {"master", with("err", "1"), []string{"rq", "--reason", "x"}},
	} {
		if _, err := run(c.self, c.env, c.args...); err == nil {
			t.Errorf("%s: reopened", name)
		}
	}
	if _, err := run("master", with("err", "1"), "rq", "--reason", "x"); err == nil || !strings.Contains(err.Error(), "cannot prove that master runs this") {
		t.Fatalf("ancestry unread: %v", err)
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
