package finedraw

import (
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
// sample, its height on the shared zero-based scale: the top value on the
// top dot, a zero on the bottom one (a measured zero shows), a gap no dot.
func TestChartBrailleDots(t *testing.T) {
	// 1 row, 2 cells: 4 x points, 4 levels (0..3) on top 3
	rows := Chart([]float64{3, 0, gap, 2}, nil, 3, 2, 1, StyleBraille)
	if len(rows) != 1 || len(rows[0]) != 2 {
		t.Fatalf("shape %v", rows)
	}
	// cell 0: left at level 3 (top dot, bit 0), right at level 0 (bottom, bit 7)
	if got := []rune(rows[0][0].Text)[0]; got != 0x2800|0x01|0x80 {
		t.Errorf("cell 0 %U", got)
	}
	// cell 1: left a gap (no dot), right level 2 (second from top on the right, bit 4)
	if got := []rune(rows[0][1].Text)[0]; got != 0x2800|0x10 {
		t.Errorf("cell 1 %U", got)
	}
	if rows[0][0].Part != ChartA || rows[0][1].Part != ChartA {
		t.Errorf("parts %v %v, want series A's", rows[0][0].Part, rows[0][1].Part)
	}
}

// Every bit position, from the spec's table: left column top to bottom
// [0,1,2,6], right [3,4,5,7]; rows stack, top row first.
func TestChartBrailleBits(t *testing.T) {
	want := map[int][2]rune{0: {0x40, 0x80}, 1: {0x04, 0x20}, 2: {0x02, 0x10}, 3: {0x01, 0x08}}
	for lv, bits := range want {
		rows := Chart([]float64{float64(lv), float64(lv)}, nil, 3, 1, 1, StyleBraille)
		if got := []rune(rows[0][0].Text)[0]; got != 0x2800|bits[0]|bits[1] {
			t.Errorf("level %d: %U, want %U", lv, got, 0x2800|bits[0]|bits[1])
		}
	}
	// two rows: 8 levels; level 7 is the top row's top dot, level 0 the bottom row's bottom one
	rows := Chart([]float64{7, 0}, nil, 7, 1, 2, StyleBraille)
	if top, bot := []rune(rows[0][0].Text)[0], []rune(rows[1][0].Text)[0]; top != 0x2800|0x01 || bot != 0x2800|0x80 {
		t.Errorf("two rows: top %U bottom %U", top, bot)
	}
}

// One foreground per cell: a cell holding both series' dots is ChartBoth,
// its mask the two combined; a cell of one series is that series'; an empty
// cell is blank and keeps its width (U+2800).
func TestChartOverlap(t *testing.T) {
	rows := Chart([]float64{3, gap, 3, gap}, []float64{0, gap, gap, gap}, 3, 2, 1, StyleBraille)
	c0, c1 := rows[0][0], rows[0][1]
	if c0.Part != ChartBoth || []rune(c0.Text)[0] != 0x2800|0x01|0x40 {
		t.Errorf("overlap %v %U", c0.Part, []rune(c0.Text)[0])
	}
	if c1.Part != ChartA || []rune(c1.Text)[0] != 0x2800|0x01 {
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
// several points.
func TestChartResample(t *testing.T) {
	rows := Chart([]float64{0, 3, gap, gap, 1, gap, 0, 0}, nil, 3, 1, 1, StyleBraille) // 8 samples -> 2 points of 4
	if got := []rune(rows[0][0].Text)[0]; got != 0x2800|0x01|0x20 {
		t.Errorf("down-sampled %U", got)
	}
	up := Chart([]float64{3, 0}, nil, 3, 2, 1, StyleBraille) // 2 samples -> 4 points
	if got := cellsText(up)[0]; got != string([]rune{0x2800 | 0x09, 0x2800 | 0xC0}) {
		t.Errorf("up-sampled %q", got)
	}
}

// The fallbacks keep the geometry: block draws one point per cell on two
// half-cells (▀ ▄, █ for both halves), ascii one point per cell and row
// (* series A, o series B, # both); a blank cell is a space.
func TestChartFallbacks(t *testing.T) {
	blk := Chart([]float64{1, 0, gap}, []float64{gap, 0, gap}, 1, 3, 1, StyleBlock)
	if got := cellsText(blk)[0]; got != "▀▄ " {
		t.Errorf("block %q", got)
	}
	if blk[0][1].Part != ChartBoth {
		t.Errorf("block overlap %v", blk[0][1].Part)
	}
	both := Chart([]float64{1}, []float64{0}, 1, 1, 1, StyleBlock)
	if both[0][0].Text != "█" || both[0][0].Part != ChartBoth {
		t.Errorf("block both halves %+v", both[0][0])
	}
	asc := Chart([]float64{1, 0, gap}, []float64{gap, 0, 1}, 1, 3, 2, StyleASCII)
	if got := cellsText(asc); got[0] != "* o" || got[1] != " # " {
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
// levels is the top dot, 2.4 the one below.
func TestChartRoundsToNearestLevel(t *testing.T) {
	rows := Chart([]float64{2.6, 2.4}, nil, 3, 1, 1, StyleBraille)
	if got := []rune(rows[0][0].Text)[0]; got != 0x2800|0x01|0x10 {
		t.Errorf("%U, want left top dot and right second dot", got)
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
	if top, bot := []rune(br[0][0].Text)[0], []rune(br[1][0].Text)[0]; top != 0x2800|0x01 || bot != 0x2800|0x80 {
		t.Errorf("braille: top %U bottom %U", top, bot)
	}
	blk := Chart([]float64{9}, []float64{-4}, 3, 1, 2, StyleBlock)
	if got := cellsText(blk); got[0] != Upper || got[1] != Spark4 {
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
