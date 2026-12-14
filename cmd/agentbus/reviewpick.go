package main

import (
	"context"
	"fmt"
	"io"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/modelcheck"
	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/review"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// `agentbus review pick <subject> --author <agent>` (review-diversity §2):
// the code reviewer to challenge, of another model family than the
// author's when one is available, and why. It reads and writes nothing;
// master still sends the challenge. The subject is named for the line and
// for the later --second (step 2).

const reviewPickUsage = "usage: agentbus --project <p> review pick <subject> --author <agent>"

// reviewPickDeps are pick's reads.
type reviewPickDeps struct {
	Manifest  func() (*rolecfg.Manifest, error)
	Agents    func(context.Context) (map[string]bus.AgentSnapshot, error)
	Marks     func(context.Context) (map[string]string, error)
	Fallbacks func(context.Context) (map[string]bus.FallbackRecord, error)
	// Presence judges each registered agent as agentbus agents does
	// (bus.Presence over the holder's live terminals, the park records,
	// required); read reports whether the holder answered.
	Presence func(context.Context, map[string]bus.AgentSnapshot) (p map[string]agentPresence, read bool)
	Table    func() (*models.Table, error)
	Env      func(string) string // the project template's launch (relaunch.OwnProfile); nil: the manifest's
	Project  string
}

func realReviewPickDeps(b *bus.Bus, getenv func(string) string) reviewPickDeps {
	return reviewPickDeps{
		Manifest: func() (*rolecfg.Manifest, error) {
			path, err := rolecfg.ManifestPath(getenv)
			if err != nil {
				return nil, err
			}
			return rolecfg.Load(path)
		},
		Agents:    b.Agents,
		Marks:     b.QuotaMarks,
		Fallbacks: b.Fallbacks,
		Presence: func(ctx context.Context, snaps map[string]bus.AgentSnapshot) (map[string]agentPresence, bool) {
			var man *rolecfg.Manifest
			if path, err := rolecfg.ManifestPath(getenv); err == nil {
				man, _ = rolecfg.Load(path) // nil: required unknown, fail closed (presences)
			}
			live := holderLive(ctx, b.Project())
			parked, unread, _ := b.ParkedOf(ctx, snaps)
			return presences(snaps, live, b.ReadOwes(ctx, snaps), parked, unread, man, selfRepairOn(getenv)), live != nil
		},
		Table:   func() (*models.Table, error) { return models.Load(models.CachePath()) },
		Env:     getenv,
		Project: b.Project(),
	}
}

// familyOf is the family of a model served by provider: the model table's
// Family for a provider serving another maker's model (agy), else the
// provider itself. The table maps only such rows: unread, the provider.
func familyOf(t *models.Table, provider, model string) string {
	if t != nil && model != "" {
		if p := t.Providers[provider]; p != nil {
			if r, ok := p.Find(model); ok && r.Family != "" {
				return r.Family
			}
		}
	}
	return provider
}

func runReviewPick(ctx context.Context, d reviewPickDeps, args []string, out, errw io.Writer) int {
	args, author := extractFlag(args, "--author")
	if len(args) != 2 || args[0] != "pick" || args[1] == "" || author == "" {
		fmt.Fprintln(errw, reviewPickUsage)
		return 2
	}
	fail := func(what string, err error) int {
		fmt.Fprintf(errw, "review pick: %s: %v\n", what, err)
		return 1
	}
	m, err := d.Manifest()
	if err != nil {
		return fail("reading roles.toml", err)
	}
	snaps, err := d.Agents(ctx)
	if err != nil {
		return fail("reading the agents", err)
	}
	marks, err := d.Marks(ctx)
	if err != nil {
		return fail("reading the quota marks", err)
	}
	fbs, err := d.Fallbacks(ctx)
	if err != nil {
		return fail("reading the fallback records", err)
	}
	tbl, _ := d.Table() // advice: unread, a family is its provider (familyOf)
	pres, holderRead := d.Presence(ctx, snaps)

	authorFamily := ""
	if s, ok := snaps[author]; ok && s.Provider != "" {
		authorFamily = familyOf(tbl, s.Provider, s.Model)
	}
	var cands []review.Candidate
	for _, role := range m.RolesReviewing("code") {
		c := review.Candidate{Role: role, AutoPop: m.RoleAutoPop(role) == "any"}
		provider := ""
		s, registered := snaps[role]
		if registered { // a snapshot outlives its pane: bus.Presence says whether it runs (cleaning-up-agents §3)
			switch p := pres[role]; {
			case p.State == bus.PresenceRunning:
				c.Running, c.HolderUnread = true, !holderRead
			case p.State == "":
				c.Down = "presence unknown"
			case p.Reason != "":
				c.Down = p.State + " (no live terminal; " + p.Reason + ")"
			default:
				c.Down = p.State + " (no live terminal)"
			}
		}
		if c.Running {
			provider = s.Provider
			c.Family = familyOf(tbl, s.Provider, s.Model)
			if s.Provider == "" {
				c.FamilyErr = "no provider on its snapshot"
			}
		} else if p, err := modelcheck.CurrentProfile(m, d.Env, d.Project, role, fbs); err != nil {
			c.FamilyErr = err.Error()
		} else {
			provider = p.Provider
			c.Family = familyOf(tbl, p.Provider, p.Model)
		}
		c.Held = bus.HeldReason(marks, role, provider)
		cands = append(cands, c)
	}
	p, err := review.Choose(author, authorFamily, cands)
	if err != nil {
		fmt.Fprintf(errw, "review pick %s: %v\n", args[1], err)
		return 1
	}
	fmt.Fprintln(out, p.Role)
	fmt.Fprintln(out, "  "+p.Line)
	return 0
}
