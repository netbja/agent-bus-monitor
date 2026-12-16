package main

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// bucketSpan is the readout's span of the bucket starting at start: its
// local start and end, as the chart's ticks read the clock.
func bucketSpan(start int64) string {
	return time.Unix(start, 0).In(time.Local).Format("15:04") + "–" + time.Unix(start+900, 0).In(time.Local).Format("15:04")
}

// busmon-usage MASTER.md, Rendering: with the chart focused, arrows inspect
// a bucket's exact values and its times; esc leaves the inspection first,
// then closes the page. Before enter, the arrows inspect nothing.
func TestUsageChartInspection(t *testing.T) {
	st := usageShared(shellNow)
	cur := shellNow.Unix() - shellNow.Unix()%900
	q := &st.tok.projects[0].q15
	q.meta.From = cur - 90*900 // the five oldest buckets are gaps
	m := usageShell(t, st, 190, 48)
	m = keys(t, m, kLeft)
	if rowWith(screenRows(m), "in 86 400") >= 0 {
		t.Fatal("an arrow inspected before enter")
	}
	if rows := screenRows(m); !strings.Contains(rows[len(rows)-1], "enter inspect") {
		t.Fatalf("the footer offers no inspection: %q", rows[len(rows)-1])
	}
	m = keys(t, m, kEnter) // the newest bucket: 9 agents x 9,600 in, 9 x 30 out
	if rowWith(screenRows(m), bucketSpan(cur), "in 86 400", "out 270") < 0 {
		t.Fatalf("enter: no readout of the newest bucket\n%s", strings.Join(screenRows(m), "\n"))
	}
	if rows := screenRows(m); !strings.Contains(rows[len(rows)-1], GlyphArrowL+GlyphArrowR+" bucket") || strings.Contains(rows[len(rows)-1], "next/prev") {
		t.Fatalf("the footer while inspecting: %q", rows[len(rows)-1])
	}
	m = keys(t, m, kLeft)
	if rowWith(screenRows(m), bucketSpan(cur-900), "in 85 500", "out 270") < 0 {
		t.Fatal("left: no readout of the bucket before")
	}
	m = keys(t, m, kRight, kRight) // stops at the newest
	if rowWith(screenRows(m), bucketSpan(cur), "in 86 400") < 0 {
		t.Fatal("right past the newest bucket")
	}
	for range 100 { // to the oldest, a gap
		m = keys(t, m, kLeft)
	}
	if rowWith(screenRows(m), bucketSpan(cur-95*900), "no reading") < 0 {
		t.Fatal("the oldest bucket, a gap, does not read as no reading")
	}
	if m = keys(t, m, kRight); rowWith(screenRows(m), bucketSpan(cur-94*900), "no reading") < 0 { // the lefts past the oldest did not pile up
		t.Fatal("right after the oldest bucket is not the next one")
	}
	m = keys(t, m, kLeft)
	m = keys(t, m, kEsc)
	if !m.rd.open() || m.rd.top().kind != ovTokens {
		t.Fatal("esc closed the page before leaving the inspection")
	}
	if rowWith(screenRows(m), "no reading") >= 0 {
		t.Fatal("esc left the readout")
	}
	if m = keys(t, m, kEsc); m.rd.open() {
		t.Fatal("the second esc did not close the page")
	}
}

// A measured zero reads 0, not a gap.
func TestUsageInspectMeasuredZero(t *testing.T) {
	st := usageShared(shellNow)
	cur := shellNow.Unix() - shellNow.Unix()%900
	q := &st.tok.projects[0].q15
	for k := range q.rows {
		if strings.HasPrefix(k, strconv.FormatInt(cur, 10)+"|") {
			delete(q.rows, k)
		}
	}
	m := keys(t, usageShell(t, st, 190, 48), kEnter)
	if rowWith(screenRows(m), bucketSpan(cur), "in 0", "out 0") < 0 {
		t.Fatalf("a measured empty bucket\n%s", strings.Join(screenRows(m), "\n"))
	}
}

// Without a chart (only daily totals) enter inspects nothing and the
// arrows keep their page meaning.
func TestUsageNoChartNoInspection(t *testing.T) {
	st := usageShared(shellNow)
	st.tok.projects[0].q15 = tokQuarters{}
	m := keys(t, usageShell(t, st, 190, 48), kEnter)
	if m.rd.top().tokInspect {
		t.Fatal("enter inspected a chart that is not drawn")
	}
}

// The help lists the inspection and its keys.
func TestUsageInspectHelp(t *testing.T) {
	found := 0
	for _, b := range bindings(ModeOverlay) {
		if b.Act == ActInspect || b.Act == ActInspectStep {
			found++
			if !strings.Contains(b.Help, "U") {
				t.Errorf("%v help does not name the page: %q", b.Act, b.Help)
			}
		}
	}
	if found != 2 {
		t.Fatalf("%d inspection bindings, want 2", found)
	}
}

// busmon-usage MASTER.md, Rendering: each agent's 24h total as a one-row
// sparkline on its own scale (shape only); the numbers stay; gaps blank.
func TestAgentSpark(t *testing.T) {
	vals := make([]float64, 96)
	for i := range vals {
		vals[i] = 1
	}
	vals[95] = 4 // a tiny agent still reaches the top of its own scale
	s := []rune(agentSpark(vals, 24, "block"))
	if len(s) != 24 || string(s[23]) != "█" || string(s[0]) == "█" {
		t.Fatalf("own scale: %q", string(s))
	}
	for i := range 8 {
		vals[i] = math.NaN()
	}
	if s = []rune(agentSpark(vals, 24, "block")); s[0] != ' ' || s[1] != ' ' || s[2] == ' ' {
		t.Fatalf("gaps: %q", string(s))
	}
	if got := agentSpark(vals, 24, "braille"); len([]rune(got)) != 24 {
		t.Fatalf("braille: %d cells, want 24", len([]rune(got)))
	}
	if got := agentSpark(make([]float64, 96), 24, "block"); len([]rune(got)) != 24 {
		t.Fatalf("all zero: %q", got)
	}
}

// The agents panel carries the 24h column where it fits and drops it first
// on resize: the bar stays where the sparkline goes.
func TestUsageAgentSparkColumn(t *testing.T) {
	st := usageShared(shellNow)
	for k := range st.tok.projects[0].q15.rows { // docs measured nothing all day: its own line is the baseline alone (usage-curves-connected), never another agent's curve
		if strings.Contains(k, "|docs|") {
			delete(st.tok.projects[0].q15.rows, k)
		}
	}
	m := usageShell(t, st, 190, 48)
	rows := screenRows(m)
	spark := func(row string) string { // the 24 cells after the share
		_, after, _ := strings.Cut(row, "%  ")
		return string([]rune(after + strings.Repeat(" ", 24))[:24])
	}
	isSpark := func(c rune) bool { return c > 0x2800 && c <= 0x28ff || c >= 0x2581 && c <= 0x2588 }
	risen := func(c rune) bool { return isSpark(c) && c != 0x2800|0xC0 && c != []rune(GlyphSpark1)[0] }
	if d := rowWith(rows, "docs ", "%"); d < 0 || strings.ContainsFunc(spark(rows[d]), risen) || !strings.ContainsFunc(spark(rows[d]), isSpark) {
		t.Fatalf("docs's sparkline is not its own: %q", rows[max(d, 0)])
	}
	h := rowWith(rows, "agent", "provider", "share", "24h")
	if h < 0 {
		t.Fatalf("no 24h column at 190\n%s", strings.Join(rows, "\n"))
	}
	r := rowWith(rows, "coder2 ", "%")
	if r < 0 || !strings.ContainsFunc(spark(rows[r]), isSpark) {
		t.Fatalf("coder2's row has no sparkline: %q", rows[max(r, 0)])
	}
	m = usageShell(t, usageShared(shellNow), 80, 24)
	for range 30 {
		m = keys(t, m, kDown)
	}
	if rowWith(screenRows(m), "agent", "provider", "24h") >= 0 {
		t.Fatal("the 24h column at 80 cells")
	}
}

// foureyes on r1: the inspection's mark sits under the cell that draws the
// inspected bucket (finedraw.Chart's own mapping), at widths whose points
// are fewer, as many as and more than the 96 buckets, block and braille.
func TestInspectMarkUnderItsBucket(t *testing.T) {
	plain := func(l Line) []rune {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.Text)
		}
		return []rune(b.String())
	}
	for _, style := range []string{graphsBlock, graphsBraille} {
		for _, w := range []int{40, 54, 66, 100, 106, 150} {
			for _, sel := range []int{0, 1, 2, 47, 94, 95} {
				s := usageSeries{start: 0, in: make([]float64, 96), out: make([]float64, 96), known: true}
				for i := range s.in {
					s.in[i], s.out[i] = math.NaN(), math.NaN()
				}
				s.in[sel], s.out[sel] = 100, 100
				lines := chartPanel(s, style, w, 6, shellNow, sel)
				drawn := map[int]bool{}
				for _, l := range lines[:len(lines)-1] {
					for x, r := range plain(l) {
						if x > 0 && r != ' ' && r != 0x2800 && (r < '0' || r > '9') && r != 'k' && r != 'M' && r != '.' {
							drawn[x] = true
						}
					}
				}
				mark := -1
				for x, r := range plain(lines[len(lines)-1]) {
					if string(r) == GlyphUp {
						mark = x
					}
				}
				if !drawn[mark] {
					t.Errorf("%s w=%d sel=%d: the mark at %d, the bucket drawn at %v", style, w, sel, mark, drawn)
				}
			}
		}
	}
}

// foureyes on r1 (a): the inspected bucket is a time, not an index: when
// the window slides by a bucket, the readout stays on it.
func TestUsageInspectionHoldsItsBucket(t *testing.T) {
	st := usageShared(shellNow)
	cur := shellNow.Unix() - shellNow.Unix()%900
	m := keys(t, usageShell(t, st, 190, 48), kEnter, kLeft)
	later := shellNow.Add(15 * time.Minute)
	m = step(t, m, pollMsg{snap: takeSnapshot(st, later), at: later})
	if rowWith(screenRows(m), bucketSpan(cur-900), "in 85 500") < 0 {
		t.Fatalf("the window slid and the inspection moved\n%s", strings.Join(screenRows(m), "\n"))
	}
}

// usage-curves-connected: an agent's 24h curve is one area: a measured zero
// is the baseline (the lowest step, a braille bottom dot), never a blank
// that cuts the curve; only a span of gaps is blank. A spike rises from it.
func TestAgentSparkIsConnected(t *testing.T) {
	vals := make([]float64, 96) // zeros, one spike, then gaps
	vals[40] = 8
	for i := 88; i < 96; i++ {
		vals[i] = math.NaN()
	}
	for _, style := range []string{"block", "braille", "ascii"} {
		s := []rune(agentSpark(vals, 24, style))
		if len(s) != 24 {
			t.Fatalf("%s: %d cells", style, len(s))
		}
		base := map[string]rune{"block": []rune(GlyphSpark1)[0], "braille": 0x2800 | 0x40 | 0x80, "ascii": []rune(finedraw.ASCIISteps[0])[0]}[style]
		blank := map[string]rune{"block": ' ', "braille": finedraw.BrailleBlank, "ascii": ' '}[style]
		for i, r := range s {
			switch {
			case i == 10: // the spike's cell: its highest step
				if r == base || r == blank {
					t.Errorf("%s: the spike's cell %q", style, string(r))
				}
			case i >= 22: // the gaps
				if r != blank && r != ' ' {
					t.Errorf("%s: gap cell %d %q", style, i, string(r))
				}
			default:
				if r != base {
					t.Errorf("%s: zero cell %d %q, want the baseline %q", style, i, string(r), string(base))
				}
			}
		}
	}
	// all zero: one baseline across
	if s := agentSpark(make([]float64, 96), 24, "braille"); s != strings.Repeat(string(rune(0x2800|0xC0)), 24) {
		t.Errorf("all zero: %q", s)
	}
}
