package pushlock

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	project = "demo"
	refusal = "/dev/null/agentbus-push-lock/this-role-does-not-push/ask-master-to-deliver"
)

var build struct {
	sync.Once
	dir, out string
	err      error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if build.dir != "" {
		_ = os.RemoveAll(build.dir)
	}
	os.Exit(code)
}

func repoRoot(t testing.TB) string {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..", "..")
}

// binary is agentbus, built once.
func binary(t testing.TB) string {
	t.Helper()
	build.Do(func() {
		if build.dir, build.err = os.MkdirTemp("", "pushlock"); build.err != nil {
			return
		}
		c := exec.Command("go", "build", "-o", filepath.Join(build.dir, "agentbus"), "./cmd/agentbus")
		c.Dir = repoRoot(t)
		out, err := c.CombinedOutput()
		build.out, build.err = string(out), err
	})
	if build.err != nil {
		t.Fatalf("build agentbus: %v\n%s", build.err, build.out)
	}
	return filepath.Join(build.dir, "agentbus")
}

// The roles: master delivers; coder, cox, gro, ag, and kim do not, each on the
// client of its name's start (coder on Claude Code).
const roles = `schema_version = 2

[defaults]
profile = "claude"

[profiles.claude]
client = "claude-code"
provider = "anthropic"
model = "opus"
options = { permission = "manual" }

[profiles.codex]
client = "codex"
provider = "openai"
model = "gpt-5.6"
options = { sandbox = "workspace-write", approval = "on-request" }

[profiles.grok]
client = "grok"
provider = "xai"
model = "grok-5"

[profiles.agy]
client = "agy"
provider = "google"
model = "gemini-3-pro"

[profiles.kimi]
client = "kimi-cli"
provider = "moonshot"
model = "kimi-k3"

[roles.master]
tier = "boot"
delivers = true

[roles.coder]
tier = "boot"

[roles.cox]
tier = "boot"
profile = "codex"

[roles.gro]
tier = "boot"
profile = "grok"

[roles.ag]
tier = "boot"
profile = "agy"

[roles.kim]
tier = "boot"
profile = "kimi"
`

// The stand-in client: it answers --help with every flag a launch asks for,
// else writes what it was started with and runs the test's script, as a
// client's shell tool runs a command.
const client = `#!/bin/sh
case "$1" in --help|--version)
	echo "--model --append-system-prompt --name --settings --permission-mode --config --sandbox --ask-for-approval --rules --deny --agent-file --effort --prompt-interactive --dangerously-skip-permissions --mode --add-dir 1.0.0"
	exit 0;;
esac
printf '%s\n' "$@" > "$OUT/argv"
env > "$OUT/env"
exec sh -c "$SCRIPT" > "$OUT/script" 2>&1
`

// World is one computer: a home, agentbus with its roles, a project cloned
// from a bare repository, and stand-in clients.
type World struct {
	t    *testing.T
	root string
	Repo string // the project's folder
	Bare string // the repository it was cloned from
	Env  []string
}

func NewWorld(t *testing.T) *World {
	t.Helper()
	forStep(t, "plLock")
	w := &World{t: t, root: t.TempDir()}
	w.Repo, w.Bare = w.path("work", project), w.path("forge", "demo.git")
	for _, d := range []string{"home", "run", "bin", "out", "forge", "checkout/roles"} {
		if err := os.MkdirAll(w.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := os.ReadFile(binary(t))
	if err != nil {
		t.Fatal(err)
	}
	w.Write("checkout/agentbus", string(bin), 0o700)
	w.Write("checkout/roles.toml", roles, 0o600)
	for _, r := range []string{"master", "coder", "cox", "gro", "ag", "kim"} {
		w.Write("checkout/roles/"+r+".md", "You are "+r+".\n", 0o600)
	}
	for _, c := range []string{"claude", "codex", "grok", "agy", "kimi"} {
		w.Write("bin/"+c, client, 0o700)
	}
	w.Write("home/.gitconfig", "[user]\n\tname = t\n\temail = t@example.invalid\n[init]\n\tdefaultBranch = main\n", 0o600)
	w.Git(w.root, "init", "-q", "--bare", w.Bare)
	w.Git(w.root, "init", "-q", w.Repo)
	w.Git(w.Repo, "commit", "-q", "--allow-empty", "-m", "start")
	w.Git(w.Repo, "remote", "add", "origin", w.Bare)
	w.Git(w.Repo, "push", "-q", "origin", "HEAD:refs/heads/main")
	return w
}

func (w *World) path(rel ...string) string {
	return filepath.Join(append([]string{w.root}, rel...)...)
}

func (w *World) Write(rel, body string, mode os.FileMode) {
	w.t.Helper()
	f := w.path(rel)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(body), mode); err != nil {
		w.t.Fatal(err)
	}
}

// base is the environment of the person's terminal: nothing of the test's own.
func (w *World) base() []string {
	return []string{"PATH=" + w.path("bin") + ":" + os.Getenv("PATH"), "HOME=" + w.path("home"), "XDG_CONFIG_HOME=" + w.path("config"),
		"XDG_STATE_HOME=" + w.path("state"), "XDG_CACHE_HOME=" + w.path("cache"), "XDG_RUNTIME_DIR=" + w.path("run"),
		"CLAUDE_CONFIG_DIR=" + w.path("claude"), "CODEX_HOME=" + w.path("codex"), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_SSH_COMMAND=false", "OUT=" + w.path("out"), "ROLES_TOML=" + w.path("checkout/roles.toml"), "AGENTBUS_BIN=" + w.path("checkout/agentbus")}
}

func (w *World) command(dir string, env []string, argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir, c.Env = dir, append(w.base(), env...)
	c.WaitDelay = 2 * time.Second
	out, err := c.CombinedOutput()
	return string(out), err
}

// Git runs git as the person does, in a terminal of their own.
func (w *World) Git(dir string, args ...string) string {
	w.t.Helper()
	out, err := w.command(dir, nil, append([]string{"git"}, args...)...)
	if err != nil {
		w.t.Fatalf("setup: git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(out)
}

// Launched is one agent, started, that ran its script and ended.
type Launched struct {
	Said   string            // what the launch printed
	Script string            // what the script printed, both streams
	Code   error             // the script's
	Env    map[string]string // what the client got
	Argv   []string
}

// Launch starts role as agent-launch does, with script run by its client.
func (w *World) Launch(role, script string, env ...string) Launched {
	w.t.Helper()
	for _, f := range []string{"argv", "env", "script"} {
		_ = os.Remove(w.path("out", f))
	}
	said, err := w.command(w.Repo, append(append(slices.Clone(w.Env), "SCRIPT="+script), env...), w.path("checkout/agentbus"), "roles", "launch", role, project)
	l := Launched{Said: said, Code: err, Env: map[string]string{}}
	raw, e := os.ReadFile(w.path("out/env"))
	if e != nil {
		w.t.Fatalf("%s's client did not start: %v\n%s", role, err, said)
	}
	for _, kv := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			l.Env[k] = v
		}
	}
	a, _ := os.ReadFile(w.path("out/argv"))
	s, _ := os.ReadFile(w.path("out/script"))
	l.Argv, l.Script = strings.Split(strings.TrimSuffix(string(a), "\n"), "\n"), string(s)
	return l
}

// Refs are a bare repository's branches.
func (w *World) Refs(bare string) string {
	return w.Git(w.root, "-C", bare, "for-each-ref", "--format=%(refname) %(objectname)")
}

// Refused fails the test unless script, run by role's client, was stopped by
// the lock and changed no branch.
func (w *World) Refused(what, role, script string) Launched {
	w.t.Helper()
	before := w.Refs(w.Bare)
	l := w.Launch(role, script)
	if l.Code == nil || !strings.Contains(l.Script, refusal) {
		w.t.Errorf("%s: %s's %q was not refused by the lock: %v\n%s%s", what, role, script, l.Code, l.Said, l.Script)
	}
	if after := w.Refs(w.Bare); after != before {
		w.t.Errorf("%s: %s's %q moved the branches:\n%s\nwere\n%s", what, role, script, after, before)
	}
	return l
}

// Works fails the test unless script, run by role's client, succeeded.
func (w *World) Works(what, role, script string) Launched {
	w.t.Helper()
	l := w.Launch(role, script)
	if l.Code != nil {
		w.t.Errorf("%s: %s's %q failed: %v\n%s%s", what, role, script, l.Code, l.Said, l.Script)
	}
	return l
}

// lockLines are the launch's lines about a remote that is not locked.
func lockLines(said string) (out []string) {
	for _, l := range strings.Split(said, "\n") {
		if strings.Contains(l, "is not locked") {
			out = append(out, l)
		}
	}
	return out
}

// Silent fails the test when the launch said something of the lock.
func (w *World) Silent(what string, l Launched) {
	w.t.Helper()
	if ls := lockLines(l.Said); len(ls) > 0 {
		w.t.Errorf("%s: the launch speaks of the lock: %q", what, ls)
	}
}

// Says fails the test unless the launch has one line on what is not locked,
// naming name and role.
func (w *World) Says(what string, l Launched, name, role string) {
	w.t.Helper()
	ls := lockLines(l.Said)
	if len(ls) != 1 || !strings.Contains(ls[0], name) || !strings.Contains(ls[0], role) {
		w.t.Errorf("%s: want one line that a push to %s is not locked for %s, have %q", what, name, role, ls)
	}
}

// NoLock fails the test when anything of the lock is in what the client got.
func (w *World) NoLock(what string, l Launched) {
	w.t.Helper()
	for k, v := range l.Env {
		if strings.Contains(v, "agentbus-push-lock") {
			w.t.Errorf("%s: the client got %s=%s", what, k, v)
		}
	}
	if strings.Contains(strings.Join(l.Argv, "\n"), "agentbus-push-lock") {
		w.t.Errorf("%s: the client's arguments hold the lock: %q", what, l.Argv)
	}
}

// entries are the client's GIT_CONFIG_* pairs, in order.
func (l Launched) entries() (out []string) {
	for i := 0; ; i++ {
		k, ok := l.Env[fmt.Sprintf("GIT_CONFIG_KEY_%d", i)]
		if !ok {
			return out
		}
		out = append(out, k+"="+l.Env[fmt.Sprintf("GIT_CONFIG_VALUE_%d", i)])
	}
}
