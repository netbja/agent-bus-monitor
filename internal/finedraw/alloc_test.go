package finedraw

import (
	"slices"
	"testing"

	"github.com/rivo/uniseg"
)

// Alloc (board-plan-refinements §6.1, plan-lifecycle r7 §B10.1): cells in
// proportion to each count, at least one for a non-empty count, none for an
// empty one, the largest remainders taking what is left, total = width.
func TestAlloc(t *testing.T) {
	for _, c := range []struct {
		counts []int
		width  int
		want   []int
	}{
		{[]int{0, 0, 6, 0, 0, 8, 15}, 40, []int{0, 0, 8, 0, 0, 11, 21}},
		{[]int{1, 0, 0, 0, 0, 0, 28}, 10, []int{1, 0, 0, 0, 0, 0, 9}}, // P6: 29 tasks on ten cells
		{[]int{1, 1, 1}, 40, []int{14, 13, 13}},                       // equal remainders: the lowest index first
		{[]int{0, 0, 0}, 10, []int{0, 0, 0}},                          // nothing: no cell
		{[]int{5, 1, 1, 1}, 3, []int{1, 1, 1, 0}},                     // more stages than cells: the largest first, then the order
		{[]int{2}, 0, []int{0}},
	} {
		got := Alloc(c.counts, c.width)
		if !slices.Equal(got, c.want) {
			t.Errorf("Alloc(%v, %d) = %v, want %v", c.counts, c.width, got, c.want)
		}
	}
	// The rule, over many shapes: total = width, a cell for each non-empty count when they fit.
	for total := 1; total <= 40; total++ {
		for _, w := range []int{10, 40} {
			counts := []int{total / 7, 0, total / 3, total % 3, 0, total / 5, total - total/7 - total/3 - total%3 - total/5}
			got, sum := Alloc(counts, w), 0
			for i, n := range got {
				sum += n
				if counts[i] == 0 && n != 0 || counts[i] > 0 && n == 0 {
					t.Errorf("Alloc(%v, %d) = %v: cell %d", counts, w, got, i)
				}
			}
			if sum != w {
				t.Errorf("Alloc(%v, %d) = %v: total %d", counts, w, got, sum)
			}
		}
	}
	for _, g := range []string{Shade3, Shade2} {
		if uniseg.StringWidth(g) != 1 {
			t.Errorf("%q not one cell", g)
		}
	}
}
