package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// The U page (spec docs/superpowers/specs/2026-10-28-tokens-dashboard-design.md,
// redesigned as the Usage overview by busmon-usage MASTER.md): the account
// limits, the open project's 24h chart, seven days, agents and insights
// (usage_overview.go). Read every requestPoll tick through the optional
// tokensReader; a failed read keeps the last value. No cost, by rule;
// pending, unknown and zero never share a glyph.

// tokensReader is what the U page reads (a *bus.Bus).
type tokensReader interface {
	TokensOf(ctx context.Context, project string) (map[string]bus.TokenRow, bus.TokensMeta, bool, error)
}

// tokProject is one project's {p}:tokens as last read.
type tokProject struct {
	name    string
	known   bool // the key exists
	partial bool
	days    map[string]bus.TokenRow
	rows    map[string]bus.TokenRow // the open project's rows (per agent)
	q15     tokQuarters             // the open project's {p}:tokens:q15
}

// quartersReader reads {p}:tokens:q15 (a *bus.Bus); optional, as the 24h
// chart is: without it the page draws the 7 days alone.
type quartersReader interface {
	TokenQuartersOf(ctx context.Context, project string) (map[string]bus.TokenRow, bus.TokenQuartersMeta, bool, error)
}

// tokState is the U page's facts.
type tokState struct {
	polled   bool
	projects []tokProject
	failed   bool // the last read failed: the values are the kept ones
}

// readTokens reads the open project's tokens and quarters (the overview's
// one project filter: no keyspace scan); prev is kept on a failure.
func readTokens(ctx context.Context, b busReader, project string, now time.Time, prev tokState) tokState {
	tr, ok := b.(tokensReader)
	if !ok {
		return prev
	}
	rows, meta, known, err := tr.TokensOf(ctx, project)
	if err != nil {
		prev.failed = true
		return prev
	}
	p := tokProject{name: project, known: known, partial: meta.Partial, days: tokens.ProjectDays(rows), rows: rows}
	if qr, ok := b.(quartersReader); ok {
		q, qmeta, qknown, err := qr.TokenQuartersOf(ctx, project)
		if err != nil {
			prev.failed = true
			return prev
		}
		p.q15 = tokQuarters{known: qknown, rows: q, meta: qmeta}
	}
	return tokState{polled: true, projects: []tokProject{p}}
}

// tokensPage is the U page's body at width cells: the overview's panels and
// the legend. icons is display.icons, off below 80 cells (the caller's tier):
// an account row's provider and an agent row's provider carry their icon
// pair (busmon-icons §7.3). graphs is the charts' resolved style
// (graphsStyle; "" draws blocks). sel is the 24h chart's inspected bucket,
// -1 none.
func tokensPage(icons, graphs string, st tokState, budgets map[string]bus.BudgetSnapshot, holds map[string]int64, agents map[string]*agentState,
	project string, now time.Time, width int, pending bool, bars barView, all bool, sel int) []Line {
	lines := overview(icons, graphs, st, budgets, holds, agents, project, now, width, pending, bars, all, sel)
	legend := "in = input + cache writes " + GlyphNone + " out = output " + GlyphNone + " ~ still counting " + GlyphNone + " no cost, by rule"
	if width < 100 {
		legend = "in: input + cache writes " + GlyphNone + " ~ counting " + GlyphNone + " no cost"
	}
	lines = append(lines, nil, Line{S(RoleMuted, legend)})
	for i := range lines {
		lines[i] = FitLine(lines[i], width)
	}
	return lines
}

// shortTokReason is an unknown agent's reason as its row reads it: grey and
// short, the long sentence in the CLI (agentbus tokens).
func shortTokReason(r string) string {
	if r == "no session proved with its process" {
		return "no proved session"
	}
	return r
}

// tokensTitle is the U page's counter summary: the period, the fullest
// window of a provider not held, and each held provider with its time left.
func tokensTitle(budgets map[string]bus.BudgetSnapshot, holds map[string]int64, now time.Time) string {
	parts := []string{"Tokens", "today"}
	provs := make([]string, 0, len(budgets))
	for p := range budgets {
		provs = append(provs, p)
	}
	sort.Strings(provs)
	best, bestPct := "", -1.0
	for _, p := range provs {
		if _, isHeld := held(holds, p, now); isHeld {
			continue
		}
		for _, w := range budgets[p].Windows {
			if !windowUnobserved(w) && w.UsedPct > bestPct {
				best, bestPct = fmt.Sprintf("%s %.0f%% %s", p, w.UsedPct, w.Name), w.UsedPct
			}
		}
	}
	if best != "" {
		parts = append(parts, best)
	}
	for _, p := range provs {
		if until, isHeld := held(holds, p, now); isHeld {
			parts = append(parts, p+" held "+compactDur(until.Sub(now)))
		}
	}
	return strings.Join(parts, " "+GlyphNone+" ")
}

// tokensOpen: the U page is on the reader's stack.
func (m Model) tokensOpen() bool {
	if m.rd == nil {
		return false
	}
	for _, p := range m.rd.pages {
		if p.kind == ovTokens {
			return true
		}
	}
	return false
}

// skeletonFor is how long after busmon starts a pending first reading
// shimmers; after it, an absent reading is unknown ('?'), not pending.
const skeletonFor = 2 * time.Minute

// tokensSkeleton: the U page is open, the dispatcher is up, the open
// project's tokens have no reading yet, and busmon started less than
// skeletonFor ago. Only then does the page shimmer.
func (m Model) tokensSkeleton() bool {
	if !m.tokensOpen() || m.sig.started.IsZero() || m.now.Sub(m.sig.started) >= skeletonFor {
		return false
	}
	switch m.snap.dispatch {
	case "", "down", "stopped", "failed", "gave-up":
		return false
	}
	for _, p := range m.snap.tok.projects {
		if p.name == m.cfg.project {
			return !p.known
		}
	}
	return true // not read yet
}
