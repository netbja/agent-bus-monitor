package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/bothbrokers"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/projectlive"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// moveDeps is this machine, as a move looks at it.
type moveDeps struct {
	Caller    func(ctx context.Context) string      // why this is not the person, "" when it is
	Installed func(ctx context.Context) error       // whether the agentbus installed opens a project where its file is
	Services  func() (service.Manager, string)      // the manager, or why there is none
	Terms     func(string) ([]termhost.Term, error) // a project's terminals on its holder
	ProcStart func(int) (uint64, error)             // when a process started
	Lock      func(string, bool) (func(), error)    // against an agentbus up of the project
	placed    func()                                // a test's: right after the broker has the file
	checked   func()                                // a test's: once that file was compared
}

const command = "redis-to-sqlite --move"

func realMoveDeps() moveDeps {
	return moveDeps{
		Caller: func(ctx context.Context) string {
			if why := agentcaller.Refuse(ctx, os.Getenv, agentcaller.Ancestor, "moving a project", command); why != "" {
				return why
			}
			return agentcaller.UnderHolder(os.Getenv, command)
		},
		Installed: installed,
		Services: func() (service.Manager, string) {
			return service.Detect(runtime.GOOS, service.CommandRunner(service.ManagerBin(runtime.GOOS, os.Getenv)), os.Getenv)
		},
		Terms:     projectlive.Terms(os.Getenv),
		ProcStart: dispatch.ProcStart,
		Lock:      relaunch.ProjectLock(relaunch.CacheDir(os.Getenv)),
	}
}

// move gives project to the native broker of this machine, and says what to do next.
// Until the broker has the file nothing has changed; after, Redis still has the
// project as it was.
func move(ctx context.Context, c *bus.Conn, project, dir string, noACL bool, d moveDeps, out io.Writer) error {
	if why := d.Caller(ctx); why != "" {
		return errors.New(why)
	}
	if config.Machine(os.Getenv).String("broker.acl") == "on" && !noACL {
		return errors.New("broker.acl is on, and the native broker has no users of its own: a reviewer would have the rights of every agent. Accept it with --without-acl")
	}
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		return err
	}
	file := paths.BrokerFile(project)
	if err := livebroker.Refuse(file); err != nil {
		return err
	}
	if _, err := os.Lstat(file); err == nil {
		return fmt.Errorf("%s is there already: the project is on the native broker", file)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := d.Installed(ctx); err != nil {
		return err
	}
	mgr, none := d.Services()
	if mgr == nil && service.ManagerChoice(os.Getenv) != "none" {
		return fmt.Errorf("no service manager to ask (%s), so whether its services run is unknown. If this machine runs none: %s=none", none, config.EnvName("services.manager"))
	}
	unlock, err := d.Lock(project, false)
	if err != nil {
		return err
	}
	defer unlock()
	b, err := bus.Open(c, project)
	if err != nil {
		return err
	}
	stopped := func() error {
		why, err := projectlive.Checks{Services: mgr, Terms: d.Terms, ProcStart: d.ProcStart}.Why(ctx, b, project)
		if err != nil {
			return fmt.Errorf("whether it is stopped is unknown: %w", err)
		}
		if why != "" {
			return fmt.Errorf("it is at work: %s", why)
		}
		return nil
	}
	if err := stopped(); err != nil {
		return err
	}
	began := time.Now()
	r := c.Redis()
	moved := false
	err = withCopy(ctx, r, project, dir, func(path string, from bothbrokers.Project) error {
		still := func(ctx context.Context) error {
			now, err := bothbrokers.ReadRedis(ctx, r, project)
			if err != nil {
				return fmt.Errorf("the second read: %w", err)
			}
			if diff := bothbrokers.Differences(from, now); len(diff) > 0 {
				return fmt.Errorf("something still writes to it on Redis (a busmon, a command, an agent): %s", list(diff))
			}
			return nil
		}
		if err := errors.Join(stopped(), still(ctx)); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// From here on it goes to its end: half a move is what nobody wants.
		ctx := context.WithoutCancel(ctx)
		return withBroker(ctx, paths.BrokerDir(), d.ProcStart, func(a *client.Admin) error {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			if err := a.Restore(ctx, project, f, false); err != nil {
				return fmt.Errorf("the native broker did not take it: %w (is %s there? then it did)", err, file)
			}
			if d.placed != nil {
				d.placed()
			}
			// Someone may use it there already, or it is not what was sent, or nobody can
			// tell: then it is not this program that may delete it.
			asSent := func() error {
				to, err := bothbrokers.ReadFile(ctx, file)
				if err != nil {
					return fmt.Errorf("the native broker has it, but its file could not be read: %w. Nothing was deleted, neither %s nor the project on Redis", err, file)
				}
				if diff := bothbrokers.Differences(from, to); len(diff) > 0 {
					return fmt.Errorf("the native broker has it, but not as it was read: %s. Nothing was deleted, neither %s nor the project on Redis", list(diff), file)
				}
				return nil
			}
			if err := asSent(); err != nil {
				return err
			}
			if d.checked != nil {
				d.checked()
			}
			if err := still(ctx); err != nil {
				if used := asSent(); used != nil {
					return fmt.Errorf("%w; and %w", err, used)
				}
				if derr := a.Delete(ctx, project); derr != nil {
					return fmt.Errorf("%w; and taking it back failed, so it is on the native broker: %w", err, derr)
				}
				return fmt.Errorf("%w. It was taken back: the project is on Redis, as before", err)
			}
			fmt.Fprintf(out, `%s: MOVED, %s, %s
  its file: %s
  Redis still has the project as it was. Nothing reads it there any more.
  now:      agentbus up %s
  to go back, losing what is done from now on:
            agentbus down %[1]s && agentbus broker stop && mv %[4]s* <another folder>
`, project, from.Count(), time.Since(began).Round(time.Millisecond), file, project)
			moved = true
			return nil
		})
	})
	if moved && err != nil { // what is left to clean, which undoes nothing
		fmt.Fprintf(out, "  but:      %v\n", err)
		return nil
	}
	return err
}

// withBroker gives do the native broker of dir: the one that runs, else one that
// lives as long as do. Before its first project a machine has none.
func withBroker(ctx context.Context, dir string, procStart func(int) (uint64, error), do func(*client.Admin) error) (err error) {
	socket := wire.Socket(dir)
	if err := livebroker.Refuse(socket); err != nil {
		return err
	}
	if conn, derr := net.Dial("unix", socket); derr == nil {
		conn.Close()
	} else {
		defer syscall.Umask(syscall.Umask(0o077)) // SQLite makes its files with what it leaves
		s, err := server.Listen(server.Config{Dir: dir, Build: command, ValidProject: bus.ValidName, ProcStart: procStart, Log: func(string, ...any) {}})
		if err != nil {
			return fmt.Errorf("the native broker: %w", err)
		}
		serving, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- s.Serve(serving) }()
		defer func() { stop(); err = errors.Join(err, <-done) }()
	}
	a := client.OpenAdmin(socket, command)
	defer a.Close()
	return do(a)
}

// installed is an error unless the agentbus of PATH opens a project where its file
// is: an older one would go on with Redis's copy of a project that moved. It is asked
// for a project whose file is none, in a folder of its own, and must refuse it.
func installed(ctx context.Context) error {
	exe, err := exec.LookPath("agentbus")
	if err != nil {
		return fmt.Errorf("the installed agentbus: %w", err)
	}
	home, err := os.MkdirTemp("", "redis-to-sqlite-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	if err := os.MkdirAll(filepath.Join(home, "agentbus", "broker", "probe.db"), 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--project", "probe", "agents")
	cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+home)
	said, err := cmd.CombinedOutput()
	if err != nil && strings.Contains(string(said), "is no regular file") {
		return nil
	}
	return fmt.Errorf("%s is too old: it would go on with Redis's copy. Update agentbus first", exe)
}
