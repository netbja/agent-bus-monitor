package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// headerData is everything the header reports (spec §3.2).
type headerData struct {
	project       string
	badge         bool // the project's name as the launch's badge
	health        health
	guardian      guardianSummary
	dispatch      string            // "", "up", "down", or a service state (serviceFact)
	others        string            // "other: N for you · M merge" (others.go), "" when nothing waits
	missions      string            // the same; shown only when not ""
	missionsArmed bool              // the conductor armed, or a change's missions running
	run           *missionRun       // a change whose missions run: the missions word says its tests (busmon-kanban §7.1)
	pilot         string            // pilot-lease driver, "" = autonomous
	self          string            // the person busmon writes as (humanLabel); "" = not shown
	update        string            // a newer release tag ("" = none): the last, lowest-priority item
	codex         string            // a newer Codex published, its whole line ("" = none): after update
	note          string            // non-fatal local settings note
	waiting       string            // owedText: what the Requests view says is owed to the person, "" when nothing
	background    string            // backgroundChip: agents' background work, "" when none (progress-line §4.3)
	asks          int               // agents in state waiting: decisions a person owes
	strip         queueStrip        // the shell's queue strip (busmon-queue-triage §3), shown instead of asks
	shell         bool              // the shell's header: badges first (compact under 120 columns), the pause on row 2
	unread        int               // Activity entries for the person not opened yet (unread.go)
	pause         *bus.PauseRecord  // the project pause, nil when not paused
	holds         map[string]int64  // provider → quota hold reset
	quotaDrain    string            // the provider whose quota drains the run, "" none
	pace          map[string]string // provider → "~25m"
	budgets       map[string]bus.BudgetSnapshot
	bars          barView      // the gauges as they slide
	plan          *planSummary // the batch's plan (P); nil when none is loaded
	icons         string       // display.icons: a gauge's provider icon, the first thing to go for room (busmon-icons)
	dev           bool         // development mode is on (self-repair 4.5): "dev" by the project
	lsp           Line         // the lsp badge (lsp_badge.go), nil when hidden: it takes only free room
	theme         string       // the theme on screen, for the light or dark switch (themeShown), "" when busmon cannot switch
	chevron       string       // the chat's sign at the end of the first line (chatChevron), "" without a chat
	now           time.Time
}

// hItem is one header element. Elements are admitted by prio (1 first) while
// they fit, then drawn in display order; the project alone may be truncated.
type hItem struct {
	line  Line
	prio  int
	trunc bool         // may be cut with "…" down to minProject cells
	right bool         // right-aligned on its row (the theme's switch, the clock, the chat's chevron)
	order int          // display order
	spare int          // cells that must stay free for it to be admitted beside the project (item 0)
	hit   headerHit    // what a click on it does (§3.2)
	spans []headerSpan // its parts' own clicks, x from its start
}

const minProject = 6

// badgePad is the cells the launch's badge adds to the project's name.
const badgePad = 2

// lastPrio is admitted after every other item: it takes what they leave.
const lastPrio = 1000

// headerRows lays the header out on rows lines (1 or 2), each exactly width
// cells: the shell's header is two lines, one on a terminal under 12 rows.
func headerRows(d headerData, width int, tier Tier, rows int) []Line {
	lines, _ := headerLayout(d, width, tier, rows)
	return lines
}

// headerLayout is headerRows with the clickable items' places (busmon-queue-
// triage §3.2). The first line is the project's: its name (at least 6 cells,
// or dropped), what waits, who pilots, the notices, the switch and the clock,
// admitted by priority. The second is the state line (state_line.go). On one
// line, the state line's shortest forms are items of the first.
func headerLayout(d headerData, width int, tier Tier, rows int) ([]Line, []headerSpan) {
	gap := 2
	if tier == TierWide {
		gap = 3
	}
	var items []hItem
	add := func(l Line, prio int) *hItem {
		items = append(items, hItem{line: l, prio: prio, order: len(items)})
		return &items[len(items)-1]
	}
	proj := Seg{Text: Preview(d.project), Role: RoleText, Bold: true}
	if d.badge { // the launch's badge: a pill in the accent colour, reverse under NO_COLOR (busmon-project-badge)
		proj = Seg{Text: " " + Preview(d.project) + " ", Role: RoleAccent, Bold: true, Pill: true}
	}
	add(Line{proj}, 3).trunc = true
	if d.dev { // development mode unlocks values such as shadow: never out of sight
		add(Line{{Text: "dev", Role: RoleAttention, Bold: true}}, 1)
	}
	if rows == 1 {
		svcs, parts := servicesLine(stateServices(d), iconsOff, lessCounts)
		add(svcs, 1).spans = parts
	}
	decideItem := -1 // the for-you chip's wordless form ("◆4") when "N for you" costs the project its name
	var decideShort Line
	if d.shell { // the strip is what the person acts on: admitted before anything it could lose to
		for _, c := range stripChips(d.strip, d.icons, width >= wideMinWidth) {
			add(c.line, 0).hit = c.hit
			if c.hit == hitInbox && width >= wideMinWidth {
				decideItem = len(items) - 1
				decideShort = stripChips(queueStrip{decide: d.strip.decide + d.strip.merge}, d.icons, false)[0].line
			}
		}
	} else if d.unread > 0 {
		add(Line{{Text: fmt.Sprintf("%s %d unread", GlyphUnread, d.unread), Role: RoleAttention}}, 3)
	}
	if d.pause != nil { // the alert line says it at every width: the project's name comes first
		add(pauseSeg(d.pause, d.now), 4)
	}
	if l := quotaDrainMark(d); l != nil { // the team stopped by a quota
		add(l, 1)
	}
	if !d.health.ok && d.health.err != "" {
		add(Line{{Text: "(" + Preview(d.health.err) + ")", Role: RoleMuted}}, 9)
	}
	if d.asks > 0 {
		add(Line{{Text: decisionGlyph(d.icons) + " " + decisionsWord(d.asks), Role: RoleAttention}}, 2)
	}
	if d.self != "" {
		add(humanLabel(d.icons, d.self, d.pilot), 4)
	}
	if d.pilot != "" && d.pilot != d.self {
		add(Line{{Text: "pilot ", Role: RoleMuted}, {Text: Preview(d.pilot), Role: RoleText}}, 4)
	} else if d.pilot == "" {
		add(Line{{Text: "autonomous", Role: RoleMuted}}, 4)
	}
	if d.background != "" { // admitted last: a narrow header drops it before anything else (progress-line §4.3)
		add(Line{{Text: Preview(d.background), Role: RoleMuted}}, 104)
	}
	if d.waiting != "" {
		add(Line{{Text: Preview(d.waiting), Role: RoleAttention}}, 5)
	}
	if d.plan != nil {
		add(planSeg(*d.plan, d.now), 5)
	}
	if rows == 1 { // each provider's fullest window, a held one before the others
		for i, g := range stateGauges(d, width) {
			prio := 6 + i
			if g.held {
				prio = 2
			}
			add(g.line(d, lessWindows), prio)
		}
	}
	if d.note != "" {
		add(Line{{Text: Preview(d.note), Role: RoleMuted}}, 5)
	}
	if d.others != "" { // the other projects' counter: dropped early, after the update notices
		add(Line{{Text: d.others + " (O)", Role: RoleAttention}}, 101)
	}
	if d.update != "" { // a newer release: among the first items to go when space is short
		add(Line{{Text: GlyphUp + " " + Preview(d.update), Role: RoleMuted}}, 102)
	}
	if d.codex != "" { // the whole line, its command included (spec 4)
		add(Line{{Text: GlyphUp + " " + Preview(d.codex), Role: RoleMuted}}, 103)
	}
	if d.theme != "" { // before the clock, which goes first when one of the two must
		it := add(Line{{Text: themeIcon(d.icons, d.theme), Role: RoleText}}, 98)
		it.right, it.hit = true, hitTheme
	}
	clock := add(Line{{Text: d.now.Format("15:04:05"), Role: RoleMuted}}, 99)
	clock.right = true
	if d.chevron != "" { // the first of the three to go
		it := add(Line{{Text: d.chevron, Role: RoleAccent, Bold: true}}, 100)
		it.right, it.hit = true, hitChevron
	}
	if !d.badge { // when the launch's badge ends, nothing may come into its two cells and push the icon or the clock out
		for i := range items[1:] {
			items[i+1].spare = badgePad
		}
	}

	admitted, cut := admitHeader(items, width, gap)
	if decideItem >= 0 && (!admitted[0] || cut[0] > 0) {
		short := slices.Clone(items)
		short[decideItem].line = decideShort
		if a, c := admitHeader(short, width, gap); a[0] && (!admitted[0] || c[0] == 0 || c[0] > cut[0]) {
			items, admitted, cut = short, a, c
		}
	}
	if rows == 1 && d.lsp != nil { // dev-review §E2: nothing gives way to it
		with := append(slices.Clone(items), hItem{line: d.lsp, prio: lastPrio, order: len(items), hit: hitLSP})
		if a, c := admitHeader(with, width, gap); a[len(items)] {
			items, admitted, cut = with, a, c
		}
	}

	left := Line{{Text: " "}}
	var right Line
	var spans, rightSpans []headerSpan // rightSpans: x from right's own start
	first := true
	for i, it := range items {
		if !admitted[i] {
			continue
		}
		l := it.line
		if cut[i] > 0 {
			l = FitLine(l, cut[i])
		}
		if it.right {
			if right != nil {
				right = append(right, Seg{Text: strings.Repeat(" ", gap)})
			}
			if it.hit != hitNone {
				rightSpans = append(rightSpans, headerSpan{x: right.Width(), w: l.Width(), hit: it.hit})
			}
			right = append(right, l...)
			continue
		}
		if !first {
			left = append(left, Seg{Text: strings.Repeat(" ", gap)})
		}
		if it.hit != hitNone {
			spans = append(spans, headerSpan{x: left.Width(), w: l.Width(), hit: it.hit})
		}
		for _, s := range it.spans {
			s.row, s.x = 0, s.x+left.Width()
			spans = append(spans, s)
		}
		left = append(left, l...)
		first = false
	}
	if right != nil {
		pad := max(1, width-left.Width()-right.Width()-1)
		left = append(left, Seg{Text: strings.Repeat(" ", pad)})
		for _, s := range rightSpans {
			s.x += left.Width()
			spans = append(spans, s)
		}
		left = append(left, right...)
	}
	out := []Line{FitLine(left, width)}
	if rows == 2 {
		state, stateSpans := stateLine(d, width)
		out, spans = append(out, state), append(spans, stateSpans...)
	}
	return out, spans
}

// admitHeader is the first line's admission: items cheapest-first by
// priority. It starts with a 1-cell margin; every admitted element after the
// first costs a gap. It returns what is admitted and each item's
// truncation width (0 = whole).
func admitHeader(items []hItem, width, gap int) (admitted []bool, cut []int) {
	used, count := 0, 0
	admitted = make([]bool, len(items))
	cut = make([]int, len(items)) // truncation width, 0 = whole
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return items[idx[a]].prio < items[idx[b]].prio })
	for _, i := range idx {
		it := items[i]
		cost := it.line.Width()
		g := 0
		if count > 0 {
			g = gap
		}
		room := width - 1 - used - g
		spare := it.spare
		if !admitted[0] { // the project's name, dropped: its badge would be too
			spare = 0
		}
		switch {
		case cost+spare <= room:
		case it.trunc && room >= minProject:
			cut[i], cost = room, room
		default:
			continue
		}
		admitted[i] = true
		used += g + cost
		count++
	}
	return admitted, cut
}

// busDownAge is how long busmon has not read the bus, "" unknown.
func busDownAge(h health, now time.Time) string {
	if h.since.IsZero() {
		return ""
	}
	return humanAge(now.Sub(h.since))
}

// budgetRole is a usage level's colour (usage-cards, the person's choice):
// a deep green below 80 % (RoleGauge, usage-green), amber from 80 %, red from
// 95 %, before the provider limit.
func budgetRole(pct float64) Role {
	switch {
	case pct >= 95:
		return RoleError
	case pct >= 80:
		return RoleAttention
	}
	return RoleGauge
}

// pauseSeg: "paused · resumes in 1h52 (quota)"; past the deadline, before the
// dispatcher has ended it, "paused · resume due" (no dispatcher runs, or it is
// about to).
func pauseSeg(p *bus.PauseRecord, now time.Time) Line {
	if p.Suspended() { // "suspended since 21:40 · by dana · reboot": no deadline, only resume ends it
		text := "suspended since " + time.UnixMilli(p.At).Local().Format("15:04")
		if p.By != "" {
			text += " " + GlyphNone + " by " + p.By
		}
		if p.Reason != "" {
			text += " " + GlyphNone + " " + Preview(p.Reason)
		}
		return Line{{Text: text, Role: RoleAttention}}
	}
	left := p.UntilTime().Sub(now)
	text := "paused " + GlyphNone + " resume due"
	if left > 0 {
		text = "paused " + GlyphNone + " resumes in " + compactDur(left)
	}
	if p.Reason != "" {
		text += " (" + Preview(p.Reason) + ")"
	}
	if p.By == "dispatch" && strings.HasPrefix(p.Reason, "quota ") && left > longPause {
		text += " " + GlyphNone + " long pause, see Activity"
	}
	return Line{{Text: text, Role: RoleAttention}}
}

// compactDur: 1h52, 7m, <1m.
func compactDur(d time.Duration) string {
	d = d.Round(time.Minute)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%02d", int(d.Hours()), int(d.Minutes())%60)
}

// longPause is the dispatcher's default LongHold (v0.15 §5): past it, its
// notify in Activity says how to continue before the reset.
const longPause = 2 * time.Hour
