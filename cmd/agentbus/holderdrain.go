package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/holderdrain"
)

// holderDrainDeps is what holder drain reads and runs, injected for tests.
type holderDrainDeps struct {
	Getenv func(string) string
	// Version and Build are the running binary's release tag
	// (buildinfo.Version) and holder build (holder.BuildID()): the drain
	// ask's question id is recomputed from them (quiet-update-drain §5.2).
	Version, Build string
	Bus            func(project string) (*bus.Bus, func(), error)
	// Drain is the project's drain on this host's holders.
	Drain func(ctx context.Context, b *bus.Bus, project string) (holderdrain.Deps, error)
	Run   func(ctx context.Context, d holderdrain.Deps, out io.Writer) int
	// RunJSON is Run with --json: the report as one JSON object (busmon,
	// the updater; holder-drain-ux).
	RunJSON func(ctx context.Context, d holderdrain.Deps, out io.Writer) int
	Survey  func(ctx context.Context, d holderdrain.Deps) ([]bus.DrainAgent, error)
}

// runHolderDrain is `agentbus --project <p> holder drain [<project>]
// [--ignore-background | --approved <ask id> | --ask]`: the person finishes
// an old holder build's drain (herdr exit spec 4.4, holderdrain); the updater
// opens the drain ask after an install (--ask) and runs the drain on the
// person's typed yes (--approved, quiet-update-drain §5.2). Exit 0 drained,
// 1 failed, 2 refused, 3 agents skipped (run it again).
func runHolderDrain(project, host string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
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
		Drain: func(_ context.Context, b *bus.Bus, p string) (holderdrain.Deps, error) {
			h, err := holder.NewHost(p, holder.BuildID(), getenv)
			if err != nil {
				return holderdrain.Deps{}, err
			}
			gc := func() error {
				if code := gcHolderCmd(realServiceCmdDeps(host), p, stdout, stderr); code != 0 {
					return fmt.Errorf("agentbus service gc exited %d", code)
				}
				return nil
			}
			return holderdrain.NewDeps(p, h, b, holder.BuildID(), h.SocketFiles, gc), nil
		},
		Run:     holderdrain.Run,
		RunJSON: holderdrain.RunJSON,
		Survey:  holderdrain.Survey,
	}
	return holderDrain(context.Background(), d, project, args, stdout, stderr)
}

// holderDrainArgs are the parsed arguments.
type holderDrainArgs struct {
	project          string
	ignoreBackground bool
	approved         string // the ask id
	ask              bool
	json             bool // the report as JSON (holder-drain-ux)
}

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
		case "--approved":
			if i+1 >= len(args) || args[i+1] == "" || args[i+1][0] == '-' {
				return a, "holder drain: --approved needs the drain ask's id"
			}
			a.approved = args[i+1]
			i++
		default:
			rest = append(rest, args[i])
		}
	}
	switch {
	case a.approved != "" && a.ignoreBackground:
		return a, "holder drain: --ignore-background with --approved is refused: the choice comes only from the person's typed answer"
	case a.ask && (a.approved != "" || a.ignoreBackground || a.json):
		return a, "holder drain: --ask opens the drain ask, alone (it prints its record as JSON)"
	case len(rest) == 1 && a.project == "":
		a.project = rest[0]
	case len(rest) == 1 && rest[0] != a.project:
		return a, fmt.Sprintf("holder drain: project %s and --project %s differ", rest[0], a.project)
	case len(rest) > 1:
		return a, "usage: agentbus holder drain <project>"
	}
	if !bus.ValidName(a.project) {
		return a, "usage: agentbus holder drain <project>"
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
	dd, err := d.Drain(ctx, b, a.project)
	if err != nil {
		fmt.Fprintf(stderr, "holder drain: %v\n", err)
		return 1
	}
	if a.ask {
		return holderDrainAsk(ctx, d, b, dd, a.project, stdout, stderr)
	}
	dd.IgnoreBackground = a.ignoreBackground
	dd.IgnoreUnknownBackground = unknown
	if a.json {
		return d.RunJSON(ctx, dd, stdout)
	}
	return d.Run(ctx, dd, stdout)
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
