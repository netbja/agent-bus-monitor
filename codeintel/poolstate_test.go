package codeintel

import (
	"context"
	"strings"
	"sync"
	"testing"
)

// stateLog collects every PoolState the pool reports.
type stateLog struct {
	mu  sync.Mutex
	all []PoolState
}

func (l *stateLog) add(s PoolState) { l.mu.Lock(); defer l.mu.Unlock(); l.all = append(l.all, s) }

func (l *stateLog) last(t *testing.T) PoolState {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.all) == 0 {
		t.Fatal("no state reported")
	}
	return l.all[len(l.all)-1]
}

func (l *stateLog) n() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.all) }

// code-intel §8, step 4: the pool reports each backend it starts and stops,
// with its worktree, branch, head, server, pid and start; why a start was
// refused (cap, soft, start), cleared by the next start; and its memory
// bound. A call to a running backend reports nothing.
func TestPoolState(t *testing.T) {
	rss := &rssTable{}
	p, _, _ := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 10 * gib, Budget: 2 * gib, TreeRSS: rss.read})
	log := &stateLog{}
	p.OnChange = log.add
	ctx := context.Background()
	a, b := goTree(t), goTree(t)
	if m := p.MemoryMode(); m != "soft" {
		t.Errorf("memory mode %q", m)
	}
	pid := answered(t, p.Call(ctx, a, "symbols", refsArgs)).PID
	st := log.last(t)
	if len(st.Backends) != 1 || st.Memory != "soft" || st.Reason != "" || st.Error != "" {
		t.Fatalf("after a start: %+v", st)
	}
	be := st.Backends[0]
	if be.Worktree != a.Path || be.Branch != "dev" || be.Head != a.Head || be.Server == "" || be.PID <= 0 || be.Started.IsZero() {
		t.Errorf("backend %+v (answer pid %d)", be, pid)
	}
	n := log.n()
	answered(t, p.Call(ctx, a, "symbols", refsArgs))
	if log.n() != n {
		t.Error("a call to a running backend reported a change")
	}
	rss.set(9*gib, 0)
	refused(t, p.Call(ctx, b, "symbols", refsArgs), "memory cap reached")
	if st := log.last(t); st.Reason != "cap" || !strings.Contains(st.Error, "memory cap reached") || len(st.Backends) != 1 {
		t.Fatalf("after a cap refusal: %+v", st)
	}
	n = log.n()
	refused(t, p.Call(ctx, b, "symbols", refsArgs), "memory cap reached")
	if log.n() != n+1 {
		t.Errorf("the same refusal again: %d reports, want one", log.n()-n)
	}
	p.Memory.SoftOK = false
	refused(t, p.Call(ctx, b, "symbols", refsArgs), "no hard memory bound")
	if st := log.last(t); st.Reason != "soft" {
		t.Fatalf("after a soft refusal: %+v", st)
	}
	p.Memory.SoftOK = true
	rss.set(gib, 0)
	answered(t, p.Call(ctx, b, "symbols", refsArgs))
	if st := log.last(t); st.Reason != "" || st.Error != "" || len(st.Backends) != 2 {
		t.Fatalf("a start clears the refusal: %+v", st)
	}
	p.Sweep(&Trees{List: []Worktree{b}})
	if st := log.last(t); len(st.Backends) != 1 || st.Backends[0].Worktree != b.Path {
		t.Fatalf("after a sweep: %+v", st)
	}
	n = log.n()
	p.Sweep(&Trees{List: []Worktree{b}})
	if log.n() != n {
		t.Error("a sweep that stopped nothing reported a change")
	}
	rss.set(gib, 3*gib)
	p.WatchMemory()
	if st := log.last(t); len(st.Backends) != 0 || st.Reason != "cap" || !strings.Contains(st.Error, "killed above its memory budget") {
		t.Fatalf("after the soft watch's kill: %+v", st)
	}
}

// A backend that does not start says start; the hard mode says hard.
func TestPoolStateStartFailed(t *testing.T) {
	p, _, _ := guarded(t, &Memory{Root: hardRoot(t), Cap: 100 * gib, Budget: gib, TreeRSS: (&rssTable{}).read})
	log := &stateLog{}
	p.OnChange = log.add
	if m := p.MemoryMode(); m != "hard" {
		t.Errorf("memory mode %q", m)
	}
	p.Servers[0].Argv = nil // no backend command
	res := p.Call(context.Background(), goTree(t), "symbols", refsArgs)
	if !res.IsError {
		t.Fatalf("%+v", res)
	}
	if st := log.last(t); st.Reason != "start" || !strings.Contains(st.Error, "did not start") || st.Memory != "hard" {
		t.Fatalf("%+v", st)
	}
	if (&Pool{}).MemoryMode() != "" {
		t.Error("no guard: a memory mode")
	}
}
