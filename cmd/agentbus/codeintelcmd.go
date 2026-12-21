package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/projlist"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// runCodeIntel is agentbus code-intel (code-intel spec): mcp, the relay
// (runCodeIntelMCP), and watch, the watchdog the relay starts per backend
// (§5): code-intel watch --parent <pid>:<start> [--cgroup <dir>] --
// <backend argv>. watch has no project and no broker; it returns the
// backend's exit code, 2 for a usage error, 1 when the backend could not be
// started (the relay gone included).
func runCodeIntel(args []string, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "install" {
		return runCodeIntelInstall(context.Background(), realCodeIntelInstallDeps(), args[1:], os.Stdout, stderr)
	}
	if len(args) > 0 && args[0] == "pins" {
		return runCodeIntelPins(realCodeIntelInstallDeps(), args[1:], os.Stdout, stderr)
	}
	if len(args) > 0 && args[0] == "bench" {
		return runCodeIntelBench(context.Background(), args[1:], realBenchDeps(), os.Stdout, stderr)
	}
	if len(args) > 0 && args[0] == "usage" {
		read := func(_ context.Context, project string, days int) (bus.CIUseUsage, error) {
			return withProjectBus(project, func(ctx context.Context, b *bus.Bus) (bus.CIUseUsage, error) {
				return b.CodeIntelUsage(ctx, time.Now(), days)
			})
		}
		return runCodeIntelUsage(context.Background(), args[1:], read, os.Stdout, stderr)
	}
	if len(args) > 0 && args[0] == "mcp" {
		d := realRelayDeps()
		d.Stderr = stderr
		return runCodeIntelMCP(context.Background(), args[1:], d)
	}
	if len(args) == 0 || args[0] != "watch" {
		fmt.Fprintln(stderr, "usage: agentbus code-intel watch --parent <pid>:<start> [--cgroup <dir>] -- <backend argv...>\n       "+mcpUsage+"\n       "+benchUsage+"\n       "+ciUsageUsage+"\n       "+codeIntelInstallUsage+"\n       usage: agentbus code-intel pins [--changed]")
		return 2
	}
	o := codeintel.WatchOpts{Env: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	rest := args[1:]
	var parent string
	for len(rest) > 0 && rest[0] != "--" {
		if len(rest) < 2 {
			return codeIntelUsage(stderr, "a flag without its value: "+rest[0])
		}
		switch rest[0] {
		case "--parent":
			parent = rest[1]
		case "--cgroup":
			o.Cgroup = rest[1]
		default:
			return codeIntelUsage(stderr, "unknown flag "+rest[0])
		}
		rest = rest[2:]
	}
	if len(rest) < 2 {
		return codeIntelUsage(stderr, "no backend command after --")
	}
	var err error
	if o.Parent, o.ParentStart, err = codeintel.ParseParent(parent); err != nil {
		return codeIntelUsage(stderr, err.Error())
	}
	o.Argv = rest[1:]
	code, err := codeintel.Watch(o)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus code-intel watch:", err)
		return 1
	}
	return code
}

func codeIntelUsage(stderr io.Writer, why string) int {
	fmt.Fprintln(stderr, "agentbus code-intel watch: "+why+"\nusage: agentbus code-intel watch --parent <pid>:<start> [--cgroup <dir>] -- <backend argv...>")
	return 2
}

const mcpUsage = "usage: agentbus code-intel mcp --project <p> --agent <a> --role <r>"

// relayDeps are what the relay reads at its start, and its stdio.
type relayDeps struct {
	// Snapshot is the agent's verified process in {p}:agents.
	Snapshot func(ctx context.Context, project, agent string) (pid int, start uint64, found bool, err error)
	// Parent is the relay's parent process, read now.
	Parent func() (pid int, start uint64, err error)
	// Roles are the roles of the project's roles.toml.
	Roles func() ([]string, error)
	// Repo is the project's repository: its template's working_dir.
	Repo func(project string) (string, error)
	// Board is the project's board, read at each rename (§7).
	Board func(ctx context.Context, project string) (map[string]bus.BoardEntry, error)
	// Helper writes the relay's state, {p}:helpers (§8).
	Helper func(ctx context.Context, project, agent string, rec bus.HelperRecord) error
	// Count counts one finished call in {p}:ciuse:<day> (code-intel-finish
	// G3); nil counts nothing.
	Count func(ctx context.Context, project string, c bus.CIUseCall) error
	// Beat is how often the record is written again; 0 is helperBeat.
	Beat time.Duration
	// Ticks, when set, drive the beat instead of Beat's ticker, and BeatHook
	// runs inside each beat's write, the lock held (tests).
	Ticks    <-chan time.Time
	BeatHook func()
	Env      []string // git's environment (relayGitEnv)
	// Getenv finds the person's config.toml (code_intel.read_only_roles).
	Getenv func(string) string
	// Pool is the relay's backends (§3, §5, §6), built once the launch is
	// verified; nil, or an error, starts none and every call says so.
	Pool   func() (*codeintel.Pool, error)
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// runCodeIntelMCP is the relay (code-intel §3, §7): --project, --agent and
// --role from the launcher's argv, never from the environment; the launch
// checked once, at start, against the agent's verified snapshot, the
// relay's parent and the roles file. An unverified launch is still served,
// with no tool, so the client sees why. It returns 0 when its stdin closes
// (the client ended), 2 for a usage error.
func runCodeIntelMCP(ctx context.Context, args []string, d relayDeps) int {
	l, err := parseRelayArgs(args)
	if err != nil {
		fmt.Fprintf(d.Stderr, "agentbus code-intel mcp: %v\n%s\n", err, mcpUsage)
		return 2
	}
	getenv := d.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	r := &codeintel.Relay{Project: l.Project, Role: l.Role, ReadOnly: codeIntelReadOnly(getenv, l.Project),
		Identity: relayIdentity(ctx, l, d),
		Trees: func(ctx context.Context) (codeintel.Trees, error) {
			repo, err := d.Repo(l.Project)
			if err != nil {
				return codeintel.Trees{}, err
			}
			return codeintel.List(ctx, l.Project, repo, d.Env)
		},
		Stamp: func(ctx context.Context, w codeintel.Worktree) (codeintel.Revision, error) {
			return codeintel.Stamp(ctx, w, d.Env)
		},
		Owns: func(ctx context.Context, branch string) (bool, error) {
			board, err := d.Board(ctx, l.Project)
			if err != nil {
				return false, err
			}
			return bus.OwnsWorkBranch(board, l.Agent, branch), nil
		},
	}
	if r.Identity == nil && d.Pool != nil {
		p, err := d.Pool()
		if err != nil { // the calls answer that there is no backend: never a backend unguarded
			fmt.Fprintln(d.Stderr, "agentbus code-intel mcp: no backend:", err)
		} else {
			r.Pool = p
		}
	}
	if d.Count != nil { // as the agent of the argv, never of the environment
		r.Count = func(ctx context.Context, tool, outcome string, elapsed time.Duration) error {
			return d.Count(ctx, l.Project, bus.CIUseCall{Agent: l.Agent, Tool: tool, Outcome: outcome, Elapsed: elapsed})
		}
		r.Stderr = d.Stderr
	}
	start := bus.HelperRecord{State: bus.HelperOn}
	if r.Pool != nil {
		start.Memory = r.Pool.MemoryMode()
	}
	if r.Identity != nil {
		fmt.Fprintln(d.Stderr, r.Identity)
		start = bus.HelperRecord{State: bus.HelperRefused, Reason: bus.HelperReasonIdentity, Error: helperError(r.Identity.Error())}
	}
	// One lock holds the record and its write: a write always sends the
	// newest record, and two writes never cross (reviewer-codex r1).
	var (
		mu   sync.Mutex
		last bus.HelperRecord
	)
	write := func(rec bus.HelperRecord) { // mu held; the record never stops the relay (§8)
		last = rec
		if err := d.Helper(ctx, l.Project, l.Agent, rec); err != nil {
			fmt.Fprintln(d.Stderr, "agentbus code-intel mcp: {p}:helpers not written:", err)
		}
	}
	record := func(rec bus.HelperRecord) {
		mu.Lock()
		defer mu.Unlock()
		write(rec)
	}
	record(start)
	if r.Pool != nil { // each backend start, stop and refused start (§8, step 4)
		r.Pool.OnChange = func(st codeintel.PoolState) { record(helperOf(st)) }
	}
	ticks := d.Ticks
	if ticks == nil {
		beat := d.Beat
		if beat <= 0 {
			beat = helperBeat
		}
		t := time.NewTicker(beat)
		defer t.Stop()
		ticks = t.C
	}
	served, beaten := make(chan struct{}), make(chan struct{})
	go func() { // the newest record again, so a live relay is never read as stale (busmon: 10 minutes)
		defer close(beaten)
		for {
			select {
			case <-served:
				return
			case <-ticks:
				mu.Lock()
				if d.BeatHook != nil {
					d.BeatHook()
				}
				if last.State != bus.HelperOff {
					write(last)
				}
				mu.Unlock()
			}
		}
	}()
	serveErr := r.Serve(ctx, d.Stdin, d.Stdout)
	close(served)
	<-beaten // the beat is over before off: nothing is written after it
	record(bus.HelperRecord{State: bus.HelperOff})
	if serveErr != nil {
		fmt.Fprintln(d.Stderr, "agentbus code-intel mcp:", serveErr)
		return 1
	}
	return 0
}

// helperBeat is how often a live relay writes its record again: well under
// busmon's 10 minutes, after which a record reads stale (§8).
const helperBeat = 4 * time.Minute

// helperOf is the pool's state as {p}:helpers keeps it: the backends whose
// fields the record takes (a head that is no commit id, or a detached
// worktree's, is left out rather than refuse the whole record).
func helperOf(st codeintel.PoolState) bus.HelperRecord {
	rec := bus.HelperRecord{State: bus.HelperOn, Memory: st.Memory, Reason: st.Reason, Error: helperError(st.Error)}
	if rec.Error == "" {
		rec.Reason = ""
	}
	for _, b := range st.Backends {
		be := bus.HelperBackend{Worktree: b.Worktree, Branch: b.Branch, Head: b.Head, Server: b.Server, PID: b.PID, Started: b.Started.UnixMilli()}
		if be.Valid() == nil {
			rec.Backends = append(rec.Backends, be)
		}
	}
	return rec
}

// helperError is a refusal as {p}:helpers keeps it: one line, cut to its bound.
func helperError(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > bus.HelperErrorMax {
		s = string(r[:bus.HelperErrorMax-1]) + "…"
	}
	return s
}

// parseRelayArgs takes each of the three flags exactly once.
func parseRelayArgs(args []string) (codeintel.Launch, error) {
	var l codeintel.Launch
	seen := map[string]bool{}
	for len(args) > 0 {
		f := args[0]
		var dst *string
		switch f {
		case "--project":
			dst = &l.Project
		case "--agent":
			dst = &l.Agent
		case "--role":
			dst = &l.Role
		default:
			return l, fmt.Errorf("unknown argument %s", f)
		}
		if len(args) < 2 {
			return l, fmt.Errorf("%s without its value", f)
		}
		if seen[f] {
			return l, fmt.Errorf("%s given twice", f)
		}
		seen[f], *dst, args = true, args[1], args[2:]
	}
	for _, v := range []struct{ flag, val string }{{"--project", l.Project}, {"--agent", l.Agent}, {"--role", l.Role}} {
		if !bus.ValidName(v.val) {
			return l, fmt.Errorf("%s %q is not a valid name", v.flag, v.val)
		}
	}
	return l, nil
}

// relayIdentity reads what CheckLaunch checks; any read that fails is a
// launch not verified, its reason kept.
func relayIdentity(ctx context.Context, l codeintel.Launch, d relayDeps) error {
	not := func(what string, err error) error {
		return fmt.Errorf("code-intel: launch identity not verified: %s unreadable: %v", what, err)
	}
	var id codeintel.Identity
	var err error
	if id.SnapPID, id.SnapStart, id.Found, err = d.Snapshot(ctx, l.Project, l.Agent); err != nil {
		return not("the agent's snapshot", err)
	}
	if id.ParentPID, id.ParentStart, err = d.Parent(); err != nil {
		return not("the relay's parent", err)
	}
	if id.Roles, err = d.Roles(); err != nil {
		return not("the roles file", err)
	}
	return codeintel.CheckLaunch(l, id)
}

// relayGitEnv is the environment the relay's git runs with: the caller's
// PATH, home, temp dir and locale, and nothing else (no GIT_DIR or
// GIT_WORK_TREE to read another repository, no agent variable).
func relayGitEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "PATH", k == "HOME", k == "TMPDIR", k == "XDG_CONFIG_HOME", k == "LANG", strings.HasPrefix(k, "LC_"):
			out = append(out, kv)
		}
	}
	return out
}

// realRelayDeps reads the broker, the system, the roles file and the
// project's template.
// backendEnv is a backend's environment: git's, and the Go settings that
// make modules resolve as go test does in the worktree (§4). GOTOOLCHAIN is
// left out: the pool sets it to local.
func backendEnv(environ []string) []string {
	out := relayGitEnv(environ)
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GOPATH", "GOMODCACHE", "GOCACHE", "GOENV", "GOFLAGS", "GOPROXY", "GOPRIVATE", "GONOPROXY", "GONOSUMDB", "GOSUMDB", "GOINSECURE":
			out = append(out, kv)
		}
	}
	return out
}

// realPool is the relay's backends: §3's server table, each under this
// binary's watchdog, guarded by §6 over the agent's cgroup root. Without a
// root the mode is soft, and no backend starts unless soft_memory_ok is set
// (the launcher step's setting: false until then).
func realPool() (*codeintel.Pool, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("this binary's path: %w", err)
	}
	m := &codeintel.Memory{Client: os.Getppid()}
	if root, err := cgroot.Self(); err == nil {
		m.Root = root
	}
	pins, err := codeintel.LoadPins()
	if err != nil {
		return nil, err
	}
	// The pinned binaries by full path, never PATH (§10): with no home, no server.
	servers := codeintel.ServersAt(codeintel.DefaultServers, pins.BinDir(os.Getenv), pins, runtime.GOOS+"/"+runtime.GOARCH)
	return &codeintel.Pool{Servers: servers, Env: backendEnv(os.Environ()), GitEnv: relayGitEnv(os.Environ()),
		Command: codeintel.WatchCommand([]string{exe, "code-intel", "watch"}), Memory: m,
		Limits: func() codeintel.Limits { return codeIntelLimits(os.Getenv) }}, nil
}

// codeIntelLimits are the person's settings for the relay's backends
// (code-intel §9), read at each backend start and each sweep: a value
// config.toml's rule refuses is the default.
func codeIntelLimits(getenv func(string) string) codeintel.Limits {
	r := config.Machine(getenv)
	budget, err := config.ParseSize(r.String("code_intel.backend_memory"))
	if err != nil {
		budget = codeintel.DefaultBackendMemory
	}
	return codeintel.Limits{IdleStop: r.Duration("code_intel.idle_stop"), Max: r.Int("code_intel.max_backends"),
		Budget: budget, SoftOK: r.Bool("code_intel.soft_memory_ok")}
}

// codeIntelReadOnly are the roles of project the relay offers no rename
// (code_intel.read_only_roles), read at its start.
func codeIntelReadOnly(getenv func(string) string, project string) []string {
	f := config.Load(config.Path(getenv), "config.toml")
	v, _ := config.ProjectValue(f, nil, project, "code_intel.read_only_roles").Value.(string)
	var out []string
	for _, r := range strings.Split(v, ",") {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

func realRelayDeps() relayDeps {
	return relayDeps{
		Pool: realPool,
		Snapshot: func(_ context.Context, project, agent string) (int, uint64, bool, error) {
			snaps, err := withProjectBus(project, func(ctx context.Context, b *bus.Bus) (map[string]bus.AgentSnapshot, error) { return b.Agents(ctx) })
			if err != nil {
				return 0, 0, false, err
			}
			s, ok := snaps[agent]
			return s.PID, s.PIDStart, ok, nil
		},
		Parent: func() (int, uint64, error) {
			pid := os.Getppid()
			start, err := dispatch.ProcStart(pid)
			return pid, start, err
		},
		Roles: func() ([]string, error) {
			path, err := manifestPath(os.Environ())
			if err != nil {
				return nil, err
			}
			if path == "" {
				return nil, errors.New("no roles.toml found")
			}
			m, err := rolecfg.Load(path)
			if err != nil {
				return nil, err
			}
			return m.RoleNames(), nil
		},
		Repo: func(project string) (string, error) {
			rows, err := projlist.Templates(rolecfg.ProjectsDir(os.Getenv))
			if err != nil {
				return "", err
			}
			for _, r := range rows {
				if r.Name == project && r.WorkingDir != "" {
					return r.WorkingDir, nil
				}
			}
			return "", fmt.Errorf("%s has no working_dir in its template", project)
		},
		Board: func(_ context.Context, project string) (map[string]bus.BoardEntry, error) {
			return withProjectBus(project, func(ctx context.Context, b *bus.Bus) (map[string]bus.BoardEntry, error) { return b.Board(ctx) })
		},
		Helper: func(_ context.Context, project, agent string, rec bus.HelperRecord) error {
			_, err := withProjectBus(project, func(ctx context.Context, b *bus.Bus) (struct{}, error) {
				return struct{}{}, b.WriteHelper(ctx, agent, rec)
			})
			return err
		},
		Count: func(_ context.Context, project string, c bus.CIUseCall) error {
			_, err := withProjectBus(project, func(ctx context.Context, b *bus.Bus) (struct{}, error) {
				ctx, cancel := context.WithTimeout(ctx, countTimeout)
				defer cancel()
				return struct{}{}, b.CountCodeIntel(ctx, time.Now(), c)
			})
			return err
		},
		Env:    relayGitEnv(os.Environ()),
		Getenv: os.Getenv,
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
}
