package main

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// busmon-three-tabs §7.2, §11 step 0 (the directive's "Where was I" paging
// bug): on a recap taller than the page, pgdn and pgup move the selection by
// the page's visible rows, home and g go to the first row, end and G to the
// last, and q closes it as on every other page; F5 and / keep their global
// meaning instead of being swallowed.
func TestRecapPaging(t *testing.T) {
	rows := []recapRow{{Section: "Agents", Title: "Agents"}}
	for i := range 80 {
		rows = append(rows, recapRow{Key: fmt.Sprintf("agent:a%02d", i), Section: "Agents", Title: fmt.Sprintf("a%02d · working", i), Selectable: true})
	}
	open := func(t *testing.T) Model {
		t.Helper()
		m := reqShell(t, 70, 24, nil)
		m.gotRecap(recapMsg{model: recapModel{Rows: rows}})
		m.maybeOpenRecap()
		if p := m.rd.top(); p == nil || p.kind != ovRecap {
			t.Fatal("the recap did not open")
		}
		return m
	}
	m := open(t)
	sel := func(m Model) int { return m.rd.top().sel }
	key := func(m Model, k any) Model { t.Helper(); return step(t, m, keyMsg(k)) }

	m = key(m, rune('g'))
	first := sel(m)
	if first != 1 {
		t.Fatalf("g: row %d, want the first selectable, 1", first)
	}
	page := m.readerRows()
	if page < 5 || page >= len(rows)/2 {
		t.Fatalf("the page shows %d rows: the fixture must be taller than two pages", page)
	}
	m = key(m, tea.Key{Code: tea.KeyPgDown})
	if got := sel(m); got != first+page {
		t.Fatalf("pgdn: row %d, want %d (a page of %d rows)", got, first+page, page)
	}
	if line := m.rd.top().recapLine; line < m.rd.top().top || line >= m.rd.top().top+page {
		t.Fatalf("pgdn: the selected line %d is off the page (top %d)", line, m.rd.top().top)
	}
	m = key(m, tea.Key{Code: tea.KeyPgDown})
	m = key(m, tea.Key{Code: tea.KeyPgUp})
	if got := sel(m); got != first+page {
		t.Fatalf("pgdn pgdn pgup: row %d, want %d", got, first+page)
	}
	m = key(m, tea.Key{Code: tea.KeyPgUp})
	m = key(m, tea.Key{Code: tea.KeyPgUp})
	if got := sel(m); got != first {
		t.Fatalf("pgup past the top: row %d, want the first, %d", got, first)
	}
	m = key(m, tea.Key{Code: tea.KeyEnd})
	if got := sel(m); got != len(rows)-1 {
		t.Fatalf("end: row %d, want the last, %d", got, len(rows)-1)
	}
	if line := m.rd.top().recapLine; line < m.rd.top().top || line >= m.rd.top().top+page {
		t.Fatalf("end: the selected line %d is off the page (top %d)", line, m.rd.top().top)
	}
	m = key(m, tea.Key{Code: tea.KeyPgDown})
	if got := sel(m); got != len(rows)-1 {
		t.Fatalf("pgdn past the end: row %d, want the last", got)
	}
	m = key(m, tea.Key{Code: tea.KeyHome})
	if got := sel(m); got != first {
		t.Fatalf("home: row %d, want %d", got, first)
	}
	m = key(m, rune('G'))
	if got := sel(m); got != len(rows)-1 {
		t.Fatalf("G: row %d, want the last", got)
	}
	m = key(m, rune('g'))
	if got := sel(m); got != first {
		t.Fatalf("g after G: row %d, want %d", got, first)
	}
	m = key(m, rune('q'))
	if p := m.rd.top(); p != nil && p.kind == ovRecap {
		t.Fatal("q did not close the recap")
	}

	// F5 and / keep their global meaning on the recap
	m = key(open(t), tea.Key{Code: tea.KeyF5})
	if p := m.rd.top(); p == nil || p.kind != ovHealth {
		t.Fatalf("F5 on the recap: %+v", p)
	}
	m = key(open(t), rune('/'))
	if m.ui.line != lineMessage || m.ui.edit != "/" {
		t.Fatalf("/ on the recap: line %v edit %q", m.ui.line, m.ui.edit)
	}
}
