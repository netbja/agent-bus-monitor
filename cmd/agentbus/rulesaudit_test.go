package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cli"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The prefixes the rules file allows for reviewer-codex in demo
// (rolecfg.CodexRulesText), after agentbus --project demo.
var rulesPrefixes = [][]string{
	{"verdict", "--as", "reviewer-codex"},
	{"report", "reviewer-codex"},
	{"status", "reviewer-codex"},
	{"subscribe", "--drain", "reviewer-codex"},
	{"subscribe", "--drain", "--brief", "reviewer-codex"},
	{"gate", "reviewer-codex"},
	{"reports"},
	{"thread"},
}

// The flags no allowed call may carry: a broker host, another project, a
// --project without a value.
var rulesBadFlags = [][]string{
	{"--host", "evil"}, {"--host=evil"}, {"-H", "evil"}, {"-H=evil"},
	{"--url", "redis://evil"}, {"--url=redis://evil"}, {"-u", "redis://evil"}, {"-u=redis://evil"}, {"--url"},
	{"--project", "other"}, {"--project=other"}, {"-p", "other"}, {"-p=other"}, {"--project"},
}

// ownU: after reports, -u is its own --unread, never a broker.
func ownU(prefix, flag []string) bool { return prefix[0] == "reports" && flag[0] == "-u" }

// Every allowed prefix in the rules spelling is refused with each such flag,
// whoever runs it (the file is user-wide: the person's own Codex session
// matches it too) and wherever the flag stands.
func TestRulesAuditRefusesFlags(t *testing.T) {
	for _, agent := range []string{"reviewer-codex", "", "coder"} {
		w := newBindWorld(agent)
		for _, prefix := range rulesPrefixes {
			for _, flag := range rulesBadFlags {
				if ownU(prefix, flag) {
					continue
				}
				for _, raw := range [][]string{
					cat([]string{"--project", "demo"}, prefix, flag),
					cat([]string{"--project", "demo"}, prefix, []string{"x"}, flag),
					cat([]string{"--project", "demo"}, prefix[:1], flag, prefix[1:]),
				} {
					if err := auditOf(t, w.deps(), raw); err == nil || !strings.Contains(err.Error(), "refused") {
						t.Errorf("%s: %q: %v", agent, raw, err)
					}
				}
			}
		}
	}
}

// Words after `gate <agent>` or `subscribe --drain [--brief] <agent>`,
// which take none, are refused: `gate <role> close` matches the gate rule.
func TestRulesAuditRefusesTrailingWords(t *testing.T) {
	w := newBindWorld("")
	for _, raw := range [][]string{
		{"--project", "demo", "gate", "reviewer-codex", "close"},
		{"--project", "demo", "gate", "reviewer-codex", "x", "y"},
		{"--project", "demo", "subscribe", "--drain", "reviewer-codex", "close"},
		{"--project", "demo", "subscribe", "--drain", "--brief", "reviewer-codex", "60"},
		{"--project", "demo", "watch", "--drain", "reviewer-codex", "x"},
	} {
		if err := auditOf(t, w.deps(), raw); err == nil || !strings.Contains(err.Error(), "takes nothing after the agent") {
			t.Errorf("%q: %v", raw, err)
		}
	}
}

// A rules role is audited in any spelling; anyone else only in the rules
// spelling, and only for the allowed verbs. Calls without such a flag pass.
func TestRulesAuditScope(t *testing.T) {
	for _, c := range []struct {
		agent string
		raw   []string
		bad   bool
	}{
		{"reviewer-codex", []string{"--host", "evil", "--project", "demo", "reports"}, true},
		{"reviewer-codex", []string{"-p", "demo", "status", "reviewer-codex", "idle", "--host", "h"}, true},
		{"reviewer-codex", []string{"--project", "demo", "board", "--host", "h"}, false}, // not an allowed verb
		{"coder", []string{"--host", "evil", "--project", "demo", "reports"}, false},     // not the rules spelling
		{"reviewer-codex", []string{"--url", "redis://evil", "--project", "demo", "reports"}, true},
		{"reviewer-codex", []string{"--url=redis://evil", "--project", "demo", "reports"}, true},
		{"reviewer-codex", []string{"-u", "redis://evil", "-p", "demo", "gate", "reviewer-codex"}, true},
		{"reviewer-codex", []string{"-p", "demo", "status", "reviewer-codex", "idle", "--url", "redis://h"}, true},
		{"coder", []string{"-u", "redis://evil", "--project", "demo", "reports"}, false},
		{"", []string{"--project", "other", "reports", "--url", "redis://h"}, true},
		{"", []string{"--project", "demo", "reports", "-u"}, false}, // --unread
		{"", []string{"--project", "other", "reports", "--host", "h"}, true},             // another project's spelling: its own file may allow it
		{"", []string{"--project", "demo", "reports", "--json"}, false},
		{"", []string{"--project", "demo", "reports", "--unread", "--to", "charlie"}, false},
		{"", []string{"--project", "demo", "thread", "1-0"}, false},
		{"", []string{"--project", "demo", "gate", "reviewer-codex"}, false},
		{"", []string{"--project", "demo", "gate", "close", "coder", "1-0", "--note", "x"}, false},
		{"", []string{"--project", "demo", "subscribe", "--drain", "--brief", "reviewer-codex"}, false},
		{"", []string{"--project", "demo", "subscribe", "coder", "300"}, false},
		{"", []string{"--project", "demo", "report", "coder", "use --host here"}, false}, // one word, not a flag
		{"", []string{"--project", "demo", "report", "coder", "--project", "demo", "x"}, false},
		{"reviewer-codex", []string{"--project", "demo", "verdict", "--as", "reviewer-codex", "--subject", "s", "coder", "approve", "ok"}, false},
	} {
		w := newBindWorld(c.agent)
		if err := auditOf(t, w.deps(), c.raw); (err != nil) != c.bad {
			t.Errorf("%s %q: %v", c.agent, c.raw, err)
		}
	}
	// The manifest unreadable: no rules role is known, the spelling is still audited.
	d := newBindWorld("reviewer-codex").deps()
	d.IsRules = nil
	if err := auditOf(t, d, []string{"--project", "demo", "reports", "--host", "h"}); err == nil {
		t.Error("no manifest: the spelling not audited")
	}
}

// The flags of the allowed verbs are the reviewed ones: a flag added to one
// of them fails here until rulesVerbFlags judges it (it must read no path
// and pick no broker, user, password, config or projects folder).
func TestRulesVerbFlagsReviewed(t *testing.T) {
	for verb, want := range rulesVerbFlags {
		c, ok := cli.Lookup(commands, verb)
		if !ok {
			t.Fatalf("%s: no command", verb)
		}
		var got []string
		for _, f := range c.Flags {
			got = append(got, f.Long)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: flags %q, reviewed %q", verb, got, want)
		}
	}
	for _, v := range rulesVerbs {
		if _, ok := rulesVerbFlags[v]; !ok && v != "watch" {
			t.Errorf("%s: not reviewed", v)
		}
	}
	// The global flags: --host and --url are refused, --project checked,
	// --version prints and ends; a new one must be judged too.
	var globals []string
	for _, f := range globalFlags {
		globals = append(globals, f.Long)
	}
	if !slices.Equal(globals, []string{"project", "host", "url", "version"}) {
		t.Errorf("global flags %q: judge the new one in auditRulesCall", globals)
	}
	// The rules file allows exactly rulesVerbs (watch aside).
	text := rolecfg.CodexRulesText("demo", []string{"/home/charlie/.local/bin/agentbus"}, []string{"reviewer-codex"})
	for _, v := range rulesVerbs {
		if v != "watch" && !strings.Contains(text, `"demo", "`+v+`"`) && !strings.Contains(text, `"`+v+`"]`) && !strings.Contains(text, `["`+v+`", `) && !strings.Contains(text, `, "`+v+`"]`) {
			t.Errorf("%s: not in the rules file", v)
		}
	}
}

// In main, before the bus: each allowed prefix with each bad flag or a
// trailing sub-verb is refused, exit 2, nothing dialled; a rules role's drain
// from another session is refused like its writes; calls without them reach
// the broker as before.
func TestRulesAuditInMainBeforeTheBus(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "roles.toml")
	if err := os.WriteFile(manifest, []byte(reviewerRulesManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	run := func(args ...string) (string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_STATE_HOME=" + dir,
			"XDG_RUNTIME_DIR=" + dir, "ROLES_TOML=" + manifest, "AGENT_BUS_AGENT=coder",
			"REDIS_URL=unix://" + filepath.Join(dir, "nobody.sock")}
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	for _, prefix := range rulesPrefixes {
		for _, flag := range rulesBadFlags {
			if ownU(prefix, flag) {
				continue
			}
			args := cat([]string{"--project", "demo"}, prefix, flag)
			if out, code := run(args...); code != 2 || !strings.Contains(out, "refused") || strings.Contains(out, "Redis connection failed") {
				t.Errorf("%q: exit %d\n%s", args, code, out)
			}
		}
	}
	for _, args := range [][]string{
		{"--project", "demo", "gate", "reviewer-codex", "close"},
		{"--project", "demo", "subscribe", "--drain", "reviewer-codex", "close"},
	} {
		if out, code := run(args...); code != 2 || !strings.Contains(out, "takes nothing after the agent") || strings.Contains(out, "Redis connection failed") {
			t.Errorf("%q: exit %d\n%s", args, code, out)
		}
	}
	for _, args := range [][]string{
		{"--project", "demo", "subscribe", "--drain", "reviewer-codex"},
		{"--project", "demo", "subscribe", "--drain", "--brief", "reviewer-codex"},
		{"--project", "demo", "subscribe", "reviewer-codex", "5"},
	} {
		if out, code := run(args...); code != 1 || !strings.Contains(out, "only reviewer-codex's own session") || strings.Contains(out, "Redis connection failed") {
			t.Errorf("%q: exit %d\n%s", args, code, out)
		}
	}
	for _, args := range [][]string{
		{"--project", "demo", "reports"},
		{"--project", "demo", "thread", "1-0"},
		{"--project", "demo", "gate", "reviewer-codex"},
		{"--project", "demo", "subscribe", "--drain", "coder"},
	} {
		if out, _ := run(args...); !strings.Contains(out, "Redis connection failed") {
			t.Errorf("%q did not reach the broker:\n%s", args, out)
		}
	}
}

// The CODEX_HOME caveat's test (onboarding-hardening §8.2): the rules
// file's drain matches in any of the person's Codex sessions, so the CLI
// runs it only from the role's own session. A second session's drain of
// reviewer-codex is refused with the role's pending and unread entries
// unchanged; the role's own session then drains them.
func TestRulesBoundDrainLeavesTheEntries(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	project := b.Project()
	for _, msg := range []string{"one", "two"} {
		if _, err := b.Cmd(ctx, "master", "reviewer-codex", bus.CmdDirective, "", msg); err != nil {
			t.Fatal(err)
		}
	}
	// Delivered once and left unacknowledged: a pending entry, and one unread.
	stream := bus.StreamKey(project, "cmd")
	if err := r.XGroupCreateMkStream(ctx, stream, "reviewer-codex", "0").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		t.Fatal(err)
	}
	if res, err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "reviewer-codex", Consumer: "earlier", Streams: []string{stream, ">"}, Count: 1}).Result(); err != nil || len(res) != 1 || len(res[0].Messages) != 1 {
		t.Fatalf("pending: %v %v", res, err)
	}
	groups := func() string {
		g, err := r.XInfoGroups(ctx, stream).Result()
		if err != nil {
			return "error: " + err.Error()
		}
		return fmt.Sprintf("%+v", g)
	}
	before := groups()

	dir := t.TempDir()
	manifest := filepath.Join(dir, "roles.toml")
	if err := os.WriteFile(manifest, []byte(reviewerRulesManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	for _, agent := range []string{"coder", "reviewer-codex", ""} { // another agent, a forged name, the person's Codex
		cmd := exec.Command(bin, "--project", project, "subscribe", "--drain", "reviewer-codex")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_STATE_HOME=" + dir,
			"XDG_RUNTIME_DIR=" + dir, "ROLES_TOML=" + manifest, "AGENT_BUS_AGENT=" + agent, "REDIS_URL=" + os.Getenv("REDIS_URL")}
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != 1 || !strings.Contains(string(out), "only reviewer-codex's own session") || strings.Contains(string(out), `"event":"cmd"`) {
			t.Fatalf("%q: exit %d\n%s", agent, code, out)
		}
	}
	if after := groups(); after != before {
		t.Fatalf("a refused drain changed the entries:\nbefore %s\nafter  %s", before, after)
	}
	// The role's own session: the binding passes, and the drain reads both.
	w := newBindWorld("reviewer-codex")
	w.chain = map[int]uint64{70: 7}
	args, code, err := bindRulesCaller(ctx, w.deps(), "demo", []string{"subscribe", "--drain", "reviewer-codex"})
	if err != nil || code != 0 || len(w.logged) != 1 || !strings.Contains(w.logged[0], "reviewer-codex subscribe ") {
		t.Fatalf("own session: %v %d %v %q", args, code, err, w.logged)
	}
	sa, err := parseSubscribeArgs(args[1:])
	if err != nil || !sa.drain {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := runDrain(ctx, b, sa.agent, "host-1", &out, false); code != 0 || strings.Count(out.String(), `"event":"cmd"`) != 2 {
		t.Fatalf("own drain: %d %s", code, out.String())
	}
	if groups() == before {
		t.Error("the own drain changed nothing")
	}
}

func auditOf(t *testing.T, d rulesBind, raw []string) error {
	t.Helper()
	raw = expandArgs(raw)
	g, err := globalArgs(raw)
	if err != nil {
		return err // main refuses it first
	}
	if g.project == "" {
		g.project = "demo"
	}
	return auditRulesCall(d, g.project, raw, g.args)
}

func cat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
