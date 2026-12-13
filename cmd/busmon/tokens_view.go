package main

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// The U page (spec docs/superpowers/specs/2026-10-28-tokens-dashboard-design.md):
// the account windows with a 24-hour sparkline, every project side by side
// with a 7-day bar chart, and the open project by agent today. Read every
// requestPoll tick through the optional tokensReader; a failed read keeps the
// last value. No cost, by rule; pending, unknown and zero never share a glyph.

// tokensReader is what the U page reads (a *bus.Bus).
type tokensReader interface {
	ProjectNames(ctx context.Context) ([]string, error)
	TokensOf(ctx context.Context, project string) (map[string]bus.TokenRow, bus.TokensMeta, bool, error)
}

// tokProject is one project's {p}:tokens as last read.
type tokProject struct {
	name    string
	known   bool // the key exists
	partial bool
	days    map[string]bus.TokenRow
	rows    map[string]bus.TokenRow // the open project's rows (per agent)
	q15     tokQuarters             // the open project's {p}:tokens:q15
}

// quartersReader reads {p}:tokens:q15 (a *bus.Bus); optional, as the 24h
// chart is: without it the page draws the 7 days alone.
type quartersReader interface {
	TokenQuartersOf(ctx context.Context, project string) (map[string]bus.TokenRow, bus.TokenQuartersMeta, bool, error)
}

// tokState is the U page's facts.
type tokState struct {
	polled   bool
	projects []tokProject
	failed   bool // the last read failed: the values are the kept ones
}

// readTokens reads every project's tokens and the open project's account
// history; prev is kept on a failure.
func readTokens(ctx context.Context, b busReader, project string, now time.Time, prev tokState) tokState {
	tr, ok := b.(tokensReader)
	if !ok {
		return prev
	}
	names, err := tr.ProjectNames(ctx)
	if err != nil {
		prev.failed = true
		return prev
	}
	if !slices.Contains(names, project) {
		names = append(names, project)
	}
	out := tokState{polled: true}
	for _, n := range names {
		rows, meta, known, err := tr.TokensOf(ctx, n)
		if err != nil {
			prev.failed = true
			return prev
		}
		p := tokProject{name: n, known: known, partial: meta.Partial, days: tokens.ProjectDays(rows)}
		if n == project {
			p.rows = rows
			if qr, ok := b.(quartersReader); ok {
				q, meta, known, err := qr.TokenQuartersOf(ctx, n)
				if err != nil {
					prev.failed = true
					return prev
				}
				p.q15 = tokQuarters{known: known, rows: q, meta: meta}
			}
		}
		out.projects = append(out.projects, p)
	}
	return out
}

// tokSparkCells is the Projects sparkline's width: 14 cells, seven days of
// two cells (28 braille points), whatever the data's resolution;
// tokSparkNarrow, one cell per day, where 14 would push the 7d total off
// the page (reviewer-codex on 90286e22).
const (
	tokSparkCells  = 14
	tokSparkNarrow = 7
	tokSparkWide   = 28 // fine, when the row has room: two braille rows (tui-rendering §4.2)
	tokIdleFold    = 3  // more idle projects than this fold into one line
)

// tokensPage is the U page's body at width cells. icons is display.icons, off
// below 80 cells (the caller's tier): an account row's provider and an agent
// row's provider carry their icon pair, the trailing room paying (busmon-icons §7.3).
// graphs is the sparklines' resolved style (graphsStyle; "" draws blocks).
func tokensPage(icons, graphs string, st tokState, budgets map[string]bus.BudgetSnapshot, holds map[string]int64, agents map[string]*agentState,
	project string, now time.Time, width int, pending bool, bars barView, all bool) []Line {
	var b body
	// pending: the first reading is on its way (tokensSkeleton): a shimmering
	// skeleton row stands where the open project's numbers will be.
	skeleton := func() {
		b.text("  ").seg(RoleAccent, Fit(Preview(project), 20)).text(" ").
			segs(Seg{Text: strings.Repeat(GlyphBarEmpty, 24), Role: RoleMuted, Fade: fadeLevel(now)}).
			seg(RoleMuted, "  first reading pending").text("\n")
	}
	head := func(s string) { b.segs(Seg{Text: s, Role: RoleText, Bold: true}).text("\n") }
	muted := func(s string) { b.seg(RoleMuted, s).text("\n") }
	barW := 20 // a zone's bars, against its largest row (busmon pages, Tokens)
	if width < 100 {
		barW = 8
	}
	relBar := func(v, max int64) Line {
		if max <= 0 {
			return Line{S(RoleDim, strings.Repeat(" ", barW))}
		}
		return rampGauge(float64(v)*100/float64(max), barW, volumeRamp(RoleOK), false) // a light gradient (tui-rendering §4.2)
	}

	iconW := 0
	if icons != iconsOff && icons != "" {
		iconW = 2
	}
	head("Accounts")
	provs := make([]string, 0, len(budgets))
	for p := range budgets {
		provs = append(provs, p)
	}
	sort.Strings(provs)
	if len(provs) == 0 {
		muted("  ? no account reading (no dispatch service collecting quotas)")
	}
	cardW := min(width, cardMaxWidth) // usage-card-width: at most 80 cells, left-aligned; narrower fits down
	for n, p := range provs {
		if n > 0 { // a thin rule between cards, as wide as a card
			b.text("  ").seg(RoleLine, strings.Repeat(glyphHorizontal, max(0, cardW-4))).text("\n")
		}
		for _, l := range accountCard(icons, p, budgets[p], holds, now, cardW, bars) {
			b.segs(l...).text("\n")
		}
	}
	for _, l := range loginHoldLines(agents) { // a login hold is an agent's, not an account's (login-updates r9 §3.6)
		b.text("  ").segs(l...).text("\n")
	}

	days := tokens.LastDays(now, time.Local, 7)
	today := days[len(days)-1]
	joined := width < 90 // one in+out column
	cols := fmt.Sprintf(" %8s %8s", "in", "out")
	if joined {
		cols = fmt.Sprintf(" %8s", "in+out")
	}
	// The header names each column over it, and the line under it the
	// sparkline's period (tokens-layout): the totals are the seven days' in+out.
	lead := strings.Repeat(" ", 22-Width("Projects")) + cols + "  "
	spark, sparkRows := tokSparkCells, 1
	switch fits := func(n int) bool { return 22+Width(cols)+2+n+2+barW+2+8 <= width }; { // name, in/out, spark, bar, total
	case graphs == graphsBraille && fits(tokSparkWide):
		spark, sparkRows = tokSparkWide, 2
	case graphs == graphsBraille && fits(tokSparkCells):
		sparkRows = 2
	case !fits(tokSparkCells):
		spark = tokSparkNarrow
	}
	b.segs(Seg{Text: "Projects", Role: RoleText, Bold: true}).
		seg(RoleMuted, lead+pad("7 days", spark)+"  "+strings.Repeat(" ", barW)+fmt.Sprintf("  %8s", "7d total")).text("\n")
	b.seg(RoleMuted, strings.Repeat(" ", 22)+strings.Repeat(" ", Width(cols)+2)+days[0][5:]+" to "+today[5:]).text("\n")
	// unknownRow keeps the open project visible, unknown, with its reason,
	// once no reading is pending any more (never folded, never 0).
	unknownRow := func(reason string) {
		b.text("  ").seg(RoleAccent, Fit(Preview(project), 20)).seg(RoleMuted, fmt.Sprintf(" %8s %8s  ", "?", "?")).seg(RoleMuted, reason).text("\n")
	}
	if !st.polled && pending {
		skeleton()
	} else if !st.polled {
		unknownRow("not read yet")
	} else {
		ps := append([]tokProject(nil), st.projects...)
		sort.SliceStable(ps, func(i, j int) bool {
			if (ps[i].name == project) != (ps[j].name == project) {
				return ps[i].name == project
			}
			a, c := ps[i].days[today], ps[j].days[today]
			return a.In+a.Write+a.Out > c.In+c.Write+c.Out
		})
		var maxTotal, maxToday int64
		top := ""
		for _, p := range ps {
			var total int64
			for _, d := range days {
				u := p.days[d]
				total += u.In + u.Write + u.Out
			}
			maxTotal = max(maxTotal, total)
			if u := p.days[today]; p.known && u.In+u.Write+u.Out > maxToday {
				maxToday, top = u.In+u.Write+u.Out, p.name
			}
		}
		var none []string
		// A project with no tokens in the seven days is dimmed; more than
		// tokIdleFold of them fold into one line (tui-rendering §4.2). The
		// open project is never folded.
		weekOf := func(p tokProject) (week []float64, total, rowMax int64) {
			for _, d := range days {
				v := p.days[d].In + p.days[d].Write + p.days[d].Out
				total += v
				rowMax = max(rowMax, v)
				week = append(week, float64(v))
			}
			return week, total, rowMax
		}
		idle := 0
		for _, p := range ps {
			if _, total, _ := weekOf(p); p.known && p.name != project && total == 0 {
				idle++
			}
		}
		fold := idle > tokIdleFold
		sparkAt := strings.Repeat(" ", 22+Width(cols)+2) // the sparkline's column
		for _, p := range ps {
			if !p.known && p.name == project {
				if pending {
					skeleton()
				} else {
					unknownRow("no tokens recorded (no dispatch service counting them)")
				}
				continue
			}
			if !p.known {
				none = append(none, p.name)
				continue
			}
			week, total, rowMax := weekOf(p)
			quiet := total == 0 && p.name != project
			if quiet && fold {
				continue
			}
			u := p.days[today]
			mark := ""
			if p.partial {
				mark = "~"
			}
			role, text := RoleText, RoleText
			if p.name == project {
				role = RoleAccent
			}
			if quiet {
				role, text = RoleDim, RoleDim
			}
			num := func(s string) Seg { return Seg{Text: s, Role: text, Bold: p.name == top} } // the zone's top consumer
			// The sparkline, scaled per row (its own shape; the bar compares),
			// on the accent's ramp; its top row and the row's largest day go
			// on the line above, which also keeps two bar rows apart
			// (tokens-layout).
			lines, share := finedraw.SparkLines(week, float64(rowMax), spark, sparkRows, graphs)
			ramp := volumeRamp(RoleAccent)
			sparkSegs := func(line string) Line {
				var l Line
				for i, g := range []rune(line) {
					c := Seg{Text: string(g), Role: RoleAccent}
					c.Ink, _ = ramp.ink(share[i])
					if n := len(l); n > 0 && l[n-1].Ink == c.Ink {
						l[n-1].Text += c.Text
						continue
					}
					l = append(l, c)
				}
				return l
			}
			above := Line{S(RoleDim, sparkAt)}
			if len(lines) > 1 {
				above = append(above, sparkSegs(lines[0])...)
			} else {
				above = append(above, S(RoleDim, strings.Repeat(" ", spark)))
			}
			if rowMax > 0 {
				above = append(above, S(RoleMuted, "  max "+textfmt.TokCount(rowMax)+"/day"))
			}
			b.segs(above...).text("\n")
			b.text("  ").seg(role, Fit(Preview(p.name), 20))
			if joined {
				b.segs(num(fmt.Sprintf(" %8s", mark+textfmt.TokCount(u.In+u.Write+u.Out))))
			} else {
				b.segs(num(fmt.Sprintf(" %8s", mark+textfmt.TokCount(u.In+u.Write)))).seg(text, fmt.Sprintf(" %8s", mark+textfmt.TokCount(u.Out)))
			}
			b.text("  ").segs(sparkSegs(lines[len(lines)-1])...)
			b.text("  ").segs(relBar(total, maxTotal)...).seg(text, fmt.Sprintf("  %8s", mark+textfmt.TokCount(total))).text("\n")
		}
		if fold {
			b.text("  ").seg(RoleDim, fmt.Sprintf("%d projects idle this week", idle)).text("\n")
		}
		if len(none) > 0 {
			b.text("  ").seg(RoleMuted, Preview(strings.Join(none, " "))+"  no data (no dispatch service counting tokens)").text("\n")
		}
	}

	agentsHead := "Agents, " + Preview(project)
	b.segs(Seg{Text: agentsHead, Role: RoleText, Bold: true}). // the columns over in and out: name 16, provider 10
									seg(RoleMuted, strings.Repeat(" ", max(1, 2+16+1+iconW+10-Width(agentsHead)))+fmt.Sprintf(" %8s %8s", "in", "out")).text("\n")
	var open tokProject
	for _, p := range st.projects {
		if p.name == project {
			open = p
		}
	}
	snaps := map[string]bus.AgentSnapshot{}
	for n, a := range agents {
		if a.registered {
			snaps[n] = bus.AgentSnapshot{PID: a.pid, Provider: a.provider, Client: a.client, IdentSession: a.identSession}
		}
	}
	reason := "no tokens recorded (no dispatch service counting them)"
	if !st.polled {
		reason = "not read yet"
	}
	if pending {
		reason = "first reading pending"
	}
	rows := tokens.AgentRows(open.rows, open.known, reason, snaps, today)
	var maxAgent int64
	top := ""
	for _, r := range rows {
		if r.In != nil && *r.In+*r.Out > maxAgent {
			maxAgent, top = *r.In+*r.Out, r.Agent
		}
	}
	// provider is an agent row's provider cell: its icon pair (the client's
	// logo, else the provider's, as on the Agents rows) and its name.
	provider := func(r tokens.AgentRow) {
		if iconW > 0 {
			client := ""
			if a := agents[r.Agent]; a != nil {
				client = a.client
			}
			b.segs(iconPair(agentIcon(icons, client, r.Provider), r.Provider))
		}
		b.seg(providerRole(r.Provider, RoleMuted), Fit(Preview(r.Provider), 10))
	}
	var folded []string // the short reasons of the rows a folds, in order
	foldedN := map[string]int{}
	gap := false
	for _, r := range rows {
		if r.In != nil || all {
			if gap {
				b.text("\n")
			}
			gap = true
		}
		if r.In == nil {
			why := shortTokReason(r.Reason)
			if !all {
				if foldedN[why] == 0 {
					folded = append(folded, why)
				}
				foldedN[why]++
				continue
			}
			b.text("  ").text(Fit(Preview(r.Agent), 16)).text(" ")
			provider(r)
			b.seg(RoleMuted, fmt.Sprintf(" %8s %8s  ", "?", "?")).seg(RoleMuted, Preview(why)).text("\n")
			continue
		}
		bold := r.Agent == top
		b.text("  ").text(Fit(Preview(r.Agent), 16)).text(" ")
		provider(r)
		b.segs(Seg{Text: fmt.Sprintf(" %8s", textfmt.TokCount(*r.In)), Role: RoleText, Bold: bold}).text(fmt.Sprintf(" %8s", textfmt.TokCount(*r.Out))).
			text("  ").segs(relBar(*r.In+*r.Out, maxAgent)...).text("\n")
	}
	for _, why := range folded {
		muted(fmt.Sprintf("  %d more %s %s  (a lists them)", foldedN[why], GlyphNone, why))
	}
	b.text("\n")
	if width < 100 {
		muted("in: input + cache writes " + GlyphNone + " ~ counting " + GlyphNone + " no cost")
	} else {
		muted("in = input + cache writes " + GlyphNone + " out = output " + GlyphNone + " ~ still counting " + GlyphNone + " no cost, by rule")
	}
	lines := b.Lines()
	for i := range lines {
		lines[i] = FitLine(lines[i], width)
	}
	return lines
}

// shortTokReason is an unknown agent's reason as its row reads it: grey and
// short, the long sentence in the CLI (agentbus tokens).
func shortTokReason(r string) string {
	if r == "no session proved with its process" {
		return "no proved session"
	}
	return r
}

// tokensTitle is the U page's counter summary: the period, the fullest
// window of a provider not held, and each held provider with its time left.
func tokensTitle(budgets map[string]bus.BudgetSnapshot, holds map[string]int64, now time.Time) string {
	parts := []string{"Tokens", "today"}
	provs := make([]string, 0, len(budgets))
	for p := range budgets {
		provs = append(provs, p)
	}
	sort.Strings(provs)
	best, bestPct := "", -1.0
	for _, p := range provs {
		if _, isHeld := held(holds, p, now); isHeld {
			continue
		}
		for _, w := range budgets[p].Windows {
			if !windowUnobserved(w) && w.UsedPct > bestPct {
				best, bestPct = fmt.Sprintf("%s %.0f%% %s", p, w.UsedPct, w.Name), w.UsedPct
			}
		}
	}
	if best != "" {
		parts = append(parts, best)
	}
	for _, p := range provs {
		if until, isHeld := held(holds, p, now); isHeld {
			parts = append(parts, p+" held "+compactDur(until.Sub(now)))
		}
	}
	return strings.Join(parts, " "+GlyphNone+" ")
}

// tokensOpen: the U page is on the reader's stack.
func (m Model) tokensOpen() bool {
	if m.rd == nil {
		return false
	}
	for _, p := range m.rd.pages {
		if p.kind == ovTokens {
			return true
		}
	}
	return false
}

// skeletonFor is how long after busmon starts a pending first reading
// shimmers; after it, an absent reading is unknown ('?'), not pending.
const skeletonFor = 2 * time.Minute

// tokensSkeleton: the U page is open, the dispatcher is up, the open
// project's tokens have no reading yet, and busmon started less than
// skeletonFor ago. Only then does the page shimmer.
func (m Model) tokensSkeleton() bool {
	if !m.tokensOpen() || m.sig.started.IsZero() || m.now.Sub(m.sig.started) >= skeletonFor {
		return false
	}
	switch m.snap.dispatch {
	case "", "down", "stopped", "failed", "gave-up":
		return false
	}
	for _, p := range m.snap.tok.projects {
		if p.name == m.cfg.project {
			return !p.known
		}
	}
	return true // not read yet
}
