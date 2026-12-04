package main

import (
	"maps"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// betweenShell is the fixture shell at 140×40 whose board holds a request
// between agents, one the person sent, one owed to the person and a plain task.
func betweenShell(t *testing.T) Model {
	t.Helper()
	m := shellWith(t, 140, 40, shellConfig{}, false)
	snap := m.snap
	snap.board = maps.Clone(snap.board)
	req := func(from, to string) *bus.RequestInfo {
		return &bus.RequestInfo{ID: "1-0", From: from, Target: to, CreatedAt: shellNow.Add(-time.Minute).UnixMilli()}
	}
	at := shellNow.Add(-time.Minute).Unix()
	snap.board["agents-only"] = bus.BoardEntry{Owner: "coder", State: "requested", Updated: at, Request: req("master", "coder")}
	snap.board["from-person"] = bus.BoardEntry{Owner: "coder", State: "requested", Updated: at, Request: req("charlie", "coder")}
	snap.board["to-person"] = bus.BoardEntry{Owner: "charlie", State: "requested", Updated: at, Request: req("master", "charlie")}
	return step(t, m, pollMsg{snap: snap, at: shellNow})
}

// d, o, + and - mean the same in the sub-view whatever opened it: o folds
// alike, and + aims at the same request.
func TestRequestsKeysSameFromEveryOrigin(t *testing.T) {
	pinLocal(t)
	var folded []bool
	var targets []string
	for _, tab := range []rune{'2', '3', '1'} {
		m := keys(t, keys(t, betweenShell(t), tab), 'r')
		folded = append(folded, keys(t, m, 'o').ui.reqOpen.folded)
		m.lists.requests.Select("req:agents-only")
		r, why := m.priorityTarget()
		targets = append(targets, r.Task+"|"+why)
		for _, k := range []rune{'d', 'o', '+', '-'} {
			if a := lookup(ModeShell, PanelRequests, m.layout.Tier, Key{Code: keyRune, Rune: k}); a == ActNone {
				t.Fatalf("%c unbound in the sub-view", k)
			}
		}
	}
	if folded[0] != folded[1] || folded[1] != folded[2] || targets[0] != targets[1] || targets[1] != targets[2] {
		t.Fatalf("by origin: o %v, + %q", folded, targets)
	}
}

var kF2 = tea.Key{Code: tea.KeyF2}
