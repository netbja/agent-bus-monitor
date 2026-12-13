package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// busmon-three-tabs §9, the migration table: each row of the left column
// that names a key or an act is pressed in its new place, and the act is
// checked. The rows whose new place is a later step are listed with it:
// Triage's c picker (step 4, the Board's resend, cancel and reassign),
// Activity's chips and t (step 6, the Requests' o and Activity's quick
// filters), the Plan side pane (step 5, Work's NEXT and IDEAS).
func TestMigrationTable(t *testing.T) {
	pinLocal(t)
	type world struct {
		m  Model
		fw *fakeWriter
	}
	now := func(t *testing.T) world { // Now's sections: a row in each (nowSnap)
		return world{m: keys(t, nowShell(t, 160, 45), '1')}
	}
	reqs := func(t *testing.T) world { // Now with every thread, a writer, tracked requests to set (priorityShell)
		fw := &fakeWriter{}
		return world{m: priorityShell(t, fw), fw: fw}
	}
	sel := func(w *world, key string) {
		t.Helper()
		if w.m.selectCardKey(key); w.m.lists.now.Selected() != key {
			t.Fatalf("no row %q: %v", key, rowKeys(w.m))
		}
	}
	rows := []struct {
		was, now string
		world    func(*testing.T) world
		act      func(t *testing.T, w *world)
	}{
		{"Board d done", "Now d, the Done section", now, func(t *testing.T, w *world) {
			if w.m = keys(t, w.m, 'd'); !w.m.ui.now.done {
				t.Fatal("d: Done not shown")
			}
			if w.m = keys(t, w.m, 'd'); w.m.ui.now.done {
				t.Fatal("d again: Done still shown")
			}
		}},
		{"Board enter: diagnostics or the task page", "the drawer, then v", now, func(t *testing.T, w *world) {
			sel(w, "task:spec-review")
			if w.m = keys(t, w.m, kEnter); w.m.ui.now.drawer != "task:spec-review" {
				t.Fatalf("enter: drawer %q", w.m.ui.now.drawer)
			}
			if w.m = keys(t, w.m, 'v'); w.m.rd.top() == nil || w.m.rd.top().kind != ovRequest {
				t.Fatalf("v: page %+v", w.m.rd.top())
			}
		}},
		{"Board, Work and Requests y", "Now y", now, func(t *testing.T, w *world) {
			sel(w, "task:spec-review")
			if w.m = keys(t, w.m, 'y'); !strings.Contains(w.m.ui.flash, "copied") {
				t.Fatalf("y: flash %q", w.m.ui.flash)
			}
		}},
		{"compose chip [board: task]", "[task: <id>] from a Now row", reqs, func(t *testing.T, w *world) {
			sel(w, "task:solo")
			w.m = keys(t, w.m, 'I', kCtrlO)
			if c := w.m.ui.compose; c == nil || c.chip == nil || c.chip.label != "[task: solo]" {
				t.Fatalf("ctrl+o in the compose window: %+v", c)
			}
		}},
		{"the between-agents filter, Work's Between line", "Now f between", now, func(t *testing.T, w *world) {
			w.m = keys(t, w.m, 'f')
			w.m = typeText(t, w.m, "between")
			if w.m = keys(t, w.m, kEnter); w.m.ui.now.filter != "between" || w.m.ui.focus != PanelNow {
				t.Fatalf("f between: filter %q focus %v", w.m.ui.now.filter, w.m.ui.focus)
			}
		}},
		{"Work, Requests + and - on a request row", "Now + -", reqs, func(t *testing.T, w *world) {
			sel(w, "task:solo")
			w.m = keyRun(t, w.m, '+')
			w.m = keyRun(t, w.m, '-')
			if got := w.fw.priorities(); !slices.Equal(got, []string{"priority solo high charlie", "priority solo normal charlie"}) {
				t.Fatalf("+ -: %v", got)
			}
		}},
		{"Work's decide chip click", "Now's first Needs you row", now, func(t *testing.T, w *world) {
			w.m = keys(t, w.m, '3')
			w.m.selectNowNeedsYou()
			r, ok := w.m.nowRowByKey(w.m.lists.now.Selected())
			if w.m.ui.focus != PanelNow || !ok || r.Section != nowNeedsYou {
				t.Fatalf("decide: focus %v row %+v", w.m.ui.focus, r)
			}
		}},
		{"Requests d, with y, closes untracked threads", "Now x, with y", reqs, func(t *testing.T, w *world) {
			closed := false
			for _, k := range rowKeys(w.m) {
				if !strings.HasPrefix(k, "thr:") {
					continue
				}
				n := w.m
				n.selectCardKey(k)
				n, cmd := pressCmd(t, keys(t, n, 'x'), 'y')
				run(t, n, cmd)
				if strings.Contains(sentBy(w.fw), "close ") {
					closed = true
					break
				}
			}
			if !closed {
				t.Fatalf("x then y on every thread row closed none: %s", sentBy(w.fw))
			}
		}},
		{"Requests F2, r", "Now, the filter all", now, func(t *testing.T, w *world) {
			for _, k := range []any{'r', tea.Key{Code: tea.KeyF2}} {
				n := keys(t, keys(t, w.m, '3'), k)
				if n.ui.focus != PanelNow || n.ui.now.filter != "all" {
					t.Fatalf("%v: focus %v filter %q", k, n.ui.focus, n.ui.now.filter)
				}
			}
		}},
		{"Requests enter on a notice group", "f notices, then enter", reqs, func(t *testing.T, w *world) {
			w.m = keys(t, w.m, kEsc, 'f') // esc ends r's filter all: f edits the filter in place
			w.m = typeText(t, w.m, "notices")
			w.m = keys(t, w.m, kEnter)
			if w.m.ui.now.filter != "notices" {
				t.Fatalf("f notices: filter %q", w.m.ui.now.filter)
			}
			for _, k := range rowKeys(w.m) {
				if r, ok := w.m.nowRowByKey(k); ok && r.Notice {
					w.m.selectCardKey(k)
					if w.m = keys(t, w.m, kEnter); w.m.ui.now.drawer != k {
						t.Fatalf("enter on notice %s: drawer %q", k, w.m.ui.now.drawer)
					}
					return
				}
			}
			t.Fatalf("f notices shows no notice row: %v", rowKeys(w.m))
		}},
		{"Requests /retro on the selected row", "/retro on the selected Now row", nil, nil}, // TestPaletteRetro
		{"Plan V, the Releases column", "Plan V", now, func(t *testing.T, w *world) {
			w.m = keys(t, w.m, '2')
			before := w.m.releasesShown()
			if w.m = keys(t, w.m, 'V'); w.m.releasesShown() == before {
				t.Fatalf("V: releases shown %v, unchanged", before)
			}
		}},
		{"Triage T", "T jumps to the first For you card (busmon-kanban §2)", now, func(t *testing.T, w *world) {
			if w.m = keys(t, w.m, 'T'); w.m.rd.open() || w.m.ui.focus != PanelNow || w.m.ui.now.col != boardForYou {
				t.Fatalf("T: reader %v focus %v column %v", w.m.rd.open(), w.m.ui.focus, w.m.ui.now.col)
			}
		}},
		{"Recap R", "R: Activity on the since-left filter, no window (busmon-kanban §6)", now, func(t *testing.T, w *world) {
			if w.m = keys(t, w.m, 'R'); w.m.rd.open() || !strings.Contains(w.m.grid().plain(), "filter: since-left") {
				t.Fatalf("R: reader %v, screen:\n%s", w.m.rd.open(), w.m.grid().plain())
			}
		}},
		{"1-4, 1-6 at narrow", "1-3, 1-5 at narrow", nil, nil}, // TestThreeTabsKeys
	}
	for _, r := range rows {
		t.Run(r.was, func(t *testing.T) {
			if r.act == nil {
				return // its own test, named beside the row
			}
			w := r.world(t)
			r.act(t, &w)
		})
	}
}
