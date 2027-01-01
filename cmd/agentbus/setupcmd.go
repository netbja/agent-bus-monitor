package main

import (
	"context"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/brokerrt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/setup"
	"github.com/redis/go-redis/v9"
)

// `agentbus setup [--repo <dir>] install|update|uninstall|status [setup.sh's
// flags]` (spec docs/superpowers/specs/2026-10-28-go-installer-design.md):
// the installer, run by the thin ./setup.sh since the switch (rollout step
// 2).

// execRunner is the real setup.Runner, the only one: every external command
// setup runs goes through it.
type execRunner struct{}

func (execRunner) Run(ctx context.Context, c setup.Cmd) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Dir = c.Dir
	switch {
	case c.Attach:
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return nil, cmd.Run()
	case c.Stdout:
		return cmd.Output()
	}
	return cmd.CombinedOutput()
}

func (execRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

func runSetup(args []string, getenv func(string) string, r setup.Runner, stdout, stderr io.Writer, color bool) int {
	repo := ""
	if len(args) >= 2 && args[0] == "--repo" {
		repo, args = args[1], args[2:]
	}
	if repo == "" {
		repo, _ = os.Getwd()
	}
	o := setup.NewOutput(stdout, stderr, color)
	opt, code := setup.ParseArgs(args, getenv, o)
	if code >= 0 {
		return code
	}
	if !isFile(filepath.Join(repo, "go.mod")) || !isDir(filepath.Join(repo, "cmd", "agentbus")) {
		o.Fatal("setup.sh must run from a clone of agent-bus-monitor (no go.mod next to it in " + repo + ")")
		return 1
	}
	switch opt.Sub {
	case "install":
		ctx := context.Background()
		return runInstall(ctx, r, o, opt, repo, getenv, func(e bus.AuditEntry) { auditHostProjects(ctx, "", e) })
	case "status":
		in := &setup.Installer{R: r, O: o, Opt: opt, Repo: repo, Getenv: getenv,
			BrokerProjects: localBrokerProjects, Users: dialLocalUser, BuildID: holder.BuildID(),
			Refuse: func(ctx context.Context) string {
				return agentcaller.Refuse(ctx, getenv, agentcaller.Ancestor, "checking the broker's ACL drift", "./setup.sh status")
			}}
		return in.Status(context.Background())
	case "rotate-redis-password":
		in := &setup.Installer{R: r, O: o, Opt: opt, Repo: repo, Getenv: getenv}
		var tty io.ReadWriter
		if t := setup.OpenTTY(); t != nil {
			defer t.Close()
			tty = t
		}
		return in.RotateRedisPassword(context.Background(), &setup.Prompter{Yes: opt.Yes, TTY: tty}, dialLocalBroker, dialLocalUser)
	case "acl":
		in := &setup.Installer{R: r, O: o, Opt: opt, Repo: repo, Getenv: getenv, BrokerProjects: localBrokerProjects, BuildID: holder.BuildID()}
		var tty io.ReadWriter
		if t := setup.OpenTTY(); t != nil {
			defer t.Close()
			tty = t
		}
		refuse := func(ctx context.Context) string {
			return agentcaller.Refuse(ctx, getenv, agentcaller.Ancestor, "turning the broker's ACL users "+opt.ACL, "./setup.sh acl "+opt.ACL)
		}
		return in.ACL(context.Background(), &setup.Prompter{Yes: opt.Yes, TTY: tty}, opt.ACL == "on", refuse, loginLocalBroker, dialLocalUser)
	case "uninstall":
		in := &setup.Installer{R: r, O: o, Opt: opt, Repo: repo, Getenv: getenv, Now: time.Now}
		var tty io.ReadWriter
		if t := setup.OpenTTY(); t != nil {
			defer t.Close()
			tty = t
		}
		return in.Uninstall(context.Background(), &setup.Prompter{Yes: opt.Yes, TTY: tty})
	}
	in := &setup.Installer{R: r, O: o, Opt: opt, Repo: repo, Getenv: getenv,
		Script: getenv("AGENTBUS_SETUP_SCRIPT"),
		Exec: func(path string, args, env []string) error {
			return syscall.Exec(path, append([]string{path}, args...), env)
		}}
	return in.Update(context.Background())
}

// runInstall is setup.sh install's steps, in its order. Over an existing
// install, once the binaries' step begins, every exit is recorded by audit
// (reinstallAct: audit step 2b), a failed build of the second binary too.
func runInstall(ctx context.Context, r setup.Runner, o *setup.Output, opt setup.Options, repo string, getenv func(string) string, audit func(bus.AuditEntry)) (code int) {
	opt.NoRedis = bus.RedisOff(getenv)
	missing, docker := setup.Preflight(ctx, r, o, opt, goModVersion(repo), runtime.GOOS, runtime.GOARCH, brokerrt.Of(getenv))
	if missing > 0 && !opt.DryRun {
		o.Fatal(itoa(missing) + " required tool(s) missing; install them and re-run.")
		return 1
	}
	tmp, err := os.MkdirTemp("", "agentbus-setup-")
	if err != nil {
		o.Fatal(err.Error())
		return 1
	}
	defer os.RemoveAll(tmp)
	in := &setup.Installer{R: r, O: o, Opt: opt, Repo: repo, Tmp: tmp, Getenv: getenv, Now: time.Now, Setenv: os.Setenv}
	had := isFile(filepath.Join(opt.BinDir, "agentbus")) // a reinstall: its audit line (audit step 2b)
	defer func() {
		if e, ok := reinstallAct(had, opt.DryRun, code, in.Rev, personActor(getenv)); ok && audit != nil {
			audit(e)
		}
	}()
	o.Step("2/4 Building and installing agentbus & busmon")
	in.Rev = in.RepoRev(ctx)
	if !opt.DryRun {
		if err := os.MkdirAll(opt.BinDir, 0o755); err != nil {
			o.Fatal(err.Error())
			return 1
		}
	}
	for _, b := range [][2]string{{"agentbus", "./cmd/agentbus"}, {"busmon", "./cmd/busmon"}} {
		if err := in.BuildAndInstall(ctx, b[0], b[1]); err != nil {
			return 1
		}
	}
	in.RoleScriptLinks()
	in.CheckPath(getenv("PATH"))
	in.ExternalSkills(ctx)
	in.RoleSkills(ctx)
	o.Step("3/4 Checking Redis broker service")
	in.Redis(ctx, docker)
	in.ACLSynced(ctx)
	in.Clients()
	var tty io.ReadWriter
	if t := setup.OpenTTY(); t != nil {
		defer t.Close()
		tty = t
	}
	prompt := &setup.Prompter{Yes: opt.Yes, TTY: tty} // one reader for the terminal: answers typed ahead stay for their questions
	in.Identity(ctx, prompt)
	in.RestartStale(ctx, prompt) // after the broker step: service stale reads it (P2-13)
	in.Models(ctx)
	return o.Summary(opt, missing, in.Rev)
}

// goModVersion is go.mod's go line, as setup.sh reads it.
func goModVersion(repo string) string {
	b, err := os.ReadFile(filepath.Join(repo, "go.mod"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "go "); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }
func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }

// dialLocalBroker is the rotation's connection: the broker this checkout's
// compose publishes on 127.0.0.1:6380, with pw (redis-password).
// loginLocalBroker proves a login to the local broker as user ("" = the
// default user) for ./setup.sh acl.
func loginLocalBroker(ctx context.Context, user, pw string) error {
	c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6380", Username: user, Password: pw, DialTimeout: 5 * time.Second})
	defer c.Close()
	return c.Ping(ctx).Err()
}

func dialLocalBroker(ctx context.Context, pw string) (setup.PasswordSetter, func(), error) {
	c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6380", Password: pw, DialTimeout: 5 * time.Second})
	if err := c.Ping(ctx).Err(); err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	return setup.RedisSetter{C: c}, func() { _ = c.Close() }, nil
}

// localBrokerProjects is the projects on the local broker (bus.ProjectNames),
// logged in as user ("" the default user) with pw: acl on's
// reviewer-acl-template-guard.
func localBrokerProjects(ctx context.Context, user, pw string) ([]string, error) {
	c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6380", Username: user, Password: pw, DialTimeout: 5 * time.Second})
	defer c.Close()
	return bus.ProjectNames(ctx, bus.OnRedis(c))
}

// dialLocalUser is the rotation's connection with broker.acl on: the local
// broker as user (admin, for ACL SETUSER and ACL SAVE; each user for its
// proof).
func dialLocalUser(ctx context.Context, user, pw string) (setup.ACLUsers, func(), error) {
	c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6380", Username: user, Password: pw, DialTimeout: 5 * time.Second})
	if err := c.Ping(ctx).Err(); err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	return setup.RedisUsers{C: c}, func() { _ = c.Close() }, nil
}
