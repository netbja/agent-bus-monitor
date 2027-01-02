package agentstate

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func boolp(b bool) *bool    { return &b }
func strp(s string) *string { return &s }

// Herdr exit step 2b, spec 4.3b: background work is none only when every
// source the client's profile declares authoritative says none; any source
// alone says running; a missing authoritative source is unknown (which the
// rule treats as running: fail closed).
func TestBackgroundJudgement(t *testing.T) {
	now := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	claude := Background{Authoritative: []string{SourceHooks, SourceProcess}, Helpers: compileAll(t, `^node$`)}
	codex := Background{Helpers: compileAll(t, `^codex$`), Screen: compileAll(t, `Background terminals`)}
	agy := Background{Authoritative: []string{SourceHooks}}
	idleProc := &ProcessFacts{Window: 10 * time.Second, Procs: []Proc{{Name: "node", Start: now.Add(-time.Hour), CPUGrowth: 10 * time.Millisecond}}}
	cases := []struct {
		name string
		prof Background
		f    Facts
		want BackgroundState
		what string
	}{
		{"every authoritative source says none", claude, Facts{Hooks: &HookFacts{}, Process: idleProc}, BackgroundNone, ""},
		{"a subagent", claude, Facts{Hooks: &HookFacts{Subagents: 2}, Process: idleProc}, BackgroundRunning, "subagent ×2"},
		{"background tasks, from Stop's list", claude, Facts{Hooks: &HookFacts{Tasks: 2}, Process: idleProc}, BackgroundRunning, "background task ×2"},
		{"the hooks say none", claude, Facts{Hooks: &HookFacts{}, Process: idleProc}, BackgroundNone, ""},
		{"a process that is no helper", claude, Facts{Hooks: &HookFacts{}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "node"}, {Name: "pytest", Start: now.Add(-4 * time.Minute)}}}}, BackgroundRunning, "process 'pytest' 4m"},
		{"an active helper", claude, Facts{Hooks: &HookFacts{}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "node", Start: now.Add(-90 * time.Second), CPUGrowth: 300 * time.Millisecond}}}}, BackgroundRunning, "process 'node' 1m"},
		{"a helper at the threshold is idle", claude, Facts{Hooks: &HookFacts{}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "node", CPUGrowth: 200 * time.Millisecond}}}}, BackgroundNone, ""},
		{"a launcher-configured MCP server is a helper", claude, Facts{Hooks: &HookFacts{}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "mcp-memory"}}}, ExtraHelpers: []string{"mcp-memory"}}, BackgroundNone, ""},
		{"an authoritative source not read", claude, Facts{Hooks: &HookFacts{}}, BackgroundUnknown, ""},
		{"nothing read", claude, Facts{}, BackgroundUnknown, ""},
		{"no authoritative source: never none", codex, Facts{Process: &ProcessFacts{Window: 10 * time.Second}, Screen: strp("› ready"), Hooks: &HookFacts{}}, BackgroundUnknown, ""},
		{"a non-authoritative source still says running", codex, Facts{Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "cargo", Start: now.Add(-30 * time.Second)}}}}, BackgroundRunning, "process 'cargo' 30s"},
		{"the screen says running", codex, Facts{Screen: strp("\x1b[1m2 Background terminals\x1b[0m running")}, BackgroundRunning, "background work on screen"},
		{"agy fullyIdle false", agy, Facts{Hooks: &HookFacts{FullyIdle: boolp(false)}}, BackgroundRunning, "background tasks"},
		{"agy fullyIdle true", agy, Facts{Hooks: &HookFacts{FullyIdle: boolp(true)}}, BackgroundNone, ""},
		{"several at once", claude, Facts{Hooks: &HookFacts{Subagents: 1}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "pytest", Start: now.Add(-125 * time.Second)}}}}, BackgroundRunning, "subagent ×1, process 'pytest' 2m"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.prof.Judge(c.f, now)
			if got.State != c.want || got.What() != c.what {
				t.Fatalf("got %v %q; want %v %q", got.State, got.What(), c.want, c.what)
			}
			if blocks := got.State != BackgroundNone; blocks != got.Blocks() {
				t.Fatalf("Blocks()=%v for %v", got.Blocks(), got.State)
			}
		})
	}
}

// Subagent counts: a start adds, a stop removes, never below zero, and a
// SessionStart resets, so a lost stop cannot hold the fact forever.
func TestSubagentCount(t *testing.T) {
	var h HookFacts
	for _, c := range []struct {
		event string
		want  int
	}{
		{"SubagentStart", 1}, {"SubagentStart", 2}, {"SubagentStop", 1},
		{"PostToolUse", 1}, {"SessionStart", 0}, {"SubagentStop", 0}, {"SubagentStart", 1},
	} {
		h = h.Apply(c.event)
		if h.Subagents != c.want {
			t.Fatalf("after %s: %d; want %d", c.event, h.Subagents, c.want)
		}
	}
	h.FullyIdle = boolp(false)
	if h = h.Apply("SessionStart"); h.FullyIdle != nil {
		t.Fatal("SessionStart kept agy's fullyIdle")
	}
}

// The profiles state their sources honestly: Claude Code's hooks and process
// tree; Codex's and Grok's process facts never authoritative (a shared
// daemon or leader process); the rest unverified, so never none yet.
func TestBackgroundProfiles(t *testing.T) {
	p := Profiles()
	want := map[string][]string{
		"claude": {SourceHooks, SourceProcess},
		"codex":  nil, "grok": nil, "kimi": nil, "agy": nil,
	}
	for c, w := range want {
		if got := p[c].Background.Authoritative; strings.Join(got, ",") != strings.Join(w, ",") {
			t.Errorf("%s authoritative %v; want %v", c, got, w)
		}
	}
	for _, c := range []string{"codex", "grok"} {
		for _, a := range p[c].Background.Authoritative {
			if a == SourceProcess {
				t.Errorf("%s: process facts authoritative", c)
			}
		}
	}
	for _, bad := range []string{
		"client = \"x\"\n[signature]\nprompt = '^>'\n[background]\nauthoritative = ['tea leaves']\n",
		"client = \"x\"\n[signature]\nprompt = '^>'\n[background]\nhelpers = ['(']\n",
		"client = \"x\"\n[signature]\nprompt = '^>'\nblocked = ['(']\n",
	} {
		if _, err := parseProfile("x.toml", []byte(bad)); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}

func compileAll(t *testing.T, ps ...string) []*regexp.Regexp {
	t.Helper()
	var out []*regexp.Regexp
	for _, p := range ps {
		out = append(out, regexp.MustCompile(p))
	}
	return out
}

// background-work-visible step 2: the process source's count and oldest age,
// for the observation: active non-helper descendants only, no names.
func TestJudgeProcessCount(t *testing.T) {
	now := time.Unix(1000000, 0)
	claude := Background{Authoritative: []string{SourceHooks, SourceProcess}}
	f := Facts{Process: &ProcessFacts{Window: 10 * time.Second, Procs: []Proc{
		{Name: "make", Seen: now.Add(-14 * time.Minute), CPUGrowth: 5 * time.Second},
		{Name: "go", Seen: now.Add(-3 * time.Minute), CPUGrowth: time.Second},
		{Name: "node", Start: now.Add(-40 * time.Minute)}, // an idle MCP helper: not counted
	}}, ExtraHelpers: []string{"node"}}
	j := claude.Judge(f, now)
	if j.Procs() != 2 || j.OldestAge() != 14*time.Minute {
		t.Fatalf("procs %d oldest %v", j.Procs(), j.OldestAge())
	}
	if j.What() != "process 'make', process 'go'" { // a first sight never enters the text
		t.Fatalf("what %q", j.What())
	}
	if j := claude.Judge(Facts{Process: &ProcessFacts{Window: 10 * time.Second}}, now); j.Procs() != 0 || j.OldestAge() != 0 {
		t.Fatalf("no process: %d %v", j.Procs(), j.OldestAge())
	}
}

// background-work-visible §4b: the agent's declared text is a fourth source,
// always running; the judgement names the source that blocked; without the
// declaration (context escalation, for auto-clear) the judgement is the
// other sources' alone.
func TestJudgeDeclared(t *testing.T) {
	now := time.Unix(1000000, 0)
	claude := Background{Authoritative: []string{SourceHooks, SourceProcess}}
	text := "2 checks running"
	idle := &ProcessFacts{Window: 10 * time.Second}
	j := claude.Judge(Facts{Hooks: &HookFacts{}, Process: idle, Declared: &text}, now)
	if j.State != BackgroundRunning || j.Source() != SourceDeclared || j.What() != "declared: 2 checks running" {
		t.Fatalf("declared: %v %q %q", j.State, j.Source(), j.What())
	}
	if w := j.WithoutDeclared(); w.State != BackgroundNone || w.What() != "" {
		t.Fatalf("without the declaration, hooks and process say none: %v %q", w.State, w.What())
	}
	busy := &ProcessFacts{Window: 10 * time.Second, Procs: []Proc{{Name: "make", CPUGrowth: time.Second}}}
	j = claude.Judge(Facts{Hooks: &HookFacts{}, Process: busy, Declared: &text}, now)
	if w := j.WithoutDeclared(); w.State != BackgroundRunning || w.Source() != SourceProcess {
		t.Fatalf("observed work still skips: %v %q", w.State, w.Source())
	}
	if j := claude.Judge(Facts{Hooks: &HookFacts{Subagents: 1}, Process: idle}, now); j.Source() != SourceHooks {
		t.Fatalf("source %q", j.Source())
	}
	// Claude's Stop list alone (step 1's tasks, merged before this step).
	if j := claude.Judge(Facts{Hooks: &HookFacts{Tasks: 2}, Process: idle}, now); j.Source() != SourceHooks {
		t.Fatalf("tasks source %q", j.Source())
	}
	if j := claude.Judge(Facts{}, now); j.Source() != "unknown" {
		t.Fatalf("unknown source %q", j.Source())
	}
}

// DirectHelpers: a direct child that is not a shell is the client's helper,
// whatever its CPU, and so is its whole subtree (codegraph's watcher, an npx
// MCP server's node); a direct shell and its subtree still count, and so does
// a process of unknown branch; a profile without it counts them all.
func TestJudgeDirectHelpers(t *testing.T) {
	now := time.Unix(1000000, 0)
	procs := &ProcessFacts{Window: 10 * time.Second, Procs: []Proc{
		{Name: "codebase-memory", Branch: "codebase-memory", CPUGrowth: 9 * time.Second},
		{Name: "MainThread", Branch: "MainThread", CPUGrowth: 9 * time.Second}, // codegraph's node
		{Name: "MainThread", Branch: "MainThread", CPUGrowth: 9 * time.Second}, // its watcher, a grandchild
		{Name: "node", Branch: "npm exec", CPUGrowth: 9 * time.Second},         // an npx-started server
	}}
	claude := Background{Authoritative: []string{SourceHooks, SourceProcess}, DirectHelpers: true}
	if j := claude.Judge(Facts{Hooks: &HookFacts{}, Process: procs}, now); j.State != BackgroundNone || j.Procs() != 0 {
		t.Fatalf("the client's helpers and their children: %v %d %q", j.State, j.Procs(), j.What())
	}
	work := &ProcessFacts{Window: 10 * time.Second, Procs: append(procs.Procs,
		Proc{Name: "bash", Branch: "bash"}, Proc{Name: "node", Branch: "bash", CPUGrowth: time.Second}, Proc{Name: "pytest"})}
	if j := claude.Judge(Facts{Hooks: &HookFacts{}, Process: work}, now); j.State != BackgroundRunning || j.Procs() != 3 ||
		j.What() != "process 'bash', process 'node', process 'pytest'" {
		t.Fatalf("a command under its shell, and one of unknown branch: %v %d %q", j.State, j.Procs(), j.What())
	}
	other := Background{Authoritative: []string{SourceProcess}}
	if j := other.Judge(Facts{Process: procs}, now); j.State != BackgroundRunning || j.Procs() != 4 {
		t.Fatalf("without DirectHelpers: %v %d", j.State, j.Procs())
	}
}

// HelperBranches: a direct child whose name the profile lists is a helper,
// with its subtree, whatever its CPU; any other direct child still counts,
// so a command a one-command shell exec'd in place (Codex) is still work.
func TestJudgeHelperBranches(t *testing.T) {
	now := time.Unix(1000000, 0)
	codex := Background{HelperBranches: []*regexp.Regexp{regexp.MustCompile(`^codex-code-mode$`), regexp.MustCompile(`^codebase-memory$`)}}
	helpers := []Proc{
		{Name: "codex-code-mode", Branch: "codex-code-mode", CPUGrowth: 9 * time.Second},
		{Name: "codebase-memory", Branch: "codebase-memory", CPUGrowth: 9 * time.Second},
		{Name: "git", Branch: "codebase-memory", CPUGrowth: 9 * time.Second},
	}
	if j := codex.Judge(Facts{Process: &ProcessFacts{Window: 10 * time.Second, Procs: helpers}}, now); j.State != BackgroundUnknown || j.Procs() != 0 {
		t.Fatalf("the listed helpers: %v %d %q", j.State, j.Procs(), j.What())
	}
	work := append(helpers, Proc{Name: "npm", Branch: "npm"}, Proc{Name: "MainThread", Branch: "MainThread"}, Proc{Name: "pytest"})
	if j := codex.Judge(Facts{Process: &ProcessFacts{Window: 10 * time.Second, Procs: work}}, now); j.State != BackgroundRunning ||
		j.What() != "process 'npm', process 'MainThread', process 'pytest'" {
		t.Fatalf("exec'd in place, an unlisted branch, an unknown one: %v %q", j.State, j.What())
	}
}

// The shipped Codex profile lists its code-mode host and the MCP server named
// apart from any command; node ("MainThread" on Node 24, codegraph's too) is
// not listed: a dev server is node as well.
func TestProfilesHelperBranches(t *testing.T) {
	bg := Profiles()["codex"].Background
	for name, want := range map[string]bool{"codex-code-mode": true, "codebase-memory": true, "MainThread": false, "node": false, "bash": false} {
		if got := anyMatch(bg.HelperBranches, name); got != want {
			t.Errorf("codex %q: %v, want %v", name, got, want)
		}
	}
	if Profiles()["claude"].Background.HelperBranches != nil {
		t.Error("claude lists helper branches: direct_helpers covers it")
	}
}

// The shipped Claude Code profile declares it; the others do not.
func TestProfilesDirectHelpers(t *testing.T) {
	for client, want := range map[string]bool{"claude": true, "codex": false, "grok": false, "kimi": false, "agy": false} {
		if got := Profiles()[client].Background.DirectHelpers; got != want {
			t.Errorf("%s: %v, want %v", client, got, want)
		}
	}
}

// A direct child whose argv its host matched to this client's
// helper_branch_args (BranchArgsHelper) is a helper, with its subtree
// (codegraph's node, MainThread by name, and its watcher), whatever its CPU;
// a direct child by the same name not matched still counts, and so does one
// of unknown branch (fail closed).
func TestJudgeHelperBranchArgs(t *testing.T) {
	now := time.Unix(1000000, 0)
	codex := Background{}
	helpers := []Proc{
		{Name: "MainThread", Branch: "MainThread", BranchArgsHelper: true, CPUGrowth: 9 * time.Second},
		{Name: "MainThread", Branch: "MainThread", BranchArgsHelper: true, CPUGrowth: 9 * time.Second}, // its watcher
	}
	if j := codex.Judge(Facts{Process: &ProcessFacts{Window: 10 * time.Second, Procs: helpers}}, now); j.Procs() != 0 || j.What() != "" {
		t.Fatalf("codegraph's MCP server and its watcher: %d %q", j.Procs(), j.What())
	}
	work := append(helpers,
		Proc{Name: "MainThread", Branch: "MainThread"},
		Proc{Name: "MainThread", BranchArgsHelper: true})
	if j := codex.Judge(Facts{Process: &ProcessFacts{Window: 10 * time.Second, Procs: work}}, now); j.State != BackgroundRunning || j.Procs() != 2 {
		t.Fatalf("not matched, an unknown branch: %v %d %q", j.State, j.Procs(), j.What())
	}
}

// HelperOf names the clients whose profile matches an argv: codex for
// codegraph's server, none for anything else or an argv not read.
func TestHelperOf(t *testing.T) {
	cg := "/home/u/.codegraph/versions/v1.2.0/node --liftoff-only /home/u/.codegraph/versions/v1.2.0/lib/dist/bin/codegraph.js serve --mcp --path /home/u/p"
	if got := HelperOf(cg); len(got) != 1 || got[0] != "codex" {
		t.Errorf("codegraph: %v", got)
	}
	for _, args := range []string{"", "node /srv/app/server.js", "bash -c x"} {
		if got := HelperOf(args); got != nil {
			t.Errorf("%q: %v", args, got)
		}
	}
}

// The shipped Codex profile knows codegraph's MCP server by its argv, as
// /proc showed it under codex-cli (2026-12-03); node running anything else,
// codegraph run as a command, and an unread argv do not match.
func TestProfilesHelperBranchArgs(t *testing.T) {
	bg := Profiles()["codex"].Background
	for args, want := range map[string]bool{
		"/home/u/.codegraph/versions/v1.2.0/node --liftoff-only /home/u/.codegraph/versions/v1.2.0/lib/dist/bin/codegraph.js serve --mcp --path /home/u/p": true,
		"/home/u/.codegraph/versions/v1.2.0/node /home/u/.codegraph/versions/v1.2.0/lib/dist/bin/codegraph.js serve --mcp":                                 true,
		"node /srv/app/server.js --mcp":                                                                             false,
		"node /home/u/.codegraph/lib/dist/bin/codegraph.js index":                                                   false,
		"/home/u/.codegraph/versions/v1/node /home/u/.codegraph/versions/v1/lib/dist/bin/codegraph.js serve --mcpx": false,
		"/tmp/node /tmp/codegraph.js serve --mcp":                                                                   false,
		"/usr/bin/node /home/u/.codegraph/versions/v1/lib/dist/bin/codegraph.js serve --mcp":                        true,
		"python3 /home/u/.codegraph/versions/v1/lib/dist/bin/codegraph.js serve --mcp":                              false,
		"node --require=/tmp/x.js /home/u/.codegraph/versions/v1/lib/dist/bin/codegraph.js serve --mcp":             false,
		"node --eval=x /home/u/.codegraph/versions/v1/lib/dist/bin/codegraph.js serve --mcp":                        false,
		"/home/u/.codegraph/versions/v1/node /tmp/codegraph.js serve --mcp":                                         false,
		"bash -c node codegraph.js serve --mcp":                                                                     false,
		"":                                                                                                          false,
	} {
		if got := anyMatch(bg.HelperBranchArgs, args); got != want {
			t.Errorf("codex %q: %v, want %v", args, got, want)
		}
	}
	for _, client := range []string{"claude", "grok", "kimi", "agy"} {
		if Profiles()[client].Background.HelperBranchArgs != nil {
			t.Errorf("%s lists helper branch args", client)
		}
	}
}

// code-intel §8: Codex's profile declares the relay (code_intel_relay):
// an argv of exactly its shape, its three names valid, is the clients'
// that declare it; any other word, order or name is none. The executable is
// the holder's to check (holder.relayHelperOf), never this argv's first word.
func TestRelayHelperOf(t *testing.T) {
	relay := []string{"/any/agentbus", "code-intel", "mcp", "--project", "demo", "--agent", "coder", "--role", "coder"}
	if got := RelayHelperOf(relay); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("relay: %v", got)
	}
	with := func(i int, v string) []string { a := slices.Clone(relay); a[i] = v; return a }
	for name, argv := range map[string][]string{
		"empty":         nil,
		"argv0 only":    relay[:1],
		"a word short":  relay[:8],
		"a word more":   append(slices.Clone(relay), "--x"),
		"watch":         with(2, "watch"),
		"subscribe":     with(1, "subscribe"),
		"flags swapped": with(3, "--agent"),
		"Demo":          with(4, "Demo"),
		"multibyte":     with(4, "dém"),
		"long name":     with(6, "c"+strings.Repeat("o", 32)),
		"empty role":    with(8, ""),
		"a space":       with(8, "coder x"),
	} {
		if got := RelayHelperOf(argv); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	for _, client := range []string{"claude", "grok", "kimi", "agy"} {
		if Profiles()[client].Background.CodeIntelRelay {
			t.Errorf("%s declares the relay", client)
		}
	}
	// No argv pattern stands for it any more (reviewer-codex on r3).
	if got := HelperOf("/tmp/agentbus code-intel mcp --project demo --agent coder --role coder"); got != nil {
		t.Errorf("an argv alone passes: %v", got)
	}
}

// dispatch-bg-tasks: a hooks task that runs as a process of the client (a
// shell, a command monitor) is believed only while the process source, read,
// sees a descendant: the Stop list of a resumed session can keep tasks whose
// process is gone (master's two monitors, 2026-12-15). A task that runs in the
// client (a workflow, a subagent) is never judged by the tree; an unread tree
// judges nothing.
func TestJudgeHookProcessTasksNeedTheTree(t *testing.T) {
	now := time.Unix(1000000, 0)
	claude := Background{Authoritative: []string{SourceHooks, SourceProcess}}
	empty := &ProcessFacts{Window: 10 * time.Second}
	cases := []struct {
		name  string
		f     Facts
		state BackgroundState
		what  string
	}{
		{"stale: the tree read, none", Facts{Hooks: &HookFacts{Tasks: 2, ProcTasks: 2}, Process: empty}, BackgroundNone, ""},
		{"a task in the client stays", Facts{Hooks: &HookFacts{Tasks: 3, ProcTasks: 2}, Process: empty}, BackgroundRunning, "background task ×1"},
		{"a descendant: all counted", Facts{Hooks: &HookFacts{Tasks: 2, ProcTasks: 2}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "sleep", Branch: "bash", Start: now.Add(-time.Minute)}}}}, BackgroundRunning, "background task ×2, process 'sleep' 1m"},
		{"the tree unread: counted", Facts{Hooks: &HookFacts{Tasks: 2, ProcTasks: 2}}, BackgroundRunning, "background task ×2"},
		{"a helper alone is no descendant", Facts{Hooks: &HookFacts{Tasks: 1, ProcTasks: 1}, Process: &ProcessFacts{Window: 10 * time.Second,
			Procs: []Proc{{Name: "codebase-memory", Branch: "codebase-memory"}}}}, BackgroundNone, ""},
	}
	claude.DirectHelpers = true
	for _, c := range cases {
		j := claude.Judge(c.f, now)
		if j.State != c.state || j.What() != c.what {
			t.Errorf("%s: %v %q, want %v %q", c.name, j.State, j.What(), c.state, c.what)
		}
	}
}

// drain-line §3.2: what a judgement says runs, by group. Each thing that makes it
// say running is in one, and a helper in none.
func TestBackgroundWork(t *testing.T) {
	b := Background{Helpers: compileAll(t, `^node$`), Screen: compileAll(t, `Background terminals`)}
	procs := func(names ...string) *ProcessFacts {
		p := &ProcessFacts{Window: time.Second}
		for _, n := range names {
			name, listen, _ := strings.Cut(n, "@")
			p.Procs = append(p.Procs, Proc{Name: name, Listen: listen})
		}
		return p
	}
	task := Work{What: WorkTask, N: 1}
	for name, c := range map[string]struct {
		f    Facts
		want []Work
	}{
		"nothing": {Facts{Hooks: &HookFacts{}, Process: procs("node")}, nil},
		"each": {Facts{Hooks: &HookFacts{Subagents: 2, Tasks: 3}, Process: procs("go", "sleep", "bash", "sleep", "redis-server@:1", "redis-server@:2", "redis-server@:3")},
			[]Work{{WorkSubagent, "", 2}, {WorkTask, "", 3}, {WorkBroker, "redis-server", 3}, {WorkProgram, "sleep", 2}, {WorkProgram, "bash", 1}, {WorkProgram, "go", 1}}},
		"a redis-server that says no address": {Facts{Process: procs("redis-server", "redis-server@:1")}, []Work{{WorkBroker, "redis-server", 1}, {WorkProgram, "redis-server", 1}}},
		"the tasks of a tree with none":       {Facts{Hooks: &HookFacts{Tasks: 2, ProcTasks: 1}, Process: procs()}, []Work{task}},
		"the client's word alone":             {Facts{Hooks: &HookFacts{FullyIdle: boolp(false)}}, []Work{task}},
		"its word, and its count":             {Facts{Hooks: &HookFacts{Tasks: 4, FullyIdle: boolp(false)}}, []Work{{WorkTask, "", 4}}},
		"the screen":                          {Facts{Screen: strp("2 Background terminals")}, []Work{task}},
		"declared":                            {Facts{Declared: strp("a long build")}, []Work{task}},
		"a name that is none":                 {Facts{Process: procs("\x1b[2J")}, []Work{{WorkProgram, "?", 1}}},
	} {
		if got := b.Judge(c.f, time.Time{}).Work(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	for _, w := range []string{WorkSubagent, WorkTask, WorkBroker, WorkProgram, WorkOthers} {
		if !ValidWork(w) {
			t.Errorf("%s is no work", w)
		}
	}
	if ValidWork("") || ValidWork("virus") {
		t.Error("any word is work")
	}
}
