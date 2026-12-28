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
	theme         string       // the light or dark switch's glyph (themeGlyph), "" when busmon cannot switch
	now           time.Time
}

// hItem is one header element. Elements are admitted by prio (1 first) while
// they fit, then drawn in display order; the project alone may be truncated.
type hItem struct {
	line  Line
	prio  int
	row   int       // 0 or 1
	trunc bool      // may be cut with "…" down to minProject cells
	right bool      // right-aligned on its row (the theme's switch, the clock)
	order int       // display order
	spare int       // cells that must stay free for it to be admitted beside the project (item 0)
	hit   headerHit // what a click on it does (§3.2)
	key   string    // a gauge's provider, when its icon pair leads the item (busmon-kanban §7.2)
	keyW  int       // the icon pair's cells
}

const minProject = 6

// badgePad is the cells the launch's badge adds to the project's name.
const badgePad = 2

// lastPrio is admitted after every other item: it takes what they leave.
const lastPrio = 1000

// headerLines returns 1 line (wide) or 2 (medium, narrow), each exactly width
// cells. Health and dispatch are admitted first and use compact forms below 80
// columns; then the project (≥ 6 cells or dropped), pilot, waiting, budgets
// (the rightmost provider dropped first) and the clock.
func headerLines(d headerData, width int, tier Tier) []Line {
	rows := 2
	if tier == TierWide {
		rows = 1
	}
	return headerRows(d, width, tier, rows)
}

// headerRows lays the header out on rows lines (1 or 2): the shell's header
// is two lines at every tier (busmon Charm spec, "The screen").
func headerRows(d headerData, width int, tier Tier, rows int) []Line {
	lines, _ := headerLayout(d, width, tier, rows)
	return lines
}

// headerLayout is headerRows with the admitted items' places, for the
// header's click hit-test (busmon-queue-triage §3.2).
func headerLayout(d headerData, width int, tier Tier, rows int) ([]Line, []headerSpan) {
	compact := width < 80
	second := 0 // row of the secondary elements
	if rows == 2 {
		second = 1
	}
	gap := 2
	if tier == TierWide {
		gap = 3
	}

	var items []hItem
	add := func(l Line, prio, row int) *hItem {
		items = append(items, hItem{line: l, prio: prio, row: row, order: len(items)})
		return &items[len(items)-1]
	}
	proj := Seg{Text: Preview(d.project), Role: RoleText, Bold: true}
	if d.badge { // the launch's badge: a pill in the accent colour, reverse under NO_COLOR (busmon-project-badge)
		proj = Seg{Text: " " + Preview(d.project) + " ", Role: RoleAccent, Bold: true, Pill: true}
	}
	add(Line{proj}, 3, 0).trunc = true
	if d.dev { // development mode unlocks values such as shadow: never out of sight
		add(Line{{Text: "dev", Role: RoleAttention, Bold: true}}, 1, 0)
	}
	// busmon-kanban §7.1: with display.icons on, an icon stands for each
	// service's glyph and name; every one carries its hover label (§7.2).
	add(healthSegIcon(d.health, d.now, compact, serviceIcon(d.icons, svcBus)), 1, 0).hit = hitBus
	if d.guardian.Total > 0 {
		add(guardianSegIcon(d.guardian, width, unknownWhy(d.dispatch), serviceIcon(d.icons, svcHealth)), 1, 0).hit = hitHealth
	}
	add(serviceSegIcon(serviceIcon(d.icons, svcDispatch), "dispatch", "disp", d.dispatch, compact), 2, 0).hit = hitDispatch
	missionsItem := -1 // its short form, "running" without the tests, when the long one costs the project its name
	var missionsShort Line
	if d.missions != "" {
		icon := serviceIcon(d.icons, svcMissions)
		add(missionsSegOf(d.missions, d.missionsArmed, d.run, compact, icon), 2, 0).hit = hitMissions
		if d.run != nil {
			missionsItem = len(items) - 1
			missionsShort = missionsSegTests(d.missions, d.missionsArmed, d.run, false, compact, icon)
		}
	}
	if !d.health.ok && d.health.err != "" {
		add(Line{{Text: "(" + Preview(d.health.err) + ")", Role: RoleMuted}}, 9, second)
	}
	if d.pause != nil {
		row := 0
		if d.shell {
			row = second
		}
		add(pauseSeg(d.pause, d.now), 1, row)
	}
	decideItem := -1 // the for-you chip's wordless form ("◆4") when "N for you" costs the project its name
	var decideShort Line
	if d.shell { // the strip is what the person acts on: admitted before anything it could lose to
		for _, c := range stripChips(d.strip, d.icons, width >= wideMinWidth) {
			add(c.line, 0, 0).hit = c.hit
			if c.hit == hitInbox && width >= wideMinWidth {
				decideItem = len(items) - 1
				decideShort = stripChips(queueStrip{decide: d.strip.decide + d.strip.merge}, d.icons, false)[0].line
			}
		}
	} else if d.unread > 0 {
		add(Line{{Text: fmt.Sprintf("%s %d unread", GlyphUnread, d.unread), Role: RoleAttention}}, 3, 0)
	}
	if d.asks > 0 {
		add(Line{{Text: decisionGlyph(d.icons) + " " + decisionsWord(d.asks), Role: RoleAttention}}, 2, 0)
	}
	if d.self != "" {
		add(humanLabel(d.icons, d.self, d.pilot), 4, second)
	}
	if d.pilot != "" && d.pilot != d.self {
		add(Line{{Text: "pilot ", Role: RoleMuted}, {Text: Preview(d.pilot), Role: RoleText}}, 4, second)
	} else if d.pilot == "" {
		add(Line{{Text: "autonomous", Role: RoleMuted}}, 4, second)
	}
	if d.background != "" { // admitted last: a narrow header drops it before anything else (progress-line §4.3)
		add(Line{{Text: Preview(d.background), Role: RoleMuted}}, 102, second)
	}
	if d.waiting != "" {
		add(Line{{Text: Preview(d.waiting), Role: RoleAttention}}, 5, second)
	}
	if d.plan != nil {
		add(planSeg(*d.plan, d.now), 5, second)
	}
	gaugePrio := 6
	if d.shell { // the shell's second line is the gauges' (spec: never dropped for the identity)
		gaugePrio = 2
	}
	names := make([]string, 0, len(d.budgets))
	for n := range d.budgets {
		names = append(names, n)
	}
	sort.Strings(names)
	unknownQuota := false     // a provider with no reading at all: its "?" says why once, after the gauges
	var pairs []iconAt        // the gauges' icon pairs, leftmost first
	busiest := map[int]Line{} // a gauge's one-window form, by item
	for i, n := range names {
		b := d.budgets[n]
		if width < quotaRoomyWidth { // busmon-agy-p1 item 5: a 0% secondary window says nothing at a glance; U keeps it
			b = withoutZeroSecondary(b, d.now)
		}
		var l, one Line
		if len(b.Windows) == 0 && !b.Unknown && !b.Unlimited {
			l = budgetSeg(n, b, tier, d.bars) // a legacy snapshot (no dispatcher): the old gauge
		} else {
			until, isHeld := held(d.holds, n, d.now)
			l = quotaSeg(n, b, until, isHeld, d.pace, d.now, tier, d.bars)
			unknownQuota = unknownQuota || quotaAllUnknown(b, d.now)
			one = quotaSegOf(n, b, until, isHeld, d.pace, d.now, tier, d.bars, true)
		}
		if l == nil {
			continue
		}
		add(l, gaugePrio+i, second) // the rightmost provider has the lowest priority
		if one != nil && one.Width() < l.Width() {
			busiest[len(items)-1] = one
		}
		// spec §7.2: either gauge carries its provider's pair, in the wide tier only (reviewer-codex)
		if icon := providerIcon(d.icons, n); icon != "" && tier == TierWide {
			pairs = append(pairs, iconAt{len(items) - 1, iconPair(icon, n), n})
		}
	}
	for _, l := range quotaMarks(d.holds, d.quotaDrain, d.budgets, d.now) { // the team stopped by a quota: kept as the pause is
		add(l, 1, second)
	}
	if why := unknownWhy(d.dispatch); unknownQuota && why != "" {
		add(Line{{Text: "(" + why + ")", Role: RoleMuted}}, gaugePrio+len(names), second)
	}
	if d.others != "" { // the other projects' counter: dropped early, after the update notices
		add(Line{{Text: d.others + " (O)", Role: RoleAttention}}, 100, second)
	}
	if d.update != "" { // a newer release: the first item to go when space is short
		add(Line{{Text: GlyphUp + " " + Preview(d.update), Role: RoleMuted}}, 101, second)
	}
	if d.codex != "" { // the whole line, its command included (spec 4): the first item to go
		add(Line{{Text: GlyphUp + " " + Preview(d.codex), Role: RoleMuted}}, 102, second)
	}
	if d.note != "" {
		add(Line{{Text: Preview(d.note), Role: RoleMuted}}, 2, second)
	}
	spare := 0 // the launch's badge ends: the icon and the clock beside it must not come only then
	if d.theme != "" && !d.badge {
		spare = badgePad
	}
	if d.theme != "" { // before the clock, which goes first when one of the two must
		it := add(Line{{Text: d.theme, Role: RoleText}}, 99, 0)
		it.right, it.hit, it.spare = true, hitTheme, spare
	}
	clock := add(Line{{Text: d.now.Format("15:04:05"), Role: RoleMuted}}, 100, 0)
	clock.right, clock.spare = true, spare

	admitted, cut := admitHeader(items, rows, width, gap)
	// busmon-kanban §7.1: a run's tests are the first words to go when the
	// project would lose its name for them.
	if missionsItem >= 0 && (!admitted[0] || cut[0] > 0) {
		short := slices.Clone(items)
		short[missionsItem].line = missionsShort
		if a, c := admitHeader(short, rows, width, gap); a[0] && (!admitted[0] || c[0] == 0 || c[0] > cut[0]) {
			items, admitted, cut = short, a, c
		}
	}
	if decideItem >= 0 && (!admitted[0] || cut[0] > 0) {
		short := slices.Clone(items)
		short[decideItem].line = decideShort
		if a, c := admitHeader(short, rows, width, gap); a[0] && (!admitted[0] || c[0] == 0 || c[0] > cut[0]) {
			items, admitted, cut = short, a, c
		}
	}
	// usage-cards: when a gauge's two windows do not fit (cut or left out),
	// every provider keeps only its busiest window, if that shows more gauges
	// whole.
	whole := func(a []bool, c []int) int {
		n := 0
		for i := range items {
			if _, ok := busiest[i]; ok && a[i] && c[i] == 0 {
				n++
			}
		}
		return n
	}
	if len(busiest) > 0 && whole(admitted, cut) < len(busiest) {
		one := slices.Clone(items)
		for i, l := range busiest {
			one[i].line = l
		}
		if a, c := admitHeader(one, rows, width, gap); whole(a, c) > whole(admitted, cut) {
			items, admitted, cut = one, a, c
		}
	}
	// busmon-icons §4: the gauges' icon pairs are the first thing to go for
	// room, before any text: the most pairs, leftmost provider first, that
	// leave every item admitted and cut exactly as without them.
	for k := len(pairs); k > 0; k-- {
		with := slices.Clone(items)
		for _, p := range pairs[:k] {
			with[p.item].line = append(Line{p.pair}, with[p.item].line...)
			with[p.item].key, with[p.item].keyW = p.provider, Width(p.pair.Text)
		}
		if a, c := admitHeader(with, rows, width, gap); slices.Equal(a, admitted) && slices.Equal(c, cut) {
			items = with
			break
		}
	}

	// dev-review §E2: the lsp badge comes after every choice above, on the
	// first line with room left for it: nothing gives way to it.
	if d.lsp != nil {
		for row := range rows {
			with := append(slices.Clone(items), hItem{line: d.lsp, prio: lastPrio, row: row, order: len(items), hit: hitLSP})
			if a, c := admitHeader(with, rows, width, gap); a[len(items)] {
				items, admitted, cut = with, a, c
				break
			}
		}
	}

	out := make([]Line, rows)
	var spans []headerSpan
	for r := 0; r < rows; r++ {
		left := Line{{Text: " "}}
		var right Line
		var rightSpans []headerSpan // x from right's own start
		first := true
		for i, it := range items {
			if !admitted[i] || min(it.row, rows-1) != r {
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
					rightSpans = append(rightSpans, headerSpan{row: r, x: right.Width(), w: l.Width(), hit: it.hit})
				}
				right = append(right, l...)
				continue
			}
			if !first {
				left = append(left, Seg{Text: strings.Repeat(" ", gap)})
			}
			if it.hit != hitNone {
				spans = append(spans, headerSpan{row: r, x: left.Width(), w: l.Width(), hit: it.hit})
			}
			if it.key != "" { // the icon alone: the gauge right of it is no target
				spans = append(spans, headerSpan{row: r, x: left.Width(), w: min(it.keyW, l.Width()), hit: hitProvider, key: it.key})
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
		out[r] = FitLine(left, width)
	}
	return out, spans
}

// iconAt is a header item's icon pair (busmon-icons).
type iconAt struct {
	item     int
	pair     Seg
	provider string
}

// admitHeader is the header's admission: items cheapest-first by priority,
// per row. Each row starts with a 1-cell margin; every admitted element after
// the first costs a gap. It returns what is admitted and each item's
// truncation width (0 = whole).
func admitHeader(items []hItem, rows, width, gap int) (admitted []bool, cut []int) {
	used := make([]int, rows)
	count := make([]int, rows)
	admitted = make([]bool, len(items))
	cut = make([]int, len(items)) // truncation width, 0 = whole
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return items[idx[a]].prio < items[idx[b]].prio })
	for _, i := range idx {
		it := items[i]
		r := min(it.row, rows-1)
		cost := it.line.Width()
		g := 0
		if count[r] > 0 {
			g = gap
		}
		room := width - 1 - used[r] - g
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
		used[r] += g + cost
		count[r]++
	}
	return admitted, cut
}

func healthSeg(h health, now time.Time, compact bool) Line { return healthSegIcon(h, now, compact, "") }

// healthSegIcon is healthSeg with icon (display.icons) for its glyph and
// name: the icon alone when compact, else the icon and its word.
func healthSegIcon(h health, now time.Time, compact bool, icon string) Line {
	if icon != "" {
		if h.ok {
			return Line{{Text: iconWord(icon, "ok", compact), Role: RoleOK}}
		}
		return Line{{Text: iconWord(icon, strings.TrimSpace("down "+busDownAge(h, now)), compact), Role: RoleError}}
	}
	if h.ok {
		if compact {
			return Line{{Text: GlyphWorking + " bus", Role: RoleOK}}
		}
		return Line{{Text: GlyphWorking + " bus ok", Role: RoleOK}}
	}
	age := ""
	if a := busDownAge(h, now); a != "" {
		age = " " + a
	}
	if compact {
		return Line{{Text: GlyphBlocked + " bus" + age, Role: RoleError}}
	}
	return Line{{Text: GlyphBlocked + " bus down" + age, Role: RoleError}}
}

// busDownAge is how long busmon has not read the bus, "" unknown.
func busDownAge(h health, now time.Time) string {
	if h.since.IsZero() {
		return ""
	}
	return humanAge(now.Sub(h.since))
}

// iconWord is an icon and its state word; compact, the icon alone (the word
// goes first, busmon-kanban §7.1).
func iconWord(icon, word string, compact bool) string {
	if compact || word == "" {
		return icon
	}
	return icon + " " + word
}

// dispatchSeg is the dispatcher's state: up/down from its lease, or the
// service's own state (ready, failed, …) since v0.12.
func dispatchSeg(state string, compact bool) Line {
	return serviceSeg("dispatch", "disp", state, compact)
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

// budgetSeg is one provider's USED share of its account windows: gauges in
// wide (10 cells) and medium (5), plain "provider 25%/44%" in narrow.
func budgetSeg(name string, b bus.BudgetSnapshot, tier Tier, bars barView) Line {
	pr, key := providerRole(name, RoleMuted), name
	name = Preview(name)
	if tier == TierNarrow {
		return Line{{Text: name, Role: pr}, {Text: fmt.Sprintf(" %.0f%%/%.0f%%", b.SessionPct, b.WeeklyPct), Role: budgetRole(max(b.SessionPct, b.WeeklyPct))}}
	}
	cells := 10
	sep := "  "
	if tier == TierMedium {
		cells, sep = 5, " "
	}
	l := Line{{Text: name, Role: pr}, {Text: " used" + sep, Role: RoleMuted}}
	gauge := func(label, window string, pct float64) {
		l = append(l, Seg{Text: label + " ", Role: RoleMuted})
		l = append(l, bars.thin(barKey(key, window), pct, -1, cells, budgetRole(pct))...) // a legacy snapshot has no reset: no pace mark
		l = append(l, Seg{Text: fmt.Sprintf(" %.0f%%", pct), Role: RoleText})
	}
	gauge("session", "session", b.SessionPct)
	l = append(l, Seg{Text: sep})
	gauge("week", "week", b.WeeklyPct)
	return l
}

// missionsSeg is the conductor's state, next to the dispatcher's. While it
// runs, armed or disarmed is the word (busmon-agy-p1 item 9: the Agents
// footer said it before, under the header's "missions idle").
func missionsSeg(state string, armed, compact bool) Line {
	return missionsSegOf(state, armed, nil, compact, "")
}

// missionsSegOf is missionsSeg with the run (busmon-kanban §7.1: the Agents
// footer's "tests n/m" is the header's word now, "missions running · tests
// 12/40") and an icon for its glyph and name.
func missionsSegOf(state string, armed bool, run *missionRun, compact bool, icon string) Line {
	return missionsSegTests(state, armed, run, true, compact, icon)
}

// missionsSegTests is missionsSegOf; without tests a run reads "running"
// alone (the header's short form when room is short).
func missionsSegTests(state string, armed bool, run *missionRun, tests, compact bool, icon string) Line {
	if state == "" {
		state = "down"
	}
	if _, ok := serviceWord(state); ok {
		glyph, role, word := GlyphServiceUp, RoleOK, "armed"
		switch {
		case run != nil && tests:
			word = missionsRunning(*run)
		case run != nil:
			word = "running"
		case !armed:
			glyph, role, word = GlyphServiceOff, RoleMuted, "disarmed"
		}
		if icon != "" {
			return Line{{Text: iconWord(icon, word, compact), Role: role}}
		}
		if compact {
			return Line{{Text: glyph + " miss", Role: role}}
		}
		return Line{{Text: glyph + " missions " + word, Role: role}}
	}
	return serviceSegIcon(icon, "missions", "miss", state, compact)
}

// missionsRunning is the missions word while a change's missions run.
func missionsRunning(r missionRun) string {
	return fmt.Sprintf("running %s tests %d/%d", GlyphNone, r.passed, r.total)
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
