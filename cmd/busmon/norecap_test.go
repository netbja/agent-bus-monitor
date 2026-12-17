package main

import (
	"strings"
	"testing"
	"time"
)

// board-colours-no-request-mode (the person, 2026-12-16): Activity has no
// since-left mode any more: R does nothing in the shell, busmon never starts
// on it after a long absence, and help, palette and tour say nothing of it.

func TestRInTheShellIsNoMode(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	focus := m.ui.focus
	m, cmd := pressCmd(t, m, 'R')
	m = run(t, m, cmd)
	screen := m.grid().plain()
	if m.ui.focus != focus || strings.Contains(screen, "since you left") || strings.Contains(screen, "since-left") {
		t.Fatalf("R moved focus %v -> %v or showed since-left:\n%s", focus, m.ui.focus, screen)
	}
}

func TestNoSinceLeftAtStart(t *testing.T) {
	pinLocal(t)
	cache := &busmonCache{Project: "agent-bus-monitor", LastVisit: shellNow.Add(-30 * time.Hour).UnixMilli()}
	set := loadBusmonSettings(settingsDir(t, "[recap]\nauto_after = \"1h\"\n", "", nil), settingsFlags{}) // a file that still sets it
	m := shellWith(t, 140, 40, shellConfig{settings: set, cache: cache}, false)
	if s := m.grid().plain(); strings.Contains(s, "since you left") || strings.Contains(s, "since-left") {
		t.Fatalf("since-left at start after 30 h away:\n%s", s)
	}
	if cache.LastVisit != shellNow.UnixMilli() { // the visit is still recorded: the next start's unread floor reads it
		t.Fatalf("the visit was not recorded: %d", cache.LastVisit)
	}
}

func TestNoSinceLeftInHelpPaletteTour(t *testing.T) {
	help := strings.Join(strings.Fields(plainOf(helpText())), " ")
	for _, gone := range []string{"since you left", "since-left"} {
		if strings.Contains(help, gone) {
			t.Errorf("help still says %q", gone)
		}
	}
	for _, c := range paletteTable {
		if c.Act == ActRecap {
			t.Errorf("the palette still has %q", c.Name)
		}
	}
	for _, p := range tourBook {
		for _, l := range p.prose() {
			if strings.Contains(l, "since you left") {
				t.Errorf("the tour's %q still says %q", p.title, l)
			}
		}
	}
}
