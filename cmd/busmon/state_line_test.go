package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/quota"
)

// The state line (ui-state-line, mock-up E "The state line, under the tabs on
// every page" and "Version 7: the dots"): the header's second line, the
// services on the left and the quotas on the right.

func stateData() headerData {
	return headerData{project: "demo", health: health{ok: true}, guardian: guardianSummary{Total: 4, Fine: 4},
		dispatch: "ready", missions: "idle", missionsArmed: true, now: shellNow, shell: true}
}

func stateRow(d headerData, w int) string { return headerRows(d, w, tierOf(w), 2)[1].text() }

func tierOf(w int) Tier {
	switch {
	case w >= wideMinWidth:
		return TierWide
	case w >= mediumMinWidth:
		return TierMedium
	}
	return TierNarrow
}

func stateWindow(name string, pct float64, in time.Duration, minutes int, age time.Duration) bus.BudgetWindow {
	return bus.BudgetWindow{Name: name, UsedPct: pct, ResetsAt: shellNow.Add(in).Unix(), Minutes: minutes, ObservedAt: shellNow.Add(-age).UnixMilli()}
}

func stateBudgets() map[string]bus.BudgetSnapshot {
	return map[string]bus.BudgetSnapshot{
		"anthropic": {Windows: []bus.BudgetWindow{stateWindow("5h", 52, 2*time.Hour, 300, 0), stateWindow("7d", 19, 80*time.Hour, 10080, 45*time.Minute)}},
		"openai":    {Windows: []bus.BudgetWindow{stateWindow("5h", 100, 40*time.Minute, 300, 0), stateWindow("7d", 41, 90*time.Hour, 10080, 0)}},
	}
}

func TestStateLineFineServicesAreStillGreenDots(t *testing.T) {
	d := stateData()
	row := headerRows(d, 160, TierWide, 2)[1]
	if got := strings.TrimSpace(row.text()); got != "● Bus  ● Dispatcher  ● Missions  ● Health" {
		t.Fatalf("state line %q", got)
	}
	for _, s := range row {
		if strings.Contains(s.Text, GlyphWorking) && s.Role != RoleOK {
			t.Errorf("a fine service's dot in role %v", s.Role)
		}
	}
	if all := joined(headerRows(d, 160, TierWide, 2)); strings.Contains(all, GlyphDone) {
		t.Errorf("a check mark in the header:\n%s", all)
	}
}

func TestStateLineSigns(t *testing.T) {
	down := health{since: shellNow.Add(-42 * time.Second), err: "refused"}
	for name, c := range map[string]struct {
		set  func(*headerData)
		want string
		role Role // the first sign's that is not fine
	}{
		"bus down: all the rest is unknown": {func(d *headerData) { d.health = down }, "! Bus down 42s  ? Dispatcher  ? Missions  ? Health", RoleError},
		"bus not read yet":                  {func(d *headerData) { d.health = health{} }, "? Bus  ● Dispatcher  ● Missions  ● Health", RoleMuted},
		"dispatcher down":                   {func(d *headerData) { d.dispatch = "down" }, "● Bus  ! Dispatcher down  ● Missions  ? Health", RoleAttention},
		"dispatcher stopped wins over to do": {func(d *headerData) {
			d.dispatch, d.guardian = "stopped", guardianSummary{Total: 4, ToDo: 2}
		}, "● Bus  ! Dispatcher stopped  ● Missions  ? Health", RoleAttention},
		"dispatcher gave up":     {func(d *headerData) { d.dispatch = "gave-up" }, "● Bus  ! Dispatcher gave up  ● Missions  ? Health", RoleError},
		"dispatcher failed":      {func(d *headerData) { d.dispatch = "failed" }, "● Bus  ! Dispatcher failed  ● Missions  ? Health", RoleError},
		"dispatcher starting":    {func(d *headerData) { d.dispatch = "starting" }, "● Bus  – Dispatcher starting  ● Missions  ● Health", RoleMuted},
		"dispatcher waits":       {func(d *headerData) { d.dispatch = "holder-behind" }, "● Bus  ! Dispatcher no holder of its build  ● Missions  ● Health", RoleAttention},
		"dispatcher unread":      {func(d *headerData) { d.dispatch = "" }, "● Bus  ? Dispatcher  ● Missions  ● Health", RoleMuted},
		"missions disarmed":      {func(d *headerData) { d.missionsArmed = false }, "● Bus  ● Dispatcher  – Missions disarmed  ● Health", RoleMuted},
		"missions failed":        {func(d *headerData) { d.missions = "failed" }, "● Bus  ● Dispatcher  ! Missions failed  ● Health", RoleError},
		"no missions here":       {func(d *headerData) { d.missions = "" }, "● Bus  ● Dispatcher  – Missions off  ● Health", RoleMuted},
		"health to do":           {func(d *headerData) { d.guardian.ToDo = 1 }, "● Bus  ● Dispatcher  ● Missions  ! Health 1 to do", RoleAttention},
		"health fails":           {func(d *headerData) { d.guardian.ToDo, d.guardian.ToDoFail = 2, true }, "● Bus  ● Dispatcher  ● Missions  ! Health 2 to do", RoleError},
		"health partly unread":   {func(d *headerData) { d.guardian.Unmeasured = 3 }, "● Bus  ● Dispatcher  ● Missions  ? Health", RoleMuted},
		"health never read":      {func(d *headerData) { d.guardian = guardianSummary{} }, "● Bus  ● Dispatcher  ● Missions  ? Health", RoleMuted},
		"health only in hand":    {func(d *headerData) { d.guardian.InHand = 1 }, "● Bus  ● Dispatcher  ● Missions  ● Health", RoleOK},
		"a run says its figures": {func(d *headerData) { d.run = &missionRun{passed: 12, total: 40} }, "● Bus  ● Dispatcher  ● Missions tests 12/40  ● Health", RoleOK},
	} {
		d := stateData()
		c.set(&d)
		row := headerRows(d, 160, TierWide, 2)[1]
		if got := strings.TrimSpace(row.text()); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if c.role == RoleOK {
			continue
		}
		i := slices.IndexFunc(row, func(s Seg) bool { return strings.ContainsAny(s.Text, "!?–") })
		if i < 0 || row[i].Role != c.role {
			t.Errorf("%s: the sign's role is not %v in %+v", name, c.role, row)
		}
	}
}

func TestStateLineQuotas(t *testing.T) {
	d := stateData()
	d.budgets = stateBudgets()
	d.holds = map[string]int64{"openai": shellNow.Add(40 * time.Minute).Unix()}
	d.pace = map[string]string{"openai|7d": "~54h00"}
	back := "back " + shellNow.Add(40*time.Minute).Local().Format("15:04")
	row := headerRows(d, 200, TierWide, 2)[1]
	text := row.text()
	for _, want := range []string{"claude 5h ", " 52%", "7d ", " 19% 45m old", "codex 5h ", " 100% " + back, " 41% ~54h00 left"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %q", want, text)
		}
	}
	if !strings.HasSuffix(text, "left ") {
		t.Errorf("the quotas are not at the right edge: %q", text)
	}
	if strings.Contains(joined(headerRows(d, 200, TierWide, 2)), "held by quota") {
		t.Error("the hold is said twice")
	}
	// The broker stopped: the last figures stay, without a level's colour.
	d.health = health{since: shellNow.Add(-time.Minute), err: "refused"}
	for _, s := range headerRows(d, 200, TierWide, 2)[1] {
		if strings.Contains(s.Text, "%") && s.Role != RoleMuted {
			t.Errorf("bus down: %q in role %v", s.Text, s.Role)
		}
	}
}

// A hold is never lost: a provider with no reading, one whose windows do not
// name it, and one the budgets do not hold at all.
func TestStateLineHoldWithoutItsWindow(t *testing.T) {
	back := "back " + shellNow.Add(40*time.Minute).Local().Format("15:04")
	for name, b := range map[string]map[string]bus.BudgetSnapshot{
		"unknown":      {"openai": {Unknown: true}},
		"absent":       nil,
		"unlimited":    {"openai": {Unlimited: true}},
		"other window": {"openai": {Windows: []bus.BudgetWindow{stateWindow("7d", 41, 90*time.Hour, 10080, 0)}}},
	} {
		d := stateData()
		d.budgets, d.holds = b, map[string]int64{"openai": shellNow.Add(40 * time.Minute).Unix()}
		if got := stateRow(d, 160); !strings.Contains(got, "codex") || strings.Count(got, back) != 1 {
			t.Errorf("%s: %q lacks codex … %q", name, got, back)
		}
	}
}

// What goes for room, in the spec's order: bars, then forecast and age, then
// all but the fullest window, then the fine services as one count, then the
// problem words. A percentage of each provider and the hour stay.
func TestStateLineGivesWayInOrder(t *testing.T) {
	d := stateData()
	d.budgets = stateBudgets()
	d.budgets["xai"] = bus.BudgetSnapshot{Windows: []bus.BudgetWindow{stateWindow("7d", 7, 80*time.Hour, 10080, 0)}}
	d.holds = map[string]int64{"openai": shellNow.Add(40 * time.Minute).Unix()}
	d.pace = map[string]string{"openai|7d": "~54h00"}
	d.dispatch = "down"
	back := "back " + shellNow.Add(40*time.Minute).Local().Format("15:04")
	has := func(s string) [5]bool {
		return [5]bool{strings.ContainsAny(s, GlyphThinBar+"─"), strings.Contains(s, "old") || strings.Contains(s, "left"),
			strings.Contains(s, "19%"), strings.Contains(s, "● Bus"), strings.Contains(s, "Dispatcher down")}
	}
	seen := map[int]bool{}
	for w := 220; w >= 80; w-- {
		s := stateRow(d, w)
		if Width(s) != w {
			t.Fatalf("width %d: %d cells", w, Width(s))
		}
		h := has(s)
		gone := 0
		for gone < 5 && !h[gone] {
			gone++
		}
		for i := gone; i < 5; i++ {
			if !h[i] {
				t.Fatalf("width %d: part %d went before part %d: %q", w, i, gone, s)
			}
		}
		seen[gone] = true
		for _, want := range []string{"claude 5h 52%", "grok 7d 7%", "! Dispatcher"} {
			if gone > 1 && !strings.Contains(s, want) {
				t.Fatalf("width %d: %q lost: %q", w, want, s)
			}
		}
		if !strings.Contains(s, back) || !strings.Contains(s, "100%") {
			t.Fatalf("width %d: the held provider's figure or hour lost: %q", w, s)
		}
	}
	for i := 0; i <= 5; i++ {
		if !seen[i] {
			t.Errorf("step %d never seen: %v", i, seen)
		}
	}
}

// Every width: exact cells, the bus's own trouble and a held provider's hour
// last of all.
func TestStateLineNarrow(t *testing.T) {
	d := stateData()
	d.budgets = stateBudgets()
	for _, p := range []string{"google", "moonshot", "xai"} {
		d.budgets[p] = bus.BudgetSnapshot{Windows: []bus.BudgetWindow{stateWindow("7d", 7, 80*time.Hour, 10080, 0)}}
	}
	d.holds = map[string]int64{"openai": shellNow.Add(40 * time.Minute).Unix()}
	d.health = health{since: shellNow.Add(-42 * time.Second), err: "refused"}
	back := "back " + shellNow.Add(40*time.Minute).Local().Format("15:04")
	for w := 48; w <= 80; w++ {
		s := stateRow(d, w)
		if Width(s) != w || !strings.Contains(s, "! Bus") || !strings.Contains(s, "100% "+back) || strings.Contains(s, GlyphEllipsis) {
			t.Errorf("width %d (%d cells): %q", w, Width(s), s)
		}
	}
	for w := 1; w < 48; w++ {
		if s := stateRow(d, w); Width(s) != w {
			t.Errorf("width %d: %d cells", w, Width(s))
		}
	}
}

// The first line keeps what is not a service or a quota.
func TestStateLineFirstLineKeepsTheRest(t *testing.T) {
	d := stateData()
	d.self, d.pilot, d.update, d.theme = "charlie", "master", "v9.9.9", GlyphDark
	d.strip = queueStrip{decide: 3}
	d.quotaDrain = "openai"
	d.budgets = stateBudgets()
	rows := headerRows(d, 200, TierWide, 2)
	for _, want := range []string{"demo", "3 for you", "pilot master", "v9.9.9", GlyphDark, "drained by quota codex", d.now.Format("15:04:05")} {
		if !strings.Contains(rows[0].text(), want) {
			t.Errorf("first line lacks %q: %q", want, rows[0].text())
		}
		if strings.Contains(rows[1].text(), want) {
			t.Errorf("%q is on the state line too", want)
		}
	}
}

// Every page has it, and a click still acts: health opens F5.
func TestStateLineOnEveryPageAndItsClicks(t *testing.T) {
	pinLocal(t)
	for _, w := range []int{190, 120, 100, 80} {
		m := fixtureShell(t, w, 40)
		for _, key := range []string{"1", "2", "3"} {
			m = step(t, m, tea.KeyPressMsg{Code: rune(key[0]), Text: key})
			if row := plainRow(m, m.layout.Header.Y+1); !strings.Contains(row, "Bus") && !strings.Contains(row, "others") && !strings.Contains(row, "services") || !strings.Contains(row, "claude") {
				t.Errorf("width %d, page %s: %q", w, key, row)
			}
		}
	}
	m := fixtureShell(t, 190, 45)
	m.snap.guardian = guardianSummary{Total: 4, ToDo: 1}
	m.snap.dispatch = "ready"
	m.refresh()
	x, y := chipX(t, m, hitHealth)
	_, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
	x = spans[slices.IndexFunc(spans, func(s headerSpan) bool { return s.hit == hitHealth })].x
	if y != 1 || !strings.HasPrefix(string([]rune(plainRow(m, y))[x:]), "! Health 1 to do") {
		t.Fatalf("health's span at %d,%d: %q", x, y, plainRow(m, y))
	}
	m = step(t, m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if !m.rd.open() || m.rd.top().kind != ovHealth {
		t.Fatal("a click on Health does not open F5")
	}
}

// The alert line comes only when something is broken; "1 to do" is not.
func TestStateLineAlerts(t *testing.T) {
	base := func() Model {
		m := fixtureShell(t, 160, 45)
		m.snap.pause, m.snap.guardianHealth = nil, map[string]guardian.Record{}
		m.snap.health, m.snap.dispatch, m.snap.missions = health{ok: true}, "ready", "idle"
		m.nowM.Rows, m.forYou = nil, nil
		return m
	}
	first := func(m Model) string {
		if a := m.alerts(); len(a) > 0 {
			return a[0].text()
		}
		return ""
	}
	m := base()
	m.snap.guardian = guardianSummary{Total: 4, ToDo: 1}
	if got := first(m); got != "" {
		t.Errorf("a thing to do alerts: %q", got)
	}
	m.snap.health = health{}
	if got := first(m); got != "" {
		t.Errorf("a bus not read yet alerts: %q", got)
	}
	m.snap.health = health{since: m.now.Add(-42 * time.Second), err: "refused"}
	m.snap.dispatch = "down"
	if got := first(m); !strings.Contains(got, "broker down 42s") {
		t.Errorf("the broker's alert is not first: %q", got)
	}
	for _, s := range []string{"failed", "gave-up", "down", "stopped"} {
		m := base()
		m.snap.missions = s
		if got := first(m); !strings.Contains(got, "missions "+serviceText(s)) || !strings.Contains(got, "F3") {
			t.Errorf("missions %s: %q", s, got)
		}
		m.snap.dispatch = "down" // the project's services: one alert says it
		if n := len(m.alerts()); n != 1 {
			t.Errorf("missions %s with dispatch down: %d alerts", s, n)
		}
	}
	for _, s := range []string{"idle", "", "starting", "waiting-git"} {
		m := base()
		m.snap.missions = s
		if got := first(m); got != "" {
			t.Errorf("missions %q alerts: %q", s, got)
		}
	}
}

// display.icons: an icon beside the name, the first thing to go for room.
func TestStateLineIconsGoFirst(t *testing.T) {
	d := stateData()
	d.budgets, d.icons = stateBudgets(), iconsNerd
	s := stateRow(d, 220)
	for _, want := range []string{"● " + nfBus + " Bus", "● " + nfCallSplit + " Dispatcher", "● " + nfCalendarClk + " Missions", "● " + nfHeartPulse + " Health", nfAlphaA + " claude 5h"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in %q", want, s)
		}
	}
	off := d
	off.icons = iconsOff
	for w := 220; w >= 60; w-- {
		if s := stateRow(d, w); !strings.Contains(s, nfBus) && s != stateRow(off, w) {
			t.Fatalf("width %d: %q, without icons %q", w, s, stateRow(off, w))
		}
	}
}

// One row (a terminal under 12 rows): the services as one word, the held
// provider first.
func TestStateLineOnOneRow(t *testing.T) {
	d := stateData()
	d.dispatch, d.budgets = "down", stateBudgets()
	d.holds = map[string]int64{"openai": shellNow.Add(40 * time.Minute).Unix()}
	rows := headerRows(d, 79, TierNarrow, 1)
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, want := range []string{"demo", "! Dispatcher", "codex 5h 100% back"} {
		if !strings.Contains(rows[0].text(), want) {
			t.Errorf("no %q in %q", want, rows[0].text())
		}
	}
	for w := 1; w <= 120; w++ {
		if got := headerRows(d, w, TierNarrow, 1)[0].Width(); got != w {
			t.Fatal(fmt.Sprint("width ", w, ": ", got))
		}
	}
}

// A hold's hour names its day when that is not today, as display.date_format
// writes it: on the gauge, in the label and in the drain's mark.
func TestStateLineLongHoldSaysItsDay(t *testing.T) {
	pinLocal(t)
	t.Cleanup(func() { dateFormat = quota.DateRelative })
	for _, c := range []struct {
		format string
		in     time.Duration
		want   string
	}{
		{quota.DateRelative, 40 * time.Minute, "15:44"},
		{quota.DateRelative, 9 * time.Hour, "tomorrow 00:04"},
		{quota.DateRelative, 80 * time.Hour, "Thu 29 Oct 23:04"},
		{quota.DateISO, 40 * time.Minute, "15:44"},
		{quota.DateISO, 80 * time.Hour, "2026-10-29 23:04"},
		{quota.DateClock12, 40 * time.Minute, "3:44 PM"},
		{quota.DateClock12, 9 * time.Hour, "tomorrow 12:04 AM"},
	} {
		in, want := c.in, c.want
		dateFormat = c.format
		until := shellNow.Add(in)
		d := stateData()
		d.budgets = map[string]bus.BudgetSnapshot{"openai": {Windows: []bus.BudgetWindow{stateWindow("7d", 100, in, 10080, 0)}}}
		d.holds = map[string]int64{"openai": until.Unix()}
		if got := stateRow(d, 160); !strings.Contains(got, "100% back "+want+" ") {
			t.Errorf("in %v: %q lacks back %s", in, got, want)
		}
		if got := providerLabelText("openai", d); !strings.Contains(got, "(held until "+want+")") {
			t.Errorf("in %v: label %q lacks %s", in, got, want)
		}
		d.holds, d.quotaDrain = nil, "openai"
		if got := quotaDrainMark(d).text(); !strings.Contains(got, "resets "+want+" (") {
			t.Errorf("in %v: drain %q lacks %s", in, got, want)
		}
	}
}

// A service only in hand has a grey dot, so a count that holds it is not green.
func TestStateLineCountWithAGreyDotIsNotGreen(t *testing.T) {
	d := stateData()
	d.dispatch = "standby"
	for inHand, want := range map[int]Role{0: RoleOK, 1: RoleMuted} {
		d.guardian.InHand = inHand
		for _, less := range []int{lessFine, lessCounts} {
			l, _ := servicesLine(stateServices(d), iconsOff, less)
			i := slices.IndexFunc(l, func(s Seg) bool { return strings.HasPrefix(s.Text, signFine) })
			if i < 0 || !strings.HasPrefix(l[i+1].Text, "3") || l[i].Role != want {
				t.Errorf("in hand %d, step %d: the count's dot is not %v in %+v", inHand, less, want, l)
			}
		}
	}
}

// Under 12 rows a service named on the one line still has its label and its click.
func TestStateLineOnOneRowKeepsItsClicks(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 120, 11)
	m.snap.health, m.snap.dispatch, m.snap.guardian = health{ok: true}, "waiting-git", guardianSummary{Total: 4, ToDo: 1}
	m.refresh()
	if m.layout.Header.H != 1 {
		t.Fatalf("header of %d rows", m.layout.Header.H)
	}
	row := plainRow(m, 0)
	for name, hit := range map[string]headerHit{"! Dispatcher": hitDispatch, "! Health": hitHealth} {
		i := strings.Index(row, name)
		if i < 0 {
			t.Fatalf("no %q in %q", name, row)
		}
		x := Width(row[:i])
		for _, at := range []int{x, x + Width(name) - 1} {
			if got := m.hoverTargetAt(at, 0); got.hit != hit || got.x != x {
				t.Errorf("%s at %d: target %+v, want x %d", name, at, got, x)
			}
		}
	}
	m = step(t, m, tea.MouseClickMsg{X: Width(row[:strings.Index(row, "! Health")]), Y: 0, Button: tea.MouseLeft})
	if !m.rd.open() || m.rd.top().kind != ovHealth {
		t.Fatal("a click on Health does not open F5")
	}
}

// The least used provider goes first, a held one last even when it is the
// least used.
func TestStateLineDropsAHeldProviderLast(t *testing.T) {
	gs := []stateGauge{
		{provider: "anthropic", b: bus.BudgetSnapshot{Windows: []bus.BudgetWindow{stateWindow("5h", 90, time.Hour, 300, 0)}}},
		{provider: "openai", held: true, until: shellNow.Add(time.Hour), b: bus.BudgetSnapshot{Windows: []bus.BudgetWindow{stateWindow("5h", 3, time.Hour, 300, 0)}}},
		{provider: "xai", b: bus.BudgetSnapshot{Windows: []bus.BudgetWindow{stateWindow("5h", 40, time.Hour, 300, 0)}}},
	}
	for _, want := range []string{"anthropic openai", "openai", ""} {
		gs = dropGauge(gs, shellNow)
		var got []string
		for _, g := range gs {
			got = append(got, g.provider)
		}
		if strings.Join(got, " ") != want {
			t.Fatalf("left %v, want %q", got, want)
		}
	}
}

// The one window kept is a recent reading, before an old one that is fuller.
func TestStateLineKeepsARecentWindowBeforeAnOldOne(t *testing.T) {
	g := stateGauge{provider: "anthropic", b: bus.BudgetSnapshot{Windows: []bus.BudgetWindow{
		stateWindow("5h", 20, 2*time.Hour, 300, 0), stateWindow("7d", 80, 80*time.Hour, 10080, 45*time.Minute)}}}
	if w, ok := g.fullest(shellNow); !ok || w.Name != "5h" {
		t.Errorf("kept %q, want the recent 5h", w.Name)
	}
}

// While the broker is down it alone is said: the missions' state is not known.
func TestStateLineNoMissionsAlertWhileTheBrokerIsDown(t *testing.T) {
	m := fixtureShell(t, 160, 45)
	m.snap.dispatch, m.snap.missions = "ready", "failed"
	m.snap.health = health{ok: true}
	if _, ok := m.missionsAlert(); !ok {
		t.Fatal("no missions alert with the broker up")
	}
	m.snap.health = health{since: m.now.Add(-42 * time.Second), err: "refused"}
	if s, ok := m.missionsAlert(); ok {
		t.Errorf("a missions alert while the broker is down: %q", s)
	}
}
