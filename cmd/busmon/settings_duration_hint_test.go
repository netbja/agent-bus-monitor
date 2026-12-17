package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// settings-duration-hint (the person): a duration field being edited says
// at once, before any refusal, that s, m or h may be typed, with examples
// (d too where the key's rule takes days); every duration key on the page.
func TestDurationFieldShowsItsUnits(t *testing.T) {
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	var themed string
	page := func() Model { // a fresh page each time: its state is shared by pointer
		return press(t, step(t, settingsShell(t, getenv, &themed), tea.WindowSizeMsg{Width: 160, Height: 90}), 'C') // every row of a group in view
	}
	seen := 0
	for _, g := range page().rd.top().set.groups {
		for _, r := range g.Rows {
			k, ok := config.Lookup(r.Key)
			if !ok || k.Kind != config.Duration || !r.Editable {
				continue
			}
			seen++
			m := showGroup(t, page(), g.Group)
			m = press(t, selectSetting(t, m, r.Key), tea.Key{Code: tea.KeyEnter})
			row := settingsRowText(t, m, r.Label)
			want := "s, m or h: 45s, 10m, 2h"
			if k.Valid("1d") {
				want = "s, m, h or d: 45s, 10m, 2h, 7d"
			}
			if !strings.Contains(row, want) || strings.Contains(row, "want a duration") {
				t.Errorf("%s being edited: %q, want %q", r.Key, row, want)
			}
			if !k.Valid("1d") && strings.Contains(row, "7d") {
				t.Errorf("%s offers days its rule refuses: %q", r.Key, row)
			}
		}
	}
	if seen < 10 {
		t.Fatalf("only %d duration rows on the page", seen)
	}
	// No key that takes days is editable on the page today; the
	// hint names d for one all the same (audit.retention takes 7d).
	if h := durationUnitsHint("audit.retention"); h != "s, m, h or d: 45s, 10m, 2h, 7d" {
		t.Errorf("audit.retention: %q", h)
	}
	if h := durationUnitsHint("display.limit"); h != "" {
		t.Errorf("an int key: %q", h)
	}
	// A refusal still takes the hint's place.
	m := showGroup(t, page(), config.GroupDisplay)
	m = press(t, selectSetting(t, m, "display.follow_resume_after"), tea.Key{Code: tea.KeyEnter})
	m = press(t, m, 'x')
	if row := settingsRowText(t, m, "Back to auto-scroll after"); !strings.Contains(row, "want a duration") {
		t.Errorf("x typed: %q", row)
	}
}

// settingsRowText is the screen's row that holds label.
func settingsRowText(t *testing.T, m Model, label string) string {
	t.Helper()
	for _, row := range strings.Split(screen(m), "\n") {
		if strings.Contains(row, label) && strings.Contains(row, "[") {
			return row
		}
	}
	t.Fatalf("no row %q being edited:\n%s", label, screen(m))
	return ""
}
