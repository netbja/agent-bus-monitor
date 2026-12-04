package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-req-header (Charlie: "Orange = ce qui t'est dû"): the header's
// orange item counts only what is owed to the person, the Requests view's
// own section, so it agrees with the tab's title; what agents owe each other
// is a muted "N between agents", no age, absent at 0.
func TestHeaderRequestsMatchTheTab(t *testing.T) {
	pinLocal(t)
	header := func(m Model) Line {
		return headerRows(m.headerData(), 230, TierWide, 2)[1] // wide enough for the discreet item, the first to go for room
	}
	find := func(l Line, sub string) (Seg, bool) {
		for _, s := range l {
			if strings.Contains(s.Text, sub) {
				return s, true
			}
		}
		return Seg{}, false
	}
	m := fixtureShell(t, 190, 50)
	cmds := reqFixture(shellNow).cmds
	cmds = append(cmds, bus.Event{ID: fmt.Sprintf("%d-0", shellNow.Add(-3*time.Hour).UnixMilli()), Kind: "cmd", Type: bus.CmdDirective,
		From: "master", Target: "charlie", Message: "which tag?"})
	m.snap.cmdHistory = cmds
	m.refresh()
	you, _, agents := requestGroups(m.requestInput()).titleCounts()
	if you == 0 || agents == 0 {
		t.Fatalf("fixture: %d for you, %d between agents", you, agents)
	}
	l := header(m)
	// One counter (requests-plan-redesign, correction 3): what the person
	// owes is in the strip's decide, no second "N requests waiting" item.
	if _, ok := find(l, "waiting"); ok {
		t.Errorf("a second owed item in the header %q", l.text())
	}
	if q := m.headerData().strip; q.decide+q.merge != m.work.youCount() || q.decide < you {
		t.Errorf("strip %+v, YOU %d, owed %d", q, m.work.youCount(), you)
	}
	between, ok := find(l, "between agents")
	if !ok || between.Text != fmt.Sprintf("%d between agents", agents) || between.Role != RoleMuted {
		t.Errorf("between item %+v, want %q muted (header %q)", between, fmt.Sprintf("%d between agents", agents), l.text())
	}
	// Nothing owed to the person: no orange item, the agents' total stays muted.
	m.snap.cmdHistory = reqFixture(shellNow).cmds
	m.snap.agents["coder"].gates = nil // the fixture's gate the person opened
	m.snap.asks = nil
	m.refresh()
	you, _, agents = requestGroups(m.requestInput()).titleCounts()
	l = header(m)
	if _, ok := find(l, "waiting"); ok || you != 0 {
		t.Errorf("%d owed: header %q still has a waiting item", you, l.text())
	}
	if _, ok := find(l, fmt.Sprintf("%d between agents", agents)); !ok {
		t.Errorf("header %q lacks %d between agents", l.text(), agents)
	}
	// Nothing at all: neither item.
	m.snap.cmdHistory = nil
	m.refresh()
	if l = header(m); strings.Contains(l.text(), "waiting") || strings.Contains(l.text(), "between agents") {
		t.Errorf("empty: header %q", l.text())
	}
}
