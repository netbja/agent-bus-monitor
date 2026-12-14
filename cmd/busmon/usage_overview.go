package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// The Usage overview (busmon-usage MASTER.md): the U page's panels. The
// first row holds the account limits, the rolling 24h chart and the seven
// local days (about 25/52/23 %), the second the open project's agents and
// the insights (72/28): the open project only, every panel. On
// resize the insights leave the agents' row first, then every panel stacks;
// the page scrolls. Numbers stay authoritative; no cost, no new read.

// The series' colours: input cyan, output violet, both in one cell neutral
// (one foreground per cell); today's bar the accent, the other days blue.
const (
	usageInRole    = RoleAccent
	usageOutRole   = RoleDispatch
	usageBothRole  = RoleMuted
	usageTodayRole = RoleAccent
	usageDayRole   = RoleDone
)

// The widths from which the first row stays three panels wide and the
// agents keep the insights beside them; below usageMidWidth every panel
// stacks.
const (
	usageWideWidth = 150
	usageMidWidth  = 100
	usageChartRows = 9 // a chart or week panel's body when nothing taller sits beside it
)

// titledBox frames body in a w-cell box of h body lines (padded or cut),
// title on its top border at the left, right at its right.
func titledBox(title, right Line, body []Line, w, h int) []Line {
	inner := max(1, w-4)
	top := Line{S(RoleLine, glyphTopLeft+glyphHorizontal+" ")}
	tl := FitLine(title, max(0, min(title.Width(), inner-1)))
	top = append(top, tl...)
	room := w - 2 - 2 - tl.Width() // corners, "─ " already drawn
	rw := 0
	if right.Width() > 0 && right.Width()+4 <= room {
		rw = right.Width() + 2
	}
	top = append(top, S(RoleLine, " "+strings.Repeat(glyphHorizontal, max(0, room-1-rw))))
	if rw > 0 {
		top = append(append(top, S(RoleLine, " ")), right...)
		top = append(top, S(RoleLine, " "))
	}
	top = append(top, S(RoleLine, glyphTopRight))
	out := []Line{FitLine(top, w)}
	for i := range h {
		var l Line
		if i < len(body) {
			l = body[i]
		}
		out = append(out, append(append(Line{S(RoleLine, glyphVertical+" ")}, FitLine(l, inner)...), S(RoleLine, " "+glyphVertical)))
	}
	return append(out, Line{S(RoleLine, glyphBottomLeft+strings.Repeat(glyphHorizontal, max(0, w-2))+glyphBottomRight)})
}

// sideBySide joins boxes of equal height left to right, one blank cell apart.
func sideBySide(boxes ...[]Line) []Line {
	var out []Line
	for i := range boxes[0] {
		var l Line
		for n, b := range boxes {
			if n > 0 {
				l = append(l, S(RoleText, " "))
			}
			l = append(l, b[i]...)
		}
		out = append(out, l)
	}
	return out
}

// split is width cut into parts by shares (the last takes the rest), one
// cell between parts.
func split(width int, shares ...float64) []int {
	avail := width - (len(shares) - 1)
	out := make([]int, len(shares))
	used := 0
	for i, s := range shares[:len(shares)-1] {
		out[i] = int(math.Round(float64(avail) * s))
		used += out[i]
	}
	out[len(out)-1] = avail - used
	return out
}

// usageLegend names the chart's two colours.
func usageLegend() Line {
	return Line{S(usageInRole, GlyphWorking), S(RoleMuted, " input  "), S(usageOutRole, GlyphWorking), S(RoleMuted, " output")}
}

// chartStyle is the chart's style for the page's graphs style: "" (no
// resolved style, the tests' default) draws blocks.
func chartStyle(graphs string) string {
	if graphs == "" {
		return graphsBlock
	}
	return graphs
}

// chartPanel is the 24h chart's body, w cells by h lines: the scale's labels
// at the left (its top, half, 0), h-1 chart lines, the time ticks under them.
// sel >= 0 is the inspected bucket: its column marked under the chart, in
// place of the ticks, with its start and end and its exact input and output
// (no reading for a gap).
func chartPanel(s usageSeries, graphs string, w, h int, now time.Time, sel int) []Line {
	high := 0.0
	for i := range s.in {
		for _, v := range []float64{s.in[i], s.out[i]} {
			if !math.IsNaN(v) && v > high {
				high = v
			}
		}
	}
	top := finedraw.NiceTop(high)
	rows := max(1, h-1)
	label := func(r int) string {
		switch {
		case r == rows-1:
			return "0"
		case top <= 0:
			return ""
		case r == 0:
			return textfmt.TokCount(int64(top))
		case rows >= 5 && r == (rows-1)/2:
			return textfmt.TokCount(int64(top / 2))
		}
		return ""
	}
	lw := 1
	for r := range rows {
		lw = max(lw, Width(label(r)))
	}
	lw++ // a blank cell before the chart
	cols := max(1, w-lw)
	cells := finedraw.Chart(s.in, s.out, top, cols, rows, chartStyle(graphs))
	var out []Line
	for r, row := range cells {
		l := Line{S(RoleMuted, fmt.Sprintf("%*s ", lw-1, label(r)))}
		for _, c := range row {
			role, text := RoleDim, c.Text
			switch c.Part {
			case finedraw.ChartA:
				role = usageInRole
			case finedraw.ChartB:
				role = usageOutRole
			case finedraw.ChartBoth:
				role = usageBothRole
			default:
				text = " "
			}
			if n := len(l); n > 1 && l[n-1].Role == role {
				l[n-1].Text += text
				continue
			}
			l = append(l, S(role, text))
		}
		out = append(out, l)
	}
	if sel >= 0 && sel < len(s.in) {
		return append(out, inspectLine(s, sel, lw, cols, chartStyle(graphs)))
	}
	out = append(out, Line{S(RoleMuted, strings.Repeat(" ", lw)+chartTicks(s.start, len(s.in), cols))})
	return out
}

// inspectLine is the line under the chart while bucket sel is inspected: a
// mark under its cell, its span and its exact values beside it (after the
// mark where they fit, else before it).
func inspectLine(s usageSeries, sel, lw, cols int, style string) Line {
	across := 1
	if style == finedraw.StyleBraille {
		across = 2
	}
	c := min(finedraw.ChartPoint(sel, len(s.in), cols*across)/across, cols-1) // the cell Chart draws it in
	start := s.start + int64(sel)*900
	text := time.Unix(start, 0).In(time.Local).Format("15:04") + "–" + time.Unix(start+900, 0).In(time.Local).Format("15:04") + "  "
	if math.IsNaN(s.in[sel]) {
		text += "no reading"
	} else {
		text += "in " + groupDigits(int(s.in[sel])) + "  out " + groupDigits(int(s.out[sel]))
	}
	tw := Width(text)
	l := Line{S(RoleMuted, strings.Repeat(" ", lw))}
	if c+2+tw <= cols {
		return append(l, S(RoleMuted, strings.Repeat(" ", c)), Seg{Text: GlyphUp, Role: RoleAccent, Bold: true}, S(RoleText, " "+text))
	}
	lead := max(0, c-tw-1)
	return append(l, S(RoleMuted, strings.Repeat(" ", lead)), S(RoleText, Fit(text, max(0, c-lead-1))+" "), Seg{Text: GlyphUp, Role: RoleAccent, Bold: true})
}

// chartTicks is the line under a chart of cols cells spanning n buckets from
// start: local clock hours, every 1, 2, 3, 4, 6 or 12 hours, the first step
// whose labels fit.
func chartTicks(start int64, n, cols int) string {
	span := float64(n * 900)
	step := 12
	for _, h := range []int{1, 2, 3, 4, 6, 12} {
		if float64(cols)*float64(h*3600)/span >= 7 {
			step = h
			break
		}
	}
	buf := []rune(strings.Repeat(" ", cols))
	end := -1
	t := time.Unix(start, 0).In(time.Local).Truncate(time.Hour)
	for ; t.Unix() <= start+int64(span); t = t.Add(time.Hour) {
		if t.Unix() < start || t.Hour()%step != 0 {
			continue
		}
		x := int(float64(t.Unix()-start) / span * float64(cols))
		at := min(max(0, x-2), cols-5)
		if at <= end || at < 0 {
			continue
		}
		copy(buf[at:], []rune(t.Format("15:04")))
		end = at + 5
	}
	return string(buf)
}

// weekValues are p's seven local days (in + cache writes + out, as the
// Projects rows count them), the oldest first.
func weekValues(p tokProject, now time.Time) (days []string, vals []int64) {
	days = tokens.LastDays(now, time.Local, 7)
	for _, d := range days {
		u := p.days[d]
		vals = append(vals, u.In+u.Write+u.Out)
	}
	return days, vals
}

// weekPanel is the seven days' body, w cells by h lines: one bar a day on
// one scale, its value above it, the day under it; today highlighted.
func weekPanel(p tokProject, now time.Time, graphs string, w, h int) []Line {
	days, vals := weekValues(p, now)
	var high int64
	for _, v := range vals {
		high = max(high, v)
	}
	cw := max(2, w/7)
	lead := strings.Repeat(" ", max(0, (w-7*cw)/2))
	bars := max(1, h-2) // a line for the tallest value, one for the days
	steps := []string{" ", GlyphSpark1, finedraw.Spark2, finedraw.Spark3, finedraw.Spark4, finedraw.Spark5, finedraw.Spark6, finedraw.Gauge, GlyphBarFull}
	if graphs == graphsASCII {
		steps = []string{" ", " ", " ", " ", "#", "#", "#", "#", "#"}
	}
	units := make([]int, 7)
	for i, v := range vals {
		if high > 0 {
			units[i] = int(math.Round(float64(v) / float64(high) * float64(bars*8)))
		}
		if v > 0 && units[i] == 0 {
			units[i] = 1 // a day with tokens is never an empty column
		}
	}
	today := len(days) - 1
	bw := max(1, cw-1)
	labelAt := func(i int) int { return (units[i]+7)/8 + 1 } // the line of day i's value, counted as level
	var out []Line
	for r := range bars + 1 { // line 0 only ever holds the tallest bar's value
		level := bars + 1 - r // this line's level from the bottom, 1..bars+1
		l := Line{S(RoleText, lead)}
		for i := range 7 {
			role := usageDayRole
			if i == today {
				role = usageTodayRole
			}
			cell := strings.Repeat(" ", cw)
			if lvl := units[i] - (level-1)*8; lvl > 0 {
				cell = strings.Repeat(steps[min(8, lvl)], bw) + " "
			} else if level == labelAt(i) { // just above the bar's top cell
				// a blank cell before the next column, or the whole column
				// when the next column has neither its value nor its bar on this line
				if v := textfmt.TokCount(vals[i]); Width(v) < cw || (Width(v) == cw && (i == 6 || labelAt(i+1) != level && units[i+1] <= (level-1)*8)) {
					cell, role = pad(v, cw), RoleMuted
				}
			}
			l = append(l, S(role, cell))
		}
		out = append(out, l)
	}
	labels := Line{S(RoleText, lead)}
	for i, d := range days {
		t, _ := time.ParseInLocation("2006-01-02", d, time.Local)
		name := t.Weekday().String()[:3]
		if cw < 4 {
			name = name[:1]
		}
		if i == today {
			labels = append(labels, Seg{Text: name, Role: usageTodayRole, Bold: true}, S(RoleText, strings.Repeat(" ", max(0, cw-Width(name)))))
			continue
		}
		labels = append(labels, S(RoleMuted, pad(name, cw)))
	}
	return append(out, labels)
}

// weekTitle is the seven days' panel title: their total, ~ while counting.
func weekTitle(p tokProject, now time.Time) Line {
	_, vals := weekValues(p, now)
	var total int64
	for _, v := range vals {
		total += v
	}
	t := Line{Seg{Text: "7 days", Role: RoleText, Bold: true}}
	if p.known {
		mark := ""
		if p.partial {
			mark = "~"
		}
		t = append(t, S(RoleMuted, " "+GlyphNone+" "+mark+textfmt.TokCount(total)))
	}
	return t
}

// openProject is the open project's facts in st (zero when not read).
func openProject(st tokState, project string) tokProject {
	for _, p := range st.projects {
		if p.name == project {
			return p
		}
	}
	return tokProject{name: project}
}

// usageAgentRows are the open project's agents today, the most first, and
// the project's total today.
func usageAgentRows(st tokState, agents map[string]*agentState, project string, now time.Time, pending bool) ([]tokens.AgentRow, int64) {
	open := openProject(st, project)
	snaps := map[string]bus.AgentSnapshot{}
	for n, a := range agents {
		if a.registered {
			snaps[n] = bus.AgentSnapshot{PID: a.pid, Provider: a.provider, Client: a.client, IdentSession: a.identSession}
		}
	}
	reason := tokReason(st, pending)
	days := tokens.LastDays(now, time.Local, 1)
	rows := tokens.AgentRows(open.rows, open.known, reason, snaps, days[0])
	var total int64
	for _, r := range rows {
		if r.In != nil {
			total += *r.In + *r.Out
		}
	}
	return rows, total
}

// tokReason is why the open project has no tokens to show: not read yet,
// its first reading pending, or no dispatcher counting them.
func tokReason(st tokState, pending bool) string {
	switch {
	case pending:
		return "first reading pending"
	case !st.polled:
		return "not read yet"
	}
	return "no tokens recorded (no dispatch service counting them)"
}

// agentsTitle is the agents panel's title: the period and the project's total.
func agentsTitle(st tokState, agents map[string]*agentState, project string, now time.Time) Line {
	_, total := usageAgentRows(st, agents, project, now, false)
	t := Line{Seg{Text: "Agents", Role: RoleText, Bold: true}, S(RoleMuted, " "+GlyphNone+" today "+GlyphNone+" "+Preview(project))}
	if openProject(st, project).known {
		t = append(t, S(RoleMuted, " "+GlyphNone+" "+textfmt.TokCount(total)+" tokens"))
	}
	return t
}

// agentsPanel is the agents panel's body at w cells: agent, provider, input
// (input + cache writes), output, total, share of the project's total and a
// bar of the same share of its width, input and output in their colours.
// An agent without a count reads ? with its reason; unless all, those fold
// into one line per reason (a lists them).
func agentsPanel(icons string, st tokState, agents map[string]*agentState, project string, now time.Time, w int, pending, all bool) []Line {
	return agentsTable(icons, "", false, st, agents, project, now, w, pending, all)
}

// usageSparkCells is the 24h sparkline's width in the agents panel: 96
// buckets, four a cell (block) or two (braille).
const usageSparkCells = 24

// agentsTable is agentsPanel, and with sparks each agent's last 24h
// (input + output, the 15-minute buckets) as a one-row sparkline on its own
// scale after the share, shape only, in the style graphs; where the panel
// cannot hold it beside a 6-cell bar it is the first to go.
func agentsTable(icons, graphs string, sparks bool, st tokState, agents map[string]*agentState, project string, now time.Time, w int, pending, all bool) []Line {
	iconW := 0
	if icons != iconsOff && icons != "" {
		iconW = 2
	}
	rows, total := usageAgentRows(st, agents, project, now, pending)
	fixed := 16 + 1 + iconW + 10 + 3*9 + 8 // name, provider, input/output/total, share
	q := openProject(st, project).q15
	sparkW := 0
	if sparks && q.known && w-fixed-2-(usageSparkCells+2) >= 6 {
		sparkW = usageSparkCells
	}
	barW := w - fixed - 2
	if sparkW > 0 {
		barW -= sparkW + 2
	}
	if barW < 6 {
		barW = 0
	}
	head := Line{S(RoleMuted, pad("agent", 16)+" "+pad("provider", iconW+10)+fmt.Sprintf(" %8s %8s %8s %7s", "input", "output", "total", "share"))}
	if sparkW > 0 {
		head = append(head, S(RoleMuted, "  "+pad("24h", sparkW)))
	}
	out := []Line{head}
	top := ""
	if len(rows) > 0 && rows[0].In != nil && *rows[0].In+*rows[0].Out > 0 {
		top = rows[0].Agent
	}
	provider := func(r tokens.AgentRow) Line {
		var l Line
		if iconW > 0 {
			client := ""
			if a := agents[r.Agent]; a != nil {
				client = a.client
			}
			l = append(l, iconPair(agentIcon(icons, client, r.Provider), r.Provider))
		}
		return append(l, S(providerRole(r.Provider, RoleMuted), Fit(Preview(r.Provider), 10)))
	}
	var folded []string
	foldedN := map[string]int{}
	for _, r := range rows {
		if r.In == nil {
			why := shortTokReason(r.Reason)
			if !all {
				if foldedN[why] == 0 {
					folded = append(folded, why)
				}
				foldedN[why]++
				continue
			}
			l := append(Line{S(RoleText, Fit(Preview(r.Agent), 16)+" ")}, provider(r)...)
			out = append(out, append(l, S(RoleMuted, fmt.Sprintf(" %8s %8s %8s  ", "?", "?", "?")), S(RoleMuted, Preview(why))))
			continue
		}
		sum := *r.In + *r.Out
		share := 0.0
		if total > 0 {
			share = float64(sum) * 100 / float64(total)
		}
		l := append(Line{S(RoleText, Fit(Preview(r.Agent), 16)+" ")}, provider(r)...)
		l = append(l, S(RoleText, fmt.Sprintf(" %8s %8s", textfmt.TokCount(*r.In), textfmt.TokCount(*r.Out))),
			Seg{Text: fmt.Sprintf(" %8s", textfmt.TokCount(sum)), Role: RoleText, Bold: r.Agent == top},
			S(RoleMuted, fmt.Sprintf(" %6.1f%%", share)))
		if sparkW > 0 {
			agent, prov := r.Agent, r.Provider
			s := quarterSeriesOf(q, now, func(a, p string) bool { return a == agent && p == prov })
			vals := make([]float64, len(s.in))
			for i := range vals {
				vals[i] = s.in[i] + s.out[i] // NaN stays a gap
			}
			l = append(l, S(RoleMuted, "  "), S(usageInRole, agentSpark(vals, sparkW, chartStyle(graphs))))
		}
		if barW > 0 {
			l = append(l, S(RoleText, "  "))
			l = append(l, stackedBar(*r.In, *r.Out, total, barW)...)
		}
		out = append(out, l)
	}
	for _, why := range folded {
		out = append(out, Line{S(RoleMuted, fmt.Sprintf("%d more %s %s  (a lists them)", foldedN[why], GlyphNone, why))})
	}
	return out
}

// agentSpark is vals over cells on their own highest value, shape only:
// each point the highest of the buckets it spans (gaps ignored, a span of
// gaps blank).
func agentSpark(vals []float64, cells int, style string) string {
	per := 1
	if style == finedraw.StyleBraille {
		per = 2
	}
	points := make([]float64, cells*per)
	top := 0.0
	for x := range points {
		lo := x * len(vals) / len(points)
		hi := max((x+1)*len(vals)/len(points), lo+1)
		v := math.NaN()
		for _, b := range vals[lo:min(hi, len(vals))] {
			if !math.IsNaN(b) && (math.IsNaN(v) || b > v) {
				v = b
			}
		}
		if math.IsNaN(v) {
			v = 0 // a span of gaps: blank (Level draws none for 0)
		}
		points[x] = v
		top = max(top, v)
	}
	return string([]rune(finedraw.Spark(points, top, style))[:cells]) // braille pads to one cell a point: its first cells hold the line
}

// stackedBar is in + out as a share of total over w cells: input's cells,
// then output's, then the track.
func stackedBar(in, out, total int64, w int) Line {
	if total <= 0 {
		return Line{S(RoleLine, strings.Repeat(GlyphBarEmpty, w))}
	}
	fill := int(math.Round(float64(in+out) / float64(total) * float64(w)))
	ci := 0
	if in+out > 0 {
		ci = int(math.Round(float64(in) / float64(in+out) * float64(fill)))
	}
	l := Line{}
	if ci > 0 {
		l = append(l, S(usageInRole, strings.Repeat(GlyphBarFull, ci)))
	}
	if fill-ci > 0 {
		l = append(l, S(usageOutRole, strings.Repeat(GlyphBarFull, fill-ci)))
	}
	if w-fill > 0 {
		l = append(l, Seg{Text: strings.Repeat(GlyphBarEmpty, w-fill), Role: RoleLine, Track: true})
	}
	return l
}

// weeklyWindow is a provider's weekly window, when it has an observed one.
func weeklyWindow(b bus.BudgetSnapshot) (bus.BudgetWindow, bool) {
	for _, w := range b.Windows {
		if (w.Name == "7d" || w.Name == "weekly") && !windowUnobserved(w) {
			return w, true
		}
	}
	return bus.BudgetWindow{}, false
}

// titleWord is s with its first letter upper case.
func titleWord(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// insightsPanel is the insights' body at w cells: the leading contributor,
// each provider's weekly quota left, the most input-heavy agent with its
// counts, the daily average with the days it covers. Only what the readings
// support: a fact without data is left out.
func insightsPanel(st tokState, budgets map[string]bus.BudgetSnapshot, agents map[string]*agentState, project string, now time.Time, w int) []Line {
	var out []Line
	item := func(head string, value Line) {
		out = append(out, Line{Seg{Text: head, Role: RoleText, Bold: true}}, append(Line{S(RoleText, "  ")}, value...))
	}
	rows, total := usageAgentRows(st, agents, project, now, false)
	if len(rows) > 0 && rows[0].In != nil && total > 0 {
		r := rows[0]
		item("Top consumer", Line{S(RoleText, Preview(r.Agent)), S(RoleMuted, fmt.Sprintf("  %.1f%%", float64(*r.In+*r.Out)*100/float64(total)))})
	}
	provs := make([]string, 0, len(budgets))
	for p := range budgets {
		provs = append(provs, p)
	}
	sort.Strings(provs)
	var left Line
	for _, p := range provs {
		if wk, ok := weeklyWindow(budgets[p]); ok {
			if len(left) > 0 {
				left = append(left, S(RoleText, "   "))
			}
			left = append(left, S(providerRole(p, RoleText), titleWord(providerLabel(p))), S(RoleText, fmt.Sprintf(" %.0f%%", max(0, 100-wk.UsedPct))))
		}
	}
	if len(left) > 0 {
		item("Weekly quota left", left)
	}
	heavy, ratio := -1, 0.0
	for i, r := range rows {
		if r.In == nil || *r.In+*r.Out == 0 {
			continue
		}
		if x := float64(*r.In) / float64(*r.In+*r.Out); x > ratio {
			heavy, ratio = i, x
		}
	}
	if heavy >= 0 {
		r := rows[heavy]
		item("Input-heavy agent", Line{S(RoleText, Preview(r.Agent)), S(RoleMuted, "  "+textfmt.TokCount(*r.In)+" in / "+textfmt.TokCount(*r.Out)+" out")})
	}
	open := openProject(st, project)
	if open.known {
		// Over all seven days (reviewer-codex): a pass makes a day with no
		// row a day with no tokens; one still counting is marked ~.
		_, vals := weekValues(open, now)
		var sum int64
		for _, v := range vals {
			sum += v
		}
		if sum > 0 {
			mark, note := "", "  over 7 days"
			if open.partial {
				mark, note = "~", note+", still counting"
			}
			item("Daily average", Line{S(RoleText, mark+textfmt.TokCount(sum/int64(len(vals)))+"/day"), S(RoleMuted, note)})
		}
	}
	if len(out) == 0 {
		out = append(out, Line{S(RoleMuted, "nothing to read yet")})
	}
	for i := range out {
		out[i] = FitLine(out[i], w)
	}
	return out
}

// accountsPanel is the account limits' body at w cells: one card per
// provider, each quota alone with its used percent, bar and reset (or its
// hold), then any login hold.
func accountsPanel(icons string, budgets map[string]bus.BudgetSnapshot, holds map[string]int64, agents map[string]*agentState, now time.Time, w int, bars barView) []Line {
	provs := make([]string, 0, len(budgets))
	for p := range budgets {
		provs = append(provs, p)
	}
	sort.Strings(provs)
	var out []Line
	if len(provs) == 0 {
		out = append(out, Line{S(RoleMuted, "? no account reading (no dispatch service collecting quotas)")})
	}
	w = min(w, cardMaxWidth) // usage-card-width: at most 80 cells, left-aligned; narrower fits down
	for n, p := range provs {
		if n > 0 { // a thin rule between cards
			out = append(out, Line{S(RoleLine, "  "+strings.Repeat(glyphHorizontal, max(0, w-4)))})
		}
		out = append(out, accountCard(icons, p, budgets[p], holds, now, w, bars)...)
	}
	for _, l := range loginHoldLines(agents) { // a login hold is an agent's, not an account's (login-updates r9 §3.6)
		out = append(out, append(Line{S(RoleText, "  ")}, l...))
	}
	return out
}

// overview is the panels at width: the first row (or its stack), the
// agents and the insights.
func overview(icons, graphs string, st tokState, budgets map[string]bus.BudgetSnapshot, holds map[string]int64, agents map[string]*agentState,
	project string, now time.Time, width int, pending bool, bars barView, all bool, sel int) []Line {
	open := openProject(st, project)
	series := quarterSeries(open.q15, now)
	hasChart := series.known
	bold := func(s string) Line { return Line{Seg{Text: s, Role: RoleText, Bold: true}} }
	chartTitle := func() Line {
		t := bold("Token rate " + GlyphNone + " last 24h")
		if series.partial {
			t = append(t, S(RoleMuted, " ~"))
		}
		return append(t, S(RoleMuted, "  tokens / 15 min"))
	}
	box := func(title, right Line, body func(inner int) []Line, w, h int) []Line {
		b := body(w - 4)
		if h <= 0 {
			h = len(b)
		}
		return titledBox(title, right, b, w, h)
	}
	accounts := func(inner int) []Line { return accountsPanel(icons, budgets, holds, agents, now, inner, bars) }
	agentsBody := func(inner int) []Line {
		return agentsTable(icons, graphs, true, st, agents, project, now, inner, pending, all)
	}
	insights := func(inner int) []Line { return insightsPanel(st, budgets, agents, project, now, inner) }
	weekRows := usageChartRows
	if !open.known {
		weekRows = 0 // one line says why, no empty chart
	}
	week := func(h int) func(inner int) []Line {
		return func(inner int) []Line {
			switch {
			case !open.known && pending: // the first reading is on its way (tokensSkeleton): a shimmering row
				return []Line{{S(RoleAccent, Fit(Preview(project), 20)+" "), Seg{Text: strings.Repeat(GlyphBarEmpty, 24), Role: RoleMuted, Fade: fadeLevel(now)},
					S(RoleMuted, "  first reading pending")}}
			case !open.known:
				return []Line{{S(RoleMuted, "? "+tokReason(st, pending))}}
			}
			return weekPanel(open, now, graphs, inner, h)
		}
	}
	var out []Line
	switch {
	case width >= usageWideWidth:
		var ws []int
		if hasChart {
			ws = split(width, 0.25, 0.52, 0.23)
		} else {
			ws = split(width, 0.25, 0.75) // only daily totals: the week takes the chart's room
		}
		h := max(usageChartRows, len(accounts(ws[0]-4)))
		row := [][]Line{box(bold("Account limits"), nil, accounts, ws[0], h)}
		if hasChart {
			row = append(row, box(chartTitle(), usageLegend(), func(inner int) []Line { return chartPanel(series, graphs, inner, h, now, sel) }, ws[1], h))
		}
		wk := ws[len(ws)-1]
		row = append(row, box(weekTitle(open, now), nil, week(h), wk, h))
		out = append(out, sideBySide(row...)...)
		ws = split(width, 0.72, 0.28)
		ag, in := agentsBody(ws[0]-4), insights(ws[1]-4)
		h = max(len(ag), len(in))
		out = append(out, sideBySide(titledBox(agentsTitle(st, agents, project, now), nil, ag, ws[0], h), titledBox(bold("Insights"), nil, in, ws[1], h))...)
	case width >= usageMidWidth:
		out = append(out, box(bold("Account limits"), nil, accounts, width, 0)...)
		if hasChart {
			ws := split(width, 0.65, 0.35)
			out = append(out, sideBySide(
				box(chartTitle(), usageLegend(), func(inner int) []Line { return chartPanel(series, graphs, inner, usageChartRows, now, sel) }, ws[0], usageChartRows),
				box(weekTitle(open, now), nil, week(usageChartRows), ws[1], usageChartRows))...)
		} else {
			out = append(out, box(weekTitle(open, now), nil, week(usageChartRows), width, weekRows)...)
		}
		out = append(out, box(agentsTitle(st, agents, project, now), nil, agentsBody, width, 0)...)
		out = append(out, box(bold("Insights"), nil, insights, width, 0)...)
	default: // every panel stacked; the page scrolls
		out = append(out, box(bold("Account limits"), nil, accounts, width, 0)...)
		if hasChart {
			out = append(out, box(chartTitle(), nil, func(inner int) []Line {
				return append([]Line{usageLegend()}, chartPanel(series, graphs, inner, usageChartRows-1, now, sel)...)
			}, width, usageChartRows)...)
		}
		out = append(out, box(weekTitle(open, now), nil, week(usageChartRows), width, weekRows)...)
		out = append(out, box(agentsTitle(st, agents, project, now), nil, agentsBody, width, 0)...)
		out = append(out, box(bold("Insights"), nil, insights, width, 0)...)
	}
	return out
}
