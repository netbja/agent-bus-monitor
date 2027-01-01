package dispatch

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
)

// undelivered-role R1 (docs/superpowers/specs/2026-12-30-undelivered-role-design.md §2): a start that
// the broker refuses is recorded, tried again after Retry, and stops no pass. The
// acceptance test has the same on Redis, with its real users.

// refusing is the native broker, which refuses every change that writes one of keys.
type refusing struct {
	broker.Broker
	keys  []broker.Key
	tries atomic.Int32 // the changes refused
}

func (f *refusing) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	for _, w := range c.Writes {
		if slices.Contains(f.keys, w.Key) {
			f.tries.Add(1)
			return broker.Applied{}, errors.New("no right on " + string(w.Key))
		}
	}
	return f.Broker.Apply(ctx, c)
}

func refusedStart(t *testing.T, retry time.Duration, refused ...broker.Key) (*bus.Bus, *refusing, *syncBuf, *fakePops, *fakeRT) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.db")
	if err := sqlitebroker.Create(path, "demo"); err != nil {
		t.Fatal(err)
	}
	s, err := sqlitebroker.Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	k := &refusing{Broker: s}
	b, err := bus.OpenNative(k, "demo", "here")
	if err != nil {
		t.Fatal(err)
	}
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	register(t, b, "docs", "w1:docs")
	k.keys = refused
	f := newFakePops(t, b)
	f.live["docs"] = "w1:docs"
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.Retry = retry
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, cfg)
	return b, k, cfg.Log.(*syncBuf), f, rt
}

// wokenAt waits until docs's terminal is typed in.
func wokenAt(t *testing.T, rt *fakeRT, log *syncBuf) {
	t.Helper()
	waitFor(t, 5*time.Second, "docs is woken\n"+log.String(), func() bool {
		return slices.ContainsFunc(rt.Prompts(), func(p promptRec) bool { return p.Pane == "w1:docs" })
	})
}

func TestAutoPopRefusedByTheBroker(t *testing.T) {
	b, k, log, f, rt := refusedStart(t, time.Hour, "swaps")
	ctx := context.Background()
	waitFor(t, 5*time.Second, "the refusal is recorded", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined
	})
	if st, _ := b.AutoPop(ctx, "architect"); st.Record.Reason != "the start was refused: no right on swaps" || st.Record.Waiting != 1 || st.Record.Trigger == "" || len(st.Starts) != 0 {
		t.Errorf("record %+v", st)
	}
	send(t, b, "docs", "notes")
	wokenAt(t, rt, log)
	if n := k.tries.Load(); n != 1 {
		t.Errorf("%d tries before Retry, want 1", n)
	}
	if strings.Contains(log.String(), `"op":"reconcile"`) {
		t.Errorf("the refusal failed a pass:\n%s", log)
	}
	if runs := f.Runs(); len(runs) != 0 {
		t.Errorf("started %q", runs)
	}
}

// Its record refused too: the pass's error names both, once per Retry.
func TestAutoPopRefusedWithItsRecord(t *testing.T) {
	b, _, log, _, rt := refusedStart(t, time.Hour, "swaps", "autopop")
	const want = "the start of architect was refused: no right on swaps; its record was refused too: no right on autopop"
	waitFor(t, 5*time.Second, "both errors are logged", func() bool { return strings.Contains(log.String(), want) })
	send(t, b, "docs", "notes")
	wokenAt(t, rt, log)
	if n := strings.Count(log.String(), `"op":"reconcile",`); n != 1 {
		t.Errorf("%d passes failed before Retry, want 1:\n%s", n, log)
	}
}
