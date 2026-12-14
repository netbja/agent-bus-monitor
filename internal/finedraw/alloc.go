package finedraw

import "math"

// The segmented bar's shades (board-plan-refinements §6.1): Full, Shade3,
// Shade2 and Empty are four stages' cells.
const (
	Shade3 = "▓" // dark shade
	Shade2 = "▒" // medium shade
)

// Alloc shares width cells among counts (the segmented bar, plan-lifecycle
// r7 §B10.1): in proportion, at least one cell for a non-empty count and none
// for an empty one, the largest remainders taking the cells left, the total
// width. With more non-empty counts than cells, the largest counts get one
// each, ties to the lower index. Equal remainders go to the lower index.
func Alloc(counts []int, width int) []int {
	out := make([]int, len(counts))
	total, nonEmpty := 0, 0
	for _, n := range counts {
		if n > 0 {
			total += n
			nonEmpty++
		}
	}
	if total == 0 || width <= 0 {
		return out
	}
	if nonEmpty > width {
		for range width {
			best := -1
			for i, n := range counts {
				if n > 0 && out[i] == 0 && (best < 0 || n > counts[best]) {
					best = i
				}
			}
			out[best] = 1
		}
		return out
	}
	q := make([]float64, len(counts))
	sum := 0
	for i, n := range counts {
		if n <= 0 {
			continue
		}
		q[i] = float64(n) * float64(width) / float64(total)
		out[i] = max(1, int(math.Floor(q[i])))
		sum += out[i]
	}
	for sum > width { // the at-least-one rule overspent: take from the most over-allotted
		best := -1
		for i := range counts {
			if out[i] > 1 && (best < 0 || float64(out[i])-q[i] > float64(out[best])-q[best]) {
				best = i
			}
		}
		out[best]--
		sum--
	}
	for sum < width { // the largest remainders
		best := -1
		for i, n := range counts {
			if n > 0 && (best < 0 || q[i]-float64(out[i]) > q[best]-float64(out[best])) {
				best = i
			}
		}
		out[best]++
		sum++
	}
	return out
}
