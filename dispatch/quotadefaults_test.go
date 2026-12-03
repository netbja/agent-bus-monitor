package dispatch

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// quota-default-thresholds (the person's answer, 1796279391081-0): warn 80,
// drain 90, hold 95; the registry's defaults and the fallback of a broken
// order are the same three.
func TestQuotaDefaultsAreTheRegistrys(t *testing.T) {
	for name, want := range map[string]float64{"dispatch.quota_warn": defaultWarnPct, "dispatch.quota_drain": defaultDrainPct, "dispatch.quota_hold": defaultHoldPct} {
		k, ok := config.Lookup(name)
		if !ok || k.Default != want {
			t.Errorf("%s: registry %v, dispatch %v", name, k.Default, want)
		}
	}
	if defaultWarnPct != 80 || defaultDrainPct != 90 || defaultHoldPct != 95 {
		t.Fatalf("defaults %v/%v/%v, want 80/90/95", defaultWarnPct, defaultDrainPct, defaultHoldPct)
	}
	if d, set, ok := DefaultQuotaThresholds().Defaults(); !ok || set || d != (QuotaLevels{80, 90, 95}) {
		t.Fatalf("DefaultQuotaThresholds %v %v %v", d, set, ok)
	}
	if d, _, ok := (QuotaThresholds{Warn: 92, Drain: 90, Hold: 95, DrainSet: true}).Defaults(); ok || d != (QuotaLevels{80, 90, 95}) {
		t.Fatalf("a broken order's fallback %v", d)
	}
}

// An unset drain is the default drain (90), raised to the warning and lowered
// to the hold in force, so it never breaks the order on its own:
// with the defaults, a person who set only warn (95, above 90) keeps
// warn <= drain <= hold, never falling back; a warning under 90 drains at
// 90; a warning above the hold is still a broken order. A provider's own
// warning raises its own drain alike; a drain set in a file is the
// person's, raised to a provider's warning at least (as before).
func TestUnsetDrainIsTheDefaultRaisedToTheWarning(t *testing.T) {
	cases := []struct {
		name string
		th   QuotaThresholds
		p    string
		want QuotaLevels
		src  string
		from string
	}{
		{"the defaults", QuotaThresholds{Warn: 80, Hold: 95}, "x", QuotaLevels{80, 90, 95}, QuotaFromDefault, "Default"},
		{"warn 95 alone", QuotaThresholds{Warn: 95, Hold: 95}, "x", QuotaLevels{95, 95, 95}, QuotaFromDefault, "warn"},
		{"warn 70 alone", QuotaThresholds{Warn: 70, Hold: 95}, "x", QuotaLevels{70, 90, 95}, QuotaFromDefault, "Default"},
		{"warn over the hold", QuotaThresholds{Warn: 97, Hold: 95}, "x", QuotaLevels{80, 90, 95}, QuotaFromOrder, ""},
		{"a provider's warn over 90", QuotaThresholds{Warn: 80, Hold: 95, Providers: map[string]QuotaLevels{"x": {Warn: 93}}}, "x", QuotaLevels{93, 93, 95}, QuotaFromProvider, "warn"},
		{"a provider's warn under 90", QuotaThresholds{Warn: 80, Hold: 95, Providers: map[string]QuotaLevels{"x": {Warn: 60}}}, "x", QuotaLevels{60, 90, 95}, QuotaFromProvider, "Default"},
		{"hold 85 alone: the drain lowered to it", QuotaThresholds{Warn: 80, Hold: 85}, "x", QuotaLevels{80, 85, 85}, QuotaFromDefault, "hold"},
		{"a provider's warn 70 and hold 80", QuotaThresholds{Warn: 80, Hold: 95, Providers: map[string]QuotaLevels{"x": {Warn: 70, Hold: 80}}}, "x", QuotaLevels{70, 80, 80}, QuotaFromProvider, "hold"},
		{"warn equal to the hold", QuotaThresholds{Warn: 95, Hold: 95}, "y", QuotaLevels{95, 95, 95}, QuotaFromDefault, "warn"},
		{"a drain set, a provider's warn above it", QuotaThresholds{Warn: 80, Drain: 85, Hold: 95, DrainSet: true, Providers: map[string]QuotaLevels{"x": {Warn: 88}}}, "x", QuotaLevels{88, 88, 95}, QuotaFromProvider, "Default"},
	}
	for _, c := range cases {
		got, src := c.th.For(c.p)
		if got != c.want || src != c.src {
			t.Errorf("%s: For %v %q, want %v %q", c.name, got, src, c.want, c.src)
		}
		if c.from == "" {
			continue
		}
		if l, from, ok := c.th.Resolve(c.p); !ok || l != c.want || from[1] != c.from {
			t.Errorf("%s: Resolve %v %v %v, drain from %q", c.name, l, from, ok, c.from)
		}
	}
}

// A loop with no Thresholds reader uses its own fields: a drain given is the
// drain (set), an unset one UnsetDrain's (the filled-old mutant: a given
// drain was dropped for the computed one).
func TestStaticThresholds(t *testing.T) {
	for _, c := range []struct {
		q    QuotaConfig
		want QuotaLevels
	}{
		{QuotaConfig{WarnPct: 60, DrainPct: 70, HoldPct: 99}, QuotaLevels{60, 70, 99}},
		{QuotaConfig{WarnPct: 60, HoldPct: 99}, QuotaLevels{60, 90, 99}},
		{QuotaConfig{WarnPct: 95}, QuotaLevels{95, 95, 95}},
		{QuotaConfig{}, QuotaLevels{80, 90, 95}},
	} {
		got, src := staticThresholds(c.q.filled()).For("x")
		if got != c.want || src != QuotaFromDefault {
			t.Errorf("%+v: %v %q, want %v", c.q, got, src, c.want)
		}
	}
}
