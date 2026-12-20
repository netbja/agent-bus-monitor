package main

import (
	"slices"
	"strings"
	"testing"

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
		{"Board enter: diagnostics or the task page", "the detail pane, then v", now, func(t *testing.T, w *world) {
			sel(w, "task:spec-review")
			if w.m = keys(t, w.m); w.m.ui.now.selKey != "task:spec-review" || len(w.m.boardV.pane) == 0 {
				t.Fatalf("selected: %q, %d pane lines", w.m.ui.now.selKey, len(w.m.boardV.pane))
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
			w.m = keys(t, w.m, 'I', kEsc, kCtrlO) // the window, its agent selector left (C5)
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
		{"Work's decide chip click", "the header's for-you count: master's chat (board-redesign §4.2)", now, func(t *testing.T, w *world) {
			w.m = keys(t, w.m, '3')
			if len(w.m.inboxOpen()) == 0 {
				t.Fatal("fixture: no open card in master's chat")
			}
			x, y := chipX(t, w.m, hitInbox)
			w.m = clickAt(t, w.m, x, y)
			if c := w.m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "master" {
				t.Fatalf("for you: not the chat on master: %+v", c)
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
		{"Requests F2, r", "the Board, f all (busmon-kanban PR4)", now, func(t *testing.T, w *world) {
			n := keys(t, w.m, '1', 'f')
			n = typeText(t, n, "all")
			if n = keys(t, n, kEnter); n.ui.focus != PanelNow || n.ui.now.filter != "all" {
				t.Fatalf("f all: focus %v filter %q", n.ui.focus, n.ui.now.filter)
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
					if w.m = keys(t, w.m); w.m.lists.now.Selected() != k || len(w.m.boardV.pane) == 0 { // the detail pane on it (board-redesign §3.2), in the columns or the Queue (board-v3-plan §4)
						t.Fatalf("notice %s: selected %q, %d pane lines", k, w.m.lists.now.Selected(), len(w.m.boardV.pane))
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
		{"Triage T", "T jumps to the Board's first card with an item (busmon-kanban §2, board-redesign §3.1)", now, func(t *testing.T, w *world) {
			if w.m = keys(t, w.m, 'T'); w.m.rd.open() || w.m.ui.focus != PanelNow {
				t.Fatalf("T: reader %v focus %v column %v", w.m.rd.open(), w.m.ui.focus, w.m.ui.now.col)
			}
		}},
		{"Recap R", "R: no mode any more (board-colours-no-request-mode)", nil, nil}, // TestRInTheShellIsNoMode
		{"1-4, 1-6 at narrow", "1-3, 1-4 at narrow (5 For you went, board-redesign §6)", nil, nil}, // TestThreeTabsKeys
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
