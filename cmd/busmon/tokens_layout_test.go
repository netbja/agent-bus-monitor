package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// tokens-layout (the person's feedback on the Tokens page): a wider 7-day
// sparkline scaled per row with its period under the header, one-line bars
// with a gap between rows, a header over the totals, account windows named
// in full.

// sparkWide spreads the values over cells: each value repeated so the line
// is cells wide (block, ascii) or 2 points per cell (braille).
func TestSparkWide(t *testing.T) {
	week := []float64{1, 2, 3, 4, 5, 6, 7}
	for _, style := range []string{graphsBlock, graphsASCII, graphsBraille} {
		got := finedraw.SparkWide(week, 7, 14, style)
		if Width(got) != 14 {
			t.Errorf("%s: %d cells, want %d: %q", style, Width(got), 14, got)
		}
	}
	if got, want := finedraw.SparkWide(week, 7, 14, graphsBlock), finedraw.Spark([]float64{1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7}, 7, graphsBlock); got != want {
		t.Errorf("block: each day two cells: %q, want %q", got, want)
	}
	if got, want := finedraw.SparkWide(week, 7, 14, graphsBraille), string([]rune(finedraw.Spark(repeatEach(week, 4), 7, graphsBraille))[:14]); got != want {
		t.Errorf("braille: each day four points: %q, want %q", got, want)
	}
	if got := finedraw.SparkWide(nil, 0, 14, graphsBlock); got != strings.Repeat(" ", 14) {
		t.Errorf("no values: %q", got)
	}
}

func repeatEach(vals []float64, n int) []float64 {
	var out []float64
	for _, v := range vals {
		for range n {
			out = append(out, v)
		}
	}
	return out
}

// tokDays are the first and last of the page's seven days, as MM-DD.
func tokDays(now time.Time) (string, string) {
	d := tokens.LastDays(now, time.Local, 7)
	return d[0][5:], d[len(d)-1][5:]
}

// An account window's name is shown in full, never cut to "7d…".
func TestAccountCardWindowNamesInFull(t *testing.T) {
	pinLocal(t)
	now := shellNow
	b := bus.BudgetSnapshot{Windows: []bus.BudgetWindow{
		{Name: "5h", UsedPct: 10, ResetsAt: now.Unix() + 3600, ObservedAt: now.UnixMilli()},
		{Name: "7d-fable", UsedPct: 40, ResetsAt: now.Unix() + 86400, ObservedAt: now.UnixMilli()}}}
	for _, width := range []int{70, 80} {
		var bars []int
		for _, l := range accountCard(iconsOff, "anthropic", b, nil, now, width, barView{}) {
			txt := l.text()
			if strings.Contains(txt, "…") {
				t.Errorf("%d: a cut label: %q", width, txt)
			}
			if i := strings.Index(txt, GlyphThinBar); i >= 0 && (strings.Contains(txt, " 5h ") || strings.Contains(txt, "7d-fable ")) {
				bars = append(bars, Width(txt[:i]))
			}
		}
		if len(bars) != 2 || bars[0] != bars[1] {
			t.Errorf("%d: the two windows' bars do not start in one column: %v", width, bars)
		}
	}
}

// Every width the page is drawn at keeps the totals: the seven days' in
// their panel's title, each agent's in its row (no cell of them cut).
func TestTokensNarrowKeepsTheTotals(t *testing.T) {
	pinLocal(t)
	agents := map[string]*agentState{
		"foureyes": {registered: true, pid: 1, identSession: "0198e5c4-four-1", provider: "anthropic"},
		"coder":    {registered: true, pid: 2, identSession: "0198e5c4-coder-1", provider: "anthropic"},
	}
	for width := 60; width <= 200; width++ {
		s := pageText(tokFixtureState(shellNow), agents, width)
		for _, want := range []string{"7 days " + GlyphNone + " ~5.1M", "1.4M", "428k"} {
			if !strings.Contains(s, want) {
				t.Errorf("%d: %q is cut:\n%s", width, want, s)
			}
		}
	}
}

func fmtCols(width int) string {
	if width < 90 {
		return " " + strings.Repeat(" ", 8)
	}
	return strings.Repeat(" ", 18)
}
