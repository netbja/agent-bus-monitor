package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/service"
)

const brokerUsage = "usage: agentbus broker status | start | stop | restart | remove | run [--dir <dir>]"

// brokerDeps is the native broker's side of this machine.
type brokerDeps struct {
	Manager service.Manager // nil: none, and Why
	Why     string
	Paths   service.Paths
	Exe     func() (string, error) // what a unit runs
	Build   string                 // this agentbus's
	Getenv  func(string) string
	Wait    time.Duration // for a broker just started to answer
}

func realBrokerDeps() brokerDeps {
	u := realUpDeps(io.Discard, io.Discard)
	m, why := u.Services()
	return brokerDepsOf(u, m, why)
}

func brokerDepsOf(u upDeps, m service.Manager, why string) brokerDeps {
	return brokerDeps{Manager: m, Why: why, Paths: u.Paths, Exe: func() (string, error) { return unitExe(u) }, Build: holder.BuildID(),
		Getenv: u.Env, Wait: 10 * time.Second}
}

// runBroker is `agentbus broker …` (native-broker §3.1): every project of this
// account, no Redis.
func runBroker(args []string, deps func() brokerDeps, stdout, stderr io.Writer) int {
	verb := ""
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	dir := ""
	if verb == "run" || verb == "supervise" {
		args, dir = extractFlag(args, "--dir")
	}
	if len(args) > 0 {
		verb = ""
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	switch verb {
	case "run", "supervise":
		paths, err := service.PathsFrom(os.Getenv)
		if err != nil {
			return fail(err)
		}
		if dir == "" {
			dir = paths.BrokerDir()
		}
		if !filepath.IsAbs(dir) {
			return fail(fmt.Errorf("--dir %s is not an absolute path", dir))
		}
		if verb == "supervise" {
			return superviseBroker(paths, dir, stderr)
		}
		return serveBroker(dir, stderr)
	case "status":
		return brokerStatus(deps(), stdout, stderr)
	case "start", "stop", "restart", "remove":
	default:
		fmt.Fprintln(stderr, brokerUsage)
		return 2
	}
	d := deps()
	if why := agentcaller.Refuse(context.Background(), d.Getenv, nil, "the broker's "+verb+", which every project here depends on,", "agentbus broker "+verb); why != "" {
		return fail(errors.New(why))
	}
	bm, err := d.manager()
	if err != nil {
		return fail(err)
	}
	switch verb {
	case "stop":
		err = bm.StopBroker()
	case "remove":
		err = bm.RemoveBroker()
	case "restart":
		if err = bm.StopBroker(); err != nil {
			break
		}
		if b, up := d.ping(); up == nil { // it would be taken for the new one
			return fail(notTheService(b))
		}
		_, err = d.start(bm)
	default:
		_, err = d.start(bm)
	}
	if err != nil {
		return fail(err)
	}
	if b, err := d.ping(); err == nil {
		if verb == "stop" || verb == "remove" { // one run by hand is not the service's
			return fail(notTheService(b))
		}
		fmt.Fprintf(stdout, "broker: running, build %s, pid %d\n", b.Build, b.PID)
		return 0
	}
	fmt.Fprintf(stdout, "broker: %s\n", map[string]string{"stop": "stopped", "remove": "stopped, its service removed; the projects' files are kept"}[verb])
	return 0
}

func notTheService(b client.Answering) error {
	return fmt.Errorf("the service is stopped, and a broker it did not start still answers (pid %d, build %s): end that one first", b.PID, b.Build)
}

func (d brokerDeps) manager() (service.BrokerManager, error) {
	if err := livebroker.Refuse(d.Paths.BrokerDir()); err != nil {
		return nil, err
	}
	if d.Manager == nil {
		return nil, fmt.Errorf("no service manager (%s); agentbus broker run serves in a terminal", d.Why)
	}
	bm, ok := d.Manager.(service.BrokerManager)
	if !ok {
		return nil, fmt.Errorf("the %s manager cannot run it", d.Manager.Name())
	}
	return bm, nil
}

func (d brokerDeps) ping() (client.Answering, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return client.Ping(ctx, wire.Socket(d.Paths.BrokerDir()), d.Build)
}

// start starts the service unless a broker answers already, and waits until one
// does. started is false for one that was there.
func (d brokerDeps) start(bm service.BrokerManager) (started bool, err error) {
	if _, err := d.ping(); err == nil {
		return false, nil
	}
	exe, err := d.Exe()
	if err != nil {
		return false, err
	}
	if err := bm.StartBroker(service.BrokerSpec{Exe: exe, Paths: d.Paths}); err != nil {
		return false, err
	}
	for end := time.Now().Add(d.Wait); ; time.Sleep(20 * time.Millisecond) {
		if _, err = d.ping(); err == nil {
			return true, nil
		}
		if time.Now().After(end) {
			log := "journalctl --user -u " + service.BrokerUnitName
			if d.Manager.Name() != "systemd" {
				log = d.Paths.BrokerLog()
			}
			return false, fmt.Errorf("started, and it does not answer after %v: %v (its log: %s)", d.Wait, err, log)
		}
	}
}

// ensureNativeBroker is project's up: the broker runs when this machine has a
// project on it. Without one nothing is installed and nothing is said. Its
// failure is project's only when project is on it: any other goes on.
func ensureNativeBroker(d brokerDeps, project string, stdout io.Writer) error {
	projects, err := d.Paths.BrokerProjects()
	if err == nil && len(projects) == 0 {
		return nil
	}
	started := false
	if err == nil {
		var bm service.BrokerManager
		if bm, err = d.manager(); err == nil {
			started, err = d.start(bm)
		}
	}
	if started {
		fmt.Fprintf(stdout, "broker: started as a %s service (one per host, for the projects on the native broker)\n", d.Manager.Name())
	}
	if err != nil && !slices.Contains(projects, project) {
		fmt.Fprintf(stdout, "warning: the native broker, which %s does not use: %v\n", project, err)
		return nil
	}
	return err
}

// brokerStatus prints what runs, and exits 1 when the broker is needed and does
// not answer.
func brokerStatus(d brokerDeps, stdout, stderr io.Writer) int {
	projects, err := d.Paths.BrokerProjects()
	if err != nil {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	b, down := d.ping()
	switch {
	case down == nil:
		fmt.Fprintf(stdout, "broker: running, build %s, pid %d\n", b.Build, b.PID)
	case len(projects) == 0:
		fmt.Fprintln(stdout, "broker: not running, and not needed: no project here is on it yet; agentbus up starts it for a new one")
	default:
		fmt.Fprintf(stdout, "broker: does not answer (%v): agentbus broker start\n", down)
	}
	unit := "none (" + d.Why + ")"
	if bm, err := d.manager(); err == nil {
		st, err := bm.BrokerState()
		switch {
		case err != nil:
			unit = "unknown (" + err.Error() + ")"
		case !st.Installed:
			unit = "not installed (" + d.Manager.Name() + ")"
		default:
			unit = st.Status + " (" + d.Manager.Name() + ")"
		}
	}
	fmt.Fprintf(stdout, "service: %s\n", unit)
	if len(projects) > 0 {
		sizes := map[string]string{}
		if down == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			a := client.OpenAdmin(wire.Socket(d.Paths.BrokerDir()), d.Build)
			defer a.Close()
			list, err := a.Projects(ctx)
			if err != nil {
				fmt.Fprintf(stderr, "broker: %v\n", err)
			}
			for _, p := range list {
				sizes[p.Name] = fmt.Sprintf(" (%.1f MiB)", float64(p.Bytes+p.Kept)/(1<<20))
			}
		}
		for i, p := range projects {
			projects[i] = p + sizes[p]
		}
		fmt.Fprintf(stdout, "projects: %s, in %s\n", strings.Join(projects, ", "), d.Paths.BrokerDir())
		if down != nil {
			return 1
		}
	}
	return 0
}

// serveBroker is the broker, in this terminal or under its unit, until a signal.
func serveBroker(dir string, stderr io.Writer) int {
	// SQLite makes its files with what the umask leaves.
	syscall.Umask(0o077)
	start := procStartFn()
	if start == nil {
		start = func(int) (uint64, error) { return 0, errors.New("this system does not tell when a process started") }
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	build := holder.BuildID()
	s, err := server.Listen(server.Config{Dir: dir, Build: build, ValidProject: bus.ValidName, ProcStart: start, Person: agentcaller.Person(os.Getenv),
		Log: func(format string, a ...any) { fmt.Fprintf(stderr, "broker: "+format+"\n", a...) }})
	if err != nil {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	fmt.Fprintf(stderr, "broker: build %s, pid %d, socket %s\n", build, os.Getpid(), wire.Socket(dir))
	if err := s.Serve(ctx); err != nil {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	fmt.Fprintln(stderr, "broker: stopped")
	return 0
}

// superviseBroker is `agentbus broker supervise`, what holder.Supervised starts
// detached where no service manager runs: the broker under the units' policy.
func superviseBroker(paths service.Paths, dir string, stderr io.Writer) int {
	lock := holder.BrokerSupervisorLock(paths)
	if err := livebroker.Refuse(lock, dir); err != nil {
		fmt.Fprintf(stderr, "supervise: the broker: %v\n", err)
		return 1
	}
	holder.UnignoreTermSignals()
	l, err := pidlock.Take(lock)
	if err != nil {
		fmt.Fprintf(stderr, "supervise: the broker: %v\n", err)
		return 1
	}
	defer l.Close()
	exe := os.Args[0] // as StartBroker names it: after an update, the new one
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(stderr, "supervise: the broker (pid %d)\n", os.Getpid())
	sup := service.Supervisor{Log: stderr, Command: func() *exec.Cmd {
		c := exec.Command(exe, "broker", "run", "--dir", dir)
		c.Stdout, c.Stderr = stderr, stderr
		return c
	}}
	if sup.Run(ctx) {
		return 1
	}
	return 0
}
