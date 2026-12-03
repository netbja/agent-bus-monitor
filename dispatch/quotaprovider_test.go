package dispatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// quota-per-provider (the person, 2026-11-25): a default for every provider
// and an optional value per provider. A provider's own value wins over the
// default; one left at 0 is the default's. A drain no file sets follows the
// default drain (90) raised to the warning in force, the provider's included
// (quota-default-thresholds); a drain set by the files stays, raised to
// a provider's warning above it. A provider whose resolved order is broken
// (warn <= drain <= hold) runs on the defaults in force, never half of each.
func TestQuotaThresholdsFor(t *testing.T) {
	base := QuotaThresholds{Warn: 85, Drain: 85, Hold: 95, MaxAge: time.Minute}
	set := base
	set.Drain, set.DrainSet = 88, true
	cases := []struct {
		name string
		th   QuotaThresholds
		p    QuotaLevels
		want QuotaLevels
		from string
	}{
		{"no provider value", base, QuotaLevels{}, QuotaLevels{85, 90, 95}, ""},
		{"hold only", base, QuotaLevels{Hold: 90}, QuotaLevels{85, 90, 90}, "provider"},
		{"warn under 90: the unset drain is 90", base, QuotaLevels{Warn: 70}, QuotaLevels{70, 90, 95}, "provider"},
		{"warn over 90: the unset drain follows it", base, QuotaLevels{Warn: 93}, QuotaLevels{93, 93, 95}, "provider"},
		{"all three", base, QuotaLevels{60, 70, 80}, QuotaLevels{60, 70, 80}, "provider"},
		{"a set drain stays", set, QuotaLevels{Warn: 70}, QuotaLevels{70, 88, 95}, "provider"},
		{"a set drain raised to the warn", set, QuotaLevels{Warn: 90}, QuotaLevels{90, 90, 95}, "provider"},
		{"hold under the warn: the defaults", base, QuotaLevels{Hold: 80}, QuotaLevels{85, 90, 95}, "order"},
		{"drain over the hold: the defaults", base, QuotaLevels{Drain: 97}, QuotaLevels{85, 90, 95}, "order"},
		{"the defaults' own order broken", QuotaThresholds{Warn: 90, Drain: 80, Hold: 95, DrainSet: true}, QuotaLevels{}, QuotaLevels{80, 90, 95}, "order"},
		// reviewer-codex: broken defaults are replaced by the registry's, and a
		// provider's own values still apply over those, as the dispatcher does.
		{"broken defaults, a provider's own set", QuotaThresholds{Warn: 90, Drain: 80, Hold: 95, DrainSet: true}, QuotaLevels{60, 70, 80}, QuotaLevels{60, 70, 80}, "provider"},
		{"broken defaults, a provider's warn: the registry's drain", QuotaThresholds{Warn: 90, Drain: 80, Hold: 95, DrainSet: true}, QuotaLevels{Warn: 60}, QuotaLevels{60, 90, 95}, "provider"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			th := c.th
			th.Providers = map[string]QuotaLevels{"openai": c.p}
			got, from := th.For("openai")
			if got != c.want || from != c.from {
				t.Fatalf("For = %+v %q, want %+v %q", got, from, c.want, c.from)
			}
			if c.th.Warn == 85 && c.th.Drain == 85 && !c.th.DrainSet { // another provider keeps the defaults, whatever openai's value
				if other, from := th.For("xai"); other != (QuotaLevels{85, 90, 95}) || from != "" {
					t.Fatalf("another provider: %+v %q", other, from)
				}
			}
		})
	}
}

// One provider held at its own threshold leaves the others running: openai's
// warning 70 and hold 80 hold coder at 85; moonshot at 85 is under the default 95 and
// kimi is woken; moonshot's own warning at 90 sends no warning at 86, which
// the default 85 would.
func TestRunQuotaPerProviderThresholds(t *testing.T) {
	b, _ := dialRun(t)
	cleanupQuota(t, b)
	registerAs(t, b, "master", "p-master", "anthropic")
	registerAs(t, b, "coder", "p-coder", "openai")
	registerAs(t, b, "kimi", "p-kimi", "moonshot")
	f := &fakeQuota{}
	f.set(reading("anthropic", 10), reading("openai", 85), reading("moonshot", 86))
	th := &fakeThresholds{}
	th.set(QuotaThresholds{Warn: 85, Drain: 85, Hold: 95, MaxAge: 30 * time.Minute,
		Providers: map[string]QuotaLevels{"openai": {Warn: 70, Hold: 80}, "moonshot": {Warn: 90}}}, nil)
	cfg := quotaConfig(f)
	cfg.Quota.Thresholds = th.read
	send(t, b, "coder", "build it")
	send(t, b, "kimi", "check it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "kimi woken", func() bool {
		for _, p := range rt.Prompts() {
			if p.Pane == "p-kimi" {
				return true
			}
		}
		return false
	})
	waitFor(t, 3*time.Second, "openai held at its own 80", func() bool {
		marks, _ := b.QuotaMarks(context.Background())
		return marks["hold:openai"] != ""
	})
	time.Sleep(200 * time.Millisecond)
	for _, p := range rt.Prompts() {
		if p.Pane == "p-coder" {
			t.Fatal("coder prompted while openai is held")
		}
	}
	marks, _ := b.QuotaMarks(context.Background())
	if marks["hold:moonshot"] != "" || marks["hold:anthropic"] != "" {
		t.Fatalf("another provider held: %v", marks)
	}
	if n := countTo(t, b, "master", "Quota moonshot"); n != 0 {
		t.Fatalf("%d moonshot warnings at 86%% under its own 90%%", n)
	}
	if n := countTo(t, b, "master", "Quota openai 85%"); n != 1 {
		t.Fatalf("%d openai warnings at 85%%, want 1", n)
	}
}

// A provider's broken order is logged once, naming it, and that provider
// runs on the defaults: openai's hold at 80 under the warning 85 holds
// nothing at 85.
func TestRunQuotaProviderBrokenOrder(t *testing.T) {
	b, _ := dialRun(t)
	cleanupQuota(t, b)
	registerAs(t, b, "master", "p-master", "anthropic")
	registerAs(t, b, "coder", "p-coder", "openai")
	f := &fakeQuota{}
	f.set(reading("anthropic", 10), reading("openai", 88))
	th := &fakeThresholds{}
	th.set(QuotaThresholds{Warn: 85, Drain: 85, Hold: 95, MaxAge: 30 * time.Minute,
		Providers: map[string]QuotaLevels{"openai": {Warn: 90, Hold: 80}}}, nil)
	cfg := quotaConfig(f)
	cfg.Quota.Thresholds = th.read
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "openai warned at the default 85", func() bool {
		return countTo(t, b, "master", "Quota openai 88%") == 1
	})
	time.Sleep(200 * time.Millisecond)
	if marks, _ := b.QuotaMarks(context.Background()); marks["hold:openai"] != "" {
		t.Fatal("openai held by a broken order's 80")
	}
	log := cfg.Log.(*syncBuf).String()
	if n := strings.Count(log, `"action":"quota-order"`); n != 1 || !strings.Contains(log, `"provider":"openai"`) {
		t.Fatalf("the provider's broken order logged %d times:\n%s", n, log)
	}
}

// master's provider drains the run at its own drain and runs it again under
// it: anthropic's 90/95/98 does not drain at 92, over its warning, where the
// default drain 85 would; drains at 96, and runs again at 92.
func TestRunQuotaProviderDrain(t *testing.T) {
	f := &fakeThresholds{}
	f.set(QuotaThresholds{Warn: 85, Drain: 85, Hold: 95, MaxAge: 30 * time.Minute,
		Providers: map[string]QuotaLevels{"anthropic": {Warn: 90, Drain: 95, Hold: 98}}}, nil)
	b, q, cfg := drainWorld(t, f)
	q.set(reading("anthropic", 92))
	start(t, b, newFakeRT(alwaysReady), cfg)
	// master's warning is sent after the drain is judged, in the same pass
	waitFor(t, 3*time.Second, "master warned at 92", func() bool { return countTo(t, b, "master", "Quota anthropic 92%") == 1 })
	if s, n := runState(b), countTo(t, b, "master", "Run draining"); s != bus.RunRunning || n != 0 {
		t.Fatalf("the run is %q (drain told %d times) at 92%% under anthropic's own drain 95", s, n)
	}
	q.set(reading("anthropic", 96))
	waitFor(t, 3*time.Second, "the run draining at anthropic's own 95", func() bool { return runState(b) == bus.RunDraining })
	q.set(reading("anthropic", 92)) // under its drain, over the default's
	waitFor(t, 3*time.Second, "the run running again under anthropic's drain", func() bool { return runState(b) == bus.RunRunning })
}

// A provider's hold above the default releases under its own value: openai
// held at 99 under its hold 98 is released at 96, which the default 95 would
// keep held.
func TestRunQuotaProviderHoldReleases(t *testing.T) {
	b, _ := dialRun(t)
	cleanupQuota(t, b)
	registerAs(t, b, "master", "p-master", "anthropic")
	registerAs(t, b, "coder", "p-coder", "openai")
	f := &fakeQuota{}
	f.set(reading("anthropic", 10), reading("openai", 99))
	th := &fakeThresholds{}
	th.set(QuotaThresholds{Warn: 85, Drain: 85, Hold: 95, MaxAge: 30 * time.Minute,
		Providers: map[string]QuotaLevels{"openai": {Hold: 98}}}, nil)
	cfg := quotaConfig(f)
	cfg.Quota.Thresholds = th.read
	start(t, b, newFakeRT(alwaysReady), cfg)
	held := func() bool { m, _ := b.QuotaMarks(context.Background()); return m["hold:openai"] != "" }
	waitFor(t, 3*time.Second, "openai held at 99", held)
	r := reading("openai", 96)
	r.Windows[0].ResetsAt = f.read(context.Background())[1].Windows[0].ResetsAt // the same window, lower
	f.set(reading("anthropic", 10), r)
	waitFor(t, 3*time.Second, "openai released at 96 under its own 98", func() bool { return !held() })
}

// reviewer-codex: the dispatcher enforces what agentbus quota shows. With
// the defaults' order broken (90/80/95), openai's own 60/70/80 still holds
// it at 85, and For on the thresholds as read agrees.
func TestRunQuotaProviderOverBrokenDefaults(t *testing.T) {
	b, _ := dialRun(t)
	cleanupQuota(t, b)
	registerAs(t, b, "master", "p-master", "anthropic")
	registerAs(t, b, "coder", "p-coder", "openai")
	f := &fakeQuota{}
	f.set(reading("anthropic", 10), reading("openai", 85))
	raw := QuotaThresholds{Warn: 90, Drain: 80, Hold: 95, DrainSet: true, MaxAge: 30 * time.Minute,
		Providers: map[string]QuotaLevels{"openai": {Warn: 60, Drain: 70, Hold: 80}}}
	if lv, from := raw.For("openai"); lv != (QuotaLevels{60, 70, 80}) || from != QuotaFromProvider {
		t.Fatalf("For on the thresholds as read: %+v %q", lv, from)
	}
	th := &fakeThresholds{}
	th.set(raw, nil)
	cfg := quotaConfig(f)
	cfg.Quota.Thresholds = th.read
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "openai held at its own 80", func() bool {
		m, _ := b.QuotaMarks(context.Background())
		return m["hold:openai"] != ""
	})
}

// quota-settings §9.7: Resolve is For's levels before the order check, with
// each level's origin, so busmon names what breaks; For is Resolve, then
// the defaults when its order breaks. Defaults is defaults(), exported.
func TestQuotaThresholdsResolve(t *testing.T) {
	th := QuotaThresholds{Warn: 85, Drain: 90, Hold: 95, DrainSet: true, Providers: map[string]QuotaLevels{"openai": {Warn: 92, Drain: 91}}}
	l, from, ok := th.Resolve("openai")
	if ok || l != (QuotaLevels{92, 91, 95}) || from != [3]string{"own", "own", "Default"} {
		t.Fatalf("openai %v %v %v", l, from, ok)
	}
	if got, src := th.For("openai"); src != QuotaFromOrder || got != (QuotaLevels{85, 90, 95}) { // the defaults in force
		t.Fatalf("For %v %s", got, src)
	}
	th.DrainSet, th.Providers["openai"] = false, QuotaLevels{Warn: 92}
	if l, from, _ := th.Resolve("openai"); l.Drain != 92 || from[1] != "warn" {
		t.Fatalf("an unset drain raised to the warning: %v %v", l, from)
	}
	if l, from, ok := th.Resolve("xai"); !ok || l.Drain != 90 || from != [3]string{"Default", "Default", "Default"} {
		t.Fatalf("xai %v %v", l, from)
	}
	// warn 92 set alone: the unset drain follows it, the order holds (master's case).
	if d, set, ok := (QuotaThresholds{Warn: 92, Drain: 90, Hold: 95}).Defaults(); !ok || set || d != (QuotaLevels{92, 92, 95}) {
		t.Fatalf("warn alone %v %v %v", d, set, ok)
	}
	if d, _, ok := (QuotaThresholds{Warn: 97, Hold: 95}).Defaults(); ok || d != (QuotaLevels{80, 90, 95}) {
		t.Fatalf("a warning over the hold: broken, the registry's %v %v", d, ok)
	}
}
