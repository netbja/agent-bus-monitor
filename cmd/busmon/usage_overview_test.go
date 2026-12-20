package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// usageAgents are the nine agents of the target picture, each with tokens
// today: name, provider, input, output.
var usageAgents = []struct {
	name, provider string
	in, out        int64
}{
	{"reviewer-codex", "openai", 2_600_000, 553_000},
	{"coder2", "anthropic", 1_100_000, 351_000},
	{"coder", "anthropic", 863_000, 301_000},
	{"foureyes", "anthropic", 835_000, 189_000},
	{"sentinel", "anthropic", 556_000, 2_000},
	{"master", "anthropic", 432_000, 106_000},
	{"architect", "anthropic", 405_000, 94_000},
	{"security", "anthropic", 434_000, 43_000},
	{"docs", "anthropic", 132_000, 2_000},
}

// usageShared is the poller's state for the Usage overview: the nine agents
// registered and proved, their tokens today and on four earlier days, a
// complete 24h of quarters (input rising through the day), two accounts.
func usageShared(now time.Time) *shared {
	day := func(back int) string { return now.In(time.Local).AddDate(0, 0, -back).Format("2006-01-02") }
	rows := map[string]bus.TokenRow{}
	agents := map[string]*agentState{}
	cur := now.Unix() - now.Unix()%900
	q := map[string]bus.TokenRow{}
	for i, a := range usageAgents {
		agents[a.name] = &agentState{registered: true, pid: 100 + i, identSession: fmt.Sprintf("0198e5c4-%s-1", a.name), provider: a.provider, state: "idle", lastSeen: now}
		if a.provider == "openai" {
			agents[a.name].client = "codex"
		}
		rows[bus.TokenKey(day(0), a.name, a.provider)] = bus.TokenRow{In: a.in, Out: a.out}
		for b := range 96 {
			q[bus.TokenQuarterKey(cur-int64(95-b)*900, a.name, a.provider)] = bus.TokenRow{In: int64(b+1) * 100, Out: 30}
		}
	}
	for back, v := range map[int]int64{1: 9_800_000, 2: 3_100_000, 3: 8_500_000, 5: 10_700_000} {
		rows[bus.TokenKey(day(back), "coder", "anthropic")] = bus.TokenRow{In: v}
	}
	obs := now.UnixMilli()
	return &shared{agents: agents, person: "charlie", health: health{ok: true},
		budgets: map[string]bus.BudgetSnapshot{
			"anthropic": {Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: 7, ResetsAt: now.Add(3 * time.Hour).Unix(), ObservedAt: obs}, {Name: "7d", UsedPct: 56, ResetsAt: now.Add(80 * time.Hour).Unix(), ObservedAt: obs}}},
			"openai":    {Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: 1, ResetsAt: now.Add(4 * time.Hour).Unix(), ObservedAt: obs}, {Name: "7d", UsedPct: 7, ResetsAt: now.Add(100 * time.Hour).Unix(), ObservedAt: obs}}},
		},
		tok: tokState{polled: true, projects: []tokProject{
			{name: "agent-bus-monitor", known: true, days: daysOf(rows), rows: rows,
				q15: tokQuarters{known: true, rows: q, meta: bus.TokenQuartersMeta{At: now.UnixMilli(), From: cur - 95*900}}},
			{name: "blog", known: true, days: map[string]bus.TokenRow{day(0): {In: 5}}},
		}},
	}
}

// usageShell is busmon at w x h on st, the U page open.
func usageShell(t *testing.T, st *shared, w, h int) Model {
	t.Helper()
	pinLocal(t)
	withRendering(t, renderMode)
	m := newShell(shellConfig{project: "agent-bus-monitor", self: "charlie", st: st, getenv: func(string) string { return "" }})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	m = keys(t, m, 'U')
	if !m.rd.open() || m.rd.top().kind != ovTokens {
		t.Fatal("U opened no tokens page")
	}
	return m
}

// screenRows is the screen's text, one string per row.
func screenRows(m Model) []string { return strings.Split(m.grid().plain(), "\n") }

// rowWith is the first screen row holding every s, -1 when none does.
func rowWith(rows []string, s ...string) int {
	for i, r := range rows {
		all := true
		for _, x := range s {
			all = all && strings.Contains(r, x)
		}
		if all {
			return i
		}
	}
	return -1
}

// busmon-usage MASTER.md, Scope and layout: at 190x48 the first row holds
// the account limits, the 24h chart and the seven days side by side (about
// 25/52/23 %), the second the agents and the insights (72/28), and all nine
// agents are on screen without scrolling.
func TestUsageOverviewAt190x48(t *testing.T) {
	m := usageShell(t, usageShared(shellNow), 190, 48)
	rows := screenRows(m)
	r1 := rowWith(rows, "Account limits", "Token rate", "7 days")
	if r1 < 0 {
		t.Fatalf("no row holds the three first panels:\n%s", strings.Join(rows, "\n"))
	}
	acc, chart, week := strings.Index(rows[r1], "Account limits"), strings.Index(rows[r1], "Token rate"), strings.Index(rows[r1], "7 days")
	if !(acc < chart && chart < week) {
		t.Errorf("first row order: %d %d %d", acc, chart, week)
	}
	body := m.readerRect().W - 2
	if share := float64(Width(rows[r1][:strings.Index(rows[r1], "Token rate")])) / float64(body); share < 0.2 || share > 0.32 {
		t.Errorf("account limits take %.0f%% of the row, want about 25%%:\n%s", share*100, rows[r1])
	}
	r2 := rowWith(rows, "Agents", "today", "Insights")
	if r2 <= r1 {
		t.Fatalf("no second row of agents and insights below the first:\n%s", strings.Join(rows, "\n"))
	}
	for _, a := range usageAgents {
		if rowWith(rows[r2:], " "+a.name+" ") < 0 {
			t.Errorf("%s is not on screen at 190x48:\n%s", a.name, strings.Join(rows, "\n"))
		}
	}
	// Each quota stands alone (used %, bar, reset); no aggregate percent in
	// the panel's title.
	if strings.Contains(rows[r1], "%") {
		t.Errorf("an aggregate percent in the first row's titles: %q", rows[r1])
	}
	if rowWith(rows, "CLAUDE") < 0 || rowWith(rows, "CODEX") < 0 || rowWith(rows, "56%", "resets") < 0 {
		t.Errorf("a quota is missing its percent or reset:\n%s", strings.Join(rows, "\n"))
	}
}

// Rendering: the chart draws input and output on one zero-based scale with
// a legend and time ticks; its labels read the scale's top and 0.
func TestUsageChartPanel(t *testing.T) {
	pinLocal(t)
	s := quarterSeries(usageShared(shellNow).tok.projects[0].q15, shellNow)
	lines := chartPanel(s, graphsBraille, 90, 10, shellNow, -1)
	text := linesText(lines)
	if len(lines) != 10 {
		t.Fatalf("the panel body is %d lines, want 10:\n%s", len(lines), text)
	}
	for _, l := range lines {
		if l.Width() != 90 {
			t.Errorf("a line is %d cells, want 90: %q", l.Width(), l.text())
		}
	}
	// 9 agents x 9600 at the last bucket: the top is 100k; 0 at the bottom row.
	if !strings.HasPrefix(strings.TrimSpace(lines[0].text()), "100k") || !strings.HasPrefix(strings.TrimSpace(lines[8].text()), "0") {
		t.Errorf("the scale's labels:\n%s", text)
	}
	ticks := lines[9].text()
	for _, h := range []string{"16:00", "20:00", "00:00", "08:00", "12:00"} {
		if !strings.Contains(ticks, h) {
			t.Errorf("the time ticks lack %s: %q", h, ticks)
		}
	}
	var in, out bool
	for _, l := range lines[:9] {
		for _, sg := range l {
			if r := []rune(sg.Text); len(r) > 0 && r[0] >= 0x2801 && r[0] <= 0x28FF {
				in = in || sg.Role == usageInRole
				out = out || sg.Role == usageOutRole
			}
		}
	}
	if !in || !out {
		t.Errorf("braille dots in the input colour %v, output colour %v", in, out)
	}
	if got := linesText([]Line{usageLegend()}); !strings.Contains(got, "input") || !strings.Contains(got, "output") {
		t.Errorf("legend: %q", got)
	}
}

// The seven local days: today's bar highlighted, each day labelled; without
// quarters the chart is gone and the seven days take its room.
func TestUsageWeekPanel(t *testing.T) {
	st := usageShared(shellNow)
	m := usageShell(t, st, 190, 48)
	rows := screenRows(m)
	if rowWith(rows, "Mon", "Sun") < 0 {
		t.Errorf("the days are not labelled:\n%s", strings.Join(rows, "\n"))
	}
	today := shellNow.Weekday().String()[:3]
	var hi bool
	for _, l := range weekPanel(st.tok.projects[0], shellNow, graphsBraille, 40, 10) {
		for _, sg := range l {
			if sg.Text == today && sg.Bold && sg.Role == usageTodayRole {
				hi = true
			}
		}
	}
	if !hi {
		t.Error("today's label is not highlighted")
	}
	// and its bar: today's column in the accent, every other day's in blue
	for _, l := range weekPanel(st.tok.projects[0], shellNow, graphsBraille, 42, 10) {
		x := 0
		for _, sg := range l {
			if strings.Contains(sg.Text, GlyphBarFull) {
				if want := map[bool]Role{true: usageTodayRole, false: usageDayRole}[x >= 36]; sg.Role != want {
					t.Errorf("the bar at cell %d is in role %d, want %d", x, sg.Role, want)
				}
			}
			x += Width(sg.Text)
		}
	}
	st.tok.projects[0].q15 = tokQuarters{}
	rows = screenRows(usageShell(t, st, 190, 48))
	r := rowWith(rows, "Account limits", "7 days")
	if r < 0 || strings.Contains(rows[r], "Token rate") {
		t.Fatalf("without quarters the chart must go:\n%s", strings.Join(rows, "\n"))
	}
	if w := Width(rows[r]) - Width(rows[r][:strings.Index(rows[r], "7 days")]); w < 120 {
		t.Errorf("the seven days did not widen into the chart's room: %q", rows[r])
	}
}

// The agents panel: sorted by total, provider, input, output, total and
// share of the project's total, a bar scaled to 100% of the project's
// volume in the series' colours.
func TestUsageAgentsPanel(t *testing.T) {
	m := usageShell(t, usageShared(shellNow), 190, 48)
	rows := screenRows(m)
	rows = rows[rowWith(rows, "Agents", "Insights"):] // the panel, not the Agents band over the page
	prev := -1
	for _, a := range usageAgents {
		r := rowWith(rows, " "+a.name+" ")
		if r <= prev {
			t.Errorf("%s out of order (row %d after %d)", a.name, r, prev)
		}
		prev = r
	}
	r := rowWith(rows, " reviewer-codex ")
	for _, s := range []string{"openai", "2.6M", "553k", "3.2M", "35.0%"} {
		if !strings.Contains(rows[r], s) {
			t.Errorf("reviewer-codex's row lacks %q: %q", s, rows[r])
		}
	}
	var total int64
	for _, a := range usageAgents {
		total += a.in + a.out
	}
	ag := agentsPanelOf(m)
	bar := func(name string) (in, out int) {
		for _, l := range ag {
			if !strings.HasPrefix(l.text(), name+" ") {
				continue
			}
			for _, sg := range l {
				if strings.Contains(sg.Text, GlyphBarFull) {
					n := strings.Count(sg.Text, GlyphBarFull)
					switch sg.Role {
					case usageInRole:
						in += n
					case usageOutRole:
						out += n
					}
				}
			}
		}
		return in, out
	}
	in, out := bar("reviewer-codex")
	w := usageBarWidth(ag)
	if want := int(math.Round(float64(2_600_000+553_000) / float64(total) * float64(w))); in+out != want || in <= out || out == 0 {
		t.Errorf("reviewer-codex's bar: %d in + %d out of %d cells, want %d in all", in, out, w, want)
	}
}

// agentsPanelOf is the agents panel's body, as the page draws it.
func agentsPanelOf(m Model) []Line {
	s := m.snap
	return agentsPanel(iconsOff, s.tok, s.agents, m.cfg.project, m.now, usagePanelW, false, true)
}

// usagePanelW is the agents panel's body width in agentsPanelOf.
const usagePanelW = 130

// usageBarWidth is the bar column's width in an agents panel body: the
// cells of its header's "share" column to the line's end.
func usageBarWidth(ls []Line) int {
	for _, l := range ls {
		t := l.text()
		if i := strings.Index(t, "share"); i >= 0 {
			return usagePanelW - Width(t[:i+len("share")]) - 2
		}
	}
	return 0
}

// Insights: the leading contributor, each provider's weekly quota left, the
// most input-heavy agent with its counts, the daily average with coverage.
func TestUsageInsights(t *testing.T) {
	st := usageShared(shellNow)
	text := linesText(insightsPanel(takeSnapshot(st, shellNow).tok, st.budgets, st.agents, "agent-bus-monitor", shellNow, 40))
	for _, s := range []string{"Top consumer", "reviewer-codex", "35.0%",
		"Weekly quota left", "Claude 44%", "Codex 93%",
		"Input-heavy", "sentinel", "556k in / 2k out",
		"Daily average", "over 7 days"} {
		if !strings.Contains(text, s) {
			t.Errorf("insights lack %q:\n%s", s, text)
		}
	}
}

// Resize (Rendering): at 120x40 the insights leave the agents' row; at
// 80x24 every panel stacks and scrolls, the totals and resets kept.
func TestUsageResize(t *testing.T) {
	m := usageShell(t, usageShared(shellNow), 120, 40)
	page := linesText(m.rd.top().body)
	if rowWith(strings.Split(page, "\n"), "Agents", "Insights") >= 0 {
		t.Errorf("at 120 the insights still share the agents' row:\n%s", page)
	}
	if !strings.Contains(page, "Insights") {
		t.Errorf("at 120 the insights are gone:\n%s", page)
	}
	m = usageShell(t, usageShared(shellNow), 80, 24)
	page = linesText(m.rd.top().body)
	ls := strings.Split(page, "\n")
	for _, s := range []string{"Account limits", "Token rate", "7 days", "Agents", "Insights"} {
		r := rowWith(ls, s)
		if r < 0 {
			t.Errorf("at 80 the %s panel is gone", s)
			continue
		}
		for _, o := range []string{"Account limits", "Token rate", "7 days", "Insights"} {
			if o != s && strings.Contains(ls[r], o) {
				t.Errorf("at 80 %s and %s share a row: %q", s, o, ls[r])
			}
		}
	}
	for _, s := range []string{"resets", "3.2M", "35.0%"} {
		if !strings.Contains(page, s) {
			t.Errorf("at 80 %q is lost:\n%s", s, page)
		}
	}
}

// panelOf is the body of the page's box titled title, one string per line
// (between "│ " and " │"), nil when no box has that title. Every cell of the
// lines is one rune (icons off).
func panelOf(lines []string, title string) []string {
	for i, l := range lines {
		r := []rune(l)
		at := strings.Index(l, glyphTopLeft+glyphHorizontal+" "+title)
		if at < 0 {
			continue
		}
		c0 := len([]rune(l[:at]))
		c1 := c0 + 1
		for c1 < len(r) && string(r[c1]) != glyphTopRight {
			c1++
		}
		var out []string
		for _, b := range lines[i+1:] {
			br := []rune(b)
			if len(br) <= c1 || string(br[c0]) == glyphBottomLeft {
				break
			}
			out = append(out, string(br[c0+2:c1-1]))
		}
		return out
	}
	return nil
}

// A day's value as wide as its column is shown, unless the next column's
// value sits on the same line (they would touch): 19.8M in 5-cell columns.
func TestUsageWeekValueFillsItsColumn(t *testing.T) {
	pinLocal(t)
	day := func(back int) string { return shellNow.AddDate(0, 0, -back).Format("2006-01-02") }
	week := func(vals map[int]int64) string {
		p := tokProject{known: true, days: map[string]bus.TokenRow{}}
		for back, v := range vals {
			p.days[day(back)] = bus.TokenRow{In: v}
		}
		return linesText(weekPanel(p, shellNow, graphsBlock, 35, 8))
	}
	if s := week(map[int]int64{4: 19_800_000, 1: 2_000_000}); !strings.Contains(s, "19.8M") {
		t.Errorf("a lone 5-cell value in a 5-cell column is hidden:\n%s", s)
	}
	s := week(map[int]int64{4: 19_800_000, 3: 19_700_000})
	if strings.Contains(s, "19.8M") || !strings.Contains(s, "19.7M") {
		t.Errorf("two touching values: the left one must give way:\n%s", s)
	}
	// nor against the next column's bar on its line
	if s := week(map[int]int64{4: 11_000_000, 3: 19_700_000}); strings.Contains(s, "11.0M") {
		t.Errorf("a value touches the next bar:\n%s", s)
	}
}

// The time ticks keep one step: at 40 cells for 24 hours (1.7 cells an
// hour) every 6 hours, on the local clock's 00, 06, 12 and 18.
func TestUsageChartTicksStep(t *testing.T) {
	pinLocal(t)
	start := time.Date(2026, 10, 25, 15, 15, 0, 0, time.UTC).Unix()
	got := strings.Fields(chartTicks(start, 96, 40))
	if strings.Join(got, " ") != "18:00 00:00 06:00 12:00" {
		t.Errorf("ticks %q, want 18:00 00:00 06:00 12:00", got)
	}
}

// The daily average (reviewer-codex on usage PR3): a complete pass makes a
// day with no row a day with no tokens, so it counts; 100 tokens on one
// day of seven read 14/day, not 100. A pass still counting marks it ~.
func TestUsageDailyAverageCountsEmptyDays(t *testing.T) {
	for _, c := range []struct {
		name    string
		partial bool
		want    string
	}{
		{"complete", false, "14/day  over 7 days"},
		{"still counting", true, "~14/day  over 7 days, still counting"},
	} {
		st := usageShared(shellNow)
		day := tokens.LastDays(shellNow, time.Local, 7)[6]
		st.tok.projects[0].days = map[string]bus.TokenRow{day: {In: 60, Out: 40}}
		st.tok.projects[0].partial = c.partial
		text := linesText(insightsPanel(takeSnapshot(st, shellNow).tok, st.budgets, st.agents, "agent-bus-monitor", shellNow, 60))
		if !strings.Contains(text, c.want) {
			t.Errorf("%s: want %q:\n%s", c.name, c.want, text)
		}
	}
}

// The U key's help names what the page shows (foureyes on usage PR3): the
// projects side by side are gone.
func TestTokensHelpLine(t *testing.T) {
	for _, b := range bindings(ModePanel) {
		if b.Act == ActTokens {
			if strings.Contains(b.Help, "every project") || !strings.Contains(b.Help, "24h chart") {
				t.Errorf("U help: %q", b.Help)
			}
			return
		}
	}
	t.Fatal("no U binding")
}
