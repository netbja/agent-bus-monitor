package codeintel

import (
	"reflect"
	"slices"
	"strings"
	"time"
)

// The pool's state, as the relay records it in {p}:helpers (code-intel §8,
// step 4): the running backends, the memory bound, and why the last start
// was refused, until the next one's process starts.

// The refusals' reasons, as bus.HelperReason* names them.
const (
	ReasonCap   = "cap"   // memory cap reached, or the soft watch killed a backend above its budget
	ReasonSoft  = "soft"  // no hard bound and code_intel.soft_memory_ok off
	ReasonStart = "start" // the backend did not start
)

// Where a backend's server stands (dev-review §E1), as bus.HelperPhase* names
// it.
const (
	PhaseStarting = "starting" // not initialized yet
	PhaseIndexing = "indexing" // initialized, a piece of work it reports is open
	PhaseReady    = "ready"    // initialized, no work open
)

// PoolState is what the pool reports at each change.
type PoolState struct {
	Backends []BackendState
	Memory   string // "hard", "soft", or "" with no guard
	Reason   string // a Reason*, "" once a backend's process started
	Error    string // the refusal, said in full
}

// BackendState is one backend, from its process's start.
type BackendState struct {
	Worktree, Branch, Head, Server string
	PID                            int
	Started                        time.Time
	Phase                          string // a Phase*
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

// refused records why a start was refused.
func (p *Pool) refused(reason string, err error) {
	p.because(reason, strings.Join(strings.Fields(err.Error()), " "))
}

// because sets the state's refusal; show clears it.
func (p *Pool) because(reason, why string) {
	p.smu.Lock()
	defer p.smu.Unlock()
	p.reason, p.why = reason, why
}

// show puts b, its process just started, in the pool's state, the last refusal
// out of it: a start that fails after this says its own.
func (p *Pool) show(b *backend) {
	p.smu.Lock()
	p.shown = append(p.shown, b)
	p.reason, p.why = "", ""
	p.smu.Unlock()
	p.changed()
}

// forget takes b, stopped or ended, out of the pool's state, whether or not
// anything reads it.
func (p *Pool) forget(b *backend) {
	p.smu.Lock()
	defer p.smu.Unlock()
	p.shown = slices.DeleteFunc(p.shown, func(o *backend) bool { return o == b })
}

// state is the pool now: the live backends by worktree, one the pool is
// stopping left out.
func (p *Pool) state() PoolState {
	st := PoolState{Memory: p.memoryMode()}
	p.smu.Lock()
	defer p.smu.Unlock()
	st.Reason, st.Error = p.reason, p.why
	for _, b := range p.shown {
		st.Backends = append(st.Backends, BackendState{Worktree: b.tree, Branch: b.branch, Head: b.head, Server: b.server, PID: b.cmd.Process.Pid, Started: b.started, Phase: b.phase()})
	}
	slices.SortFunc(st.Backends, func(x, y BackendState) int { return strings.Compare(x.Worktree, y.Worktree) })
	return st
}

// tell reports the pool's state to OnChange, one report at a time and in
// the order the changes happened: the state is read under the same lock
// the report holds, never p.mu (the callback may write to the broker). A
// state already told is told again only with again (a refusal, each time).
// Close ends the reports: each passes here, and quiet is read last, after the
// wait for the report before it. Close waits for none, so one that read quiet
// just before may still come as Close returns (the relay's off is final).
func (p *Pool) tell(again bool) {
	if p.OnChange == nil {
		return
	}
	p.nmu.Lock()
	defer p.nmu.Unlock()
	st := p.state()
	if !again && p.told != nil && reflect.DeepEqual(*p.told, st) {
		return
	}
	if p.quiet.Load() {
		return
	}
	p.told = &st
	p.OnChange(st)
}

// changed has the state told soon, from another goroutine: a backend's
// reader and a start that holds p.mu wait for no report. Changes that come
// faster than the reports are told once, as they last are.
func (p *Pool) changed() {
	p.smu.Lock()
	defer p.smu.Unlock()
	p.dirty = true
	if !p.reporting {
		p.reporting = true
		go p.tellAll()
	}
}

// tellAll tells the changes until none is left.
func (p *Pool) tellAll() {
	for {
		p.smu.Lock()
		if !p.dirty {
			p.reporting = false
			p.smu.Unlock()
			return
		}
		p.dirty = false
		p.smu.Unlock()
		p.tell(false)
	}
}

// phase is where the server stands (Phase*).
func (b *backend) phase() string {
	b.pmu.Lock()
	defer b.pmu.Unlock()
	switch {
	case !b.up:
		return PhaseStarting
	case len(b.work) > 0:
		return PhaseIndexing
	}
	return PhaseReady
}

// stand makes one change to where the server stands. The pool's state is told
// again only when the phase moved with it (tell).
func (b *backend) stand(change func()) {
	b.pmu.Lock()
	change()
	b.pmu.Unlock()
	b.changed()
}

// progress takes a notification: the begin and the end of a piece of work.
func (b *backend) progress(m message) {
	token, kind, ok := progressOf(m)
	if !ok {
		return
	}
	switch kind {
	case "begin":
		b.stand(func() { b.work[token] = true })
	case "end":
		b.stand(func() { delete(b.work, token) })
	}
}
