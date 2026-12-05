package codeintel

import (
	"slices"
	"strings"
	"time"
)

// The pool's state, as the relay records it in {p}:helpers (code-intel §8,
// step 4): the running backends, the memory bound, and why the last start
// was refused, until the next start clears it.

// The refusals' reasons, as bus.HelperReason* names them.
const (
	ReasonCap   = "cap"   // memory cap reached, or the soft watch killed a backend above its budget
	ReasonSoft  = "soft"  // no hard bound and code_intel.soft_memory_ok off
	ReasonStart = "start" // the backend did not start
)

// PoolState is what the pool reports at each change.
type PoolState struct {
	Backends []BackendState
	Memory   string // "hard", "soft", or "" with no guard
	Reason   string // a Reason*, "" once a backend started
	Error    string // the refusal, said in full
}

// BackendState is one running backend.
type BackendState struct {
	Worktree, Branch, Head, Server string
	PID                            int
	Started                        time.Time
}

// MemoryMode is the bound a backend would start under: hard in a delegated
// cgroup mode with a whole-cgroup kill, soft otherwise; "" with no guard.
func (p *Pool) MemoryMode() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.memoryMode()
}

func (p *Pool) memoryMode() string {
	if p.Memory == nil {
		return ""
	}
	if hard, _ := p.Memory.hard(); hard {
		return "hard"
	}
	return "soft"
}

// refused records why a start was refused (p.mu held).
func (p *Pool) refused(reason string, err error) {
	p.reason, p.why = reason, strings.Join(strings.Fields(err.Error()), " ")
}

// state is the pool now (p.mu held): the live backends by worktree.
func (p *Pool) state() PoolState {
	st := PoolState{Memory: p.memoryMode(), Reason: p.reason, Error: p.why}
	for _, b := range p.running {
		if b.alive() {
			st.Backends = append(st.Backends, BackendState{Worktree: b.tree, Branch: b.branch, Head: b.head, Server: b.server, PID: b.cmd.Process.Pid, Started: b.started})
		}
	}
	slices.SortFunc(st.Backends, func(x, y BackendState) int { return strings.Compare(x.Worktree, y.Worktree) })
	return st
}

// notify reports the pool's state to OnChange, one report at a time and in
// the order the changes happened: the state is read under the same lock
// the report holds, never p.mu (the callback may write to the broker).
func (p *Pool) notify() {
	if p.OnChange == nil {
		return
	}
	p.nmu.Lock()
	defer p.nmu.Unlock()
	p.mu.Lock()
	st := p.state()
	p.mu.Unlock()
	p.OnChange(st)
}
