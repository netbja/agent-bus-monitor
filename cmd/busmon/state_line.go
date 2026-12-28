package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/quota"
)

// The state line (ui-state-line, mock-up E): the header's second line on
// every page, the services on the left and the quotas on the right. A sign
// and a word say each state without colour: ● fine, green and still; ! look
// at it, with a word; ? not measured; – off or not started.

const (
	signFine    = GlyphWorking
	signProblem = "!"
	signUnknown = "?"
	signOff     = GlyphEnDash
)

// svcState is one service on the state line.
type svcState struct {
	svc        string // its icon's key (serviceIcon)
	name, sign string
	word       string // what it says beside its name, "" when the sign is enough
	role       Role   // the sign's
	hit        headerHit
}

// broken: busmon lost the bus; a bus not read yet is unknown, not broken.
func (h health) broken() bool { return !h.ok && (h.err != "" || !h.since.IsZero()) }

func busState(h health, now time.Time) svcState {
	s := svcState{svc: svcBus, name: "Bus", sign: signFine, role: RoleOK, hit: hitBus}
	switch {
	case h.broken():
		s.sign, s.role, s.word = signProblem, RoleError, strings.TrimSpace("down "+busDownAge(h, now))
	case !h.ok:
		s.sign, s.role = signUnknown, RoleMuted
	}
	return s
}

// serviceState is a service's sign and word from its state (serviceFact's words).
func serviceState(svc, name, state string, hit headerHit) svcState {
	word, runs := serviceWord(state)
	s := svcState{svc: svc, name: name, sign: signProblem, word: word, role: RoleAttention, hit: hit}
	switch {
	case state == "":
		s.sign, s.word, s.role = signUnknown, "", RoleMuted
	case runs:
		s.sign, s.word, s.role = signFine, "", RoleOK
	case state == "starting", state == "standby":
		s.sign, s.role = signOff, RoleMuted
	case state == "failed", state == "gave-up":
		s.role = RoleError
	}
	return s
}

func dispatcherState(state string) svcState {
	return serviceState(svcDispatch, "Dispatcher", state, hitDispatch)
}

// missionsState is the conductor's: its state, then armed or not, then the
// run's tests. "" is a project that uses no missions (missionsFact).
func missionsState(state string, armed bool, run *missionRun) svcState {
	s := serviceState(svcMissions, "Missions", state, hitMissions)
	switch {
	case state == "":
		s.sign, s.word = signOff, "off"
	case s.sign != signFine:
	case run != nil:
		s.word = fmt.Sprintf("tests %d/%d", run.passed, run.total)
	case !armed:
		s.sign, s.word, s.role = signOff, "disarmed", RoleMuted
	}
	return s
}

// checksState is the checks': the dispatcher measures them, so while it does
// not run they are not measured, whatever its last words were.
func checksState(g guardianSummary, dispatch string) svcState {
	s := svcState{svc: svcHealth, name: "Health", sign: signFine, role: RoleOK, hit: hitHealth}
	switch {
	case unknownWhy(dispatch) != "" || g.Total == 0:
		s.sign, s.role = signUnknown, RoleMuted
	case g.ToDo > 0:
		s.sign, s.role, s.word = signProblem, RoleAttention, fmt.Sprintf("%d to do", g.ToDo)
		if g.ToDoFail {
			s.role = RoleError
		}
	case g.Unmeasured > 0: // never shown as fine
		s.sign, s.role = signUnknown, RoleMuted
	case g.InHand > 0: // something deals with it: not counted, not green
		s.role = RoleMuted
	}
	return s
}

// stateServices are the state line's services. While the bus is down nothing
// else is known: a "?", never the last green dot.
func stateServices(d headerData) []svcState {
	out := []svcState{busState(d.health, d.now), dispatcherState(d.dispatch), missionsState(d.missions, d.missionsArmed, d.run), checksState(d.guardian, d.dispatch)}
	if d.health.broken() {
		for i := range out[1:] {
			s := &out[i+1]
			s.sign, s.word, s.role = signUnknown, "", RoleMuted
		}
	}
	return out
}

// line is the service drawn: its sign, its icon (display.icons), its name,
// its word.
func (s svcState) line(icons string, word bool) Line {
	text := s.name
	if icon := serviceIcon(icons, s.svc); icon != "" {
		text = icon + " " + text
	}
	if word && s.word != "" {
		text += " " + s.word
	}
	role := RoleMuted
	if s.sign == signProblem {
		role = s.role
	}
	return Line{{Text: s.sign + " ", Role: s.role, Bold: s.sign == signProblem}, {Text: text, Role: role}}
}

// What the state line gives up for room, one more thing at each step.
const (
	lessNone      = iota
	lessIcons     // display.icons' glyphs
	lessBars      // the gauges
	lessNotes     // the forecast, the age, a run's tests
	lessWindows   // all but each provider's fullest window
	lessFine      // the fine services become one count
	lessWords     // the problems' words: the alert line has them
	lessCounts    // every service that is no problem becomes a count under its sign
	lessProviders // then a provider at each step, the least used first, a held one last
)

// servicesLine is the left side at step less, with its click spans.
func servicesLine(svcs []svcState, icons string, less int) (Line, []headerSpan) {
	if less >= lessIcons {
		icons = iconsOff
	}
	count := map[string]int{}
	fineRole := RoleOK // the fine count's: green only when every dot in it is
	for _, s := range svcs {
		count[s.sign]++
		if s.sign == signFine && s.role != RoleOK {
			fineRole = s.role
		}
	}
	folds := func(sign string) bool {
		return sign != signProblem && count[sign] > 0 && (less >= lessCounts || sign == signFine && less >= lessFine && count[sign] > 1)
	}
	var l Line
	var spans []headerSpan
	add := func(part Line, hit headerHit) {
		if len(l) > 0 {
			l = append(l, Seg{Text: "  "})
		}
		if hit != hitNone {
			spans = append(spans, headerSpan{row: 1, x: l.Width(), w: part.Width(), hit: hit})
		}
		l = append(l, part...)
	}
	for _, s := range svcs {
		if folds(s.sign) {
			continue
		}
		word := less < lessWords
		if s.sign == signFine {
			word = less < lessNotes
		}
		add(s.line(icons, word), s.hit)
	}
	for _, sign := range []string{signFine, signUnknown, signOff} {
		if !folds(sign) {
			continue
		}
		role, what := RoleMuted, " others"
		if sign == signFine {
			role = fineRole
		}
		switch {
		case count[sign] == len(svcs):
			what = " services"
		case less >= lessCounts:
			what = ""
		}
		add(Line{{Text: sign + " ", Role: role}, {Text: fmt.Sprint(count[sign]) + what, Role: RoleMuted}}, hitNone)
	}
	return l, spans
}

// stateGauge is one provider's quota on the state line.
type stateGauge struct {
	provider string
	b        bus.BudgetSnapshot
	until    time.Time // the hold's reset
	held     bool
}

// stateGauges are the providers to draw, by name: each with a budget, and
// each the dispatcher holds, read or not.
func stateGauges(d headerData, width int) []stateGauge {
	names := map[string]bool{}
	for p := range d.budgets {
		names[p] = true
	}
	for p := range d.holds {
		if _, ok := held(d.holds, p, d.now); ok {
			names[p] = true
		}
	}
	var out []stateGauge
	for _, p := range slices.Sorted(maps.Keys(names)) {
		b, read := d.budgets[p]
		if !read {
			b.Unknown = true
		}
		until, isHeld := held(d.holds, p, d.now)
		if b.Unlimited && !isHeld {
			continue
		}
		if width < quotaRoomyWidth { // busmon-agy-p1 item 5
			b = withoutZeroSecondary(b, d.now)
		}
		out = append(out, stateGauge{p, b, until, isHeld})
	}
	return out
}

// windows are the gauge's, the short one first. A snapshot written with no
// dispatcher has its two figures alone.
func (g stateGauge) windows(now time.Time) []bus.BudgetWindow {
	if g.b.Unknown || g.b.Unlimited {
		return nil
	}
	if len(g.b.Windows) == 0 && (g.b.SessionPct > 0 || g.b.WeeklyPct > 0) {
		at := cmp.Or(g.b.ObservedAt, now.UnixMilli())
		return []bus.BudgetWindow{{Name: "session", UsedPct: g.b.SessionPct, ObservedAt: at}, {Name: "weekly", UsedPct: g.b.WeeklyPct, ObservedAt: at}}
	}
	return orderedQuotaWindows(g.b.Windows, now)
}

func (g stateGauge) holds(w bus.BudgetWindow) bool {
	return g.held && quota.SameReset(w.ResetsAt, g.until.Unix())
}

// fullest is the one window kept when room is short: the held one, else the
// closest to its limit, a recent reading before an old one.
func (g stateGauge) fullest(now time.Time) (bus.BudgetWindow, bool) {
	var best bus.BudgetWindow
	rank, found := -1, false
	for _, w := range g.windows(now) {
		r := 1
		switch {
		case g.holds(w):
			r = 3
		case windowUnobserved(w):
			r = 0
		case !windowAged(w, g.b, now):
			r = 2
		}
		if r > rank || r == rank && w.UsedPct > best.UsedPct {
			best, rank, found = w, r, true
		}
	}
	return best, found
}

// line is the gauge at step less: "claude 5h ━━─── 52% 45m old  7d …". The
// hour a held provider is back stays at every step.
func (g stateGauge) line(d headerData, less int) Line {
	name := Preview(providerLabel(g.provider))
	l := Line{{Text: name, Role: providerRole(g.provider, RoleMuted)}}
	ws := g.windows(d.now)
	if less >= lessWindows {
		ws = nil
		if w, ok := g.fullest(d.now); ok {
			ws = []bus.BudgetWindow{w}
		}
	}
	dim := d.health.broken() // the last figures: their level is no news
	backRole := RoleAttention
	if dim {
		backRole = RoleMuted
	}
	back := Seg{Text: " back " + headerClock(g.until, d.now), Role: backRole}
	said := !g.held
	for i, w := range ws {
		sep := " "
		if i > 0 {
			sep = "  "
		}
		l = append(l, Seg{Text: sep + Preview(windowLabel(w)) + " ", Role: RoleMuted})
		if windowUnobserved(w) { // unknown, never a 0 % bar
			l = append(l, Seg{Text: "?", Role: RoleMuted})
			continue
		}
		holds, role := g.holds(w), budgetRole(w.UsedPct)
		if holds {
			role = RoleError
		}
		if dim {
			role = RoleMuted
		}
		if less < lessBars {
			l = append(l, d.bars.thin(barKey(g.provider, w.Name), w.UsedPct, stateElapsed(w, d.now), quotaBarCells(w), role)...)
			l = append(l, Seg{Text: " "})
		}
		l = append(l, Seg{Text: fmt.Sprintf("%.0f%%", w.UsedPct), Role: role, Bold: holds && !dim})
		switch {
		case holds && !said:
			l, said = append(l, back), true
		case less >= lessNotes:
		case windowAged(w, g.b, d.now):
			l = append(l, Seg{Text: " " + windowAge(w, g.b, d.now) + " old", Role: RoleMuted})
		case d.pace[quotaWindowKey(g.provider, w)] != "":
			l = append(l, Seg{Text: " " + d.pace[quotaWindowKey(g.provider, w)] + " left", Role: RoleMuted})
		}
	}
	if len(ws) == 0 {
		l = append(l, Seg{Text: " ?", Role: RoleMuted})
	}
	if !said {
		l = append(l, back)
	}
	return l
}

// stateElapsed is the bar's pace mark, none for a window with no reset.
func stateElapsed(w bus.BudgetWindow, now time.Time) float64 {
	if w.ResetsAt == 0 {
		return -1
	}
	return windowElapsedPct(w, now)
}

// quotasLine is the right side at step less, with its provider icons' spans.
func quotasLine(gs []stateGauge, d headerData, less int) (Line, []headerSpan) {
	var l Line
	var spans []headerSpan
	for _, g := range gs {
		if len(l) > 0 {
			l = append(l, Seg{Text: "   "})
		}
		if icon := providerIcon(d.icons, g.provider); icon != "" && less < lessIcons {
			pair := iconPair(icon, g.provider)
			spans = append(spans, headerSpan{row: 1, x: l.Width(), w: Width(pair.Text), hit: hitProvider, key: g.provider})
			l = append(l, pair)
		}
		l = append(l, g.line(d, less)...)
	}
	return l, spans
}

// dropGauge is gs without its least useful provider: the least used, a held
// one last.
func dropGauge(gs []stateGauge, now time.Time) []stateGauge {
	low, at := 0.0, -1
	for i, g := range gs {
		w, _ := g.fullest(now)
		use := w.UsedPct
		if g.held {
			use += 1000
		}
		if at < 0 || use < low {
			low, at = use, i
		}
	}
	return slices.Delete(slices.Clone(gs), at, at+1)
}

// stateLine lays the state line out on width cells: the first step at which
// both sides fit. The lsp badge then takes what room is left (dev-review §E2).
func stateLine(d headerData, width int) (Line, []headerSpan) {
	const margin, gap = 1, 3
	svcs, gauges := stateServices(d), stateGauges(d, width)
	var left, right Line
	var spans, rightSpans []headerSpan
	for less := lessNone; ; less++ {
		if less >= lessProviders && len(gauges) > 0 {
			gauges = dropGauge(gauges, d.now)
		}
		left, spans = servicesLine(svcs, d.icons, less)
		right, rightSpans = quotasLine(gauges, d, less)
		need := 2*margin + left.Width()
		if len(right) > 0 {
			need += gap + right.Width()
		}
		if need <= width || less >= lessProviders && len(gauges) == 0 {
			break
		}
	}
	rightX := width - margin - right.Width()
	room := rightX - margin - left.Width()
	if len(right) > 0 {
		room -= gap
	}
	if d.lsp != nil && 2+d.lsp.Width() <= room {
		spans = append(spans, headerSpan{row: 1, x: left.Width() + 2, w: d.lsp.Width(), hit: hitLSP})
		left = append(append(left, Seg{Text: "  "}), d.lsp...)
	}
	for i := range spans {
		spans[i].x += margin
	}
	out := append(Line{{Text: strings.Repeat(" ", margin)}}, left...)
	if len(right) > 0 {
		out = append(out, Seg{Text: strings.Repeat(" ", max(0, rightX-out.Width()))})
		for _, s := range rightSpans {
			s.x += rightX
			spans = append(spans, s)
		}
		out = append(out, right...)
	}
	return FitLine(out, width), spans
}

// brokerAlert says the broker does not answer, the alert line's first; the
// dispatcher down is the services banner's (alertsDrain).
func (m Model) brokerAlert() (string, bool) {
	h := m.snap.health
	if !h.broken() {
		return "", false
	}
	return strings.TrimSpace("broker down "+busDownAge(h, m.now)) + ": the screen shows the last reading", true
}

// missionsAlert says a conductor that does not run, unless the project's
// services are down with it.
func (m Model) missionsAlert() (string, bool) {
	if !stoppedStates[m.snap.missions] || m.servicesDown() || m.snap.health.broken() {
		return "", false
	}
	return "missions " + serviceText(m.snap.missions) + ": no mission runs", true
}
