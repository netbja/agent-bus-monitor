package main

import (
	"strings"
	"testing"
)

// busmon-kanban §2: T is the jump to the first For you card (kanban5_test.go);
// its key, its footer place and its help stay.

var kT = 'T'

func TestTriageKey(t *testing.T) {
	if lookup(ModeShell, PanelNow, TierWide, Key{Code: keyRune, Rune: 'T'}) != ActTriage {
		t.Fatal("T is not triage on the main screen")
	}
	if lookup(ModeShellAsk, PanelNow, TierWide, Key{Code: keyRune, Rune: 'n'}) == ActNextItem {
		t.Fatal("n on an ask page still steps a walk")
	}
	m := rowsFixture(t, false, false)
	for _, w := range []int{140} { // the Board's own keys come before it: a narrow footer drops T
		f := footerHintsOn(ModeShell, PanelNow, TierNarrow, w, nil, m.shellHint).text()
		if !strings.Contains(f, "T inbox") || strings.Index(f, "enter") > strings.Index(f, "T inbox") {
			t.Fatalf("width %d: T is kept, after enter: %q", w, f)
		}
	}
	var help string
	for _, l := range helpText() {
		help += l.text() + "\n"
	}
	if !strings.Contains(help, "the chat on master at the oldest open card") || !strings.Contains(help, "not t, the tour") {
		t.Fatal("F1 does not list T beside t")
	}
}

// foureyes (busmon-queue-strip): the screen after a header click is already
// the refreshed one.
func TestHeaderClickRefreshes(t *testing.T) {
	for _, hit := range []headerHit{hitUnread, hitHealth, hitInbox} {
		m := stripFixture(t)
		x, y := chipX(t, m, hit)
		m = clickAt(t, m, x, y)
		got := m.grid().plain()
		m.refresh()
		if want := m.grid().plain(); got != want {
			t.Fatalf("hit %d: the screen was not refreshed after the click", hit)
		}
	}
}

func TestTourListsTriage(t *testing.T) {
	for _, p := range tourBook {
		for _, b := range p.blocks {
			for _, r := range b.rows {
				for _, c := range r.cell {
					if c.key != nil && c.key.act == ActTriage {
						if p.since < 3 { // the triage row arrived in version 3
							t.Fatalf("page %q since %d: want at least 3 so the T row is seen", p.title, p.since)
						}
						return
					}
				}
			}
		}
	}
	t.Fatal("no tour row for T")
}

func sent(tgt string, errs ...error) sendResultMsg {
	return sendResultMsg{plan: sendPlan{result: sendSent, tgt: tgt, body: "ok", directed: true}, errs: errs, window: true}
}
