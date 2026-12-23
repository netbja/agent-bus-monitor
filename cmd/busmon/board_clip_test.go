package main

import (
	"fmt"
	"strings"
	"testing"
)

// foureyes r1 of r3-pr3 (F1): a column holds one-line entries (a group's
// line) beside two-line cards, each with its spacer (dev-review §A.1 rule 1), so the clip cuts at entry boundaries, never
// by row parity: whatever the height and the selection, no entry is drawn
// in part, the selected one is drawn whole, and "↓ n more" (or "↑ n more")
// counts the entries not wholly drawn on that side; at the column's end, no
// rows are left empty that the entry above would fill.
func TestBoardClipCutsAtEntries(t *testing.T) {
	group := func(k string) []boardLine {
		return []boardLine{{key: k, bar: true, card: cardOneLine}, {key: k, bar: true, card: cardSpacer}}
	}
	card := func(k string) []boardLine {
		return []boardLine{{key: k, bar: true, card: 1}, {key: k, bar: true, card: 2}, {key: k, bar: true, card: cardSpacer}}
	}
	layouts := map[string][][]boardLine{
		"group then cards":    {group("g"), card("m1"), card("m2"), card("m3"), card("m4")},
		"cards around groups": {card("a"), group("g1"), card("b"), card("c"), group("g2"), card("d")},
		"cards only":          {card("a"), card("b"), card("c"), card("d"), card("e")},
	}
	for name, entries := range layouts {
		var rows []boardLine
		var keys []string
		for _, e := range entries {
			rows = append(rows, e...)
			keys = append(keys, e[0].key)
		}
		for h := 4; h <= 18; h++ { // three rows and less: TestBoardClipShort
			for _, sel := range keys {
				for _, top0 := range []int{0, 1, 3, len(rows)} {
					top, vis, more := boardClip(rows, sel, top0, h)
					at := fmt.Sprintf("%s h=%d sel=%s top0=%d: top %d vis %d", name, h, sel, top0, top, vis)
					if len(rows) <= h {
						if top != 0 || vis != len(rows) || more != nil {
							t.Errorf("%s: all fit, want every row and no line", at)
						}
						continue
					}
					if vis > h-1 || top < 0 || top+vis > len(rows) {
						t.Fatalf("%s: the window is out of the column", at)
					}
					above, below, selIn := 0, 0, false
					for _, k := range keys {
						first, last := -1, -1
						for i, r := range rows {
							if r.key == k {
								if first < 0 {
									first = i
								}
								last = i
							}
						}
						inFirst, inLast := first >= top && first < top+vis, last >= top && last < top+vis
						switch {
						case inFirst != inLast:
							t.Errorf("%s: %s drawn in part", at, k)
						case inFirst && k == sel:
							selIn = true
						case !inFirst && last < top:
							above++
						case !inFirst:
							below++
						}
					}
					if below == 0 && top > 0 { // at the end: no room left that the entry above would fill
						prev := top - 1
						for prev > 0 && rows[prev-1].key == rows[top-1].key {
							prev--
						}
						if vis+(top-prev) <= h-1 {
							t.Errorf("%s: the entry above fits in the empty rows", at)
						}
					}
					if !selIn {
						t.Errorf("%s: the selected %s is not drawn whole", at, sel)
					}
					want := ""
					switch {
					case below > 0:
						want = fmt.Sprintf("%s %d more", GlyphDownArrow, below)
					case above > 0:
						want = fmt.Sprintf("%s %d more", GlyphUp, above)
					}
					if got := strings.TrimSpace(plainOf(more)); got != want {
						t.Errorf("%s: more %q, want %q", at, got, want)
					}
				}
			}
		}
	}
}

// A column too short for an entry and the "↓ n more" line under it draws the
// selected entry whole, its frame's borders with it, or as much of its head as
// it has rows: never a row of another entry.
func TestBoardClipShort(t *testing.T) {
	var rows []boardLine
	for _, k := range []string{"a", "b", "c"} {
		rows = append(rows, cardRows(k, nil, nil, RoleOK)...)
	}
	rows = append(rows, boardLine{key: "g", card: cardOneLine}, boardLine{key: "g", card: cardSpacer})
	for h := -1; h <= 3; h++ {
		for at, sel := range map[int]string{0: "a", 3: "b", 6: "c", 9: "g"} {
			for _, top0 := range []int{0, 4, len(rows)} {
				top, vis, more := boardClip(rows, sel, top0, h)
				want := max(0, min(h, map[string]int{"g": 2}[sel]))
				if sel != "g" {
					want = max(0, h)
				}
				if h == 3 && sel == "g" { // the group and the line under it fit
					if top > at || top+vis < at+2 || vis > h {
						t.Errorf("h=3 sel=g top0=%d: top %d vis %d, the group not whole", top0, top, vis)
					}
					continue
				}
				if vis != want || h > 0 && top != at || more != nil {
					t.Errorf("h=%d sel=%s top0=%d: top %d vis %d more %q, want top %d vis %d and no line", h, sel, top0, top, vis, plainOf(more), at, want)
				}
			}
		}
	}
}
