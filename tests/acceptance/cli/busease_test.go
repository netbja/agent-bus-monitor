package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// The acceptance tests of docs/superpowers/specs/2026-12-28-bus-ease-design.md
// (§6 to §10). bob writes the change, zoe sends the work, foureyes reviews, and
// the task and its verdict subject are both "parser".

// As runs agentbus as agent on the world's project and the disposable broker.
func (w *World) As(agent string, args ...string) Run {
	w.t.Helper()
	return w.Agentbus(append(w.Real(), "AGENT_BUS_PROJECT="+w.Project, "AGENT_BUS_AGENT="+agent), args...)
}

// Must is As, for a command that has to work.
func (w *World) Must(agent string, args ...string) Run {
	w.t.Helper()
	r := w.As(agent, args...)
	if r.Code != 0 {
		w.t.Fatalf("setup: %s as %s: exit %d\n%s%s", r.Line, agent, r.Code, r.Out, r.Err)
	}
	return r
}

// Sh runs a command line as an agent that copies it does: in a shell, where
// agentbus is on PATH.
func (w *World) Sh(agent, line string) Run {
	w.t.Helper()
	c := exec.Command("sh", "-c", line)
	c.Dir = w.Home
	c.Env = w.Env(append(w.Real(), "AGENT_BUS_PROJECT="+w.Project, "AGENT_BUS_AGENT="+agent,
		"PATH="+built.dir+string(filepath.ListSeparator)+os.Getenv("PATH"))...)
	var out, errb strings.Builder
	c.Stdout, c.Stderr = &out, &errb
	_ = c.Run()
	return Run{Line: line, Out: out.String(), Err: errb.String(), Code: c.ProcessState.ExitCode()}
}

func (w *World) git(args ...string) string {
	w.t.Helper()
	c := exec.Command("git", append([]string{"-C", w.Home, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		w.t.Fatalf("setup: git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Checkout makes the commands' directory a repository: main, as origin has it
// too, and bob/parser, checked out, with one change to file. It returns both tips.
func (w *World) Checkout(file string) (base, head string) {
	w.t.Helper()
	w.git("init", "-q", "-b", "main", w.Home)
	w.git("commit", "-q", "--allow-empty", "-m", "start")
	base = w.git("rev-parse", "HEAD")
	w.git("update-ref", "refs/remotes/origin/main", base)
	w.git("checkout", "-q", "-b", "bob/parser")
	return base, w.Commit(file)
}

// Commit adds one change to file on the branch checked out.
func (w *World) Commit(file string) string {
	w.t.Helper()
	path := filepath.Join(w.Home, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := f.WriteString("one more line\n"); err != nil {
		w.t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		w.t.Fatal(err)
	}
	w.git("add", file)
	w.git("commit", "-q", "-m", "change "+file)
	return w.git("rev-parse", "HEAD")
}

// Send records the request parser, from zoe to bob; Accepted accepts it, and
// InReview puts its branch in review.
func (w *World) Send(more ...string) {
	w.t.Helper()
	w.Must("zoe", append(append([]string{"request", "send", "parser", "bob", "--own", "a test"}, more...), "do it")...)
}

func (w *World) Accepted() {
	w.t.Helper()
	w.Send()
	w.Must("bob", "request", "accept", "parser")
}

func (w *World) InReview() {
	w.t.Helper()
	w.Accepted()
	w.Must("bob", "request", "review", "parser", "--branch", "bob/parser")
}

// Verdict records reviewer's decision on bob's head.
func (w *World) Verdict(reviewer, head, decision string) {
	w.t.Helper()
	args := []string{"verdict", "--subject", "parser", "--head", head}
	if decision == "reject" {
		args = append(args, "--finding", "logic")
	}
	w.Must(reviewer, append(args, "bob", decision, "read")...)
}

// Bus is the project on the disposable broker, for what no command writes.
func (w *World) Bus() *bus.Bus {
	w.t.Helper()
	b, err := bus.Open(bus.OnRedis(w.R), w.Project)
	if err != nil {
		w.t.Fatal(err)
	}
	return b
}

// Old writes an entry of kind as it stands in the stream, whatever a command
// would refuse today: the ones already written must stay readable.
func (w *World) Old(kind string, fields map[string]any) (id string) {
	w.t.Helper()
	id, err := w.R.XAdd(context.Background(), &redis.XAddArgs{Stream: bus.StreamKey(w.Project, kind), Values: fields}).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// Written is how many entries the project's stream of kind holds.
func (w *World) Written(kind string) int64 {
	w.t.Helper()
	n, err := w.R.XLen(context.Background(), bus.StreamKey(w.Project, kind)).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

// Gated reports whether a gate is open on agent.
func (w *World) Gated(agent string) bool {
	w.t.Helper()
	return w.As(agent, "gate", agent).Code != 0
}

// drained is what a woken agent reads, line by line.
func (w *World) drained(agent string, before ...string) []string {
	w.t.Helper()
	return lines(w.Must(agent, append(before, "subscribe", "--drain", "--brief", agent)...).Out)
}

func lines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }

// starting is the lines that begin with word, spaces before it aside.
func starting(ls []string, word string) (out []string) {
	for _, l := range ls {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, word) {
			out = append(out, l)
		}
	}
	return out
}

// §6: a line that a file or a running process holds may be another build's, and
// is not checked. An exit 2 of a hook blocks the client's stop, and a unit that
// fails is started again.
func TestTodayALineHeldElsewhereKeepsItsAnswer(t *testing.T) {
	w := NewWorld(t, "")
	for _, c := range []struct {
		line string
		code int
		says string // on stderr; "" is silence
	}{
		{"roles turn start --bogus", 0, ""},
		{"roles turn end --bogus", 0, ""},
		{"roles report-resume x --bogus", 0, ""},
		{"roles prove-session x --bogus", 0, ""},
		{"roles record-resume x --bogus", 0, ""},
		{"roles launch --bogus", 1, "agent roles: "},
		{"service run dispatch --bogus", 0, ""},
		{"service run updater --bogus", 0, "not restarting"},
		{"service supervise --bogus", 2, "usage: agentbus --project <p> service supervise"},
		{"holder --bogus", 0, "not restarting"},
		{"statusline --bogus", 0, ""},
		{"broker --bogus", 2, "usage: agentbus broker"},
		// The updater's loop, which an update does not restart, starts these.
		// They do nothing here: update refuses the word itself.
		{"update --auto --bogus", 2, "usage: agentbus [--project <p>] update"},
		{"update --check --bogus", 2, "usage: agentbus [--project <p>] update"},
		{"update --drains --bogus", 2, "usage: agentbus [--project <p>] update"},
		{"update --services --bogus", 2, "usage: agentbus [--project <p>] update"},
		// These two read their words once they have their broker, and refuse
		// one they do not know: nothing is started here.
		{"dispatch --bogus", 2, `error: dispatch: unknown argument "--bogus"`},
		{"missions --bogus", 2, "usage: missions [--repo DIR]"},
	} {
		env := []string{"AGENT_BUS_PROJECT=" + w.Project}
		if strings.HasPrefix(c.line, "dispatch") || strings.HasPrefix(c.line, "missions") {
			env = append(env, w.Real()...)
		}
		r := w.Agentbus(env, strings.Fields(c.line)...)
		out := ""
		if strings.HasPrefix(c.line, "statusline") {
			out = "\n" // the line it draws, empty here
		}
		if r.Code != c.code || r.Out != out || (c.says == "") != (r.Err == "") || !strings.Contains(r.Err, c.says) {
			t.Errorf("%s: exit %d, want %d, %q on stdout and %q\nstdout: %s\nstderr: %s", r.Line, r.Code, c.code, out, c.says, r.Out, r.Err)
		}
		if strings.Contains(r.Err, "Closest:") || strings.Contains(r.Err, "try:") {
			t.Errorf("%s was checked: %s", r.Line, r.Err)
		}
	}
}

// §6: what an older agentbus asks the new one while it updates, and what the
// scripts ask. Their verbs are in no usage line, and a refusal stops the update.
func TestTodayWhatAnotherBuildAsksIsAnswered(t *testing.T) {
	w := NewWorld(t, "")
	env := []string{"ROLES_TOML=" + filepath.Join(repoRoot(t), "roles.toml")}
	for line, says := range map[string]string{
		"acl want --json":         `"users"`,
		"roles skill-plan --json": "{",
		"roles projects-dir":      "/",
	} {
		if r := w.Agentbus(env, strings.Fields(line)...); r.Code != 0 || !strings.Contains(r.Out, says) {
			t.Errorf("%s: exit %d, want 0 and %q\nstdout: %s\nstderr: %s", r.Line, r.Code, says, r.Out, r.Err)
		}
	}
}

// §9: --ref and --subject are read wherever they stand in a challenge.
func TestTodayAChallengesFlagsMayFollowItsText(t *testing.T) {
	w := NewWorld(t, "")
	w.Must("bob", "challenge", "foureyes", "look", "--subject", "parser", "--ref", "r1")
	if got := w.last("cmd"); got != "look" {
		t.Errorf("the challenge says %q", got)
	}
	if out := w.As("foureyes", "gate", "foureyes").Out; !strings.Contains(out, "r1") || !strings.Contains(out, "[subject parser]") {
		t.Errorf("the gate is %q", out)
	}
}

// §9, §10: what an entry without the new fields prints. Its readers, and
// drain's JSON, must not move for it.
func TestTodayAnEntryReadsAsItIs(t *testing.T) {
	w := NewWorld(t, "")
	w.Must("bob", "challenge", "foureyes", "--subject", "parser", "--ref", "r1", "first line\nsecond line")
	w.Must("bob", "cmd", "zoe", "a plain directive")
	if got := w.drained("foureyes"); len(got) != 1 || !strings.HasSuffix(got[0], ` bob [challenge r1]: first line\nsecond line`) {
		t.Errorf("drain --brief prints\n%s", strings.Join(got, "\n"))
	}
	if got := lines(w.Must("zoe", "thread", "r1").Out); len(got) != 2 || !strings.Contains(got[1], `"first line\nsecond line"`) {
		t.Errorf("thread prints\n%s", strings.Join(got, "\n"))
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(w.Must("zoe", "subscribe", "--drain", "zoe").Out), &ev); err != nil {
		t.Fatal(err)
	}
	if ev["v"] != 1.0 || ev["body"] != "a plain directive" || ev["from"] != "bob" {
		t.Errorf("drain's JSON is %v", ev)
	}
	for _, k := range []string{"head", "base", "paths", "need"} {
		if v, ok := ev[k]; ok {
			t.Errorf("drain's JSON has %s = %v, which the entry does not", k, v)
		}
	}
}

// §6: a script that reads drain's JSON gets nothing when nothing waits.
func TestTodayAnEmptyDrainIsSilentInJSON(t *testing.T) {
	w := NewWorld(t, "")
	if r := w.As("zoe", "subscribe", "--drain", "zoe"); r.Code != 64 || r.Out != "" || r.Err != "" {
		t.Errorf("%s: exit %d, want 64 and silence\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
}

// §10: a gate already open under a name that starts with a dash can still be
// answered, whatever the commands that open one refuse.
func TestTodayAGateOpenUnderADashCanBeAnswered(t *testing.T) {
	w := NewWorld(t, "")
	_, head := w.Checkout("docs/a.md")
	if err := w.Bus().OpenChallenge(context.Background(), "foureyes", "--old", bus.FormatGateMeta("bob", "--parser", "look")); err != nil {
		t.Fatal(err)
	}
	w.Must("foureyes", "verdict", "--subject", "--parser", "--ref", "--old", "--head", head, "bob", "approve", "read")
	if w.Gated("foureyes") {
		t.Error("the gate is still open")
	}
}
