package dispatch

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

// undelivered-role R2: a dispatcher that starts and finds an old request starts its
// role first. pop-waiting tells nobody on what it read before the loop's first pass ended.
func TestPopWaitingTellsAfterTheFirstPass(t *testing.T) {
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
