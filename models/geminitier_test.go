package models

import (
	"testing"
	"time"
)

// model-follow §3 (Q2, the person: levels apart): gemini's -low is fast,
// -medium workhorse, -high, -xhigh and any other level frontier; the flash
// rows keep today's tiers (the size rules run first), and a row whose own
// note names a tier keeps that one.
func TestGeminiTiers(t *testing.T) {
	tiers := DefaultTiers()
	for id, want := range map[string]string{
		"gemini-4-hydrogen-low":     Fast,
		"gemini-4-hydrogen-medium":  Workhorse,
		"gemini-4-hydrogen-high":    Frontier,
		"gemini-4-hydrogen-xhigh":   Frontier,
		"gemini-4.1-hydrogen-high":  Frontier,
		"gemini-5-helium-ultra":     Frontier,
		"gemini-3.8-flash-high":     Workhorse,
		"gemini-3.8-flash-medium":   Workhorse,
		"gemini-3.8-flash-low":      Fast,
		"gemini-4-hydrogen-high-xy": "", // a level is one word after the codename
	} {
		if got := tiers.Tier(Row{ID: id}); got != want {
			t.Errorf("%s: tier %q, want %q", id, got, want)
		}
	}
	if got := tiers.Tier(Row{ID: "gemini-4-hydrogen-low", Note: "most capable"}); got != Frontier {
		t.Errorf("a note naming a tier: %q", got)
	}
}

// With flash and hydrogen rows in one source (flash first, no default), a
// google frontier tier resolves to a hydrogen row, never a flash one; a
// follow profile's variant is never the tier's business: -high stays -high.
func TestGeminiFrontierNeverFlash(t *testing.T) {
	now := time.UnixMilli(1797000000000)
	tiers := DefaultTiers()
	var rows []Row
	for _, id := range []string{"gemini-3.8-flash-high", "gemini-3.8-flash-medium", "gemini-3.8-flash-low", "gemini-4-hydrogen-low", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-high", "gemini-4-hydrogen-xhigh"} {
		r := Row{ID: id}
		r.Tier = tiers.Tier(r)
		rows = append(rows, r)
	}
	tbl := followTable(now, "google", rows...)
	for tier, want := range map[string]string{Frontier: "gemini-4-hydrogen-high", Workhorse: "gemini-3.8-flash-high", Fast: "gemini-3.8-flash-low"} {
		if r, ok := tbl.Resolve("google", tier, now); !ok || r.ID != want {
			t.Errorf("%s: %q %v, want %q", tier, r.ID, ok, want)
		}
	}
	f, ok := tbl.Follow("google", "gemini-4-hydrogen-high", now)
	if !ok || f.Follows != "" || f.Proposal != "" {
		t.Errorf("a -high follow profile moved: %+v %v", f, ok)
	}
}

// A tier with a family (model-follow §3) never returns another maker's row
// agy serves, even its default or first in source order; "" is today's
// Resolve; a family with no row of the tier is not ok.
func TestResolveFamily(t *testing.T) {
	now := time.UnixMilli(1797000000000)
	tbl := followTable(now, "google",
		Row{ID: "claude-opus-5-5", Family: "anthropic", Tier: Frontier, Default: true},
		Row{ID: "gemini-4-hydrogen-high", Tier: Frontier},
		Row{ID: "claude-sonnet-5-5", Family: "anthropic", Tier: Workhorse})
	cases := []struct{ family, tier, want string }{
		{"gemini", Frontier, "gemini-4-hydrogen-high"},
		{"", Frontier, "claude-opus-5-5"},
		{"claude", Frontier, "claude-opus-5-5"},
		{"gemini", Workhorse, ""},
	}
	for _, c := range cases {
		r, ok := tbl.ResolveFamily("google", c.tier, c.family, now)
		if ok != (c.want != "") || r.ID != c.want {
			t.Errorf("%s/%s: %q %v, want %q", c.family, c.tier, r.ID, ok, c.want)
		}
	}
	if r, ok := tbl.Resolve("google", Frontier, now); !ok || r.ID != "claude-opus-5-5" {
		t.Errorf("Resolve changed: %q %v", r.ID, ok)
	}
}
