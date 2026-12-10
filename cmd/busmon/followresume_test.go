package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// follow-resume (the person's request): with display.follow_resume_after
// set, Activity scrolled away from its tail goes back to follow by itself
// once that long has passed without input, counted on busmon's clock (the
// polls). 0 (the default) is off; with auto-scroll off (display.follow)
// there is no follow to return to, so nothing moves.
func TestFollowResumeAfterIdle(t *testing.T) {
	scrolled := func(t *testing.T, after time.Duration, follow bool) Model {
		t.Helper()
		m := longActivity(t, 140, 40)
		m.cfg.settings.FollowResume = after
		if !follow {
			m.cfg.settings.NoFollow = true
			m.lists.activity.SetFollow(false)
		}
		m = pollAt(t, m, time.Minute)
		m = keys(t, m, 'g') // the top: away from the tail, the last input at +1m
		if m.lists.activity.Live() || m.lists.activity.Selected() == "" {
			t.Fatalf("fixture: live %v sel %q", m.lists.activity.Live(), m.lists.activity.Selected())
		}
		return m
	}
	m := scrolled(t, 30*time.Second, true)
	if !m.ui.lastInput.Equal(shellNow.Add(time.Minute)) {
		t.Fatalf("lastInput %v", m.ui.lastInput)
	}
	if m = pollAt(t, m, time.Minute+29*time.Second); m.lists.activity.Live() {
		t.Fatal("resumed before the delay")
	}
	m = pollAt(t, m, time.Minute+30*time.Second)
	if a := m.lists.activity; !a.Live() || a.Selected() != "" || m.ui.pause.Paused() {
		t.Fatalf("not back to follow at the delay: live %v sel %q paused %v", a.Live(), a.Selected(), m.ui.pause.Paused())
	}
	// An input in between starts the count again.
	m = scrolled(t, 30*time.Second, true)
	m = pollAt(t, m, time.Minute+20*time.Second)
	m = step(t, m, tea.MouseWheelMsg(tea.Mouse{X: 70, Y: 30, Button: tea.MouseWheelUp}))
	if m = pollAt(t, m, time.Minute+40*time.Second); m.lists.activity.Live() {
		t.Fatal("resumed 20s after an input")
	}
	if m = pollAt(t, m, time.Minute+50*time.Second); !m.lists.activity.Live() {
		t.Fatal("not resumed 30s after the last input")
	}
	// A resting pointer's motions are no input (busmon-kanban §7.2): follow
	// still resumes under them.
	m = scrolled(t, 30*time.Second, true)
	for i := 0; i < 50; i++ {
		m = step(t, m, tea.MouseMotionMsg(tea.Mouse{X: 70 + i%3, Y: 30}))
	}
	if m = pollAt(t, m, time.Minute+30*time.Second); !m.lists.activity.Live() {
		t.Fatal("motions held off the follow resume")
	}
	// An expanded line in Activity is closed with it.
	m = scrolled(t, 30*time.Second, true)
	m = keys(t, m, kEnter)
	if m.ui.expanded == "" {
		t.Fatal("fixture: nothing expanded")
	}
	if m = pollAt(t, m, 2*time.Minute); !m.lists.activity.Live() || m.ui.expanded != "" {
		t.Fatalf("expanded: live %v expanded %q", m.lists.activity.Live(), m.ui.expanded)
	}
	// Off, and with auto-scroll off: nothing moves, however long.
	for _, c := range []struct {
		after  time.Duration
		follow bool
	}{{0, true}, {30 * time.Second, false}} {
		m = scrolled(t, c.after, c.follow)
		if m = pollAt(t, m, 3*time.Hour); m.lists.activity.Live() || m.lists.activity.Selected() == "" {
			t.Errorf("%+v: moved (live %v sel %q)", c, m.lists.activity.Live(), m.lists.activity.Selected())
		}
	}
}

// The setting: a duration in Display, 0 by default (off), read by busmon
// live; on the settings page as "Back to auto-scroll after", off when 0.
func TestFollowResumeSetting(t *testing.T) {
	k, ok := config.Lookup("display.follow_resume_after")
	if !ok {
		t.Fatal("display.follow_resume_after not registered")
	}
	if k.Kind != config.Duration || k.Default != time.Duration(0) || k.ReadBy != "busmon" || k.Group() != config.GroupDisplay || k.Applies() != config.AppliesLive {
		t.Fatalf("%+v group %q applies %v", k, k.Group(), k.Applies())
	}
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	m = showGroup(t, m, config.GroupDisplay)
	r := settingRowOf(t, m.rd.top().set.groups, "display.follow_resume_after")
	if r.Label != "Back to auto-scroll after" || r.Value != "off" || !r.Editable {
		t.Fatalf("row %+v", r)
	}
	m = press(t, selectSetting(t, m, "display.follow_resume_after"), tea.Key{Code: tea.KeyEnter})
	for range 8 {
		m = press(t, m, tea.Key{Code: tea.KeyBackspace})
	}
	for _, c := range "45s" {
		m = press(t, m, c)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if !strings.Contains(configText(t, getenv), `follow_resume_after = "45s"`) || m.cfg.settings.FollowResume != 45*time.Second || !strings.Contains(m.ui.flash, "applied") {
		t.Fatalf("45s: file %q setting %v flash %q err %q", configText(t, getenv), m.cfg.settings.FollowResume, m.ui.flash, m.rd.top().set.err)
	}
}
