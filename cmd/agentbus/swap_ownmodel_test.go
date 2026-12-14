package main

import (
	"errors"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// swap --back compares the agent's model with its own profile's now: a
// pinned model as declared; a tier as the table resolves it, with its
// family, "" when it cannot; a follow profile as its launch would run it
// (model-follow §4), "" when it would not run.
func TestSwapOwnModelNow(t *testing.T) {
	oldTier, oldTable := rolecfg.ResolveTier, rolecfg.FollowTable
	t.Cleanup(func() { rolecfg.ResolveTier, rolecfg.FollowTable = oldTier, oldTable })
	rolecfg.ResolveTier = func(provider, tier, family string) (string, error) {
		if provider == "google" && tier == "frontier" && family == "gemini" {
			return "gemini-4-hydrogen-high", nil
		}
		return "", errors.New("no model")
	}
	table := func(ids ...string) {
		var rows []models.Row
		for _, id := range ids {
			rows = append(rows, models.Row{Provider: "google", ID: id})
		}
		tbl := &models.Table{Providers: map[string]*models.Provider{"google": {OK: true, ReadAt: time.Now().UnixMilli(), Rows: rows}}}
		rolecfg.FollowTable = func() (*models.Table, error) { return tbl, nil }
	}
	table("gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high")
	follow := rolecfg.Profile{Provider: "google", Model: "gemini-4-hydrogen-high", Follow: "generation"}
	for _, c := range []struct {
		name string
		p    rolecfg.Profile
		want string
	}{
		{"pinned", rolecfg.Profile{Provider: "google", Model: "gemini-4-hydrogen-high"}, "gemini-4-hydrogen-high"},
		{"tier with family", rolecfg.Profile{Provider: "google", Tier: "frontier", Family: "gemini"}, "gemini-4-hydrogen-high"},
		{"tier unresolved", rolecfg.Profile{Provider: "google", Tier: "frontier"}, ""},
		{"follow", follow, "gemini-4.1-hydrogen-high"},
	} {
		if got := ownModelNow(c.p); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	table("gemini-5-helium-high")
	if got := ownModelNow(follow); got != "" {
		t.Errorf("a follow profile that would not run: %q", got)
	}
}
