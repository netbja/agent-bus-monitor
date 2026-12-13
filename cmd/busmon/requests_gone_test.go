package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// busmon-kanban PR4 (the person's board feedback, item 4): the Requests
// view is gone. r and F2 no longer open the Board with the filter all, and
// the palette has no /requests; every open thread stays one f away (f all).
func TestRequestsViewGone(t *testing.T) {
	pinLocal(t)
	m := nowShell(t, 140, 40)
	m = keys(t, m, '3')
	for _, k := range []any{'r', tea.Key{Code: tea.KeyF2}} {
		if n := keys(t, m, k); n.ui.now.filter != "" || n.ui.focus != PanelActivity {
			t.Errorf("%v: focus %v filter %q, want nothing done", k, n.ui.focus, n.ui.now.filter)
		}
	}
	p := keys(t, m, kCtrlP)
	if screen := p.grid().plain(); strings.Contains(screen, "/requests") {
		t.Errorf("the palette still lists /requests:\n%s", screen)
	}
	p = typeText(t, p, "requests")
	if p = keys(t, p, kEnter); p.ui.now.filter == "all" {
		t.Error("/requests still sets the filter all")
	}
	help := plainOf(helpText()) // the whole help, past the first screen
	if strings.Contains(help, "F2") || strings.Contains(help, "/requests") {
		t.Error("help still names F2 or /requests")
	}
	if !strings.Contains(help, "f all") { // what F2 did, now typed: help says how
		t.Error("help does not say f all shows every open thread")
	}
}

// f all on the Board shows the threads between agents that the default
// filter hides: what r and F2 did, typed (the old ActRequests' one behaviour).
func TestBoardFilterAllTyped(t *testing.T) {
	pinLocal(t)
	m := reqShell(t, 140, 40, nil)
	m = keys(t, m, kEsc) // the fixture opens on the filter all: esc ends it
	if m.ui.now.filter != "" {
		t.Fatalf("esc left the filter %q", m.ui.now.filter)
	}
	before := m.grid().plain()
	m = keys(t, m, 'f')
	m = typeText(t, m, "all")
	m = keys(t, m, kEnter)
	after := m.grid().plain()
	if m.ui.now.filter != "all" || m.ui.focus != PanelNow {
		t.Fatalf("f all: focus %v filter %q", m.ui.focus, m.ui.now.filter)
	}
	if strings.Count(after, "·") <= strings.Count(before, "·") || after == before {
		t.Errorf("f all shows no more than the default filter:\nbefore\n%s\nafter\n%s", before, after)
	}
}
