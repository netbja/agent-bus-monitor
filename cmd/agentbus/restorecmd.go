package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/textfmt"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/projectlive"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/setup"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// agentbus restore (spec docs/superpowers/specs/2026-11-01-backup-design.md,
// "Restore"): the person's act, never scheduled. Every member is verified
// first; a live project is never restored, with or without --force.

const restoreUsage = "usage: agentbus restore <archive> [--project <p>]... [--redis-only | --files-only] [--with-runtime] [--identity <age key file>] [--dry-run] [--force [--yes]]"

type restoreDeps struct {
	Getenv    func(string) string
	Dial      func() (*bus.Conn, error)
	Terms     func(project string) ([]termhost.Term, error) // the project's terminals on its holder
	Services  func() (service.Manager, string)              // the manager, or why there is none
	ProcStart func(pid int) (uint64, error)
	Lock      func(project string) (func(), error)
	Stdin     io.Reader
	TTY       bool                         // stdin is a terminal: --force may ask
	LookPath  func(string) (string, error) // finds age, for --identity
}

func realRestoreDeps(redisHost string) restoreDeps {
	return restoreDeps{
		Getenv: os.Getenv,
		Dial:   func() (*bus.Conn, error) { return bus.Connect(redisHost) },
		Terms:  projectlive.Terms(os.Getenv),
		Services: func() (service.Manager, string) {
			return service.Detect(runtime.GOOS, service.CommandRunner(service.ManagerBin(runtime.GOOS, os.Getenv)), os.Getenv)
		},
		ProcStart: dispatch.ProcStart,
		Lock: func(project string) (func(), error) {
			return upLock(upCacheDir(os.Getenv))(project, false)
		},
		Stdin:    os.Stdin,
		TTY:      setup.IsTerminal(os.Stdin),
		LookPath: exec.LookPath,
	}
}

func runRestore(ctx context.Context, args []string, explicitProject string, d restoreDeps, out, errw io.Writer) int {
	usage := func(format string, a ...any) int {
		if format != "" {
			fmt.Fprintf(errw, "restore: "+format+"\n", a...)
		}
		fmt.Fprintln(errw, restoreUsage)
		return 2
	}
	// The person's act (broker-hardening step 4: restore connects as admin);
	// defence in depth, as run reset: an agent's environment is refused.
	if why := agentcaller.Refuse(ctx, d.Getenv, nil, "a restore", "agentbus restore"); why != "" {
		fmt.Fprintln(errw, "restore: "+why)
		return 1
	}
	var o backup.RestoreOptions
	args, o.RedisOnly = extractBool(args, "--redis-only")
	args, o.FilesOnly = extractBool(args, "--files-only")
	args, o.WithRuntime = extractBool(args, "--with-runtime")
	args, o.DryRun = extractBool(args, "--dry-run")
	args, o.Force = extractBool(args, "--force")
	args, yes := extractBool(args, "--yes")
	args, o.Identity = extractFlag(args, "--identity")
	if explicitProject != "" {
		o.Projects = append(o.Projects, explicitProject)
	}
	for {
		var p string
		if args, p = extractFlag(args, "--project"); p == "" {
			break
		}
		o.Projects = append(o.Projects, p)
	}
	switch {
	case len(args) != 1 || strings.HasPrefix(args[0], "-"):
		return usage("")
	case o.RedisOnly && o.FilesOnly:
		return usage("--redis-only and --files-only exclude each other")
	case yes && !o.Force:
		return usage("--yes answers --force's question: it needs --force")
	}
	for _, p := range o.Projects {
		if !bus.ValidName(p) {
			return usage("invalid project %q", p)
		}
	}
	slices.Sort(o.Projects)
	o.Projects = slices.Compact(o.Projects)
	var age string
	if o.Identity != "" {
		var err error
		if age, err = d.LookPath("age"); err != nil {
			fmt.Fprintln(errw, "restore: --identity needs age on PATH (https://age-encryption.org); nothing written")
			return 1
		}
	}
	c, err := d.Dial()
	if err != nil {
		fmt.Fprintf(errw, "restore: the broker: %v\n", err)
		return 1
	}
	paths, err := service.PathsFrom(d.Getenv)
	if err != nil {
		fmt.Fprintf(errw, "restore: %v\n", err)
		return 1
	}
	// The services' state must be known (reviewer-codex): no manager found
	// refuses, unless services.manager = none says this host runs none.
	mgr, noMgr := d.Services()
	if mgr == nil && service.ManagerChoice(d.Getenv) != "none" {
		noMgr = "no service manager to ask (" + noMgr + "): stop the project's services first (agentbus down <p>), " +
			"or set services.manager = none (" + config.EnvName("services.manager") + "=none) if this host runs none"
	} else {
		noMgr = ""
	}
	// Ctrl-C stops it between two steps: what it had unpacked is removed. A
	// second one kills it.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)
	native := nativeRestore{paths: paths}
	native.live = func(ctx context.Context, b *bus.Bus, p string) (string, error) {
		if noMgr != "" {
			return "", errors.New(noMgr)
		}
		return projectlive.Checks{Services: mgr, Terms: d.Terms, ProcStart: d.ProcStart}.Why(ctx, b, p)
	}
	in := bufio.NewReader(d.Stdin)
	rep, err := backup.Restore(ctx, args[0], o, backup.RestoreDeps{
		Broker: restoreBroker{c},
		Live: func(ctx context.Context, p string) (string, error) {
			b, err := bus.Open(c, p)
			if err != nil {
				return "", err
			}
			return native.live(ctx, b, p)
		},
		Native: native,
		Lock:   d.Lock,
		Life:   restoreLife(func(p string) (*bus.Bus, error) { return bus.Open(c, p) }, paths),
		Confirm: func(p string, keys int, says string) bool {
			if yes {
				return true
			}
			if !d.TTY {
				fmt.Fprintf(errw, "restore: --force on %s needs a terminal to ask, or --yes\n", p)
				return false
			}
			if says != "" {
				fmt.Fprintf(errw, "restore: %s\n", says)
			}
			fmt.Fprintf(errw, "restore: replace %s of %s%s? [y/N] ", textfmt.Count(keys, "key"), p, projectFacts(ctx, c, p))
			answer := make(chan string, 1)
			go func() {
				line, _ := in.ReadString('\n')
				answer <- strings.ToLower(strings.TrimSpace(line))
			}()
			select {
			case a := <-answer:
				return a == "y" || a == "yes"
			case <-ctx.Done():
				return false
			}
		},
		Loc: backup.Locations{
			ConfigDir:    filepath.Dir(config.Path(d.Getenv)),
			ProjectsDir:  rolecfg.ProjectsDir(d.Getenv),
			PasswordFile: bus.PasswordFile(d.Getenv),
			EnvFile:      paths.EnvFile,
			StateDir:     paths.StateDir,
		},
		Age: age,
	}, out)
	auditRestoreForced(context.WithoutCancel(ctx), c, native, personActor(d.Getenv), rep.Forced)
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(errw, "restore: interrupted: only what is said above was done")
		return 1
	}
	if err != nil {
		fmt.Fprintf(errw, "restore: %v\n", err)
		return 1
	}
	if rep.Refused > 0 {
		return 1
	}
	return 0
}

// restoreBroker is backup.Broker on the broker.
type restoreBroker struct{ c *bus.Conn }

func (r restoreBroker) Server(ctx context.Context) (string, string, error) {
	info, err := r.c.RedisInfo(ctx)
	return info.Product, info.Version, err
}

func (r restoreBroker) Keys(ctx context.Context, p string) ([]string, error) {
	return bus.ProjectKeys(ctx, r.c, p)
}

func (r restoreBroker) Restore(ctx context.Context, p string, keys []bus.DumpedKey, del []string, propose string) (int, string, error) {
	return bus.RestoreProject(ctx, r.c, p, keys, del, propose)
}

func (r restoreBroker) Import(ctx context.Context, p, root, from, id string) (history.Imported, error) {
	b, err := bus.Open(r.c, p)
	if err != nil {
		return history.Imported{}, err
	}
	return dispatch.ImportArchive(ctx, b, root, from, id)
}

// projectFacts is what --force replaces, as busmon --delete says it: agents
// and last activity.
func projectFacts(ctx context.Context, c *bus.Conn, p string) string {
	ps, err := bus.Projects(ctx, c)
	if err != nil {
		return ""
	}
	for _, s := range ps {
		if s.Project == p {
			last := "never"
			if s.LastTS > 0 {
				last = time.UnixMilli(s.LastTS).Local().Format("2006-01-02 15:04")
			}
			return fmt.Sprintf(" (%s, last activity %s)", textfmt.Count(s.Agents, "agent"), last)
		}
	}
	return ""
}
