package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

var hdrNow = time.Date(2026, 10, 10, 18, 26, 20, 0, time.UTC)

func fullHeader() headerData {
	return headerData{
		project:  "uidemo",
		health:   health{ok: true, since: hdrNow.Add(-time.Hour)},
		dispatch: "up",
		pilot:    "master",
		waiting:  "1 waiting · oldest 17s",
		budgets: map[string]bus.BudgetSnapshot{
			"anthropic": {SessionPct: 25, WeeklyPct: 44},
			"openai":    {SessionPct: 80, WeeklyPct: 91},
		},
		now: hdrNow,
	}
}

// headerLines is the shell's header at tier: its two lines.
func headerLines(d headerData, width int, tier Tier) []Line { return headerRows(d, width, tier, 2) }

func joined(ls []Line) string {
	var parts []string
	for _, l := range ls {
		parts = append(parts, l.text())
	}
	return strings.Join(parts, "\n")
}

func TestHeaderLineWidths(t *testing.T) {
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		for w := 1; w <= 200; w++ {
			d := fullHeader()
			d.project = strings.Repeat("p", 32)
			ls := headerLines(d, w, tier)
			if len(ls) != 2 {
				t.Fatalf("tier %d: %d lines", tier, len(ls))
			}
			for i, l := range ls {
				if l.Width() != w {
					t.Fatalf("tier %d width %d line %d: %d cells", tier, w, i, l.Width())
				}
			}
		}
	}
}

// The project's name is whole or at least 6 cells, and what goes for room on
// the first line goes in order: the clock before the pilot.
func TestHeaderAllocationOrder(t *testing.T) {
	for w := 30; w <= 200; w++ {
		for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
			d := fullHeader()
			d.pilot, d.project = "", strings.Repeat("p", 32)
			first := headerLines(d, w, tier)[0].text()
			if p := strings.Count(first, "p"); p < 5 { // ≥ 6 cells: 5 p + "…"
				t.Fatalf("w %d: project squeezed below 6 cells in %q", w, first)
			}
		}
	}
	wide := joined(headerLines(fullHeader(), 230, TierWide))
	for _, s := range []string{"uidemo", "● Bus", "● Dispatcher", "pilot master", "1 waiting", "claude 5h", "codex 5h", "18:26:20"} {
		if !strings.Contains(wide, s) {
			t.Fatalf("wide 230 header lacks %q: %q", s, wide)
		}
	}
	for w := 60; w >= 26; w-- {
		if row := headerLines(fullHeader(), w, TierNarrow)[0].text(); strings.Contains(row, "18:26:20") && !strings.Contains(row, "pilot master") {
			t.Fatalf("w %d: the pilot went before the clock: %q", w, row)
		}
	}
}

func TestHeaderBusDown(t *testing.T) {
	d := fullHeader()
	d.health = health{ok: false, since: hdrNow.Add(-42 * time.Second), err: errors.New("dial tcp: refused").Error()}
	for _, w := range []int{160, 60, 40} {
		ls := headerLines(d, w, tierOf(w))
		if !strings.Contains(ls[1].text(), "! Bus") || w == 160 && !strings.Contains(ls[1].text(), "! Bus down 42s") {
			t.Fatalf("w %d: bus down text: %q", w, ls[1].text())
		}
		for _, s := range ls[1] {
			if strings.HasPrefix(s.Text, "Bus") && s.Role != RoleError {
				t.Fatalf("bus down role %v", s.Role)
			}
		}
	}
	if !strings.Contains(headerLines(d, 160, TierWide)[0].text(), "(dial tcp: refused)") {
		t.Error("the error is gone from the first line")
	}
}

// The figures of a snapshot written with no dispatcher, by level.
func TestHeaderBudgetLevels(t *testing.T) {
	for pct, role := range map[float64]Role{79: RoleGauge, 80: RoleAttention, 94: RoleAttention, 95: RoleError} { // usage-green: deep green, amber from 80, red from 95
		d := fullHeader()
		d.budgets = map[string]bus.BudgetSnapshot{"anthropic": {SessionPct: pct, WeeklyPct: 10}}
		l := headerLines(d, 200, TierWide)[1]
		found := false
		for _, s := range l {
			if strings.Contains(s.Text, GlyphThinBar) { // the thin line's fill (usage-bars; bars.go)
				found = true
				if s.Role != role {
					t.Errorf("pct %v: first gauge role %v, want %v", pct, s.Role, role)
				}
				break
			}
		}
		if !found {
			t.Errorf("pct %v: no gauge in %q", pct, l.text())
		}
	}
	if got := headerLines(fullHeader(), 64, TierNarrow)[1].text(); !strings.Contains(got, "claude 7d 44%") {
		t.Fatalf("narrow budget text: %q", got)
	}
}

func TestHeaderNoBudget(t *testing.T) {
	d := fullHeader()
	d.budgets = nil
	if got := joined(headerLines(d, 200, TierWide)); strings.Contains(got, "%") {
		t.Fatalf("unknown budget rendered: %q", got)
	}
	d.pilot, d.waiting = "", ""
	if got := joined(headerLines(d, 200, TierWide)); !strings.Contains(got, "autonomous") || strings.Contains(got, "waiting") {
		t.Fatalf("autonomous / nothing waiting: %q", got)
	}
}

func TestHeaderHostileProject(t *testing.T) {
	d := fullHeader()
	d.project = "a\x1b[31m\tb"
	if got := headerLines(d, 120, TierWide)[0].text(); strings.ContainsAny(got, "\x1b\t") {
		t.Fatalf("control chars in header: %q", got)
	}
}

func TestHeaderPlanItem(t *testing.T) {
	d := fullHeader()
	if strings.Contains(joined(headerLines(d, 200, TierWide)), "plan ") {
		t.Fatal("a plan item with no plan loaded")
	}
	d.plan = &planSummary{name: "v0.22", done: 3, total: 9, person: 1}
	got := joined(headerLines(d, 200, TierWide))
	if !strings.Contains(got, "plan v0.22 3/9 "+GlyphHuman+" 1") {
		t.Fatalf("header %q", got)
	}
	for w := 1; w <= 200; w++ {
		for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
			for _, l := range headerLines(d, w, tier) {
				if l.Width() != w {
					t.Fatalf("tier %d width %d: %d cells", tier, w, l.Width())
				}
			}
		}
	}
}
