package dispatchsvc

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
)

// undelivered-role R2, the reader and its acts, on the native broker (the
// acceptance tests have them on Redis): master runs, the pop roles docs
// (auto_pop any) and sentinel (off) do not.

type waitingWorld struct {
	t     *testing.T
	b     *bus.Bus
	s     *stallReader
	live  map[string]bool
	lost  error         // the holder's list cannot be read
	later time.Duration // how far the pass's clock is ahead
}

func newWaitingWorld(t *testing.T) *waitingWorld {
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
	if ok, err := b.AcquireDispatch(context.Background(), "me", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
	w := &waitingWorld{t: t, b: b, live: map[string]bool{"master": true}, later: 11 * time.Minute}
	w.s = newStallReader(b, func(string) string { return "" }, dispatch.ClearConfig{}, nil)
	w.s.redisNow = func(context.Context) (time.Time, error) { return time.Now().Add(w.later), nil }
	w.s.popLive = func(context.Context) (map[string]bool, error) { return w.live, w.lost }
	w.s.popTeam = func(context.Context) (popTeam, error) {
		return popTeam{roles: map[string]bool{"master": true, "coder": true, "docs": true, "sentinel": true},
			pops: map[string]popTeamRole{"docs": {any: true}, "sentinel": {}}}, nil
	}
	return w
}

func (w *waitingWorld) must(_ any, err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *waitingWorld) request(task, role string) {
	w.t.Helper()
	w.must(w.b.Request(context.Background(), task, "master", role, "", "do it", 0))
}

// pass is one health pass and its hook.
func (w *waitingWorld) pass() health.Outcome {
	w.t.Helper()
	out, err := w.s.popWaiting(context.Background())
	if err == nil {
		err = w.s.stallWake(context.Background(), "me", "pop-waiting")
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

// told is how many times master and the person were told of role.
func (w *waitingWorld) told(role string) (master, person int) {
	w.t.Helper()
	evs, _, err := w.b.Recent(context.Background(), []string{"cmd", "notify"}, 100)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, e := range evs {
		switch about := role + " is not running, "; {
		case e.Kind == "cmd" && e.From == "dispatch" && e.Target == "master" && strings.HasPrefix(e.Message, about) && !e.NoWake:
			master++
		case e.Kind == "notify" && e.For == bus.ForPerson && strings.HasPrefix(e.Message, about):
			person++
		}
	}
	return master, person
}

func (w *waitingWorld) want(when, role string, master, person int) {
	w.t.Helper()
	if m, p := w.told(role); m != master || p != person {
		w.t.Fatalf("%s: master told %d times and the person %d of %s, want %d and %d", when, m, p, role, master, person)
	}
}

func TestPopWaitingEpisode(t *testing.T) {
	w := newWaitingWorld(t)
	w.request("notes", "docs")
	if out := w.pass(); out.Status != health.Warn || !strings.Contains(out.Detail, "docs is not running: 1 request waits, the oldest for 11m: no reason recorded") {
		t.Errorf("the check: %+v", out)
	}
	w.pass()
	w.want("at 10 minutes", "docs", 1, 0)
	w.later = 31 * time.Minute
	w.pass()
	w.pass()
	w.want("at 30 minutes", "docs", 1, 1)

	// It ran, then stopped with the same request still waiting: told again.
	w.live["docs"] = true
	if out := w.pass(); out.Status != health.OK {
		t.Errorf("docs runs: %+v", out)
	}
	delete(w.live, "docs")
	w.pass()
	w.want("a second episode", "docs", 2, 2)
}

func TestPopWaitingCounts(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, role string
		do         func(w *waitingWorld)
		waits      string // "" nothing
	}{
		{"a dropped request, its entry unread", "docs", func(w *waitingWorld) {
			w.request("notes", "docs")
			w.must(nil, w.b.BoardDrop(ctx, "notes"))
		}, ""},
		{"an accepted request, its entry unread", "docs", func(w *waitingWorld) {
			w.request("notes", "docs")
			w.must(nil, w.b.AcceptRequest(ctx, "notes", "docs"))
		}, ""},
		{"an expired request", "docs", func(w *waitingWorld) {
			w.must(w.b.Request(ctx, "notes", "master", "docs", "", "do it", time.Millisecond))
			time.Sleep(5 * time.Millisecond)
		}, ""},
		{"a directive with no wake", "docs", func(w *waitingWorld) { w.must(w.b.CmdNoWake(ctx, "master", "docs", bus.CmdDirective, "", "x")) }, ""},
		{"an approve", "docs", func(w *waitingWorld) { w.must(w.b.Cmd(ctx, "master", "docs", bus.CmdVerdict, "", "approve: fine")) }, ""},
		{"a challenge", "docs", func(w *waitingWorld) { w.must(w.b.Cmd(ctx, "master", "docs", bus.CmdChallenge, "", "x")) }, ""},
		{"a directive of the last episode", "docs", func(w *waitingWorld) {
			id, err := w.b.Cmd(ctx, "master", "docs", bus.CmdDirective, "", "x")
			w.must(id, err)
			w.must(nil, w.b.AutoPopEnded(ctx, "me", "docs", id))
		}, ""},
		{"a request and a directive", "docs", func(w *waitingWorld) {
			w.request("notes", "docs")
			w.must(w.b.Cmd(ctx, "master", "docs", bus.CmdDirective, "", "x"))
		}, "2 entries wait"},
		{"a directive to a boot role", "coder", func(w *waitingWorld) { w.must(w.b.Cmd(ctx, "master", "coder", bus.CmdDirective, "", "x")) }, ""},
		{"a request to a boot role", "coder", func(w *waitingWorld) { w.request("code", "coder") }, "1 request waits"},
		{"a reject, auto_pop off", "sentinel", func(w *waitingWorld) { w.must(w.b.Cmd(ctx, "master", "sentinel", bus.CmdVerdict, "", "reject: no")) }, "1 verdict waits"},
		{"a person's name", "pat", func(w *waitingWorld) {
			w.must(w.b.HumanCmd(ctx, "pat", "master", "x"))
			w.request("ask-pat", "pat")
		}, ""},
		// The cmd stream is capped: a person who has not written for a day is not in it.
		{"the recorded person's name, no message of theirs left", "pat", func(w *waitingWorld) {
			w.s.getenv = func(k string) string { return map[string]string{"AGENT_BUS_HUMAN": "pat"}[k] }
			w.request("ask-pat", "pat")
		}, ""},
		{"a name that nobody has", "pat", func(w *waitingWorld) { w.request("ask-pat", "pat") }, "1 request waits"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWaitingWorld(t)
			c.do(w)
			out := w.pass()
			if c.waits == "" {
				if out.Status != health.OK {
					t.Errorf("the check: %+v, want ok", out)
				}
				w.want("nothing waits", c.role, 0, 0)
				return
			}
			if !strings.Contains(out.Detail, c.role+" is not running: "+c.waits) {
				t.Errorf("the check: %+v, want %q", out, c.waits)
			}
			w.want("it waits", c.role, 1, 0)
		})
	}
}

func TestPopWaitingMaster(t *testing.T) {
	ctx := context.Background()
	w := newWaitingWorld(t)
	w.request("notes", "docs")
	w.live["master"] = false
	w.pass()
	w.want("master does not run", "docs", 0, 1)
	w.live["master"] = true
	w.pass()
	w.want("master is back", "docs", 1, 1)

	// While master is being swapped, neither is told: the next pass does it.
	w = newWaitingWorld(t)
	w.request("notes", "docs")
	w.later, w.live["master"] = 31*time.Minute, false
	w.must(nil, w.b.BeginSwap(ctx, "master", bus.SwapIntent{By: "x", Kind: "swap", Nonce: "n"}))
	w.pass()
	w.want("master is being swapped", "docs", 0, 0)
}

// While the project is paused nobody is told; after it, what still waits is.
func TestPopWaitingPaused(t *testing.T) {
	ctx := context.Background()
	w := newWaitingWorld(t)
	w.request("notes", "docs")
	w.later = 31 * time.Minute
	w.must(w.b.SetPause(ctx, "pat", "master", "lunch", time.Now().Add(3*time.Hour)))
	if out := w.pass(); out.Status != health.OK || out.Detail != "project paused" {
		t.Errorf("the check: %+v", out)
	}
	w.want("paused", "docs", 0, 0)
	w.must(w.b.Resume(ctx, "pat", "back"))
	w.pass()
	w.want("the pause ended", "docs", 1, 1)
}

// Nobody is told on a holder's list that cannot be read, and no episode ends on it.
func TestPopWaitingUnread(t *testing.T) {
	w := newWaitingWorld(t)
	w.request("notes", "docs")
	w.pass()
	w.lost = errors.New("silent")
	if out := w.pass(); out.Status != health.Unknown {
		t.Errorf("the check: %+v, want unknown", out)
	}
	w.lost = nil
	w.pass()
	w.want("the list is back", "docs", 1, 0)
}

// service-build (undelivered-role R3) wakes master once per build, and not in a pause.
func TestServiceBuildPaused(t *testing.T) {
	ctx := context.Background()
	w := newWaitingWorld(t)
	w.s.oldServices = func(_ context.Context, _ *bus.Bus, now time.Time) (health.ServiceBuildInput, error) {
		return health.ServiceBuildInput{Project: "demo", Installed: "v2", InstalledAt: now.Add(-2 * time.Hour), Now: now,
			Old: []health.OldService{{Kind: "dispatch", Build: "v1"}}}, nil
	}
	pass := func() (told int) {
		t.Helper()
		if out, err := w.s.serviceBuild(ctx); err != nil || out.Status != health.Warn {
			t.Fatalf("the check: %+v %v", out, err)
		}
		w.must(nil, w.s.stallWake(ctx, "me", "service-build"))
		evs, _, err := w.b.Recent(ctx, []string{"cmd"}, 100)
		w.must(nil, err)
		for _, e := range evs {
			if e.Target == "master" && strings.HasPrefix(e.Message, "dispatch runs v1") {
				told++
			}
		}
		return told
	}
	w.must(w.b.SetPause(ctx, "pat", "master", "lunch", time.Now().Add(time.Hour)))
	if n := pass(); n != 0 {
		t.Errorf("told %d times in a pause", n)
	}
	w.must(w.b.Resume(ctx, "pat", ""))
	pass()
	if n := pass(); n != 1 {
		t.Errorf("told %d times after it, want once", n)
	}
}
