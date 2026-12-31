package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/caprun"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// turn stop (claude-bp §1.1, foureyes r3 F1): a gated role's Stop hook. The
// gate first, then the turn end, in one command: two commands under one
// Stop matcher run apart, and the turn end would mark the agent idle while
// the gate's exit 2 keeps it going. SessionStart and SubagentStop keep turn
// end, so a sub-agent's stop never runs the gate.

// gateSlack is the gate's budget beyond check.timeout: git, a fetch, the
// broker.
const gateSlack = 90 * time.Second

// gateSlotWait is how long a Stop hook waits for a run slot, before
// check.timeout starts: its client cancels the hook at 10 minutes.
const gateSlotWait = 30 * time.Second

// gateSlot takes the gate's run slot, waiting at most wait; the wait is told
// on say.
func gateSlot(wait time.Duration, say io.Writer) func(ctx context.Context) (heldSlot, error) {
	return func(ctx context.Context) (heldSlot, error) {
		return takeRunSlot(ctx, os.Getenv, wait, say)
	}
}

// stopHookInput is what turn stop reads of the hook's JSON.
type stopHookInput struct {
	AgentID      string `json:"agent_id"`
	SubagentType string `json:"subagentType"`
	Cwd          string `json:"cwd"`
}

// turnStop runs the gate for the agent the environment names, then the turn
// end unless the gate keeps the agent going (exit 2, its text on stderr).
// gate says false when the role has no check_gate: turn stop is turn end.
func turnStop(env []string, raw []byte, stderr io.Writer,
	gate func(ctx context.Context, project, agent, dir string) (gateResult, bool),
	end func(raw []byte) int) int {
	get := func(k string) string { v, _ := lookupEnv(env, k); return v }
	agent, project := get("AGENT_BUS_AGENT"), get("AGENT_BUS_PROJECT")
	var in stopHookInput
	if !bus.ValidName(agent) || !bus.ValidName(project) || json.Unmarshal(raw, &in) != nil || in.AgentID != "" || in.SubagentType != "" {
		return end(raw)
	}
	dir := in.Cwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	r, on := gate(context.Background(), project, agent, dir)
	if !on {
		return end(raw)
	}
	if r.text != "" {
		fmt.Fprintln(stderr, r.text)
	}
	if r.code == gateKeepOn {
		return gateKeepOn // no turn end: the agent stays working while its client goes on
	}
	end(raw)
	return 0
}

// turnStartEpisode is turn start's part of the gate: a prompt that starts a
// model turn begins a new episode (tries 0). Best effort, within the turn
// hook's budget: a down broker only leaves the old count.
func turnStartEpisode(env []string, raw []byte, reset func(ctx context.Context, project, agent string) error) {
	get := func(k string) string { v, _ := lookupEnv(env, k); return v }
	agent, project := get("AGENT_BUS_AGENT"), get("AGENT_BUS_PROJECT")
	var in struct {
		Prompt       string `json:"prompt"`
		AgentID      string `json:"agent_id"`
		SubagentType string `json:"subagentType"`
	}
	if !bus.ValidName(agent) || !bus.ValidName(project) || json.Unmarshal(raw, &in) != nil || in.AgentID != "" || in.SubagentType != "" ||
		strings.HasPrefix(strings.TrimSpace(in.Prompt), "/") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnHookBudget)
	defer cancel()
	_ = reset(ctx, project, agent)
}

// realEpisodeReset is StartCheckEpisode on the broker.
func realEpisodeReset(ctx context.Context, project, agent string) error {
	b, done, err := openGateBus(ctx, "", project)
	if err != nil {
		return err
	}
	defer done()
	return b.StartCheckEpisode(ctx, agent)
}

// openGateBus dials the broker for project: host's (--host or --url), or the
// environment's when it is "", as for the hooks, which take no option.
func openGateBus(ctx context.Context, host, project string) (*bus.Bus, func(), error) {
	client, err := bus.ConnectContext(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	b, err := bus.Open(client, project)
	if err != nil {
		client.Close()
		return nil, nil, err
	}
	return b, func() { client.Close() }, nil
}

// gatedRole: roles.toml gives agent's role a check_gate. A manifest that
// cannot be read gates (fail closed: the hook is only installed on a gated
// role, so the gate runs).
func gatedRole(env []string, agent string) bool {
	path, err := manifestPath(env)
	if err != nil {
		return true
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		return true
	}
	return m.CheckGate(agent)
}

// realGate runs the gate for agent's worktree dir on the broker, with the
// machine's check.max_tries and check.timeout. byRole: only for a role with
// check_gate (the Stop hook); agentbus check runs it for anyone. task, when
// set, is the request the cap's report to master names. host is openGateBus's.
func realGate(env []string, host string, byRole bool, task string) func(ctx context.Context, project, agent, dir string) (gateResult, bool) {
	return func(ctx context.Context, project, agent, dir string) (gateResult, bool) {
		if byRole && !gatedRole(env, agent) {
			return gateResult{}, false
		}
		r := config.Machine(os.Getenv)
		timeout := r.Duration("check.timeout")
		wait, say := gateSlotWait, io.Discard // a hook's own text says it
		if !byRole {
			// agentbus check, by hand: it waits as any run.
			wait, say = r.Duration("limits.command_wait"), os.Stderr
		}
		ctx, cancel := context.WithTimeout(ctx, wait+timeout+gateSlack)
		defer cancel()
		b, done, err := openGateBus(ctx, host, project)
		if err != nil {
			return gateResult{code: gateLetStop, text: "check gate: the broker is unreachable: " + err.Error() + ": no check run"}, true
		}
		defer done()
		return checkGate(ctx, gateDeps{b: b, agent: agent, dir: dir, maxTries: r.Int("check.max_tries"), timeout: timeout, task: task, run: cappedCheck, slot: gateSlot(wait, say)}), true
	}
}

// cappedCheck runs script in dir as `agentbus run --cap --time <timeout>`
// does: its own process group, the whole group killed at the cap.
// The script gets a cgroup of its own in an agent's cap B, as any run does.
func cappedCheck(ctx context.Context, dir, script string, timeout time.Duration, hold *os.File) checkRun {
	l, argv, err := capLimits([]string{"--time", timeout.String(), "--", "bash", "-c", `cd "$1" && exec bash "$2"`, "check.sh", dir, script}, os.Getenv)
	if err != nil {
		return checkRun{code: 1, out: "check gate: " + err.Error()}
	}
	self, err := os.Executable()
	if err != nil {
		return checkRun{code: 1, out: "check gate: cannot find this agentbus: " + err.Error()}
	}
	var out bytes.Buffer
	cgroup := func() string { b, _ := os.ReadFile("/proc/self/cgroup"); return string(b) }
	root := func() cgroot.Root { r, _ := cgroot.Self(); return r }
	code := caprun.Run(ctx, l, argv, caprun.Deps{Self: self, Cgroup: cgroup, Root: root, Hold: hold, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out})
	text := out.String()
	return checkRun{out: text, code: code, timedOut: code == 137 && strings.Contains(text, "killed at time cap")}
}

// cmdCheck is `agentbus check`: the gate by hand, for every client (Codex,
// Kimi and agy, whose Stop hooks are not probed). It prints the result and
// exits 0 on a pass, 1 otherwise.
func cmdCheck(project, host string, env []string, args []string, stdout, stderr io.Writer) int {
	agent, _ := lookupEnv(env, "AGENT_BUS_AGENT")
	task := ""
	if len(args) == 2 && args[0] == "--task" && bus.ValidName(args[1]) {
		task, args = args[1], nil
	}
	if len(args) > 0 || !bus.ValidName(agent) {
		fmt.Fprintln(stderr, "usage: agentbus check [--task <task>] (as an agent: AGENT_BUS_AGENT names it)")
		return 2
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "agentbus check:", err)
		return 1
	}
	r, _ := realGate(env, host, false, task)(context.Background(), project, agent, dir)
	fmt.Fprintln(stdout, r.text)
	if r.result == bus.CheckPass {
		return 0
	}
	return 1
}
