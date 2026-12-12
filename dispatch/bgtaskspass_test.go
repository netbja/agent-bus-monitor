package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// holder-drain-auto §3.1 B: the dispatcher's pass deletes, fenced, the key
// of an ended process (its pid gone, or now another start) and every key
// that does not parse (the old per-agent key included), and logs each; it
// keeps a live process's key, a key whose process it cannot read, and a
// relayed agent's key (its TTL: its pid is another host's). Without the
// lease it deletes nothing; it runs once a minute.
func TestBgTasksPass(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	p := b.Project()
	live, gone, recycled := bus.BgTasksKey(p, "coder", bus.ProcID{PID: 100, Start: 7}), bus.BgTasksKey(p, "doc", bus.ProcID{PID: 101, Start: 7}), bus.BgTasksKey(p, "master", bus.ProcID{PID: 102, Start: 7})
	unread, relayed, legacy := bus.BgTasksKey(p, "sentinel", bus.ProcID{PID: 103, Start: 7}), bus.BgTasksKey(p, "reviewer", bus.ProcID{PID: 101, Start: 7}), p+":bgtasks:coder"
	all := []string{live, gone, recycled, unread, relayed, legacy}
	for _, k := range all {
		ttl := time.Duration(0)
		if k == relayed || k == legacy {
			ttl = time.Hour
		}
		if err := r.Set(ctx, k, `{"pid":1}`, ttl).Err(); err != nil {
			t.Fatal(err)
		}
	}
	procs := map[int]struct {
		start uint64
		err   error
	}{100: {7, nil}, 101: {0, ErrNoProcess}, 102: {8, nil}, 103: {0, errors.New("permission denied")}}
	log := &syncBuf{}
	l := &loop{b: b, token: "mine", cfg: Config{Log: log, BgProcStart: func(pid int) (uint64, error) {
		r, ok := procs[pid]
		if !ok {
			return 0, errors.New("unexpected pid")
		}
		return r.start, r.err
	}}}
	exists := func(k string) bool { n, _ := r.Exists(ctx, k).Result(); return n == 1 }
	if err := l.bgTasksPass(ctx); !errors.Is(err, bus.ErrNotHolder) {
		t.Fatalf("without the lease: %v", err)
	}
	for _, k := range all {
		if !exists(k) {
			t.Fatalf("%s deleted without the lease", k)
		}
	}
	if ok, err := b.AcquireDispatch(ctx, "mine", 15*time.Second); !ok || err != nil {
		t.Fatalf("acquire: %v %v", ok, err)
	}
	if err := l.bgTasksPass(ctx); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]bool{live: true, gone: false, recycled: false, unread: true, relayed: true, legacy: false} {
		if exists(k) != want {
			t.Errorf("%s: exists %v, want %v", k, !want, want)
		}
	}
	for _, k := range []string{gone, recycled, legacy} {
		if !strings.Contains(log.String(), k) {
			t.Errorf("deletion of %s not logged: %s", k, log)
		}
	}
	// Once a minute: a key of an ended process written now waits for the next.
	later := bus.BgTasksKey(p, "doc", bus.ProcID{PID: 101, Start: 9})
	r.Set(ctx, later, `{"pid":101}`, 0)
	if err := l.bgTasksPass(ctx); err != nil || !exists(later) {
		t.Fatalf("the pass ran again within the minute: %v", err)
	}
	l.bgTasksAt = time.Now().Add(-time.Minute)
	if err := l.bgTasksPass(ctx); err != nil || exists(later) {
		t.Fatalf("the next minute's pass: %v %v", err, exists(later))
	}
}

// The pass is part of every reconcile, a paused project's included: an ended
// process's record wakes nobody, so the pause does not hold its deletion.
func TestReconcileRunsTheBgTasksPass(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "mine", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	if _, err := b.SetPause(ctx, "pilot", "master", "lunch", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	gone := bus.BgTasksKey(b.Project(), "doc", bus.ProcID{PID: 101, Start: 7})
	r.Set(ctx, gone, `{"pid":101}`, 0)
	l := &loop{b: b, rt: newFakeRT(alwaysReady), token: "mine", last: map[string]string{}, cfg: Config{Log: &syncBuf{}, Horizon: bus.DefaultHorizon,
		BgProcStart: func(int) (uint64, error) { return 0, ErrNoProcess }}}
	if err := l.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Exists(ctx, gone).Result(); n != 0 {
		t.Fatal("reconcile left an ended process's record")
	}
}
