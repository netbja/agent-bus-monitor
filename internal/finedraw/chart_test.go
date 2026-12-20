package finedraw

import (
	"fmt"
	"math"
	"testing"
)

var gap = math.NaN()

func cellsText(rows [][]ChartCell) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		for _, c := range r {
			out[i] += c.Text
		}
	}
	return out
}

// Braille (usage overview §Rendering): two columns by four rows of dots per
// cell, left dots top to bottom bits 0,1,2,6, right 3,4,5,7. One point per
// sample, its height on the shared zero-based scale, filled down to the
// bottom (usage-curves-connected): the top value lights its whole column, a
// zero the bottom dot (a measured zero shows), a gap no dot.
func TestChartBrailleDots(t *testing.T) {
	// 1 row, 2 cells: 4 x points, 4 levels (0..3) on top 3
	rows := Chart([]float64{3, 0, gap, 2}, nil, 3, 2, 1, StyleBraille)
	if len(rows) != 1 || len(rows[0]) != 2 {
		t.Fatalf("shape %v", rows)
	}
	// cell 0: left at level 3 (its whole column, bits 0,1,2,6), right at level 0 (bottom, bit 7)
	if got := []rune(rows[0][0].Text)[0]; got != 0x2800|0x01|0x02|0x04|0x40|0x80 {
		t.Errorf("cell 0 %U", got)
	}
	// cell 1: left a gap (no dot), right level 2 (bits 4, 5, 7: up from the bottom)
	if got := []rune(rows[0][1].Text)[0]; got != 0x2800|0x10|0x20|0x80 {
		t.Errorf("cell 1 %U", got)
	}
	if rows[0][0].Part != ChartA || rows[0][1].Part != ChartA {
		t.Errorf("parts %v %v, want series A's", rows[0][0].Part, rows[0][1].Part)
	}
}

// Every bit position, from the spec's table: left column top to bottom
// [0,1,2,6], right [3,4,5,7], each level lighting its dot and those under
// it; rows stack, top row first.
func TestChartBrailleBits(t *testing.T) {
	want := map[int][2]rune{0: {0x40, 0x80}, 1: {0x44, 0xA0}, 2: {0x46, 0xB0}, 3: {0x47, 0xB8}}
	for lv, bits := range want {
		rows := Chart([]float64{float64(lv), float64(lv)}, nil, 3, 1, 1, StyleBraille)
		if got := []rune(rows[0][0].Text)[0]; got != 0x2800|bits[0]|bits[1] {
			t.Errorf("level %d: %U, want %U", lv, got, 0x2800|bits[0]|bits[1])
		}
	}
	// two rows: 8 levels; level 7 fills the left column of both rows, level 0 the bottom row's bottom dot
	rows := Chart([]float64{7, 0}, nil, 7, 1, 2, StyleBraille)
	if top, bot := []rune(rows[0][0].Text)[0], []rune(rows[1][0].Text)[0]; top != 0x2800|0x47 || bot != 0x2800|0x47|0x80 {
		t.Errorf("two rows: top %U bottom %U", top, bot)
	}
}

// One foreground per cell: a cell holding both series' dots is the front
// series' (ChartBoth on a tie), its mask the two combined; a cell of one
// series is that series'; an empty cell is blank and keeps its width
// (U+2800).
func TestChartOverlap(t *testing.T) {
	rows := Chart([]float64{3, gap, 3, gap}, []float64{0, gap, gap, gap}, 3, 2, 1, StyleBraille)
	c0, c1 := rows[0][0], rows[0][1]
	if c0.Part != ChartB || []rune(c0.Text)[0] != 0x2800|0x47 { // B's zero in front of A's area: B's colour
		t.Errorf("overlap %v %U", c0.Part, []rune(c0.Text)[0])
	}
	if c1.Part != ChartA || []rune(c1.Text)[0] != 0x2800|0x47 {
		t.Errorf("A alone %v %U", c1.Part, []rune(c1.Text)[0])
	}
	b := Chart([]float64{gap, gap}, []float64{3, 3}, 3, 1, 1, StyleBraille)
	if b[0][0].Part != ChartB {
		t.Errorf("B alone %v", b[0][0].Part)
	}
	e := Chart([]float64{gap, gap}, nil, 3, 1, 1, StyleBraille)
	if e[0][0].Part != ChartBlank || e[0][0].Text != string(BrailleBlank) {
		t.Errorf("blank %v %q", e[0][0].Part, e[0][0].Text)
	}
}

// All zeros (or no scale): every point on the bottom dot, none lost.
func TestChartAllZero(t *testing.T) {
	for _, top := range []float64{0, 5} {
		rows := Chart([]float64{0, 0, 0, 0}, nil, top, 2, 2, StyleBraille)
		if got := cellsText(rows); got[0] != string([]rune{BrailleBlank, BrailleBlank}) || got[1] != string([]rune{0x2800 | 0xC0, 0x2800 | 0xC0}) {
			t.Errorf("top %v: %q", top, got)
		}
	}
}

// More samples than points: each point is the highest sample of its span,
// gaps ignored; a span of gaps only is a gap. Fewer: each sample spans
// several points, the line joining it to the next (3, 2, then 0 at the
// second sample's point).
func TestChartResample(t *testing.T) {
	rows := Chart([]float64{0, 3, gap, gap, 1, gap, 0, 0}, nil, 3, 1, 1, StyleBraille) // 8 samples -> 2 points of 4
	if got := []rune(rows[0][0].Text)[0]; got != 0x2800|0x47|0xA0 {
		t.Errorf("down-sampled %U", got)
	}
	up := Chart([]float64{3, 0}, nil, 3, 2, 1, StyleBraille) // 2 samples -> 4 points
	if got := cellsText(up)[0]; got != string([]rune{0x2800 | 0x47 | 0xB0, 0x2800 | 0xC0}) {
		t.Errorf("up-sampled %q", got)
	}
}

// The fallbacks keep the geometry, filled down too: block draws one point
// per cell on two half-cells (▄ the lower, █ both), ascii one point per cell
// and a mark per row (* series A, o series B, # both); a blank cell is a
// space.
func TestChartFallbacks(t *testing.T) {
	blk := Chart([]float64{1, 0, gap}, []float64{gap, 0, gap}, 1, 3, 1, StyleBlock)
	if got := cellsText(blk)[0]; got != "█▄ " {
		t.Errorf("block %q", got)
	}
	if blk[0][1].Part != ChartBoth {
		t.Errorf("block overlap %v", blk[0][1].Part)
	}
	both := Chart([]float64{1}, []float64{0}, 1, 1, 1, StyleBlock)
	if both[0][0].Text != "█" || both[0][0].Part != ChartB { // B's zero in front
		t.Errorf("block both halves %+v", both[0][0])
	}
	asc := Chart([]float64{1, 0, gap}, []float64{gap, 0, 1}, 1, 3, 2, StyleASCII)
	if got := cellsText(asc); got[0] != "* o" || got[1] != "*#o" {
		t.Errorf("ascii %q", got)
	}
}

// NiceTop is the scale's top: the first 1, 2 or 5 times a power of ten at or
// above the highest value, so the axis labels stay round; 0 for nothing.
func TestNiceTop(t *testing.T) {
	for _, c := range []struct{ in, want float64 }{{0, 0}, {-1, 0}, {1, 1}, {1.3, 2}, {3, 5}, {7, 10}, {1_600_000, 2_000_000}, {500_000, 500_000}, {0.04, 0.05}} {
		if got := NiceTop(c.in); math.Abs(got-c.want) > 1e-9*math.Max(1, c.want) {
			t.Errorf("NiceTop(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// A value between two levels goes to the nearer one: 2.6 of 3 on four
// levels reaches the top dot, 2.4 the one below.
func TestChartRoundsToNearestLevel(t *testing.T) {
	rows := Chart([]float64{2.6, 2.4}, nil, 3, 1, 1, StyleBraille)
	if got := []rune(rows[0][0].Text)[0]; got != 0x2800|0x47|0xB0 {
		t.Errorf("%U, want the left column whole and the right up to its second dot", got)
	}
}

// NiceTop never returns a top below its value, even a hair above a step
// (reviewer-codex r1), and stays a 1/2/5 step for token counts.
func TestNiceTopNeverBelow(t *testing.T) {
	if got := NiceTop(1.0000000000005); got != 2 {
		t.Errorf("NiceTop(1.0000000000005) = %v, want 2", got)
	}
	for _, v := range []float64{0.001, 0.3, 0.7, 1, 9.999999999999998, 10, 10.000000000000002, 999, 1000, 1001, 123456789, 1e15 + 1} {
		if got := NiceTop(v); got < v {
			t.Errorf("NiceTop(%v) = %v, below it", v, got)
		}
	}
}

// A sample above top is drawn on the top level and one below zero on the
// bottom, never outside the grid (foureyes r1), in braille and in block.
func TestChartClampsOutOfScale(t *testing.T) {
	br := Chart([]float64{9, -4}, nil, 3, 1, 2, StyleBraille)
	if top, bot := []rune(br[0][0].Text)[0], []rune(br[1][0].Text)[0]; top != 0x2800|0x47 || bot != 0x2800|0x47|0x80 {
		t.Errorf("braille: top %U bottom %U", top, bot)
	}
	blk := Chart([]float64{9}, []float64{-4}, 3, 1, 2, StyleBlock)
	if got := cellsText(blk); got[0] != Full || got[1] != Full || blk[1][0].Part != ChartB { // B on the bottom, in front
		t.Errorf("block: %q", got)
	}
}

// The smallest positive values return, at or above themselves
// (reviewer-codex r2: a power of ten that underflowed to 0 never grew).
func TestNiceTopSubnormal(t *testing.T) {
	for _, v := range []float64{math.SmallestNonzeroFloat64, 1e-320, 2.2250738585072014e-308} {
		if got := NiceTop(v); !(got >= v) || math.IsInf(got, 0) {
			t.Errorf("NiceTop(%v) = %v", v, got)
		}
	}
}

// ChartPoint is where Chart draws a sample: the span of the point it gives
// holds the sample, and no earlier point's does.
func TestChartPoint(t *testing.T) {
	for _, n := range []int{1, 7, 96} {
		for points := 1; points <= 200; points++ {
			for i := range n {
				x := ChartPoint(i, n, points)
				lo := x * n / points
				hi := max((x+1)*n/points, lo+1)
				if i < lo || i >= hi {
					t.Fatalf("n=%d points=%d i=%d: point %d spans [%d,%d)", n, points, i, x, lo, hi)
				}
				if x > 0 {
					plo := (x - 1) * n / points
					if phi := max(x*n/points, plo+1); i >= plo && i < phi {
						t.Fatalf("n=%d points=%d i=%d: point %d, but %d holds it too", n, points, i, x, x-1)
					}
				}
			}
		}
	}
}

// usage-curves-connected (the person's choice, "Connected area"): each point
// is filled from the bottom up to its height, so neighbouring points join
// into one area and a measured zero is a continuous baseline; same scale, a
// gap (no reading) still draws nothing.
func TestChartConnectedArea(t *testing.T) {
	// a single spike among zeros: the spike's column lit from the bottom dot
	// to the top one, the zeros on the bottom dot
	rows := Chart([]float64{0, 0, 3, 0}, nil, 3, 2, 1, StyleBraille)
	if got := cellsText(rows)[0]; got != string([]rune{0x2800 | 0x40 | 0x80, 0x2800 | 0x01 | 0x02 | 0x04 | 0x40 | 0x80}) {
		t.Errorf("spike %q", got)
	}
	// two rows, 8 levels: level 5 lights the bottom row whole and the top
	// row's two lowest dots
	rows = Chart([]float64{5, 5}, nil, 7, 1, 2, StyleBraille)
	if top, bot := []rune(rows[0][0].Text)[0], []rune(rows[1][0].Text)[0]; top != 0x2800|0x44|0xA0 || bot != 0x28FF {
		t.Errorf("two rows: top %U bottom %U", top, bot)
	}
	// the other series under it: a cell both reach is the front (lower) one's
	ov := Chart([]float64{3, 3}, []float64{1, 1}, 3, 1, 1, StyleBraille)
	if ov[0][0].Part != ChartB || []rune(ov[0][0].Text)[0] != 0x28FF {
		t.Errorf("overlap %v %U", ov[0][0].Part, []rune(ov[0][0].Text)[0])
	}
	// block: one point a cell, two levels: a top value is █, a zero ▄
	if got := cellsText(Chart([]float64{1, 0, gap}, nil, 1, 3, 1, StyleBlock))[0]; got != "█▄ " {
		t.Errorf("block %q", got)
	}
	// ascii: one level a row, filled down
	if got := cellsText(Chart([]float64{1, 0, gap}, nil, 1, 3, 2, StyleASCII)); got[0] != "*  " || got[1] != "** " {
		t.Errorf("ascii %q", got)
	}
}

// The smaller series' area is in front (usage-curves-connected): a dot both
// areas reach is the lower one's, so output under input keeps its own colour
// over several rows; a dot only the higher reaches is the higher's; a tie is
// both's. Either way round.
func TestChartSmallerAreaInFront(t *testing.T) {
	for _, tc := range []struct {
		a, b        float64
		top, bottom ChartPart
	}{
		{7, 3, ChartA, ChartB},
		{3, 7, ChartB, ChartA},
		{7, 7, ChartBoth, ChartBoth},
	} {
		rows := Chart([]float64{tc.a, tc.a}, []float64{tc.b, tc.b}, 7, 1, 2, StyleBraille)
		if rows[0][0].Part != tc.top || rows[1][0].Part != tc.bottom {
			t.Errorf("a=%v b=%v: top %v bottom %v, want %v %v", tc.a, tc.b, rows[0][0].Part, rows[1][0].Part, tc.top, tc.bottom)
		}
		if []rune(rows[0][0].Text)[0] != 0x28FF || []rune(rows[1][0].Text)[0] != 0x28FF {
			t.Errorf("a=%v b=%v: the glyphs %q, want both cells full", tc.a, tc.b, cellsText(rows))
		}
	}
	// one cell holding the front series' dots and the higher one's above
	// them: the front series' colour (a small output under input stays
	// output's), either way round; a tie in one cell both's
	for _, tc := range []struct {
		a, b float64
		want ChartPart
	}{{3, 0, ChartB}, {0, 3, ChartA}, {2, 2, ChartBoth}} {
		if c := Chart([]float64{tc.a}, []float64{tc.b}, 3, 1, 1, StyleBraille)[0][0]; c.Part != tc.want {
			t.Errorf("one cell a=%v b=%v: %v, want %v", tc.a, tc.b, c.Part, tc.want)
		}
	}
	// two points in one braille cell, each series in front at one: both's
	if c := Chart([]float64{3, 0}, []float64{0, 3}, 3, 1, 1, StyleBraille)[0][0]; c.Part != ChartBoth {
		t.Errorf("crossed fronts: %v", c.Part)
	}
	// a gap in one series: the other owns its whole column
	rows := Chart([]float64{7, 7}, []float64{gap, gap}, 7, 1, 2, StyleBraille)
	if rows[0][0].Part != ChartA || rows[1][0].Part != ChartA {
		t.Errorf("B a gap: %v %v", rows[0][0].Part, rows[1][0].Part)
	}
}

// The invariant, at every width and height: a point's lit levels are exactly
// 0 up to its own (no hole in a column, none above it), a gap's none.
func TestChartAreaHasNoHoles(t *testing.T) {
	vals := []float64{0, 0, 0, 7, 0, 0, gap, gap, 2, 9, 9, 1, 0, 0, 0, 0, 4, gap, 0, 3}
	for _, style := range []string{StyleBraille, StyleBlock, StyleASCII} {
		across, sub := 1, 1
		switch style {
		case StyleBraille:
			across, sub = 2, 4
		case StyleBlock:
			sub = 2
		}
		for cols := 1; cols <= 40; cols++ {
			for rows := 1; rows <= 3; rows++ {
				out := Chart(vals, nil, 10, cols, rows, style)
				points, levels := cols*across, rows*sub
				for x := range points {
					v := chartValue(vals, x, points)
					want := -1
					if !math.IsNaN(v) {
						want = clamp(int(math.Round(v/10*float64(levels-1))), 0, levels-1)
					}
					for lv := range levels {
						fromTop := levels - 1 - lv
						lit := litAt(out[fromTop/sub][x/across], style, fromTop%sub, x%across)
						if lit != (lv <= want) {
							t.Fatalf("%s %dx%d point %d (value %v): level %d lit %v, want up to %d", style, cols, rows, x, v, lv, lit, want)
						}
					}
				}
			}
		}
	}
}

// litAt reads one dot (braille), half (block) or mark (ascii) of a cell.
func litAt(c ChartCell, style string, sub, across int) bool {
	switch style {
	case StyleBraille:
		return []rune(c.Text)[0]&brailleTop[sub][across] != 0
	case StyleBlock:
		return c.Text == Full || sub == 0 && c.Text == Upper || sub == 1 && c.Text == Spark4
	}
	return c.Text != " "
}

// pointLevels are the lit levels of each point of a one-series chart: -1 a
// point with nothing lit.
func pointLevels(out [][]ChartCell, style string, cols, rows int) []int {
	across, sub := 1, 1
	switch style {
	case StyleBraille:
		across, sub = 2, 4
	case StyleBlock:
		sub = 2
	}
	points, levels := cols*across, rows*sub
	got := make([]int, points)
	for x := range points {
		got[x] = -1
		for lv := range levels {
			fromTop := levels - 1 - lv
			if litAt(out[fromTop/sub][x/across], style, fromTop%sub, x%across) {
				got[x] = lv
			}
		}
	}
	return got
}

// Connected (reviewer-codex r1 of usage-curves-connected): where samples
// are fewer than points, the points between two samples follow the line
// joining them; each sample's own first point (ChartPoint) holds its value,
// so no peak is lowered; a gap is never bridged: the point next to one holds
// its sample's value, a gap's points are blank.
func TestChartInterpolatesBetweenSamples(t *testing.T) {
	// a spike: 3 samples over 6 points, two rows (levels 0 to 7)
	if got := pointLevels(Chart([]float64{0, 7, 0}, nil, 7, 3, 2, StyleBraille), StyleBraille, 3, 2); fmt.Sprint(got) != "[0 4 7 4 0 0]" {
		t.Errorf("spike: %v, want the ramp [0 4 7 4 0 0]", got)
	}
	// a gap on each side of a value: no line into or out of it
	if got := pointLevels(Chart([]float64{7, gap, 7, 0}, nil, 7, 4, 2, StyleBraille), StyleBraille, 4, 2); fmt.Sprint(got) != "[7 7 -1 -1 7 4 0 0]" {
		t.Errorf("gaps: %v, want [7 7 -1 -1 7 4 0 0]", got)
	}
	// a non-integer ratio: every sample's anchor holds its exact level
	vals := []float64{0, 7, 2, 7, 0, 5, 7}
	for cols := 4; cols <= 23; cols++ {
		got := pointLevels(Chart(vals, nil, 7, cols, 2, StyleBraille), StyleBraille, cols, 2)
		for i, v := range vals {
			if x := ChartPoint(i, len(vals), cols*2); cols*2 > len(vals) && got[x] != int(v) {
				t.Errorf("%d cols: sample %d (%v) at its point %d is level %d", cols, i, v, x, got[x])
			}
		}
	}
	// as many points as samples, or fewer: unchanged, each the highest of its span
	if got := pointLevels(Chart([]float64{0, 7, 0, 0, 7, 0}, nil, 7, 3, 2, StyleBraille), StyleBraille, 3, 2); fmt.Sprint(got) != "[0 7 0 0 7 0]" {
		t.Errorf("one sample a point: %v", got)
	}
}

// The connected-area invariant (usage-curves-connected r2), checked apart
// from chartValue over every style, width (1 to 60 cells) and height (1 to
// 3 rows), on series of steep steps, spikes, plateaus and gaps:
//   - samples at least the points: each point is its span's highest sample;
//   - fewer samples: each sample's own point (ChartPoint) is its exact
//     level; every point between two finite neighbours lies within one
//     level of the straight line joining their points (no step, no
//     plateau, also inside a braille cell and across cells); a point
//     before a gap or after the last sample is its sample's level; a gap's
//     points are blank;
//   - every lit point is lit from the bottom (pointLevels reads the top lit
//     level; TestChartAreaHasNoHoles holds the column whole), so two
//     neighbouring finite points always touch.
func TestChartConnectedInvariant(t *testing.T) {
	series := [][]float64{
		{0, 10, 0},
		{10, 0, 10, 0, 10},
		{0, 0, 10, 10, 0, 0},
		{10, gap, 10, 0, gap, gap, 0, 10},
		{gap, 5, gap},
		{3},
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 10},
	}
	seed := uint32(7)
	for range 4 { // pseudo-random series with gaps, the same each run
		var s []float64
		for range 13 {
			seed = seed*1664525 + 1013904223
			v := float64(seed>>24) / 255 * 10
			if seed%7 == 0 {
				v = gap
			}
			s = append(s, v)
		}
		series = append(series, s)
	}
	for _, vals := range series {
		n := len(vals)
		for _, style := range []string{StyleBraille, StyleBlock, StyleASCII} {
			across, sub := 1, 1
			switch style {
			case StyleBraille:
				across, sub = 2, 4
			case StyleBlock:
				sub = 2
			}
			for cols := 1; cols <= 60; cols++ {
				for rows := 1; rows <= 3; rows++ {
					points, levels := cols*across, rows*sub
					lvl := func(v float64) float64 { return v / 10 * float64(levels-1) }
					got := pointLevels(Chart(vals, nil, 10, cols, rows, style), style, cols, rows)
					where := func(x int) string {
						return fmt.Sprintf("%v %s %dx%d point %d: level %d", vals, style, cols, rows, x, got[x])
					}
					if points <= n {
						for x := range points {
							want := -1
							if v := spanMax(vals, x, points); !math.IsNaN(v) {
								want = int(math.Round(lvl(v)))
							}
							if got[x] != want {
								t.Fatalf("%s, want its span's highest %d", where(x), want)
							}
						}
						continue
					}
					for x := range points {
						i := x * n / points
						a := ChartPoint(i, n, points)
						v := vals[i]
						switch {
						case math.IsNaN(v):
							if got[x] != -1 {
								t.Fatalf("%s, want a gap's blank", where(x))
							}
						case x == a:
							if got[x] != int(math.Round(lvl(v))) {
								t.Fatalf("%s, want sample %d's exact %v", where(x), i, math.Round(lvl(v)))
							}
						case i+1 >= n || math.IsNaN(vals[i+1]):
							if got[x] != int(math.Round(lvl(v))) {
								t.Fatalf("%s, want its sample's level (no line into a gap or past the end)", where(x))
							}
						default:
							b := ChartPoint(i+1, n, points)
							line := lvl(v) + (lvl(vals[i+1])-lvl(v))*float64(x-a)/float64(b-a)
							if math.Abs(float64(got[x])-line) > 1 {
								t.Fatalf("%s, want within one level of the line's %.2f (samples %d and %d)", where(x), line, i, i+1)
							}
						}
					}
				}
			}
		}
	}
}
