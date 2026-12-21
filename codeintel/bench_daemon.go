package codeintel

// M7 (code-intel-finish §1, G5): where a gopls daemon started by
// -remote=auto lives, and what it costs. Two worktrees, each with its own
// forwarder (gopls -remote=auto;<id>) started as a relay backend is; the
// daemon the first forwarder starts is found by the run's id, its parent
// and cgroup reported, the first forwarder stopped to see whether the
// daemon survives it, and the daemon killed at the end. Only this mode is
// measured: a daemon started by hand is G6's.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DaemonConfig is one M7 run.
type DaemonConfig struct {
	// Relay is a relay whose pool runs the forwarders: gopls with
	// -remote=auto;<ID>, XDG_RUNTIME_DIR set to Runtime.
	Relay     *Relay
	Worktrees [2]string
	Calls     int    // M3's calls per tool on each worktree; 0: BenchCalls
	Seed      uint64 // the symbols' draw
	ID        string // the run's id, unique: the daemon's socket ends with it
	Runtime   string // the forwarders' XDG_RUNTIME_DIR, where the socket is made
	// Find is the daemon of id, if one runs.
	Find func(id string) (DaemonProc, bool, error)
	// Alive says whether pid still runs; Kill ends it.
	Alive func(pid int) bool
	Kill  func(pid int) error
	// Memory reads a forwarder's backend (BackendMemory); ProcMemory the
	// daemon's own process tree.
	Memory     func(pid int) (BenchMemory, error)
	ProcMemory func(pid int) (BenchMemory, error)
	Settle     time.Duration // the wait after the first forwarder's stop; 0: 2 s
	Clock      func() time.Time
}

// DaemonProc is the daemon's process: its pid, its parent and its cgroup
// v2 directory.
type DaemonProc struct {
	PID, PPID int
	Cgroup    string
}

// DaemonReport is M7's report.
type DaemonReport struct {
	Worktrees  []string      `json:"worktrees"`
	ID         string        `json:"id"`
	Forwarders []BenchMemory `json:"forwarders"` // each worktree's backend, as M2 reads it
	Daemon     struct {
		PID    int         `json:"pid"`
		Parent int         `json:"parent"`
		Cgroup string      `json:"cgroup"`
		Memory BenchMemory `json:"memory"`
		// InFirstForwarderCgroup: the daemon's cgroup is the first
		// forwarder's backend cgroup (CI§6: charged to that agent).
		InFirstForwarderCgroup bool `json:"in_first_forwarder_cgroup"`
		// SurvivedFirstStop: the daemon still ran after the first
		// forwarder's backend was stopped (its whole cgroup in a hard mode).
		SurvivedFirstStop bool `json:"survived_first_stop"`
		Killed            bool `json:"killed"`
	} `json:"daemon"`
	Total    BenchMemory          `json:"total"` // the forwarders and the daemon, RSS and peaks summed
	Latency  map[string]ToolStats `json:"m3_latency"`
	Refusals []string             `json:"refusals,omitempty"`
	Error    string               `json:"error,omitempty"`
}

// daemonSocketExists is a socket the daemon of id would use, already in
// dir: gopls-<hash>-daemon.<user>-<id> (gopls v0.24.0, autostart_posix.go).
func daemonSocketExists(dir, id string) (string, bool) {
	m, _ := filepath.Glob(filepath.Join(dir, "gopls-*-daemon.*-"+id))
	if len(m) > 0 {
		return m[0], true
	}
	return "", false
}

// BenchDaemon runs M7. A daemon socket for the run's id already in the
// runtime folder refuses the run before any call: the dialer removes an
// existing socket at that path before it starts a daemon.
func BenchDaemon(ctx context.Context, cfg DaemonConfig) (rep DaemonReport, err error) {
	rep = DaemonReport{Worktrees: cfg.Worktrees[:], ID: cfg.ID}
	if cfg.ID == "" || cfg.Runtime == "" {
		return rep, fmt.Errorf("code-intel bench --daemon: no run id or runtime folder")
	}
	if p, ok := daemonSocketExists(cfg.Runtime, cfg.ID); ok {
		return rep, fmt.Errorf("code-intel bench --daemon: %s exists: a daemon of this id may run", p)
	}
	now := cfg.Clock
	if now == nil {
		now = time.Now
	}
	calls := cfg.Calls
	if calls <= 0 {
		calls = BenchCalls
	}
	settle := cfg.Settle
	if settle <= 0 {
		settle = 2 * time.Second
	}
	trees, err := cfg.Relay.Trees(ctx)
	if err != nil {
		return rep, fmt.Errorf("code-intel bench --daemon: the worktrees unreadable: %w", err)
	}
	var targets []Worktree
	var drawn []benchSymbol
	for _, path := range cfg.Worktrees {
		w, err := trees.Resolve(path)
		if err != nil || w.Path != filepath.Clean(path) {
			return rep, fmt.Errorf("code-intel bench --daemon: %s is not a worktree of %s", path, trees.Project)
		}
		syms, err := exportedSymbols(w.Path)
		if err != nil || len(syms) == 0 {
			return rep, fmt.Errorf("code-intel bench --daemon: no exported Go symbol in %s", w.Path)
		}
		targets = append(targets, w)
		drawn = append(drawn, drawSymbols(syms, calls, cfg.Seed)...)
	}
	cfg.Relay.Owns = nil // no rename here
	c, end, err := startClient(ctx, cfg.Relay)
	if err != nil {
		return rep, err
	}
	defer end()
	refused := func(tool, text string) {
		rep.Refusals = append(rep.Refusals, tool+": "+strings.Join(strings.Fields(text), " "))
	}
	// Each worktree's forwarder starts; the first starts the daemon.
	for i := range targets {
		s := drawn[i*calls]
		if text, isErr, _, err := c.tool(now, "symbols", benchArgs("symbols", s)); err != nil {
			return rep, err
		} else if isErr {
			refused("symbols", text)
		}
	}
	d, found, err := cfg.Find(cfg.ID)
	if err != nil {
		return rep, err
	}
	if !found {
		rep.Error = "no daemon of id " + cfg.ID + " found after both forwarders started"
		return rep, nil
	}
	defer func() { // the daemon never outlives the run
		if cfg.Alive(d.PID) {
			_ = cfg.Kill(d.PID)
			for i := 0; i < 50 && cfg.Alive(d.PID); i++ {
				time.Sleep(20 * time.Millisecond)
			}
		}
		rep.Daemon.Killed = !cfg.Alive(d.PID)
	}()
	rep.Daemon.PID, rep.Daemon.Parent, rep.Daemon.Cgroup = d.PID, d.PPID, d.Cgroup
	if rep.Latency, _, err = warmCalls(c, now, drawn, refused); err != nil {
		return rep, err
	}
	// The memory, while both forwarders and the daemon run.
	p := cfg.Relay.Pool
	p.mu.Lock()
	st := p.state()
	p.mu.Unlock()
	for _, w := range targets {
		m := BenchMemory{Error: "no backend running for " + w.Path}
		for _, b := range st.Backends {
			if b.Worktree == w.Path {
				if m, err = cfg.Memory(b.PID); err != nil {
					m.Error = err.Error()
				}
			}
		}
		rep.Forwarders = append(rep.Forwarders, m)
		rep.Total.RSS += m.RSS
		rep.Total.Peak += m.Peak
	}
	if m, err := cfg.ProcMemory(d.PID); err != nil {
		rep.Daemon.Memory.Error = err.Error()
	} else {
		rep.Daemon.Memory = m
	}
	rep.Daemon.InFirstForwarderCgroup = d.Cgroup != "" && rep.Forwarders[0].Cgroup == d.Cgroup
	if !rep.Daemon.InFirstForwarderCgroup { // a daemon charged to a forwarder's cgroup is in its reading already
		rep.Total.RSS += rep.Daemon.Memory.RSS
		rep.Total.Peak += rep.Daemon.Memory.Peak
	}
	rep.Total.Source = "forwarders, plus the daemon when outside their cgroups"
	// The first forwarder stopped, as its idle stop or the relay's exit would.
	p.Sweep(&Trees{Project: trees.Project, List: targets[1:]})
	time.Sleep(settle)
	rep.Daemon.SurvivedFirstStop = cfg.Alive(d.PID)
	return rep, nil
}

// FindDaemon is the gopls daemon whose -listen address ends with id: its
// argv "serve -listen <network;address>" (gopls v0.24.0, cmd.go's
// remoteArgs), read from /proc.
func FindDaemon(id string) (DaemonProc, bool, error) {
	return findDaemon("/proc", "/sys/fs/cgroup", id)
}

func findDaemon(proc, cgfs, id string) (DaemonProc, bool, error) {
	ents, err := os.ReadDir(proc)
	if err != nil {
		return DaemonProc{}, false, err
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(proc, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		argv := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
		if !isDaemonOf(argv, id) {
			continue
		}
		d := DaemonProc{PID: pid}
		if st, err := os.ReadFile(filepath.Join(proc, e.Name(), "stat")); err == nil {
			d.PPID, _ = statPPID(string(st))
		}
		d.Cgroup, _ = cgroupOf(proc, cgfs, pid)
		return d, true, nil
	}
	return DaemonProc{}, false, nil
}

// isDaemonOf: argv is gopls with -listen <addr> (or -listen=<addr>), the
// address ending in "-"+id: the daemon's "serve -listen", never the
// forwarder, which names the id with -remote.
func isDaemonOf(argv []string, id string) bool {
	if len(argv) < 2 || !strings.HasSuffix(filepath.Base(argv[0]), "gopls") {
		return false
	}
	for i, a := range argv {
		addr := ""
		if a == "-listen" && i+1 < len(argv) {
			addr = argv[i+1]
		} else if v, ok := strings.CutPrefix(a, "-listen="); ok {
			addr = v
		}
		if addr != "" && strings.HasSuffix(addr, "-"+id) {
			return true
		}
	}
	return false
}

// ProcAlive says whether pid runs: listed by /proc in a state other than
// zombie (Z) or dead (X). A reparented daemon may stay a zombie a while,
// which kill(pid, 0) would still call alive. Without /proc (macOS), the
// signal check is all there is.
func ProcAlive(pid int) bool {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		return syscall.Kill(pid, 0) == nil
	}
	return procAlive("/proc", pid)
}

func procAlive(proc string, pid int) bool {
	b, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	line := string(b)
	r := strings.LastIndexByte(line, ')')
	if r < 0 {
		return false
	}
	f := strings.Fields(line[r+1:])
	return len(f) > 0 && f[0] != "Z" && f[0] != "X"
}
