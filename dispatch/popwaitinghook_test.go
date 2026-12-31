package dispatch

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

// undelivered-role R2: a dispatcher that starts and finds an old request starts its
// role first. pop-waiting tells nobody on what it read before the loop's first pass ended.
func TestPopWaitingTellsAfterTheFirstPass(t *testing.T) {
	b := nativeDemo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if ok, err := b.AcquireDispatch(ctx, "me", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}, Manager: "test"}); err != nil {
		t.Fatal(err)
	}
	def, _ := health.ByID("pop-waiting")
	def.Interval = time.Millisecond
	runs, told := 0, 0
	l := &loop{b: b, token: "me"}
	l.cfg = Config{EscalateTo: "master", Log: io.Discard, Health: HealthConfig{Tick: time.Millisecond,
		Checks: []HealthCheck{{Definition: def, Run: func(context.Context) (health.Outcome, error) {
			if runs++; runs == 3 {
				l.passed.Store(true) // the pass ends while the check reads: too late for this one
			}
			return health.Outcome{Status: health.Warn, Detail: "x"}, nil
		}}},
		StallWake: func(context.Context, string, string) error { told = runs; cancel(); return nil }}}
	_ = l.healthLoop(ctx)
	if told != 4 {
		t.Errorf("told after check %d, want 4, the first that began after the pass", told)
	}
}

func nativeDemo(t *testing.T) *bus.Bus {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.db")
	if err := sqlitebroker.Create(path, "demo"); err != nil {
		t.Fatal(err)
	}
	k, err := sqlitebroker.Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { k.Close() })
	b, err := bus.OpenNative(k, "demo", "here")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A pass that a pause stopped has started no role: after a pause, as after the
// dispatcher's start, nobody is told until a whole pass has ended.
func TestPopWaitingTellsAfterAPause(t *testing.T) {
	b, ctx := nativeDemo(t), context.Background()
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}, Manager: "test"}); err != nil {
		t.Fatal(err)
	}
	def, _ := health.ByID("pop-waiting")
	def.Interval = time.Millisecond
	var runs, told atomic.Int32
	cfg := fastConfig()
	cfg.Health = HealthConfig{Tick: time.Millisecond, PassBudget: time.Second,
		Checks: []HealthCheck{{Definition: def, Run: func(context.Context) (health.Outcome, error) {
			runs.Add(1)
			return health.Outcome{Status: health.Warn, Detail: "x"}, nil
		}}},
		StallWake: func(context.Context, string, string) error { told.Add(1); return nil }}
	log := cfg.Log.(*syncBuf)
	pause := func() {
		t.Helper()
		if _, err := b.SetPause(ctx, "pat", "master", "lunch", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	// quiet: from a check that began once the loop saw the pause, nobody is told.
	quiet := func(when string, pauses int) {
		t.Helper()
		waitFor(t, 5*time.Second, when+": the loop is paused", func() bool { return strings.Count(log.String(), `"action":"paused"`) == pauses })
		time.Sleep(3 * cfg.Tick) // that pass ends
		r, n := runs.Load(), told.Load()
		waitFor(t, 5*time.Second, when+": five checks", func() bool { return runs.Load() >= r+5 })
		if got := told.Load(); got > n+1 { // one check may have been in hand
			t.Fatalf("%s: told %d times", when, got-n)
		}
	}
	loud := func(when string) {
		t.Helper()
		n := told.Load()
		waitFor(t, 5*time.Second, when+": told", func() bool { return told.Load() > n+1 })
	}
	pause()
	start(t, b, newFakeRT(alwaysReady), cfg)
	quiet("paused at the start", 1)
	if n := told.Load(); n != 0 {
		t.Fatalf("told %d times before any whole pass", n)
	}
	if _, err := b.Resume(ctx, "pat", ""); err != nil {
		t.Fatal(err)
	}
	loud("after the pause")
	pause()
	quiet("paused again", 2)
}
