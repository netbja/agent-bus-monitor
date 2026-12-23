package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// holderDrainDeps is what holder drain reads and runs, injected for tests.
type holderDrainDeps struct {
	Getenv func(string) string
	// Version and Build are the running binary's release tag
	// (buildinfo.Version) and holder build (holder.BuildID()): the drain
	// ask's question id is recomputed from them (quiet-update-drain §5.2).
	Version, Build string
	Bus            func(project string) (*bus.Bus, func(), error)
	// Caller is why this process may not run a person's drain, "" when it may.
	Caller func(ctx context.Context, command string) string
	// Drain is the project's drain on this host's holders; what its gc says
	// goes to out.
	Drain func(ctx context.Context, b *bus.Bus, project string, out io.Writer) (holderdrain.Deps, error)
	// StateDir is where the drain's lock and record are.
	StateDir func(project string) string
	// Ready makes sure of the holder and the dispatcher; without remedy it only
	// checks them.
	Ready  func(ctx context.Context, d holderdrain.Deps, b *bus.Bus, remedy bool, stopping func() bool, out io.Writer) error
	Run    func(ctx context.Context, a *holderdrain.Action) holderdrain.Report
	Survey func(ctx context.Context, d holderdrain.Deps) ([]bus.DrainAgent, error)
	// In is where the person answers the last question; nil: stdin or stdout is
	// no terminal. TTY: stdout is one.
	In    io.Reader
	Flush func() // drops what was typed on it before the question
	TTY   bool
}

// runHolderDrain is `agentbus --project <p> holder drain [<project>] …`: the
// person finishes an old holder build's drain (herdr exit spec 4.4, dev-review
// D, holderdrain); the updater opens the drain ask after an install (--ask) and
// runs one pass of the drain on the person's typed yes (--approved,
// quiet-update-drain §5.2). Exit 0 drained, 1 failed, 2 refused, 3 agents left.
func runHolderDrain(project, host string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	// A stop ends the drain between two moves, never in one: a hang-up and a
	// reader that is gone (SIGPIPE) would else leave an agent closed.
	sigs := []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGPIPE}
	if !signal.Ignored(syscall.SIGHUP) { // nohup
		sigs = append(sigs, syscall.SIGHUP)
	}
	ctx, release := signal.NotifyContext(context.Background(), sigs...)
	defer release()
	d := holderDrainDeps{
		Getenv:  getenv,
		Version: buildinfo.Version,
		Build:   holder.BuildID(),
		Bus: func(p string) (*bus.Bus, func(), error) {
			c, err := bus.Connect(host)
			if err != nil {
				return nil, nil, err
			}
			b, err := bus.Open(c, p)
			if err != nil {
				c.Close()
				return nil, nil, err
			}
			// A yes holds until a newer install (Q2): once the ask's record
			// is gone, its typed reply is read from the archive.
			b.SetApprovalArchive(archivedReplies(p, projectArchive(b, getenv)))
			return b, func() { c.Close() }, nil
		},
		Caller: drainCaller(getenv),
		Drain: func(_ context.Context, b *bus.Bus, p string, out io.Writer) (holderdrain.Deps, error) {
			h, err := holder.NewHost(p, holder.BuildID(), getenv)
			if err != nil {
				return holderdrain.Deps{}, err
			}
			gc := func() error {
				if code := gcHolderCmd(realServiceCmdDeps(host), p, out, out); code != 0 {
					return fmt.Errorf("agentbus service gc exited %d", code)
				}
				return nil
			}
			dd := holderdrain.NewDeps(p, h, b, holder.BuildID(), h.SocketFiles, gc)
			paths, _ := service.PathsFrom(getenv)
			dd.ProfileOf = drainProfiles(p, getenv, os.Environ(), paths.EnvFile(p))
			dd.WayOut = wayOutOf(p)
			return dd, nil
		},
		StateDir: func(p string) string { paths, _ := service.PathsFrom(getenv); return paths.StateDir(p) },
		Ready:    realDrainReady(host),
		Run:      func(ctx context.Context, a *holderdrain.Action) holderdrain.Report { return a.Run(ctx) },
		Survey:   holderdrain.Survey,
		TTY:      isTerminal(stdout),
	}
	if d.TTY && term.IsTerminal(int(os.Stdin.Fd())) {
		d.In, d.Flush = os.Stdin, func() { flushInput(int(os.Stdin.Fd())) }
	}
	return holderDrain(ctx, d, project, args, stdout, stderr)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// realDrainReady is drainReady on this host.
func realDrainReady(host string) func(ctx context.Context, d holderdrain.Deps, b *bus.Bus, remedy bool, stopping func() bool, out io.Writer) error {
	return func(ctx context.Context, d holderdrain.Deps, b *bus.Bus, remedy bool, stopping func() bool, out io.Writer) error {
		up, svc := realUpDepsIn(nil, out, out), realServiceCmdDeps(host)
		m, why := service.Detect(runtime.GOOS, service.GroupRunner(service.ManagerBin(runtime.GOOS, os.Getenv)), os.Getenv)
		svc.Manager = m
		hostname, _ := os.Hostname()
		return drainReady{
			Project: d.Project, Build: d.Build, Host: hostname, Remedy: remedy,
			Bus: b, Manager: m, Why: why,
			Answers: func() bool { return up.HolderAnswers(d.Project, service.BuildKey(d.Build)) },
			StartHolder: func(m service.Manager) error {
				env, err := service.LoadEnvFile(up.Paths.EnvFile(d.Project))
				if err != nil {
					return err
				}
				return startHolder(up, m, d.Project, env[service.HolderDirEnv], out)
			},
			Restart: func() int {
				return runServiceCmd(d.Project, []string{"restart", service.Dispatch}, svc, out, out)
			},
			IsUnit: unitProcess(m, parentPID),
			Look:   d.Host.Look, Resumes: d.Resumes, ProfileOf: d.ProfileOf,
			Say:      func(s string) { fmt.Fprintln(out, holderdrain.Plain(s)) },
			Stopping: stopping, Sleep: d.Sleep, Now: d.Now,
		}.run(ctx)
	}
}

// redraw is a terminal the drain's lines are drawn on: each line erases to its
// end, and the last what is below it (dev-review D.7), so what the screen held
// before never shows beside or under them.
type redraw struct{ w io.Writer }

func (r redraw) Write(p []byte) (int, error) {
	b := append(bytes.ReplaceAll(p, []byte("\n"), []byte("\x1b[K\n")), "\x1b[J"...)
	if _, err := r.w.Write(b); err != nil {
		return 0, err
	}
	return len(p), nil
}

// holderDrainArgs are the parsed arguments.
type holderDrainArgs struct {
	project          string
	ignoreBackground bool
	approved         string // the ask id
	ask              bool
	json             bool // the report as JSON (holder-drain-ux)
	once             bool // one pass, nothing waited for
	// The person's yes for an agent in one terminal (holderdrain.Deps).
	unknownBackground, newConversation map[string]termhost.TermID
}

// termID is a terminal's id as a holder gives it: its build's key, then t<n>.
var termID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*/t[0-9]+$`)

// termPairs parses <agent>=<terminal id>[,…].
func termPairs(v string) (map[string]termhost.TermID, bool) {
	out := map[string]termhost.TermID{}
	for pair := range strings.SplitSeq(v, ",") {
		role, id, _ := strings.Cut(pair, "=")
		if _, twice := out[role]; twice || !bus.ValidName(role) || !termID.MatchString(id) {
			return nil, false
		}
		out[role] = termhost.TermID(id)
	}
	return out, true
}

const holderDrainUsage = "usage: agentbus holder drain <project>"

func parseHolderDrainArgs(project string, args []string) (holderDrainArgs, string) {
	a := holderDrainArgs{project: project}
	var rest []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--ignore-background":
			a.ignoreBackground = true
		case "--ask":
			a.ask = true
		case "--json":
			a.json = true
		case "--once":
			a.once = true
		case "--unknown-background", "--new-conversation":
			flag, v := args[i], ""
			if i++; i < len(args) {
				v = args[i]
			}
			pairs, ok := termPairs(v)
			if !ok {
				return a, "holder drain: " + flag + " needs <agent>=<terminal id>[,…], as the drain prints it"
			}
			if flag == "--new-conversation" {
				a.newConversation = pairs
			} else {
				a.unknownBackground = pairs
			}
		case "--approved":
			if i+1 >= len(args) || args[i+1] == "" || args[i+1][0] == '-' {
				return a, "holder drain: --approved needs the drain ask's id"
			}
			a.approved = args[i+1]
			i++
		default:
			if strings.HasPrefix(args[i], "-") {
				return a, fmt.Sprintf("holder drain: unknown flag %s\n%s", args[i], holderDrainUsage)
			}
			rest = append(rest, args[i])
		}
	}
	switch {
	case a.approved != "" && a.ignoreBackground:
		return a, "holder drain: --ignore-background with --approved is refused: the choice comes only from the person's typed answer"
	case (a.approved != "" || a.ask) && (a.unknownBackground != nil || a.newConversation != nil):
		return a, "holder drain: --unknown-background and --new-conversation are the person's own yes: refused with --approved and --ask"
	case a.ask && (a.approved != "" || a.ignoreBackground || a.json || a.once):
		return a, "holder drain: --ask opens the drain ask, alone (it prints its record as JSON)"
	case len(rest) == 1 && a.project == "":
		a.project = rest[0]
	case len(rest) == 1 && rest[0] != a.project:
		return a, fmt.Sprintf("holder drain: project %s and --project %s differ", rest[0], a.project)
	case len(rest) > 1:
		return a, holderDrainUsage
	}
	if !bus.ValidName(a.project) {
		return a, holderDrainUsage
	}
	return a, ""
}

func holderDrain(ctx context.Context, d holderDrainDeps, project string, args []string, stdout, stderr io.Writer) int {
	// The person's command (spec 4.4): an agent never moves the team's
	// terminals, so a caller that carries an agent's identity is refused
	// before anything is read or done; the updater has no identity.
	if a, term := d.Getenv("AGENT_BUS_AGENT"), d.Getenv("AGENTBUS_TERM_ID"); a != "" || term != "" {
		fmt.Fprintf(stderr, "holder drain: refused: it is the person's command, and this shell is an agent's (AGENT_BUS_AGENT=%q, AGENTBUS_TERM_ID=%q); run it from your own terminal\n", a, term)
		return 2
	}
	a, why := parseHolderDrainArgs(project, args)
	if why != "" {
		fmt.Fprintln(stderr, why)
		return 2
	}
	if (a.ask || a.approved != "") && d.Version == "dev" {
		fmt.Fprintf(stderr, "holder drain %s: a release build only: the drain ask is bound to the release tag\n", map[bool]string{true: "--ask", false: "--approved"}[a.ask])
		return 2
	}
	person := !a.ask && a.approved == ""
	if person {
		if why := d.Caller(ctx, "agentbus holder drain "+a.project); why != "" {
			fmt.Fprintf(stderr, "holder drain: refused: it is the person's command: %s\n", why)
			return 2
		}
	}
	b, closeBus, err := d.Bus(a.project)
	if err != nil {
		fmt.Fprintf(stderr, "holder drain: %v\n", err)
		return 1
	}
	defer closeBus()
	unknown := false
	if a.approved != "" {
		// The gate (§5.2): updater's ask, the qid of this project, this
		// binary's build and its own tag, and the person's typed yes. Any
		// failed read refuses, before the holders are looked at.
		choice, err := b.DrainApproved(ctx, a.approved, d.Build, d.Version)
		if err != nil {
			fmt.Fprintf(stderr, "holder drain: no typed yes for this drain (%v)\n", err)
			return 2
		}
		unknown = choice == bus.DrainYesUnknown
	}
	// What happens is said as it does, on stderr beside a report in JSON.
	lines := stdout
	if a.json {
		lines = stderr
	} else if d.TTY {
		lines = redraw{stdout}
	}
	dd, err := d.Drain(ctx, b, a.project, lines)
	if err != nil {
		fmt.Fprintf(stderr, "holder drain: %v\n", err)
		return 1
	}
	if a.ask {
		return holderDrainAsk(ctx, d, b, dd, a.project, stdout, stderr)
	}
	dd.IgnoreBackground = a.ignoreBackground
	dd.IgnoreUnknownBackground = unknown
	dd.UnknownBackground, dd.NewConversation = a.unknownBackground, a.newConversation

	act := &holderdrain.Action{Deps: dd, Once: a.once || !person, Out: lines, Stop: ctx.Done()}
	if person && !a.json {
		act.In, act.Flush = d.In, d.Flush
	}
	rep, refused := drainOnce(ctx, d, act, b, person)
	switch {
	case refused != nil:
		fmt.Fprintf(stderr, "holder drain: %v\n", refused)
		return 2
	case a.json:
		holderdrain.WriteJSON(stdout, rep)
		fmt.Fprint(stderr, rep.Help)
	case act.Once:
		holderdrain.WriteTable(lines, rep)
	default:
		holderdrain.WriteEnd(lines, rep)
	}
	return rep.Exit
}

// drainOnce runs act as the one drain of its project on this host; refused:
// another one runs, which ends a person's (dev-review D.3 step 2). The
// updater's is a pass that moved nobody: it comes again.
func drainOnce(ctx context.Context, d holderDrainDeps, act *holderdrain.Action, b *bus.Bus, person bool) (rep holderdrain.Report, refused error) {
	// Only the drain's own steps are stopped, each where it can be: a read cut
	// in the middle of one would be a failure.
	bg := context.WithoutCancel(ctx)
	failed := func(err error) holderdrain.Report {
		rep := holderdrain.Report{Project: act.Project, Build: act.Build, Results: []holderdrain.Result{}, Exit: 1, Summary: "holder drain: " + err.Error()}
		var not drainNotReady
		if errors.As(err, &not) {
			rep.Agents, rep.Results = len(not.Lost), append(rep.Results, not.Lost...)
		}
		if act.WayOut != nil {
			rep.Help = act.WayOut(err)
		}
		return rep
	}
	dir := d.StateDir(act.Project)
	unlock, err := lockDrain(dir)
	var held drainHeldError
	switch {
	case errors.As(err, &held) && person:
		return rep, held
	case errors.As(err, &held):
		rep = failed(held)
		rep.Exit = holderdrain.Skipped
		return rep, nil
	case err != nil:
		return failed(fmt.Errorf("its lock: %w", err)), nil
	}
	defer unlock()
	if err := endDrainIntents(bg, b); err != nil {
		return failed(fmt.Errorf("the intents a killed drain left: %w", err)), nil
	}
	if err := act.Open(bg, filepath.Join(dir, "drain.ndjson")); err != nil {
		return failed(fmt.Errorf("its record: %w", err)), nil
	}
	if err := d.Ready(bg, act.Deps, b, person, func() bool { return ctx.Err() != nil }, act.Out); err != nil {
		rep := failed(err)
		rec := rep
		var not drainNotReady
		if errors.As(err, &not) {
			rec.Summary = "holder drain: " + not.what // the record holds no command
			for _, l := range not.Lost {
				act.Record.Failed(l)
			}
		}
		act.Record.End(rec)
		return rep, nil
	}
	return d.Run(bg, act), nil
}

// drainAskRecord is holder drain --ask's output, the updater's record of the
// ask (quiet-update-drain §5.1); None when no terminal is on an old build.
type drainAskRecord struct {
	None   bool             `json:"none,omitempty"`
	Ask    string           `json:"ask,omitempty"`
	QID    string           `json:"qid,omitempty"`
	Tag    string           `json:"tag,omitempty"`
	Build  string           `json:"build,omitempty"`
	Agents []bus.DrainAgent `json:"agents,omitempty"`
}

// holderDrainAsk opens updater's drain ask for the agents on old builds,
// replacing an open one, and prints its record; with none, it opens nothing.
func holderDrainAsk(ctx context.Context, d holderDrainDeps, b *bus.Bus, dd holderdrain.Deps, project string, stdout, stderr io.Writer) int {
	agents, err := d.Survey(ctx, dd)
	if err != nil {
		fmt.Fprintf(stderr, "holder drain --ask: %v\n", err)
		return 1
	}
	rec := drainAskRecord{None: true}
	if len(agents) > 0 {
		agents = slices.Clone(agents)
		id, err := b.OpenDrainAsk(ctx, bus.DrainAskDef(project, d.Build, d.Version, agents))
		if err != nil {
			fmt.Fprintf(stderr, "holder drain --ask: %v\n", err)
			return 1
		}
		rec = drainAskRecord{Ask: id, QID: bus.DrainQID(project, d.Build, d.Version), Tag: d.Version, Build: d.Build, Agents: agents}
	}
	raw, _ := json.Marshal(rec)
	fmt.Fprintln(stdout, string(raw))
	return 0
}
