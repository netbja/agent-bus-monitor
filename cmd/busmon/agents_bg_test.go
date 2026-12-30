package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// agents-bg-flags (the person): the badge says how many, exactly when the
// hooks counted, bg? when the count is unknown; dim, in the warning colour
// once the oldest work is older than display.bg_warn_after.
func TestBgBadge(t *testing.T) {
	now := shellNow
	badge := func(a *agentState) (string, Role) {
		segs := bgBadge(a, now)
		if len(segs) == 0 {
			return "", RoleText
		}
		if len(segs) != 1 {
			t.Fatalf("segs %+v", segs)
		}
		return segs[0].Text, segs[0].Role
	}
	for name, c := range map[string]struct {
		set  func(a *agentState)
		text string
		role Role
	}{
		"none":           {func(a *agentState) {}, "", RoleText},
		"hooks":          {func(a *agentState) { a.bgTasks = hooksRecord(now); a.bgTasks.Crons = nil }, "bg3", RoleDim},
		"hooks and cron": {func(a *agentState) { a.bgTasks = hooksRecord(now) }, "bg3" + GlyphClock, RoleDim},
		"cron alone":     {func(a *agentState) { r := hooksRecord(now); r.Tasks = nil; a.bgTasks = r }, GlyphClock, RoleDim},
		"over the warn":  {func(a *agentState) { a.bgTasks = hooksRecord(now); a.bgWarnAfter = 10 * time.Minute }, "bg3" + GlyphClock, RoleAttention},
		"at the warn":    {func(a *agentState) { a.bgTasks = hooksRecord(now); a.bgWarnAfter = 14 * time.Minute }, "bg3" + GlyphClock, RoleAttention},
		"under the warn": {func(a *agentState) { a.bgTasks = hooksRecord(now); a.bgWarnAfter = 15 * time.Minute }, "bg3" + GlyphClock, RoleDim},
		"warn off":       {func(a *agentState) { a.bgTasks = hooksRecord(now); a.bgWarnAfter = 0 }, "bg3" + GlyphClock, RoleDim},
		"declared": {func(a *agentState) {
			a.bg = &bus.Background{Text: "2 checks", Since: now.Add(-40 * time.Minute)}
			a.bgWarnAfter = 30 * time.Minute
		}, "bg?", RoleAttention},
		"hooks over decl": {func(a *agentState) {
			a.bg = &bus.Background{Text: "2 checks", Since: now}
			a.bgTasks = hooksRecord(now)
			a.bgTasks.Crons = nil
		}, "bg3", RoleDim},
		"processes": {func(a *agentState) {
			a.obsBgProcs, a.obsBgOldest = 2, now.Add(-9*time.Minute)
			a.bgWarnAfter = 5 * time.Minute
		}, "bg?", RoleAttention},
		"declared, start unknown": {func(a *agentState) {
			a.bg = &bus.Background{Text: "2 checks"}
			a.bgWarnAfter = time.Minute
		}, "bg?", RoleDim},
		"declared over processes": {func(a *agentState) {
			a.bg = &bus.Background{Text: "2 checks", Since: now}
			a.obsBgProcs, a.obsBgOldest = 2, now.Add(-9*time.Minute)
			a.bgWarnAfter = 5 * time.Minute
		}, "bg?", RoleDim},
		"failed":      {func(a *agentState) { a.bgFailed = true; a.bgTasks = hooksRecord(now) }, "bg?", RoleDim},
		"stale hooks": {func(a *agentState) { a.bgTasks = hooksRecord(now); a.bgTasks.PID = 8 }, "", RoleText},
	} {
		a := bgAgent(now)
		c.set(a)
		if text, role := badge(a); text != c.text || role != c.role {
			t.Errorf("%s: %q in %v, want %q in %v", name, text, role, c.text, c.role)
		}
	}
	if bgBadge(nil, now) != nil {
		t.Error("nil agent: a badge")
	}
}

// The badge has its own slot at the flags' end: it starts in the same
// column whatever flags come before it, a row without one keeps the slot
// blank, and long flags are cut before it, never over it.
func TestBgBadgeSlot(t *testing.T) {
	now := shellNow
	for _, tier := range []Tier{TierWide, TierMedium} {
		width := 160
		if tier == TierMedium {
			width = 100
		}
		plain := bgAgent(now)
		plain.bgTasks = hooksRecord(now)
		busy := bgAgent(now)
		busy.bgTasks = hooksRecord(now)
		busy.armed, busy.gated, busy.stale = true, 3, 12
		busy.wake = &bus.WakeRecord{Escalated: "true", State: "unobserved"}
		none := bgAgent(now)
		none.armed = true
		rows := map[string]string{}
		for n, a := range map[string]*agentState{"plain": plain, "busy": busy, "none": none} {
			rows[n] = agentRow("", "coder", a, n == "busy", tier, width, now).text()
		}
		at := colOf(rows["plain"], "bg3")
		if at < 0 || colOf(rows["busy"], "bg3") != at {
			t.Fatalf("tier %v: the badge moves:\n%q\n%q", tier, rows["plain"], rows["busy"])
		}
		msg := colOf(rows["plain"], "turn ended")
		if colOf(rows["none"], "turn ended") != msg || colOf(rows["busy"], "turn ended") != msg {
			t.Fatalf("tier %v: the message moves without a badge:\n%q\n%q", tier, rows["plain"], rows["none"])
		}
		if slot := string([]rune(rows["none"])[at:msg]); strings.TrimSpace(slot) != "" {
			t.Fatalf("tier %v: the empty slot holds %q", tier, slot)
		}
		if !strings.Contains(string([]rune(rows["busy"])[:at]), "escalated") {
			t.Fatalf("tier %v: the first flag is gone: %q", tier, rows["busy"])
		}
		// Whatever the flags' width ("gate N · pilot", N of 1 to 8 digits),
		// a blank cell parts them from the badge, and on a wide row the
		// second is whole or absent, never cut (the first alone may be cut
		// to its cell, as on a medium row).
		gate := bgAgent(now)
		gate.bgTasks = hooksRecord(now)
		for n := 1; n <= 12345678; n = n*10 + n%10 + 1 {
			gate.gated = n
			row := []rune(agentRow("", "coder", gate, true, tier, width, now).text())
			if cut := tier == TierWide && strings.Contains(string(row[:at]), GlyphEllipsis); cut || row[at-1] != ' ' {
				t.Fatalf("tier %v, gate %d: a flag cut or run into the badge: %q", tier, n, string(row))
			}
		}
	}
	// narrow, with X: the badge comes before the message; without it, neither
	// tier has a flags column.
	a := bgAgent(now)
	a.bgTasks = hooksRecord(now)
	row := agentRow("", "coder", a, false, TierNarrow, 110, now).text()
	if b, m := strings.Index(row, "bg3"), strings.Index(row, "turn ended"); b < 0 || m < b {
		t.Fatalf("narrow: %q", row)
	}
}

// A second flag is kept when it fits its room exactly, left out one cell
// short, never cut; the first is kept whatever its width.
func TestFitFlags(t *testing.T) {
	fs := []agentFlag{{Word: "armed"}, {Word: "stale 2"}}
	exact := Width("armed " + GlyphNone + " stale 2")
	words := func(ss []Seg) string { return Line(ss).text() }
	if got := words(fitFlags(fs, 2, exact)); got != "armed "+GlyphNone+" stale 2" {
		t.Errorf("exact fit: %q", got)
	}
	if got := words(fitFlags(fs, 2, exact-1)); got != "armed" {
		t.Errorf("one short: %q", got)
	}
	if got := words(fitFlags(fs, 2, 1)); got != "armed" {
		t.Errorf("the first flag left out: %q", got)
	}
	if got := words(fitFlags(fs, 2, 0)); got != "armed" {
		t.Errorf("no room: %q", got)
	}
	if got := words(fitFlags(fs, 2, -1)); got != "armed "+GlyphNone+" stale 2" {
		t.Errorf("no limit: %q", got)
	}
	if got := words(fitFlags(fs, 1, -1)); got != "armed" {
		t.Errorf("keep 1: %q", got)
	}
}

// colOf is the cell column of sub in a row of one-cell runes; -1 if absent.
func colOf(row, sub string) int {
	i := strings.Index(row, sub)
	if i < 0 {
		return -1
	}
	return len([]rune(row[:i]))
}

// The badge's colours as drawn: dim, then the warning colour.
func TestBgBadgeRoleOnTheRow(t *testing.T) {
	now := shellNow
	a := bgAgent(now)
	a.bgTasks = hooksRecord(now)
	a.bgWarnAfter = 10 * time.Minute
	for _, s := range agentRow("", "coder", a, false, TierWide, 160, now) {
		if strings.HasPrefix(s.Text, "bg3") && s.Role != RoleAttention {
			t.Fatalf("an old task's badge in %v", s.Role)
		}
	}
}

// display.bg_warn_after reaches every agent's row from busmon's settings.
func TestBgWarnSetting(t *testing.T) {
	s := loadBusmonSettings(func(k string) string {
		if k == "AGENT_BUS_BG_WARN_AFTER" {
			return "7m"
		}
		return ""
	}, settingsFlags{})
	if s.BgWarn != 7*time.Minute {
		t.Fatalf("BgWarn %v", s.BgWarn)
	}
	if d := loadBusmonSettings(func(string) string { return "" }, settingsFlags{}).BgWarn; d != 30*time.Minute {
		t.Fatalf("default %v", d)
	}
	st := newShared("charlie", s) // as main builds it: the wiring
	st.agents["coder"] = bgAgent(shellNow)
	if got := takeSnapshot(st, shellNow).agents["coder"].bgWarnAfter; got != 7*time.Minute {
		t.Fatalf("snapshot bgWarnAfter %v", got)
	}
}

// The goldens of the Agents panel with badges: hooks-counted work past the
// warning on coder, declared work on master, at 80x24 and 140x40.
func TestBgBadgeGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 24}, {140, 40}} {
		withPalette(t, "dark", false, 1<<24)
		m := fixtureShell(t, size[0], size[1])
		snap := shellFixture(shellNow)
		for _, a := range snap.agents {
			a.judgedAt = shellNow
		}
		c := snap.agents["coder"]
		c.pid = 7
		c.bgTasks = hooksRecord(shellNow)
		snap.agents["master"].bg = &bus.Background{Text: "2 checks running", Since: shellNow.Add(-4 * time.Minute)}
		st := &shared{agents: snap.agents, bgWarn: 10 * time.Minute}
		for n, a := range takeSnapshot(st, shellNow).agents {
			snap.agents[n].bgWarnAfter = a.bgWarnAfter
		}
		m = unfoldAgents(step(t, m, pollMsg{snap: snap, at: shellNow}))
		m.focusPanel(PanelAgents)
		m.paint = newPainter(th)
		plain := m.grid().plain()
		if !strings.Contains(plain, "bg?") {
			t.Errorf("%v: no bg? on master's row:\n%s", size, plain)
		}
		checkGolden(t, fmt.Sprintf("agents-bg-%dx%d-dark.txt", size[0], size[1]), plain+"\n")
		if size[0] < 140 {
			continue
		}
		// The tasks themselves are on the agent's page: each one's program
		// (its basename, ? when none was reported) and its age.
		m.pushAgent("coder")
		pg := &m.rd.pages[len(m.rd.pages)-1]
		for i, l := range pg.body {
			if strings.HasPrefix(lineText(l), "Background") {
				pg.top = i
				m.clampPage(pg)
				break
			}
		}
		page := m.grid().plain()
		for _, want := range []string{"shell make " + GlyphNone + " running " + GlyphNone + " 14m", "shell ? " + GlyphNone + " running"} {
			if !strings.Contains(page, want) {
				t.Errorf("coder's page lacks %q:\n%s", want, page)
			}
		}
		checkGolden(t, "agents-bg-page-140x40-dark.txt", page+"\n")
	}
}
