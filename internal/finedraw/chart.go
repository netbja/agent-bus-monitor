package finedraw

import "math"

// The Usage overview's area chart (busmon-usage MASTER.md, Rendering; the
// person's "Connected area", usage-curves-connected): two series on one
// zero-based scale, one point per sample filled from the bottom up to its
// height, so neighbouring points join into one area, braille dots in
// fine (two columns by four rows a cell), half blocks in basic, ascii
// marks in ascii. A NaN sample is a gap (no coverage: no point); a zero is
// a point on the bottom (measured inactivity). Where both areas reach a dot,
// the smaller one is in front and owns it (a tie both own it), so output
// under input keeps its colour. The caller colours each cell by its Part:
// one foreground per cell, their marks combined; a cell holding both
// series' dots takes the front series' colour, ChartBoth (its neutral
// colour) when both are in front there (a tie, or crossed fronts).

// ChartPart is a chart cell's colour.
type ChartPart int

const (
	ChartBlank ChartPart = iota // no point
	ChartA                      // series A's points only (input)
	ChartB                      // series B's points only (output)
	ChartBoth                   // both series' points
)

// ChartCell is one cell of a chart.
type ChartCell struct {
	Text string
	Part ChartPart
}

// brailleTop are the dots of a braille cell by row from the top: left
// column bits 0,1,2,6, right 3,4,5,7.
var brailleTop = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// Chart draws a and b (b may be nil) on 0..top into rows lines of cols
// cells, top line first, in style (StyleBraille, StyleBlock, StyleASCII).
// Braille gives each cell two points across and four levels; block one
// point and two levels (▀ ▄, █ for both halves); ascii one point and one
// level (* A, o B, # both). The samples are spread over the points: a point
// spanning several samples takes their highest (gaps ignored, all gaps a
// gap); a sample may span several points. top <= 0 draws every non-gap
// sample on the bottom.
func Chart(a, b []float64, top float64, cols, rows int, style string) [][]ChartCell {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	across, sub := 1, 1 // points per cell across, levels per cell down
	switch style {
	case StyleBraille:
		across, sub = 2, 4
	case StyleBlock:
		sub = 2
	}
	points, levels := cols*across, rows*sub
	// masks[r][c][s]: series s's marks in cell (r, c)
	masks := make([][][2]rune, rows)
	front := make([][][2]bool, rows) // front[r][c][s]: s owns a dot in (r, c) the other's area also reaches
	for r := range masks {
		masks[r] = make([][2]rune, cols)
		front[r] = make([][2]bool, cols)
	}
	for x := range points {
		lv := [2]int{-1, -1} // each series' level at x, -1 a gap or no series
		for s, vals := range [2][]float64{a, b} {
			if len(vals) == 0 {
				continue
			}
			v := chartValue(vals, x, points)
			if math.IsNaN(v) {
				continue
			}
			lv[s] = 0
			if top > 0 {
				lv[s] = clamp(int(math.Round(v/top*float64(levels-1))), 0, levels-1)
			}
		}
		// the area: each point lit from the bottom up to its level
		// (usage-curves-connected); a dot both areas reach is the lower
		// one's (the smaller area in front, so each keeps its colour), a
		// tie both's
		for h := range max(lv[0], lv[1]) + 1 {
			fromTop := levels - 1 - h
			r, c := fromTop/sub, x/across
			var bit rune
			switch style {
			case StyleBraille:
				bit = brailleTop[fromTop%sub][x%across]
			default:
				bit = 1 << (fromTop % sub) // block: 1 the upper half, 2 the lower; ascii: 1
			}
			for s := range 2 {
				o := 1 - s
				if lv[s] >= h && (lv[o] < h || lv[s] <= lv[o]) {
					masks[r][c][s] |= bit
					front[r][c][s] = front[r][c][s] || lv[o] >= h
				}
			}
		}
	}
	out := make([][]ChartCell, rows)
	for r := range out {
		out[r] = make([]ChartCell, cols)
		for c := range out[r] {
			m := masks[r][c]
			part := ChartBlank
			f := front[r][c]
			switch {
			case m[0] != 0 && m[1] != 0 && f[0] != f[1]: // the front series' colour
				part = ChartA
				if f[1] {
					part = ChartB
				}
			case m[0] != 0 && m[1] != 0:
				part = ChartBoth
			case m[0] != 0:
				part = ChartA
			case m[1] != 0:
				part = ChartB
			}
			out[r][c] = ChartCell{Text: chartGlyph(style, m[0]|m[1], part), Part: part}
		}
	}
	return out
}

// ChartPoint is the first of points whose span (spanMax's) holds sample i
// of n: where Chart draws it.
func ChartPoint(i, n, points int) int {
	if n <= 0 || points <= 0 {
		return 0
	}
	for x := max(0, i*points/n-1); x < points; x++ {
		lo := x * n / points
		if hi := max((x+1)*n/points, lo+1); lo <= i && i < hi {
			return x
		}
	}
	return points - 1
}

// chartValue is point x of points' value: with at least as many samples
// as points, the highest of its span (spanMax, no peak lost); with fewer,
// the line joining its sample and the next (usage-curves-connected r1):
// each sample's first point (ChartPoint) holds its value exactly, the
// points after it go toward the next sample's, and a gap is never bridged
// (a gap's points NaN, the point before one its sample's value, as is a
// point after the last sample).
func chartValue(vals []float64, x, points int) float64 {
	n := len(vals)
	if points <= n {
		return spanMax(vals, x, points)
	}
	i := x * n / points // the one sample x's span holds
	v := vals[i]
	if math.IsNaN(v) || i+1 >= n || math.IsNaN(vals[i+1]) {
		return v
	}
	a, b := ChartPoint(i, n, points), ChartPoint(i+1, n, points)
	return v + (vals[i+1]-v)*float64(x-a)/float64(b-a)
}

// spanMax is point x of points' value: the highest of the samples it spans
// (at least one), NaN when they are all gaps.
func spanMax(vals []float64, x, points int) float64 {
	lo := x * len(vals) / points
	hi := max((x+1)*len(vals)/points, lo+1)
	v := math.NaN()
	for _, s := range vals[lo:hi] {
		if !math.IsNaN(s) && (math.IsNaN(v) || s > v) {
			v = s
		}
	}
	return v
}

// chartGlyph is a cell's text from its combined marks.
func chartGlyph(style string, mask rune, part ChartPart) string {
	switch style {
	case StyleBraille:
		return string(BrailleBlank | mask)
	case StyleBlock:
		return [4]string{" ", Upper, Spark4, Full}[mask&3]
	}
	return [4]string{" ", "*", "o", "#"}[part]
}

// NiceTop is a scale's top for a highest value of v: the first 1, 2 or 5
// times a power of ten at or above it, 0 when v is not positive.
func NiceTop(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	if p == 0 { // a subnormal v where Log10 is exact: 10^-324 underflows (reviewer-codex r2); Go's Log10 gives -308 there today
		return v
	}
	for { // never below v (reviewer-codex r1): the next power when Log10 rounds down
		for _, m := range []float64{1, 2, 5} {
			if t := m * p; t >= v {
				return t
			}
		}
		p *= 10
	}
}
