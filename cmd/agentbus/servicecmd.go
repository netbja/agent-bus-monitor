package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"


	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/lifecycle"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/service"
)

const serviceUsage = "usage: agentbus --project <p> service status|start|stop|restart|remove [dispatch|missions] | service logs [dispatch|missions] [-n 50] | service list | service stale | service remove --all | service login | service restart holder --kill-agents | service start holder | service stop holder <build> | service gc"

// serviceCmdDeps: the manager (nil when none is usable, Why says why), the
// user's directories and, for state reads, the project's bus.
type serviceCmdDeps struct {
	Manager service.Manager
	Why     string
	Paths   service.Paths
	Bus     func(project string) (*bus.Bus, error)
	AtLogin func() bool // services.start_at_login (service login); nil reads as off
	// Life marks this machine for a service that a build with no mark runs,
	// before its restart (project-admin §2.3); nil: never.
	Life func(project, kind string) error
	// The holder (herdr exit, spec 4.4a): HolderBuild is this build's raw id;
	// HolderTerms counts the terminals of the project's holder of build key.
	HolderBuild func() string
	HolderTerms func(project, key string) (int, error)
	// HolderAnswers: project's holder of build key answers on its socket;
	// HolderAnswersAny: a holder of build key answers for any project (a
	// binary copy is shared by every project of a build).
	HolderAnswers    func(project, key string) bool
	HolderAnswersAny func(key string) bool
	// HolderLive is the live terminals of project's holder of build key:
	// answered false when it does not answer; an error when it answered but
	// its list could not be read.
	HolderLive func(project, key string) (live int, answered bool, err error)
}

func realServiceCmdDeps(host string) serviceCmdDeps {
	paths, _ := service.PathsFrom(os.Getenv)
	bin := service.ManagerBin(runtime.GOOS, os.Getenv)
	m, why := service.Detect(runtime.GOOS, service.CommandRunner(bin), os.Getenv)
	return serviceCmdDeps{Manager: m, Why: why, Paths: paths, AtLogin: func() bool { return machineAtLogin(os.Getenv) },
		Life:        func(project, kind string) error { return lifeUpdate(m, paths, project, kind) },
		HolderBuild: holder.BuildID, HolderTerms: holder.Terms, HolderLive: holderLiveTerms,
		HolderAnswers:    func(project, key string) bool { _, err := holder.Terms(project, key); return err == nil },
		HolderAnswersAny: func(key string) bool { return holder.AnswersAny(os.Getenv, key) },
		Bus: func(project string) (*bus.Bus, error) {
			c, err := bus.Connect(host)
			if err != nil {
				return nil, err
			}
			return bus.Open(c, project)
		}}
}

// projectKinds are the kinds installed for project, in start order.
func projectKinds(m service.Manager, project string) ([]string, error) {
	units, err := m.List()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, k := range service.Kinds {
		for _, u := range units {
			if u.Project == project && u.Kind == k {
				out = append(out, k)
			}
		}
	}
	return out, nil
}

// runServiceCmd is `agentbus service …` (all but run).
func runServiceCmd(project string, args []string, d serviceCmdDeps, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, serviceUsage)
		return 2
	}
	sub, rest := args[0], args[1:]
	if sub == "login" && len(rest) == 0 { // the machine's option, every project: no project needed
		return serviceLogin(d, stdout, stderr)
	}
	if d.Manager == nil {
		if sub == "list" || (sub == "remove" && len(rest) == 1 && rest[0] == "--all") {
			fmt.Fprintf(stdout, "no service manager (%s): no service installed\n", d.Why)
			return 0
		}
		fmt.Fprintf(stderr, "agentbus service: no service manager (%s); set services.manager = none to supervise the services without one\n", d.Why)
		return 1
	}
	m := d.Manager
	switch sub {
	case "stale": // setup's question after an install (P2-13)
		return serviceStale(d, stdout, stderr)
	case "list":
		units, err := m.List()
		if err != nil {
			fmt.Fprintln(stderr, "error: "+err.Error())
			return 1
		}
		var holders []service.HolderUnit
		if hm, ok := m.(service.HolderManager); ok {
			if holders, err = hm.HolderUnits(""); err != nil {
				fmt.Fprintln(stderr, "error: holder units: "+err.Error())
				return 1
			}
		}
		if len(units) == 0 && len(holders) == 0 {
			fmt.Fprintf(stdout, "no agentbus service installed (%s)\n", m.Name())
		}
		for _, u := range units {
			st, _ := m.State(u.Project, u.Kind)
			fmt.Fprintf(stdout, "%-24s %-9s %s\n", u.Project, u.Kind, describeState(st))
		}
		for _, u := range holders {
			fmt.Fprintf(stdout, "%-24s %-9s %s, build %s\n", u.Project, service.Holder, holderState(m.(service.HolderManager), u), u.Raw)
		}
		return 0
	case "remove":
		if len(rest) == 1 && rest[0] == "--all" {
			units, err := m.List()
			if err != nil {
				fmt.Fprintln(stderr, "error: "+err.Error())
				return 1
			}
			code := 0
			if hm, ok := m.(service.HolderManager); ok { // first: their units name the env files
				holders, err := hm.HolderUnits("")
				if err != nil {
					fmt.Fprintln(stderr, "error: holder units: "+err.Error())
					return 1
				}
				done := map[string]bool{}
				for _, u := range holders {
					if done[u.Project] {
						continue
					}
					done[u.Project] = true
					if err := removeHolders(hm, d.Paths, u.Project, stdout); err != nil {
						fmt.Fprintf(stderr, "error: %s holder: %v\n", u.Project, err)
						code = 1
					}
				}
			}
			cleared := map[string]bool{}
			for _, u := range units {
				if err := removeProjectService(m, d.Paths, u.Project, u.Kind); err != nil {
					fmt.Fprintf(stderr, "error: %s %s: %v\n", u.Project, u.Kind, err)
					code = 1
					continue
				}
				fmt.Fprintf(stdout, "removed %s %s\n", u.Project, u.Kind)
				// Its last unit gone, the project's services marker goes too (best effort:
				// the broker may be down during an uninstall).
				if left, err := projectKinds(m, u.Project); err == nil && len(left) == 0 && !cleared[u.Project] && bus.ValidName(u.Project) {
					cleared[u.Project] = true
					if b, err := d.Bus(u.Project); err == nil {
						_ = b.ClearServices(context.Background())
					}
				}
			}
			return code
		}
	}
	if !bus.ValidName(project) {
		fmt.Fprintln(stderr, "error: project required: agentbus --project <p> service "+sub)
		return 2
	}
	if sub == "start" && len(rest) == 1 && rest[0] == service.Holder {
		return startHolderCmd(d, project, stdout, stderr)
	}
	if sub == "stop" && len(rest) >= 1 && rest[0] == service.Holder {
		return stopHolderCmd(d, project, rest[1:], stdout, stderr)
	}
	if sub == "gc" && len(rest) == 0 {
		return gcHolderCmd(d, project, stdout, stderr)
	}
	if sub == "restart" && len(rest) >= 1 && rest[0] == service.Holder {
		return restartHolder(d, project, rest[1:], stdout, stderr)
	}
	removedHolders := false
	if hm, ok := m.(service.HolderManager); ok && sub == "remove" && len(rest) == 0 {
		units, err := hm.HolderUnits(project)
		if err != nil {
			fmt.Fprintln(stderr, "error: holder units: "+err.Error())
			return 1
		}
		if len(units) > 0 {
			if err := removeHolders(hm, d.Paths, project, stdout); err != nil {
				fmt.Fprintf(stderr, "error: holder: %v\n", err)
				return 1
			}
			removedHolders = true
		}
	}
	kinds, err := projectKinds(m, project)
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
		return 1
	}
	n := 50
	if sub == "logs" {
		for i := 0; i < len(rest); i++ {
			if rest[i] == "-n" && i+1 < len(rest) {
				v, err := strconv.Atoi(rest[i+1])
				if err != nil || v <= 0 {
					fmt.Fprintln(stderr, serviceUsage)
					return 2
				}
				n = v
				rest = append(rest[:i:i], rest[i+2:]...)
				i--
			}
		}
	}
	if len(rest) > 1 || (len(rest) == 1 && !service.ValidKind(rest[0])) {
		fmt.Fprintln(stderr, serviceUsage)
		return 2
	}
	if len(rest) == 1 {
		kinds = []string{rest[0]}
	}
	if len(kinds) == 0 {
		if !removedHolders {
			fmt.Fprintf(stdout, "no service installed for %s (agentbus up %s installs them)\n", project, project)
		}
		return 0
	}
	code := 0
	fail := func(kind string, err error) {
		fmt.Fprintf(stderr, "error: %s: %v\n", kind, err)
		code = 1
	}
	switch sub {
	case "status":
		var recs map[string]bus.ServiceRecord
		if b, err := d.Bus(project); err == nil {
			_, recs, _ = b.ServiceStates(context.Background())
		} else {
			fmt.Fprintf(stdout, "(broker unreachable: %v)\n", err)
		}
		for _, k := range kinds {
			st, err := m.State(project, k)
			if err != nil {
				fail(k, err)
				continue
			}
			fmt.Fprintf(stdout, "%-9s %s\n", k, describeState(st))
			if r, ok := recs[k]; ok {
				fmt.Fprintf(stdout, "          %s\n", describeRecord(r, time.Now()))
			}
			fmt.Fprintf(stdout, "          log: %s\n", d.Paths.LogFile(project, k))
			if _, ok := m.(service.Detached); ok {
				fmt.Fprintf(stdout, "          supervisor log: %s\n", d.Paths.SuperviseLog(project, k))
			}
		}
		if dm, ok := m.(service.Detached); ok {
			fmt.Fprintf(stdout, "%s\n", dm.Limits())
		}
	case "start":
		for _, k := range kinds {
			_ = service.Budget{Path: d.Paths.BudgetFile(project, k)}.Reset()
			if err := m.Start(project, k); err != nil {
				fail(k, err)
				continue
			}
			fmt.Fprintf(stdout, "%s: started\n", k)
		}
	case "stop", "restart":
		for _, k := range kinds {
			if sub == "restart" && d.Life != nil {
				// Before the stop: what runs now is what the person uses.
				if err := d.Life(project, k); err != nil {
					fail(k, fmt.Errorf("not restarted: %w", err))
					continue
				}
			}
			if err := m.Stop(project, k); err != nil {
				fail(k, err)
				continue
			}
			if sub == "restart" {
				_ = service.Budget{Path: d.Paths.BudgetFile(project, k)}.Reset()
				if err := m.Start(project, k); err != nil {
					fail(k, err)
					continue
				}
			}
			done := "stopped"
			if sub == "restart" {
				done = "restarted"
			}
			fmt.Fprintf(stdout, "%s: %s\n", k, done)
		}
	case "logs":
		for _, k := range kinds {
			// The two sources are read apart: a service that died before its log
			// existed has only the crash file.
			lines, err := service.TailLog(d.Paths.LogFile(project, k), n)
			crash, cerr := service.TailLog(d.Paths.CrashFile(project, k), 20)
			// Without a manager, the supervisor's own lines (its starts, its
			// giving up) are in a file of their own: a service that never
			// started has only those.
			var sup []string
			serr := os.ErrNotExist
			slog := d.Paths.SuperviseLog(project, k)
			if _, ok := m.(service.Detached); ok {
				sup, serr = service.TailLog(slog, 20)
			}
			if err != nil && cerr != nil && serr != nil {
				fail(k, err)
				continue
			}
			if len(kinds) > 1 {
				fmt.Fprintf(stdout, "== %s (%s)\n", k, d.Paths.LogFile(project, k))
			}
			for _, l := range lines {
				fmt.Fprintln(stdout, l)
			}
			if cerr == nil && len(crash) > 0 {
				fmt.Fprintf(stdout, "== %s crash output (%s)\n", k, d.Paths.CrashFile(project, k))
				for _, l := range crash {
					fmt.Fprintln(stdout, l)
				}
			}
			if serr == nil && len(sup) > 0 {
				fmt.Fprintf(stdout, "== %s supervisor (%s)\n", k, slog)
				for _, l := range sup {
					fmt.Fprintln(stdout, l)
				}
			}
		}
	case "remove":
		for _, k := range kinds {
			if err := removeProjectService(m, d.Paths, project, k); err != nil {
				fail(k, err)
				continue
			}
			fmt.Fprintf(stdout, "%s: removed (data and logs kept)\n", k)
		}
		if left, err := projectKinds(m, project); err == nil && len(left) == 0 {
			_ = os.Remove(d.Paths.EnvFile(project))
			if b, err := d.Bus(project); err == nil {
				_ = b.ClearServices(context.Background())
			}
		}
	default:
		fmt.Fprintln(stderr, serviceUsage)
		return 2
	}
	return code
}

// removeProjectService stops and deletes one unit; the env file goes with the
// project's last unit (remove --all removes every one).
func removeProjectService(m service.Manager, p service.Paths, project, kind string) error {
	if err := m.Remove(project, kind); err != nil {
		return err
	}
	if left, err := projectKinds(m, project); err == nil && len(left) == 0 {
		if err := os.Remove(p.EnvFile(project)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func describeState(st service.State) string {
	s := st.Status
	if s == "" {
		s = "unknown"
	}
	if st.PID > 0 {
		s += fmt.Sprintf(", pid %d", st.PID)
	}
	return s
}

func describeRecord(r bus.ServiceRecord, now time.Time) string {
	age := now.Sub(time.UnixMilli(r.At)).Truncate(time.Second)
	s := fmt.Sprintf("%s %v ago", r.State, age)
	if r.Detail != "" {
		s += ": " + r.Detail
	}
	if r.Error != "" {
		s += " (last error: " + r.Error + ")"
	}
	if r.Host != "" {
		s += " on " + r.Host
	}
	return s
}

// runDown is `agentbus down <project>`: stop the project's services, delete
// nothing. The agents the holder ran stop with it.
func runDown(args []string, d serviceCmdDeps, stdout, stderr io.Writer) int {
	if len(args) != 1 || !bus.ValidName(args[0]) {
		fmt.Fprintln(stderr, "usage: agentbus down <project>")
		return 2
	}
	p := args[0]
	if d.Manager == nil {
		fmt.Fprintf(stdout, "no service manager (%s): no service to stop\n", d.Why)
		return 0
	}
	kinds, err := projectKinds(d.Manager, p)
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
		return 1
	}
	// Spec 4.4a: down stops every holder instance of the project (each
	// exits 0, so none comes back); up starts the current one again.
	code := 0
	var holders []service.HolderUnit
	hm, isHM := d.Manager.(service.HolderManager)
	if isHM {
		if holders, err = hm.HolderUnits(p); err != nil {
			fmt.Fprintln(stderr, "error: holder units: "+err.Error())
			return 1
		}
	}
	if len(kinds) == 0 && len(holders) == 0 {
		fmt.Fprintf(stdout, "no service installed for %s: nothing to stop\n", p)
		return 0
	}
	recordStopping(d.Paths.StateDir(p), lifecycle.CauseDown, stderr) // before the stop: the person stopped it (reboot-resume §2.1)
	var stopped, notStopped []string                                 // build ids
	for _, u := range holders {
		if err := hm.StopHolder(p, u.Key); err != nil {
			fmt.Fprintf(stderr, "error: holder (build %s): %v\n", u.Raw, err)
			notStopped = append(notStopped, u.Raw)
			code = 1
			continue
		}
		stopped = append(stopped, u.Raw)
		fmt.Fprintf(stdout, "holder (build %s): stopped\n", u.Raw)
	}
	var recs map[string]bus.ServiceRecord
	if b, err := d.Bus(p); err == nil {
		_, recs, _ = b.ServiceStates(context.Background())
	}
	for _, k := range kinds {
		if err := d.Manager.Stop(p, k); err != nil {
			fmt.Fprintf(stderr, "error: %s: %v\n", k, err)
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "%s: stopped\n", k)
		if r := recs[k]; k == service.Missions && r.State == "busy" {
			fmt.Fprintf(stdout, "  missions was %s: a check or integration in progress was interrupted (its tests killed with their process group); the conductor redoes it at the next start\n", r.Detail)
		}
	}
	switch {
	case len(notStopped) > 0:
		// Only what was stopped is said stopped (reviewer-codex).
		fmt.Fprintf(stdout, "%s: nothing deleted; %d holder could not be stopped (build %s): its agents may still run (errors above; agentbus service list).", p, len(notStopped), strings.Join(notStopped, ", "))
		if len(stopped) > 0 {
			fmt.Fprintf(stdout, " The agents of the holder(s) stopped (build %s) were stopped with them.", strings.Join(stopped, ", "))
		}
		fmt.Fprintln(stdout)
	case len(holders) > 0:
		// A holder is its agents' parent: stopping it stopped them.
		fmt.Fprintf(stdout, "%s: services stopped, nothing deleted; the agents the holder ran were stopped with it. agentbus up %s starts the services and the team again.\n", p, p)
	default:
		fmt.Fprintf(stdout, "%s: services stopped, nothing deleted. agentbus up %s starts the services again.\n", p, p)
	}
	return code
}

// holderState is a holder unit's state as list prints it.
func holderState(hm service.HolderManager, u service.HolderUnit) string {
	switch on, err := hm.HolderActive(u.Project, u.Key); {
	case err != nil:
		return "unknown"
	case on:
		return "active"
	}
	return "inactive"
}

// removeHolders stops and removes every holder unit of project, then the
// binary copies no other project's unit records (service.GCHolders, with no
// current build). Spec 4.4a: remove and uninstall leave no holder behind.
func removeHolders(hm service.HolderManager, paths service.Paths, project string, stdout io.Writer) error {
	units, err := hm.HolderUnits(project)
	if err != nil {
		return err
	}
	var errs []error
	for _, u := range units {
		if err := hm.StopHolder(project, u.Key); err != nil {
			errs = append(errs, fmt.Errorf("build %s: %v", u.Raw, err))
		}
	}
	removed, err := service.GCHolders(hm, paths, project, "", func(string) bool { return false })
	if err != nil {
		errs = append(errs, err)
	}
	for _, u := range units {
		if slices.Contains(removed, u.Key) {
			fmt.Fprintf(stdout, "holder (build %s): removed\n", u.Raw)
		}
	}
	if left, err := hm.HolderUnits(project); err == nil && len(left) > 0 && len(errs) == 0 {
		errs = append(errs, fmt.Errorf("%d holder unit(s) still installed", len(left)))
	}
	return errors.Join(errs...)
}

// startHolderCmd is `service start holder`: the current build's installed
// unit, started (sentinel's one action on a holder crit, spec 4.4a); a
// running one is left as it is (StartHolder never restarts).
func startHolderCmd(d serviceCmdDeps, project string, stdout, stderr io.Writer) int {
	hm, ok := d.Manager.(service.HolderManager)
	if !ok || d.HolderBuild == nil {
		fmt.Fprintf(stderr, "agentbus service: %s has no holder units\n", d.Manager.Name())
		return 1
	}
	raw := d.HolderBuild()
	key := service.BuildKey(raw)
	units, err := hm.HolderUnits(project)
	if err != nil {
		fmt.Fprintln(stderr, "error: holder units: "+err.Error())
		return 1
	}
	if !slices.ContainsFunc(units, func(u service.HolderUnit) bool { return u.Key == key }) {
		fmt.Fprintf(stderr, "no holder unit of build %s for %s: agentbus up %s installs it\n", raw, project, project)
		return 1
	}
	if err := hm.StartHolder(project, key); err != nil {
		fmt.Fprintf(stderr, "error: holder: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "holder (build %s): started\n", raw)
	return 0
}

// gcHolderCmd is `service gc`: the project's older builds that no longer run
// (unit, then binary copy; GCHolders), then the binary copies no unit
// records (GCHolderBinaries). Never the current build, never a running or
// answering one (spec 4.4a).
func gcHolderCmd(d serviceCmdDeps, project string, stdout, stderr io.Writer) int {
	if d.Manager == nil {
		fmt.Fprintln(stderr, "agentbus service: this host's service manager cannot be reached")
		return 1
	}
	hm, ok := d.Manager.(service.HolderManager)
	if !ok || d.HolderBuild == nil {
		fmt.Fprintf(stderr, "agentbus service: %s has no holder units\n", d.Manager.Name())
		return 1
	}
	current := service.BuildKey(d.HolderBuild())
	answers := func(key string) bool { return d.HolderAnswers != nil && d.HolderAnswers(project, key) }
	any := func(key string) bool { return d.HolderAnswersAny != nil && d.HolderAnswersAny(key) }
	raws := map[string]string{}
	if units, err := hm.HolderUnits(project); err == nil {
		for _, u := range units {
			raws[u.Key] = u.Raw
		}
	}
	code := 0
	removed, err := service.GCHolders(hm, d.Paths, project, current, answers)
	if err != nil {
		fmt.Fprintf(stderr, "error: gc: %v\n", err)
		code = 1
	}
	for _, k := range removed {
		// GCHolders keeps a copy another project's unit still runs: say what
		// is on disk now, never what was tried (reviewer-codex).
		what := "unit and binary removed"
		if _, err := os.Stat(service.HolderBinDir(d.Paths, k)); err == nil {
			what = "unit removed, binary kept (another project's holder runs this build)"
		}
		fmt.Fprintf(stdout, "holder build %s: %s\n", cmp.Or(raws[k], k), what)
	}
	bins, err := service.GCHolderBinaries(hm, d.Paths, current, any)
	if err != nil {
		fmt.Fprintf(stderr, "error: gc: %v\n", err)
		code = 1
	}
	for _, k := range bins {
		fmt.Fprintf(stdout, "holder build %s: binary copy removed (no unit recorded it)\n", k)
	}
	if len(removed) == 0 && len(bins) == 0 && code == 0 {
		fmt.Fprintln(stdout, "nothing to remove")
	}
	return code
}

// restartHolder is `service restart holder [--kill-agents]`: the current
// build's instance. The holder is every agent's parent, so a restart kills
// them all: refused unless --kill-agents is given, saying how many (spec
// 4.4a). A holder whose terminals cannot be counted is refused as well.
func restartHolder(d serviceCmdDeps, project string, args []string, stdout, stderr io.Writer) int {
	kill := len(args) == 1 && args[0] == "--kill-agents"
	if len(args) > 1 || (len(args) == 1 && !kill) {
		fmt.Fprintln(stderr, "usage: agentbus --project <p> service restart holder [--kill-agents]")
		return 2
	}
	hm, ok := d.Manager.(service.HolderManager)
	if !ok || d.HolderBuild == nil {
		fmt.Fprintf(stderr, "agentbus service: %s has no holder units\n", d.Manager.Name())
		return 1
	}
	key := service.BuildKey(d.HolderBuild())
	if !kill {
		if d.HolderTerms == nil {
			fmt.Fprintf(stderr, "refused: restarting the holder kills every agent it holds; add --kill-agents to do it anyway\n")
			return 1
		}
		n, err := d.HolderTerms(project, key)
		if err != nil {
			fmt.Fprintf(stderr, "refused: restarting the holder kills every agent it holds, and they could not be counted (%v); add --kill-agents to do it anyway\n", err)
			return 1
		}
		fmt.Fprintf(stderr, "refused: restarting the holder kills its %d agent(s) of project %s; add --kill-agents to do it anyway\n", n, project)
		return 1
	}
	if err := hm.RestartHolder(project, key); err != nil {
		fmt.Fprintf(stderr, "error: holder: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "holder: restarted (build %s); its agents were killed: agentbus up %s brings them back\n", key, project)
	return 0
}

// mainServiceRun is `agentbus --project P service run <kind> [--stderr] …`,
// the command a unit runs: environment file first, then the broker.
func mainServiceRun(project, host string, args []string) int {
	if !bus.ValidName(project) || len(args) == 0 || !service.ValidKind(args[0]) {
		fmt.Fprintln(os.Stderr, "agentbus service run: invalid project or kind; not restarting")
		return 0
	}
	kind, rest := args[0], args[1:]
	envFile := ""
	if len(rest) > 1 && rest[0] == "--env" {
		envFile, rest = rest[1], rest[2:]
	}
	toStderr := false
	if len(rest) > 0 && rest[0] == "--stderr" {
		toStderr, rest = true, rest[1:]
	}
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentbus service run: "+err.Error())
		return 0
	}
	if envFile == "" {
		envFile = paths.EnvFile(project)
	}
	env, envErr := service.LoadEnvFile(envFile)
	for k, v := range env {
		os.Setenv(k, v)
	}
	if paths, err = service.PathsFrom(os.Getenv); err != nil {
		return 0
	}
	_ = service.RotateIfLarger(paths.CrashFile(project, kind), service.LogMax)
	// A panic goes to the crash file, which service logs and busmon read (and
	// which launchd also appends stderr to). Opened here, never rotated while
	// this process runs, so the descriptor never goes stale.
	if cf, err := os.OpenFile(paths.CrashFile(project, kind), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_ = debug.SetCrashOutput(cf, debug.CrashOptions{})
		cf.Close()
	}
	var w io.Writer = os.Stderr
	if lf, err := service.OpenLog(paths.LogFile(project, kind), service.LogMax, service.LogKeep); err == nil {
		defer lf.Close()
		w = lf
		if toStderr {
			w = io.MultiWriter(lf, os.Stderr)
		}
	}
	if envErr != nil {
		fmt.Fprintf(w, "service: invalid configuration: %v (agentbus up %s rewrites it); not restarting\n", envErr, project)
		return 0
	}
	// A spent budget gives up before anything else can fail (launchd has no
	// start limit: this is what bounds a broker that stays down).
	if budget := (service.Budget{Path: paths.BudgetFile(project, kind)}); budget.Spent(time.Now()) {
		fmt.Fprintf(w, "service: gave up: %d failed starts in %v; agentbus up %s tries again\n", service.BudgetStarts, service.BudgetWindow, project)
		return 0
	}
	if os.Getenv("REDIS_URL") != "" {
		if _, err := bus.BrokerOf(os.Getenv, ""); err != nil {
			fmt.Fprintf(w, "service: invalid configuration: REDIS_URL is not a valid Redis URL (not shown: it may hold the password); not restarting\n")
			return 0
		}
	}
	here, err := life.On(project, os.Getenv)
	if err == nil {
		err = here.KeepsMarks(kind)
	}
	if err != nil {
		fmt.Fprintf(w, "service: %v; the next service restart takes this build for an older one\n", err)
	}
	var b *bus.Bus
	client, err := bus.Connect(host)
	if err == nil {
		b, err = bus.Open(client, project)
	}
	if err != nil {
		budget := service.Budget{Path: paths.BudgetFile(project, kind)}
		_ = budget.Failed(time.Now())
		if budget.Spent(time.Now()) { // systemd would refuse the next start: give up now
			fmt.Fprintf(w, "service: broker unreachable: %v; gave up after %d failed starts in %v (agentbus up %s tries again)\n", err, service.BudgetStarts, service.BudgetWindow, project)
			return 0
		}
		fmt.Fprintf(w, "service: broker unreachable: %v; the manager retries\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	hostname, _ := os.Hostname()
	deps := serviceRunDepsFor(project, host, hostname, paths)
	deps.Life = func(ctx context.Context, logf func(string, ...any)) (serviceLife, string, error) {
		watch, stop, err := here.Start(ctx, b, kind, logf)
		if watch == nil {
			return nil, stop, err
		}
		return watch, stop, err
	}
	return serviceRun(ctx, b, kind, rest, deps, w)
}

// serviceDispatchDeps is what agentbus service run gives the dispatch
// service's configuration: the base config with the service's escalation
// target (service run --escalate-to, else AGENT_BUS_ESCALATE_TO; master
// otherwise), the relay's runner, the pop's end, this boot and the unit's
// working directory (the project's repository).
func serviceDispatchDeps(b *bus.Bus, host, escalateTo string, paths service.Paths, log io.Writer) dispatchsvc.Deps {
	base := dispatchBaseConfig()
	if escalateTo != "" {
		base.EscalateTo = escalateTo
	}
	workdir, _ := os.Getwd()
	return dispatchsvc.Deps{Bus: b, Getenv: os.Getenv, Paths: paths, Workdir: workdir, Boot: runBootID(), Log: log,
		Base: base, HostOps: hostOpsConfig(b, b.Project(), host), Relay: reviewerRelay(os.Getenv),
		PopEnd: func(c dispatch.PopRetireConfig, rt dispatch.Runtime) dispatch.PopRetireConfig {
			return withPopEnd(c, b, rt, os.Getenv)
		},
		ParkStop: func(rt dispatch.Runtime) func(ctx context.Context, token, role string, p bus.Park) dispatch.ParkStop {
			return withParkStop(b, rt, os.Getenv)
		},
		OldServices: installedServices(os.Getenv), Manager: detectedManager()}
}

// detectedManager is this host's service manager (nil when none is found),
// the one the dispatcher's health checks read.
func detectedManager() service.Manager {
	m, _ := service.Detect(runtime.GOOS, service.CommandRunner(service.ManagerBin(runtime.GOOS, os.Getenv)), os.Getenv)
	return m
}

// newProbeHost is the project's holder client the service's HostPing probes
// (a test replaces it, to see that the deps probe every holder).
var newProbeHost = func(project string) (holderProber, error) {
	return holder.NewHost(project, holder.BuildID(), os.Getenv)
}

// serviceRunDepsFor is what `agentbus service run` gives serviceRun: the
// holder probe, the start of this build's holder, the dispatcher and the
// conductor (named so a test sees each hook is there).
func serviceRunDepsFor(project, host, hostname string, paths service.Paths) serviceRunDeps {
	return serviceRunDeps{
		Paths: paths, Host: hostname, Heartbeat: 5 * time.Second, Standby: 15 * time.Second, EnsureRetry: 5 * time.Minute, Now: time.Now, Build: holder.BuildID(),
		HostPing:     serviceHostPing(project, holder.BuildID(), newProbeHost),
		Settings:     func() []string { return settingsWarnings(os.Getenv) },
		EnsureHolder: serviceEnsureHolder(project, func(log io.Writer) upDeps { return realUpDepsIn(nil, log, log) }),
		RunDispatch: func(ctx context.Context, b *bus.Bus, escalateTo string, onLease func(bool), log io.Writer) int {
			var cfg dispatch.Config
			h, err := dispatchsvc.Config(serviceDispatchDeps(b, host, escalateTo, paths, log), &cfg)
			if err != nil {
				fmt.Fprintf(log, "dispatch: %v\n", err)
				return 1
			}
			run := newDispatchRunRecord(paths.StateDir(project), log) // stopped on a signal (reboot-resume §2.1); running is the judge's, after its verdict
			cfg.OnLease = onLease
			code := supervise(ctx, b, h, cfg, log)
			run.exited(ctx.Err() != nil) // the context ends on SIGTERM or SIGINT only
			return code
		},
		RunMissions: mission.Run,
	}
}

// stopHolderCmd is `service stop holder <build>` (agent-screen-blocked §4,
// the person's Q5): one older build's holder, named by its build id or key,
// stopped through the manager so service gc can remove it. Never the current
// build's (agentbus down stops the project), never one that holds a live
// terminal (agentbus holder drain moves them) or answers without its list,
// never one whose unit runs without answering (it may hold agents).
func stopHolderCmd(d serviceCmdDeps, project string, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: agentbus --project <p> service stop holder <build>")
		return 2
	}
	hm, ok := d.Manager.(service.HolderManager)
	if !ok || d.HolderBuild == nil || d.HolderLive == nil {
		fmt.Fprintf(stderr, "agentbus service: %s has no holder units\n", d.Manager.Name())
		return 1
	}
	units, err := hm.HolderUnits(project)
	if err != nil {
		fmt.Fprintln(stderr, "error: holder units: "+err.Error())
		return 1
	}
	var u service.HolderUnit
	found := false
	for _, x := range units {
		if x.Raw == args[0] || x.Key == args[0] {
			u, found = x, true
		}
	}
	if !found {
		builds := make([]string, 0, len(units))
		for _, x := range units {
			builds = append(builds, x.Raw)
		}
		fmt.Fprintf(stderr, "no holder unit of build %s for %s (installed: %s)\n", args[0], project, strings.Join(builds, ", "))
		return 1
	}
	if u.Key == service.BuildKey(d.HolderBuild()) {
		fmt.Fprintf(stderr, "holder (build %s) is the current build's: not stopped (agentbus down %s stops the project, its agents with it)\n", u.Raw, project)
		return 1
	}
	live, answered, err := d.HolderLive(project, u.Key)
	if !answered {
		// It may run with its socket hung, its terminals still alive
		// (reviewer-codex): only a unit the manager says is not running is
		// known to hold nothing.
		active, aerr := hm.HolderActive(project, u.Key)
		switch {
		case aerr != nil:
			fmt.Fprintf(stderr, "holder (build %s) does not answer and its unit's state cannot be read (%v): not stopped\n", u.Raw, aerr)
			return 1
		case active:
			fmt.Fprintf(stderr, "holder (build %s) runs but does not answer: its terminals cannot be listed, it may hold agents; not stopped (agentbus down %s stops every holder of the project, its agents with them)\n", u.Raw, project)
			return 1
		}
		fmt.Fprintf(stdout, "holder (build %s) is not running: nothing to stop; agentbus --project %s service gc removes it\n", u.Raw, project)
		return 0
	}
	switch {
	case answered && err != nil:
		fmt.Fprintf(stderr, "holder (build %s) answers but its terminals could not be listed (%v): not stopped\n", u.Raw, err)
		return 1
	case answered && live > 0:
		fmt.Fprintf(stderr, "holder (build %s) hosts %d live terminal(s): not stopped; agentbus holder drain %s moves its agents first\n", u.Raw, live, project)
		return 1
	}
	if err := hm.StopHolder(project, u.Key); err != nil {
		fmt.Fprintf(stderr, "error: holder (build %s): %v\n", u.Raw, err)
		return 1
	}
	fmt.Fprintf(stdout, "holder (build %s): stopped; agentbus --project %s service gc removes it\n", u.Raw, project)
	return 0
}
