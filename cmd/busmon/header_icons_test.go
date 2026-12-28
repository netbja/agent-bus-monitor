package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// The footer line is gone: the run's progress is said once, in the header.
func TestServicesFooterGone(t *testing.T) {
	m := stripFixture(t)
	s := m.snap
	s.missionRun = &missionRun{change: "c1", passed: 12, total: 40}
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	if got := m.lists.agents.footer.text(); got != "" {
		t.Fatalf("Agents footer %q", got)
	}
	lines := strings.Split(m.grid().plain(), "\n")
	if !strings.Contains(strings.Join(lines[:m.layout.Header.H], "\n"), "Missions tests 12/40") {
		t.Fatalf("the header does not say the run:\n%s", m.grid().plain())
	}
	for _, l := range lines[m.layout.Header.H:] {
		if strings.Contains(l, "running") || strings.Contains(l, "tests 12/40") {
			t.Fatalf("the run is said under the header: %q", l)
		}
	}
}

// The paused and held words stay in the header (§7.1).
func TestHeaderPausedAndHeld(t *testing.T) {
	m := shellWith(t, 160, 45, shellConfig{}, true)
	head := strings.Join(strings.Split(m.grid().plain(), "\n")[:m.layout.Header.H], "\n")
	if !strings.Contains(head, "paused") || !strings.Contains(head, "back ") {
		t.Fatalf("header:\n%s", head)
	}
}

// spanOf is the header span of hit, as headerClick reads it.
func spanOf(t *testing.T, m Model, hit headerHit) (int, int) {
	t.Helper()
	return chipX(t, m, hit)
}

func moveTo(t *testing.T, m Model, x, y int) Model {
	t.Helper()
	return step(t, m, tea.MouseMotionMsg{X: x, Y: y})
}

// §7.2: a label under the icon, fixed words plus the state word, gone on a
// move off, a key, or after 4 s.
func TestHeaderHoverLabel(t *testing.T) {
	m := stripFixture(t)
	x, y := spanOf(t, m, hitDispatch)
	m = moveTo(t, m, x, y)
	label := "dispatch " + GlyphDash + " delivers messages to agents (up)"
	if !strings.Contains(m.grid().plain(), label) {
		t.Fatalf("no label %q:\n%s", label, m.grid().plain())
	}
	lines := strings.Split(m.grid().plain(), "\n")
	if !strings.Contains(lines[y+1], label) {
		t.Errorf("label not on the line under the icon:\n%s", m.grid().plain())
	}

	t.Run("move off", func(t *testing.T) {
		n := moveTo(t, m, 0, m.height-1)
		if strings.Contains(n.grid().plain(), label) {
			t.Fatal("label stays after a move off")
		}
	})
	t.Run("key", func(t *testing.T) {
		n := keys(t, m, tea.Key{Code: tea.KeyF12})
		if strings.Contains(n.grid().plain(), label) {
			t.Fatal("label stays after a key")
		}
	})
	t.Run("4s", func(t *testing.T) {
		s := m.snap
		n := step(t, m, pollMsg{snap: s, at: shellNow.Add(3 * time.Second)})
		if !strings.Contains(n.grid().plain(), label) {
			t.Fatal("label gone before 4 s")
		}
		n = step(t, n, pollMsg{snap: s, at: shellNow.Add(4 * time.Second)})
		if strings.Contains(n.grid().plain(), label) {
			t.Fatal("label stays after 4 s")
		}
	})
	t.Run("its timer", func(t *testing.T) {
		n := step(t, m, hoverExpireMsg{seq: m.ui.hover.seq})
		if strings.Contains(n.grid().plain(), label) {
			t.Fatal("label stays after its timer")
		}
	})
	t.Run("an older timer", func(t *testing.T) {
		n := step(t, m, hoverExpireMsg{seq: m.ui.hover.seq - 1})
		if !strings.Contains(n.grid().plain(), label) {
			t.Fatal("an older hover's timer took the label")
		}
	})
}

func TestHeaderHoverLabels(t *testing.T) {
	d := headerData{health: health{ok: true}, guardian: guardianSummary{Total: 4, ToDo: 3}, dispatch: "ready", missions: "ready", missionsArmed: true}
	for hit, want := range map[headerHit]string{
		hitBus:      "bus " + GlyphDash + " Redis broker reachable (ok)",
		hitHealth:   "health " + GlyphDash + " 3 checks to do " + GlyphNone + " F5",
		hitDispatch: "dispatch " + GlyphDash + " delivers messages to agents (ready)",
		hitMissions: "missions " + GlyphDash + " mission runner: lease live, 0 running",
	} {
		if got := hoverLabel(hit, d); got != want {
			t.Errorf("hit %d: %q, want %q", hit, got, want)
		}
	}
	d.run = &missionRun{change: "agent text", passed: 3, total: 5}
	if got := hoverLabel(hitMissions, d); got != "missions "+GlyphDash+" mission runner: lease live, 2 running "+GlyphNone+" tests 3/5" {
		t.Errorf("running: %q", got)
	}
	d.health = health{err: "dial: refused"}
	if got := hoverLabel(hitBus, d); strings.Contains(got, "refused") || !strings.Contains(got, "unreachable") {
		t.Errorf("down: %q", got)
	}
}

// §7.2 the cost: a motion that keeps the target renders nothing; a new
// target renders once.
func TestHoverRendersOnChange(t *testing.T) {
	m := stripFixture(t)
	x, y := spanOf(t, m, hitDispatch)
	x2, y2 := spanOf(t, m, hitBus)
	m.View()
	base := m.cache.renders
	for i := 0; i < 500; i++ {
		m = moveTo(t, m, x+i%2, y)
		m.View()
	}
	if got := m.cache.renders - base; got != 1 {
		t.Fatalf("500 motions over one icon rendered %d times, want 1", got)
	}
	m = moveTo(t, m, x2, y2)
	m.View()
	if got := m.cache.renders - base; got != 2 {
		t.Fatalf("a second icon: %d renders, want 2", got)
	}
	// Anything else renders again.
	m = step(t, m, pollMsg{snap: m.snap, at: shellNow.Add(time.Second)})
	m.View()
	if got := m.cache.renders - base; got != 3 {
		t.Fatalf("a poll after the motions: %d renders, want 3", got)
	}
}

// The cached frame is the frame: what View returns after same-target motions
// is what a fresh render draws.
func TestHoverCachedFrameIsCurrent(t *testing.T) {
	m := stripFixture(t)
	x, y := spanOf(t, m, hitDispatch)
	m = moveTo(t, m, x, y)
	m.View()
	m = moveTo(t, m, x+1, y)
	got := m.View().Content
	if want := m.grid().render(m.paint); got != want {
		t.Fatal("the cached frame differs from a fresh render")
	}
}

// §7.2: motion is not input outside the idle view.
func TestMotionIsNotInput(t *testing.T) {
	m := idleShell(t, 140, 40, 10*time.Minute)
	m = pollAt(t, m, 5*time.Minute)
	before := m.ui.lastInput
	for i := 0; i < 500; i++ { // 500 motions over the next 10 minutes
		m.now = shellNow.Add(5*time.Minute + time.Duration(i)*1200*time.Millisecond)
		m = step(t, m, tea.MouseMotionMsg{X: 3 + i%7, Y: 3})
	}
	if !m.ui.lastInput.Equal(before) {
		t.Fatalf("a motion set lastInput %v, was %v", m.ui.lastInput, before)
	}
	if m = pollAt(t, m, 16*time.Minute); !m.ui.idle {
		t.Fatal("the idle view did not come under a resting pointer")
	}
	m = step(t, m, tea.MouseMotionMsg{X: 3, Y: 3})
	if m.ui.idle {
		t.Fatal("a motion no longer wakes the idle view")
	}
}

func TestNormalViewReportsAllMotion(t *testing.T) {
	m := stripFixture(t)
	if v := m.View(); v.MouseMode != tea.MouseModeAllMotion {
		t.Fatalf("mouse mode %v", v.MouseMode)
	}
}

// A click shows the same label; the health pill's click still opens F5.
func TestHeaderIconClick(t *testing.T) {
	m := stripFixture(t)
	x, y := spanOf(t, m, hitMissions)
	m = clickAt(t, m, x, y)
	if !strings.Contains(m.grid().plain(), "missions "+GlyphDash+" mission runner") {
		t.Fatalf("click: no label\n%s", m.grid().plain())
	}
	m = stripFixture(t)
	x, y = spanOf(t, m, hitHealth)
	m = clickAt(t, m, x, y)
	if !m.rd.open() || m.rd.top().kind != ovHealth || m.ui.hover.hit != hitHealth {
		t.Fatalf("health click: reader %v hover %d", m.rd.open(), m.ui.hover.hit)
	}
}

// F1 lists the legend: each icon, its name, and what its words mean.
func TestHelpListsServiceIcons(t *testing.T) {
	var all []string
	for _, l := range helpText() {
		all = append(all, l.text())
	}
	help := strings.Join(all, "\n")
	for _, s := range []string{nfBus, nfHeartPulse, nfCallSplit, nfCalendarClk, GlyphSvcBus, GlyphSvcHealth, GlyphSvcDispatch, GlyphSvcMissions, "Missions", "display.icons"} {
		if !strings.Contains(help, s) {
			t.Errorf("F1 lacks %q", s)
		}
	}
}

func TestServiceIconSets(t *testing.T) {
	for _, g := range []string{nfBus, nfHeartPulse, nfCallSplit, nfCalendarClk} {
		found := false
		for _, i := range IconGlyphs {
			found = found || i == g
		}
		if !found {
			t.Errorf("%q not in IconGlyphs", g)
		}
	}
	for _, g := range []string{GlyphSvcBus, GlyphSvcHealth, GlyphSvcDispatch, GlyphSvcMissions} {
		found := false
		for _, i := range UIGlyphs {
			found = found || i == g
		}
		if !found {
			t.Errorf("%q not in UIGlyphs", g)
		}
	}
	for _, svc := range []string{svcBus, svcHealth, svcDispatch, svcMissions} {
		if serviceIcon(iconsOff, svc) != "" || serviceIcon(iconsNerd, svc) == "" || serviceIcon(iconsFont, svc) == "" {
			t.Errorf("%s: off %q nerd %q font %q", svc, serviceIcon(iconsOff, svc), serviceIcon(iconsNerd, svc), serviceIcon(iconsFont, svc))
		}
	}
}

// busmon-kanban §10 step 2: the three icon modes at the wide, medium and
// narrow tiers (a mission running, so the missions word says its tests), and
// one label shown.
func TestHeaderIconsGoldens(t *testing.T) {
	pinLocal(t)
	shell := func(t *testing.T, mode string, w, h int) Model {
		withRendering(t, finedraw.ModeFine)
		withPalette(t, "dark", false, 1<<24)
		m := fixtureShell(t, w, h)
		m.cfg.settings.Icons = mode
		m.snap.conductorArmed = true
		m.snap.dispatch, m.snap.missions = "ready", "ready"
		m.snap.missionRun = &missionRun{change: "ci-loop", passed: 12, total: 40}
		m.snap.guardian = tourGuardian() // the health icon too
		m.refresh()
		m.paint = newPainter(th)
		return m
	}
	for _, mode := range []string{iconsOff, iconsNerd, iconsFont} {
		for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
			name := fmt.Sprintf("header-icons-%s-%dx%d.ansi", mode, size[0], size[1])
			t.Run(name, func(t *testing.T) {
				m := shell(t, mode, size[0], size[1])
				checkGolden(t, name, m.View().Content+"\n")
			})
		}
	}
	t.Run("header-hover-120x40.ansi", func(t *testing.T) {
		m := shell(t, iconsNerd, 120, 40)
		x, y := spanOf(t, m, hitMissions)
		m = moveTo(t, m, x, y)
		checkGolden(t, "header-hover-120x40.ansi", m.View().Content+"\n")
	})
}

// A window over the screen owns the mouse: no label under it, and a label
// shown before it opened is not drawn over it (reviewer-codex: compose).
func TestHoverNotUnderAModal(t *testing.T) {
	label := "delivers messages to agents"
	for name, set := range map[string]func(*Model){
		"compose":  func(m *Model) { m.ui.compose = &composeState{} },
		"chooser":  func(m *Model) { m.ui.askChoose = &askChoice{} },
		"pause":    func(m *Model) { m.ui.pausePopup = &pauseDialog{} },
		"reminder": func(m *Model) { m.ui.reminder = &reminderDialog{} },
		"tour":     func(m *Model) { m.ui.tour = &tourState{} },
		"delete":   func(m *Model) { m.ui.del = &deletePanel{} },
		"dialog":   func(m *Model) { m.ui.dialog = &confirmDialog{Title: "x", Yes: "y", No: "n"} },
		"merge":    func(m *Model) { m.ui.merge = &mergeDialog{} },
		"promote":  func(m *Model) { m.ui.promote = &promoteDialog{} },
		"acl":      func(m *Model) { m.ui.acl = &aclDialog{} },
		"base":     func(m *Model) { m.ui.base = &baseDialog{} },
	} {
		m := stripFixture(t)
		x, y := spanOf(t, m, hitDispatch)
		set(&m)
		if !m.overScreen() {
			t.Fatalf("%s: not over the screen", name)
		}
		if n := moveTo(t, m, x, y); n.ui.hover.hit != hitNone {
			t.Errorf("%s: a label under it: %d", name, n.ui.hover.hit)
		}
		c := m // a click's label: the same rule
		if cmd := c.setHover(hitDispatch, x, y-c.layout.Header.Y); cmd != nil || c.ui.hover.hit != hitNone {
			t.Errorf("%s: a click's label under it", name)
		}
		shown := moveTo(t, stripFixture(t), x, y) // shown first, then the window opens
		set(&shown)
		g := newGrid(shown.width, shown.height)
		shown.drawHover(g, shown.headerData())
		if strings.Contains(g.plain(), label) {
			t.Errorf("%s: the label drawn over it", name)
		}
	}
}

// A frame is reused only when it was drawn at the current rev: a target
// change with no View in between, then a same-target motion, renders anew.
func TestHoverNoStaleFrame(t *testing.T) {
	m := stripFixture(t)
	x, y := spanOf(t, m, hitDispatch)
	m.View() // a frame without the label
	m = moveTo(t, m, x, y)
	m = moveTo(t, m, x+1, y) // same target: reuse, but nothing was drawn at this rev
	if !strings.Contains(ansi.Strip(m.View().Content), "delivers messages to agents") {
		t.Fatal("the frame from before the label was reused")
	}
}

// A label wider than the room right of its icon moves left, whole.
func TestHoverLabelStaysOnScreen(t *testing.T) {
	m := stripFixture(t)
	m = step(t, m, tea.WindowSizeMsg{Width: 80, Height: 30})
	m.snap.budgets, m.snap.holds = nil, nil // the services keep their names
	x, y := spanOf(t, m, hitHealth)
	m = moveTo(t, m, x, y)
	label := hoverLabel(hitHealth, m.headerData())
	if x+Width(label)+2 <= m.width {
		t.Fatalf("fixture: the label fits at x %d (%d cells)", x, Width(label))
	}
	if !strings.Contains(m.grid().plain(), label) {
		t.Fatalf("label %q cut:\n%s", label, m.grid().plain())
	}
}

// The label's timer: 4 s, then hoverExpireMsg for that label's seq.
func TestHoverTimer(t *testing.T) {
	var got time.Duration
	saved := hoverTick
	hoverTick = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		got = d
		return func() tea.Msg { return fn(time.Time{}) }
	}
	t.Cleanup(func() { hoverTick = saved })
	m := stripFixture(t)
	x, y := spanOf(t, m, hitBus)
	cmd := m.setHover(hitBus, x, y-m.layout.Header.Y) // the motion's and a click's label
	if got != hoverFor || hoverFor != 4*time.Second {
		t.Fatalf("timer %v, want 4s", got)
	}
	if cmd == nil {
		t.Fatal("no timer")
	}
	if msg, ok := cmd().(hoverExpireMsg); !ok || msg.seq != m.ui.hover.seq || m.ui.hover.hit != hitBus {
		t.Fatalf("timer message %#v, label seq %d", cmd(), m.ui.hover.seq)
	}
}
