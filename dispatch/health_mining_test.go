package dispatch

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// claude-bp §6: the health loop's mining wake: the window read, the merges
// counted since its start, one fenced call per check interval.

type miningWorld struct {
	b      *bus.Bus
	r      *redis.Client
	mu     sync.Mutex
	since  []time.Time
	merged int
	err    error
	log    bytes.Buffer
}

func newMiningWorld(t *testing.T, sentinel bool) *miningWorld {
	t.Helper()
	b, r := dialRun(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "mine-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}, Manager: "test"}); err != nil {
		t.Fatal(err)
	}
	if sentinel {
		if _, err := b.Status(ctx, "sentinel", "idle", "", bus.AgentIdent{}); err != nil {
			t.Fatal(err)
		}
	}
	return &miningWorld{b: b, r: r}
}

func (w *miningWorld) start(t *testing.T, ago time.Duration) int64 {
	t.Helper()
	now, err := w.b.ServerTime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := now.Add(-ago).UnixMilli()
	if err := w.r.Set(context.Background(), bus.MiningKey(w.b.Project()), strconv.FormatInt(s, 10), 0).Err(); err != nil {
		t.Fatal(err)
	}
	return s
}

func (w *miningWorld) run(t *testing.T, days, prs int) {
	t.Helper()
	cfg := HealthConfig{Tick: time.Millisecond, PassBudget: time.Second,
		MiningSettings: func() (int, int) { return days, prs },
		MiningMerged: func(_ context.Context, since time.Time) (int, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.since = append(w.since, since)
			return w.merged, w.err
		}}
	l := &loop{b: w.b, token: "mine-holder", cfg: Config{EscalateTo: "master", Log: &w.log, Health: cfg}}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if err := l.healthLoop(ctx); err != context.DeadlineExceeded {
		t.Fatalf("healthLoop = %v", err)
	}
}

func (w *miningWorld) directives(t *testing.T) []string {
	t.Helper()
	xs, err := w.r.XRange(context.Background(), bus.StreamKey(w.b.Project(), "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range xs {
		if x.Values["from"] == "dispatch" && x.Values["target"] == "sentinel" {
			out = append(out, x.Values["command"].(string))
		}
	}
	return out
}

func TestHealthLoopMiningFiresOnMergesSinceTheWindow(t *testing.T) {
	w := newMiningWorld(t, true)
	start := w.start(t, time.Hour)
	w.merged = 50
	w.run(t, 14, 50)
	if len(w.since) != 1 || w.since[0].UnixMilli() != start {
		t.Fatalf("merged read %v, want once since %d", w.since, start)
	}
	if ds := w.directives(t); len(ds) != 1 {
		t.Fatalf("directives = %q, want exactly 1", ds)
	}
}

func TestHealthLoopMiningStartsAWindowWithoutAForgeRead(t *testing.T) {
	w := newMiningWorld(t, true)
	w.merged = 500
	w.run(t, 14, 50)
	if len(w.since) != 0 {
		t.Fatalf("a window's start read the forge: %v", w.since)
	}
	if _, has, err := w.b.MiningStart(context.Background()); err != nil || !has {
		t.Fatalf("window not started: %v %v", has, err)
	}
	if ds := w.directives(t); len(ds) != 0 {
		t.Fatalf("directives = %q", ds)
	}
}

// A failed merge count is unknown, never 0 and never due: logged, and the
// days trigger still applies.
func TestHealthLoopMiningUnknownCountKeepsTheDaysTrigger(t *testing.T) {
	w := newMiningWorld(t, true)
	w.start(t, time.Hour)
	w.merged, w.err = 999, errors.New("gh: not found")
	w.run(t, 14, 50)
	if ds := w.directives(t); len(ds) != 0 {
		t.Fatalf("an unread count fired: %q", ds)
	}
	if !bytes.Contains(w.log.Bytes(), []byte("mining")) {
		t.Fatalf("the failed read is not logged: %q", w.log.String())
	}
	w2 := newMiningWorld(t, true)
	w2.start(t, 15*24*time.Hour)
	w2.err = errors.New("gh: not found")
	w2.run(t, 14, 50)
	if ds := w2.directives(t); len(ds) != 1 {
		t.Fatalf("days trigger with an unread count = %q, want 1", ds)
	}
}

func TestHealthLoopMiningOffWhenBothSettingsZero(t *testing.T) {
	w := newMiningWorld(t, true)
	w.run(t, 0, 0)
	if _, has, _ := w.b.MiningStart(context.Background()); has || len(w.since) != 0 {
		t.Fatalf("mining off still acted: window %v reads %v", has, w.since)
	}
}

// every_prs 0: the count is never read.
func TestHealthLoopMiningNoCountReadWhenPRsOff(t *testing.T) {
	w := newMiningWorld(t, true)
	w.start(t, time.Hour)
	w.run(t, 14, 0)
	if len(w.since) != 0 {
		t.Fatalf("every_prs 0 read the forge: %v", w.since)
	}
}

func TestHealthLoopMiningStopsOnLeaseLoss(t *testing.T) {
	w := newMiningWorld(t, true)
	w.start(t, 15*24*time.Hour)
	l := &loop{b: w.b, token: "stale-holder", cfg: Config{EscalateTo: "master", Log: &w.log, Health: HealthConfig{Tick: time.Millisecond, PassBudget: time.Second,
		MiningSettings: func() (int, int) { return 14, 50 }}}}
	if err := l.healthLoop(context.Background()); err != ErrLeaseLost {
		t.Fatalf("healthLoop = %v, want ErrLeaseLost", err)
	}
	if ds := w.directives(t); len(ds) != 0 {
		t.Fatalf("a stale holder sent %q", ds)
	}
}
