package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-three-fixes 1: /resume on a project that is neither paused nor
// suspended asks nothing (no red "Run agentbus … resume --yes? y / n"):
// it says there is nothing to resume, not as an error. Paused or
// suspended, it asks as before; an unreadable pause state still asks.
func TestPaletteResumeOnlyWhenPaused(t *testing.T) {
	w := newPalCWorld(t, "charlie")
	w.run(t, "/resume")
	if w.m.ui.sleepAsk != nil || w.m.ui.flashErr || w.m.ui.flash != "the project is not paused or suspended: nothing to resume" || len(w.runs) != 0 {
		t.Fatalf("not paused: ask %v, flash %q (err %v), runs %q", w.m.ui.sleepAsk, w.m.ui.flash, w.m.ui.flashErr, w.runs)
	}
	for name, set := range map[string]func(*palCWorld){
		"paused":     func(w *palCWorld) { w.m.snap.pause = &bus.PauseRecord{By: "charlie", At: time.Now().UnixMilli()} },
		"suspended":  func(w *palCWorld) { w.m.snap.pause = &bus.PauseRecord{By: "charlie", Kind: bus.PauseKindSuspend} },
		"unreadable": func(w *palCWorld) { w.m.snap.pauseFailed = true },
	} {
		w := newPalCWorld(t, "charlie")
		set(w)
		w.run(t, "/resume")
		if w.m.ui.sleepAsk == nil || !strings.Contains(dialogText(w.m), "resume --yes") {
			t.Errorf("%s: no confirmation: dialog %q", name, dialogText(w.m))
		}
	}
}

// busmon-three-fixes 2: G (live) with auto-scroll off in the settings says
// so and names the setting; with it on, G says nothing.
func TestLiveKeySaysAutoScrollIsOff(t *testing.T) {
	pinLocal(t)
	m := shellWith(t, 140, 40, shellConfig{settings: busmonSettings{NoFollow: true}}, false)
	m = moreLines(t, m, 40, time.Second)
	m = keys(t, m, '1', '3', 'g', 'G')
	if !strings.Contains(m.ui.flash, "display.follow") || !strings.Contains(m.ui.flash, "off") || m.ui.flashErr {
		t.Fatalf("follow off: flash %q (err %v)", m.ui.flash, m.ui.flashErr)
	}
	m = moreLines(t, fixtureShell(t, 140, 40), 40, time.Second)
	if m = keys(t, m, '3', '1', 'g', 'G'); m.ui.flash != "" || !m.lists.activity.Live() {
		t.Fatalf("follow on: flash %q, live %v", m.ui.flash, m.lists.activity.Live())
	}
}
