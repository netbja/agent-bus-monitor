package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// A faked holder and process chain (codex-auto-approve §6): this process is
// pid 500; its ancestors are the pids in chain, each with its start time.
type bindWorld struct {
	env    map[string]string
	terms  []termhost.Term
	termsE error
	chain  map[int]uint64 // ancestor pid -> start time
	startE error
	asked  int // holder reads
	logged []string
}

func (w *bindWorld) deps() rulesBind {
	return rulesBind{
		Getenv:  func(k string) string { return w.env[k] },
		IsRules: func(r string) bool { return r == "reviewer-codex" },
		Terms: func(_ context.Context, p string) ([]termhost.Term, error) {
			w.asked++
			if p != "demo" {
				return nil, errors.New("another project")
			}
			return w.terms, w.termsE
		},
		Ancestor: func(cands []int, self int) (int, bool) {
			if self != 500 {
				return 0, false
			}
			for _, c := range cands {
				if _, ok := w.chain[c]; ok {
					return c, true
				}
			}
			return 0, false
		},
		Start: func(pid int) (uint64, error) {
			if w.startE != nil {
				return 0, w.startE
			}
			return w.chain[pid], nil
		},
		Self: 500,
		Log:  func(line string) error { w.logged = append(w.logged, line); return nil },
	}
}

// reviewer-codex's terminal (pid 70, started at 7) and coder's (pid 80, 8).
func newBindWorld(agent string) *bindWorld {
	return &bindWorld{
		env: map[string]string{"AGENT_BUS_AGENT": agent},
		terms: []termhost.Term{
			{ID: "k1/t7", Project: "demo", Name: "reviewer-codex", PID: 70, PIDStart: 7, Alive: true},
			{ID: "k1/t8", Project: "demo", Name: "coder", PID: 80, PIDStart: 8, Alive: true},
		},
	}
}

var reviewerWrites = [][]string{
	{"status", "reviewer-codex", "idle", "x"},
	{"report", "reviewer-codex", "hi"},
	{"report", "--to", "master", "reviewer-codex", "hi"}, // the author after a flag is still the author
	{"verdict", "--as", "reviewer-codex", "--subject", "s", "coder", "approve", "ok"},
}

// The name bound to the caller (§4 A): a rules role's report, status and
// verdict --as run only from that role's own session, proven by the holder.
func TestRulesBindingRefusesAnotherCaller(t *testing.T) {
	for name, set := range map[string]func(w *bindWorld){
		"no agent":                   func(w *bindWorld) { w.env["AGENT_BUS_AGENT"] = ""; w.chain = nil },
		"coder's session":            func(w *bindWorld) { w.chain = map[int]uint64{80: 8} },
		"ancestry unreadable":        func(w *bindWorld) { w.chain = map[int]uint64{70: 7}; w.startE = errors.New("no /proc") },
		"another start time":         func(w *bindWorld) { w.chain = map[int]uint64{70: 9} },
		"holder unreadable":          func(w *bindWorld) { w.chain = map[int]uint64{70: 7}; w.termsE = errors.New("no holder") },
		"its terminal not alive":     func(w *bindWorld) { w.chain = map[int]uint64{70: 7}; w.terms[0].Alive = false },
		"another project's terminal": func(w *bindWorld) { w.chain = map[int]uint64{70: 7}; w.terms[0].Project = "other" },
		"a terminal of another name": func(w *bindWorld) { w.chain = map[int]uint64{70: 7}; w.terms[0].Name = "reviewer" },
	} {
		for _, args := range reviewerWrites {
			w := newBindWorld("reviewer-codex")
			if strings.HasPrefix(name, "no agent") && args[0] == "verdict" {
				continue // --as without AGENT_BUS_AGENT: refused as a mismatch (below)
			}
			set(w)
			_, code, err := bindRulesCaller(context.Background(), w.deps(), "demo", args)
			if err == nil || code != 1 || !strings.Contains(err.Error(), "only reviewer-codex's own session writes as reviewer-codex") {
				t.Errorf("%s, %v: code %d, %v", name, args, code, err)
			}
			if len(w.logged) != 0 {
				t.Errorf("%s, %v: a refused call logged %v", name, args, w.logged)
			}
		}
	}
}

// From the role's own session the call passes, --as is removed before the
// verdict parses its arguments, and the call is logged (the person's "log
// every auto-approval"). No AGENTBUS_TERM_ID is needed, and no broker key is
// read: rulesBind has no bus at all, so a snapshot in {p}:agents naming this
// pid cannot prove anything, under the reviewer ACL user or not.
func TestRulesBindingPassesTheRolesOwnSession(t *testing.T) {
	for _, args := range append(reviewerWrites, []string{"verdict", "--subject", "s", "coder", "approve"}) {
		w := newBindWorld("reviewer-codex")
		w.chain = map[int]uint64{70: 7}
		got, code, err := bindRulesCaller(context.Background(), w.deps(), "demo", args)
		if err != nil || code != 0 {
			t.Fatalf("%v: %d %v", args, code, err)
		}
		want := args
		if args[0] == "verdict" && args[1] == "--as" {
			want = append([]string{"verdict"}, args[3:]...)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%v: args %v, want %v", args, got, want)
		}
		if len(w.logged) != 1 || !strings.Contains(w.logged[0], "reviewer-codex "+args[0]+" ") || !strings.Contains(w.logged[0], "term=k1/t7") {
			t.Fatalf("%v: logged %q", args, w.logged)
		}
	}
}

// A verdict without --as from a rules role's environment is bound too: the
// verdict's author is AGENT_BUS_AGENT.
func TestRulesBindingVerdictByEnvironment(t *testing.T) {
	w := newBindWorld("reviewer-codex")
	w.chain = map[int]uint64{80: 8} // coder's tree, claiming reviewer-codex
	if _, code, err := bindRulesCaller(context.Background(), w.deps(), "demo", []string{"verdict", "--subject", "s", "coder", "approve"}); err == nil || code != 1 {
		t.Fatalf("code %d, %v", code, err)
	}
}

// A verdict written under the person's identity (AGENT_BUS_AGENT unset or
// "anonymous", identity.as naming a rules role) is that role's verdict in the
// ledger (senderIdentity): it is bound as well, never passed without the
// holder's proof (security F1 on 4f518a25).
func TestRulesBindingVerdictByPersonFallback(t *testing.T) {
	for _, agent := range []string{"anonymous", ""} {
		w := newBindWorld(agent)
		env := senderEnv(t, map[string]string{"AGENT_BUS_AGENT": agent, "AGENT_BUS_HUMAN": "reviewer-codex"})
		w.chain = map[int]uint64{80: 8} // coder's tree
		d := w.deps()
		d.Getenv = env
		_, code, err := bindRulesCaller(context.Background(), d, "demo", []string{"verdict", "--subject", "s", "coder", "approve", "ok"})
		if err == nil || code != 1 || !strings.Contains(err.Error(), "only reviewer-codex's own session writes as reviewer-codex") {
			t.Errorf("AGENT_BUS_AGENT=%q: code %d, %v", agent, code, err)
		}
		if w.asked != 1 || len(w.logged) != 0 {
			t.Errorf("AGENT_BUS_AGENT=%q: holder read %d times, logged %v", agent, w.asked, w.logged)
		}
	}
}

// verdict --as <a> asserts the writer (§4 A): first after the verb only,
// equal to AGENT_BUS_AGENT, refused (exit 2) before the holder is read.
func TestVerdictAs(t *testing.T) {
	for name, c := range map[string]struct {
		agent string
		args  []string
	}{
		"another name":    {"coder", []string{"verdict", "--as", "reviewer-codex", "--subject", "s", "coder", "approve"}},
		"no identity":     {"", []string{"verdict", "--as", "coder", "--subject", "s", "x", "approve"}},
		"not first":       {"coder", []string{"verdict", "--subject", "s", "--as", "coder", "x", "approve"}},
		"no value":        {"coder", []string{"verdict", "--as"}},
		"twice":           {"coder", []string{"verdict", "--as", "coder", "--as", "coder", "--subject", "s", "x", "approve"}},
		"an invalid name": {"Coder!", []string{"verdict", "--as", "Coder!", "--subject", "s", "x", "approve"}},
	} {
		w := newBindWorld(c.agent)
		_, code, err := bindRulesCaller(context.Background(), w.deps(), "demo", c.args)
		if err == nil || code != 2 || w.asked != 0 {
			t.Errorf("%s: code %d, %v, holder read %d times", name, code, err, w.asked)
		}
	}
	if _, _, err := bindRulesCaller(context.Background(), newBindWorld("coder").deps(), "demo", []string{"verdict", "--subject", "s", "--as", "coder", "x", "approve"}); err == nil || !strings.Contains(err.Error(), "only first after the verb") {
		t.Errorf("--as not first: %v", err)
	}
	// --as naming the caller's own identity, not a rules role: removed, no holder read.
	w := newBindWorld("coder")
	got, code, err := bindRulesCaller(context.Background(), w.deps(), "demo", []string{"verdict", "--as", "coder", "--subject", "s", "x", "approve"})
	if err != nil || code != 0 || w.asked != 0 || !slices.Equal(got, []string{"verdict", "--subject", "s", "x", "approve"}) {
		t.Fatalf("coder's own --as: %v %d %v (holder %d)", got, code, err, w.asked)
	}
}

// What foureyes' allow leaves free (verdict --as foureyes *) names no other
// writer, project or broker: a later --as is refused in every spelling, the
// arguments read as main reads them, and --host or --project after the verb
// is text (foureyes-verdict-allow).
func TestVerdictAsTrailingWords(t *testing.T) {
	for _, tail := range [][]string{
		{"--as", "coder"}, {"--as=coder"}, {"--as", "foureyes"}, {"--as=foureyes"}, {"--as"},
	} {
		for _, raw := range [][]string{
			cat([]string{"verdict", "--as", "foureyes"}, tail, []string{"--subject", "s", "coder", "approve", "ok"}),
			cat([]string{"verdict", "--as", "foureyes", "--subject", "s"}, tail, []string{"coder", "approve", "ok"}),
			cat([]string{"verdict", "--as", "foureyes", "--subject", "s", "coder", "approve", "ok"}, tail),
			cat([]string{"--project", "demo", "verdict", "--as", "foureyes", "--subject", "s", "coder", "approve", "ok"}, tail),
		} {
			g, gerr := globalArgs(expandArgs(raw))
			if gerr != nil {
				t.Fatal(gerr)
			}
			args := g.args
			_, code, err := bindRulesCaller(context.Background(), newBindWorld("foureyes").deps(), "demo", args)
			if err == nil || code != 2 || !strings.Contains(err.Error(), "--as is given once") {
				t.Errorf("%q: code %d, %v", raw, code, err)
			}
		}
	}
	for _, tail := range [][]string{
		{"--host", "evil"}, {"--host=evil"}, {"-H", "evil"}, {"--project", "other"}, {"--project=other"}, {"-p", "other"},
		{"--url", "evil"}, {"--url=evil"}, {"-u", "evil"},
	} {
		raw := cat([]string{"verdict", "--as", "foureyes"}, tail, []string{"--subject", "s", "coder", "approve", "ok"}, tail)
		if g, err := globalArgs(expandArgs(raw)); err != nil || g.host != "" || g.url != "" || g.project != "" {
			t.Errorf("%q: %+v %v", raw, g, err)
		}
	}
}

// Every other name keeps today's behaviour: no holder read, no log, args as
// given; an unreadable manifest (IsRules nil) binds nothing.
func TestRulesBindingLeavesOtherNames(t *testing.T) {
	for _, args := range [][]string{
		{"status", "coder", "done", "x"},
		{"report", "master", "x"},
		{"verdict", "--subject", "s", "coder", "approve"},
		{"board"},
		{"cmd", "reviewer-codex", "hello"}, // writes to the role, not as it
	} {
		w := newBindWorld("coder")
		got, code, err := bindRulesCaller(context.Background(), w.deps(), "demo", args)
		if err != nil || code != 0 || w.asked != 0 || len(w.logged) != 0 || !slices.Equal(got, args) {
			t.Errorf("%v: %v %d %v (holder %d, log %v)", args, got, code, err, w.asked, w.logged)
		}
	}
	w := newBindWorld("coder")
	d := w.deps()
	d.IsRules = nil
	if _, code, err := bindRulesCaller(context.Background(), d, "demo", []string{"status", "reviewer-codex", "idle"}); err != nil || code != 0 {
		t.Fatalf("no manifest: %d %v", code, err)
	}
}

// In main (§6): a rules role's call from another session is refused before
// the bus, so nothing reaches the broker: REDIS_URL names a socket nobody
// listens on, and only the control call (coder's own report) gets to it.
func TestRulesBindingInMainBeforeTheBus(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "roles.toml")
	if err := os.WriteFile(manifest, []byte(reviewerRulesManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus") // not under dir: <state>/agentbus is a folder
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	runAs := func(agent string, args ...string) (string, int) {
		cmd := exec.Command(bin, append([]string{"--project", "demo"}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_STATE_HOME=" + dir,
			"XDG_RUNTIME_DIR=" + dir, "ROLES_TOML=" + manifest, "AGENT_BUS_AGENT=" + agent,
			"REDIS_URL=unix://" + filepath.Join(dir, "nobody.sock")}
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	run := func(args ...string) (string, int) { return runAs("coder", args...) }
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"report", "reviewer-codex", "hi"}, 1, "only reviewer-codex's own session writes as reviewer-codex"},
		{[]string{"status", "reviewer-codex", "idle", "x"}, 1, "only reviewer-codex's own session writes as reviewer-codex"},
		{[]string{"verdict", "--as", "reviewer-codex", "--subject", "s", "coder", "approve"}, 2, "--as reviewer-codex"},
	} {
		out, code := run(c.args...)
		if code != c.code || !strings.Contains(out, c.says) || strings.Contains(out, "Redis connection failed") {
			t.Errorf("%v: exit %d\n%s", c.args, code, out)
		}
	}
	// A caller that takes the role's name in its environment is no more it.
	for _, args := range [][]string{
		{"verdict", "--subject", "s", "coder", "approve"},
		{"verdict", "--as", "reviewer-codex", "--subject", "s", "coder", "approve"},
	} {
		out, code := runAs("reviewer-codex", args...)
		if code != 1 || !strings.Contains(out, "only reviewer-codex's own session writes as reviewer-codex") || strings.Contains(out, "Redis connection failed") {
			t.Errorf("under its name, %v: exit %d\n%s", args, code, out)
		}
	}
	if out, _ := run("report", "coder", "hi"); !strings.Contains(out, "Redis connection failed") {
		t.Fatalf("coder's own report did not get to the broker:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "agentbus", "codex-rules")); !os.IsNotExist(err) {
		t.Fatalf("a refused call wrote the log: %v", err)
	}
}

const reviewerRulesManifest = `schema_version = 2
[defaults]
profile = "p"
[profiles.p]
client = "claude-code"
provider = "anthropic"
model = "opus"
[profiles.p.options]
permission = "auto"
[profiles.cx]
client = "codex"
provider = "openai"
model = "gpt-6-luna"
[profiles.cx.options]
sandbox = "read-only"
approval = "on-request"
reviewer_rules = "on"
[roles.coder]
tier = "boot"
[roles.reviewer-codex]
profile = "cx"
tier = "pop"
`

// The log of passed calls: <state>/codex-rules/<project>.log, appended,
// 0600 in a 0700 folder.
func TestRulesLogAppends(t *testing.T) {
	state := t.TempDir()
	env := func(k string) string {
		if k == "XDG_STATE_HOME" {
			return state
		}
		return ""
	}
	for _, l := range []string{"one", "two"} {
		if err := appendRulesLog(env, "demo", l); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(state, "agentbus", "codex-rules")
	b, err := os.ReadFile(filepath.Join(dir, "demo.log"))
	if err != nil || string(b) != "one\ntwo\n" {
		t.Fatalf("%q %v", b, err)
	}
	fi, _ := os.Stat(filepath.Join(dir, "demo.log"))
	di, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("modes %v %v", fi.Mode(), di.Mode())
	}
	if err := appendRulesLog(func(string) string { return "" }, "demo", "x"); err == nil {
		t.Fatal("no state folder: no error")
	}
}
