package main

import (
	"slices"
	"testing"
)

// Every zone of the shell's layout lies on the screen, no two overlap, and
// every row of the screen belongs to a zone.
func TestShellLayoutTiles(t *testing.T) {
	for _, size := range [][2]int{{60, 20}, {80, 24}, {120, 30}, {140, 40}, {30, 6}, {79, 24}, {119, 30}, {120, 14}, {200, 60}} {
		for _, c := range []shellCounts{{Agents: 0}, {Agents: 6}, {Agents: 30}, {Agents: 4, Composing: true}} {
			for _, view := range narrowPanels {
				l := shellLayoutFor(size[0], size[1], c, view, PanelNow)
				if l.Tier == TierTooSmall {
					t.Fatalf("%v: too small", size)
				}
				zones := []Rect{l.Header, l.Tabs, l.ForYou, l.Agents, l.Lower, l.Input, l.Footer}
				cover := make([][]bool, size[1])
				for y := range cover {
					cover[y] = make([]bool, size[0])
				}
				for _, z := range zones {
					for y := z.Y; y < z.Y+z.H; y++ {
						for x := z.X; x < z.X+z.W; x++ {
							if x < 0 || y < 0 || x >= size[0] || y >= size[1] {
								t.Fatalf("%v %+v: zone %+v off screen", size, c, z)
							}
							if cover[y][x] {
								t.Fatalf("%v %+v view %d: zones overlap at %d,%d: %+v", size, c, view, x, y, l)
							}
							cover[y][x] = true
						}
					}
				}
				for y := range cover {
					if !cover[y][0] {
						t.Errorf("%v %+v view %d: row %d belongs to no zone: %+v", size, c, view, y, l)
						break
					}
				}
			}
		}
	}
}

func TestShellLayoutTiers(t *testing.T) {
	c := shellCounts{Agents: 6}
	for _, tc := range []struct {
		w, h int
		tier Tier
	}{{60, 20, TierNarrow}, {80, 24, TierMedium}, {120, 30, TierWide}, {140, 40, TierWide}} {
		l := shellLayoutFor(tc.w, tc.h, c, PanelForYou, PanelActivity)
		if l.Tier != tc.tier {
			t.Errorf("%dx%d: tier %d, want %d", tc.w, tc.h, l.Tier, tc.tier)
		}
		if tc.tier != TierNarrow && l.Header.H != 2 {
			t.Errorf("%dx%d: header %d lines, want 2", tc.w, tc.h, l.Header.H)
		}
	}
	// Wide and medium: no For you (busmon-future §4.3); Agents the whole
	// width, the tabbed panel keeps its rows.
	for _, size := range [][2]int{{140, 30}, {80, 24}} {
		l := shellLayoutFor(size[0], size[1], c, PanelNow, PanelNow)
		if l.ForYou != (Rect{}) || l.Agents.X != 0 || l.Agents.W != size[0] || l.Active != PanelNow || slices.Contains(l.Visible, PanelForYou) {
			t.Errorf("%v: %+v", size, l)
		}
	}
	// Narrow: one view at a time, Now first; an unknown view, or For you,
	// falls back to it.
	for _, v := range []PanelID{PanelID(99), PanelForYou} {
		if l := shellLayoutFor(60, 20, c, v, PanelActivity); l.Active != PanelNow || l.Lower.H == 0 {
			t.Errorf("narrow default view from %d: %+v", v, l)
		}
	}
}
