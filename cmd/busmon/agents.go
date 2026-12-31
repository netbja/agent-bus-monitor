package main

import (
	"fmt"
	"github.com/netbja/agent-bus-monitor/attention"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	healthcheck "github.com/netbja/agent-bus-monitor/health"
)

// parseCtx reads UsageSnapshot.Ctx as a token count: an optional trailing
// " ctx", then an integer or decimal with an optional k/K or M suffix. Anything
// else (a percentage, a legacy window string, empty) is not a token count.
func parseCtx(raw string) (tokens int64, ok bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSpace(strings.TrimSuffix(s, "ctx"))
	if s == "" {
		return 0, false
	}
	mult := 1.0
	switch s[len(s)-1] {
	case 'k', 'K':
		mult, s = 1e3, s[:len(s)-1]
	case 'M':
		mult, s = 1e6, s[:len(s)-1]
	}
	if s == "" || strings.Trim(s, "0123456789.") != "" { // no sign, exponent, inf or nan
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return int64(v*mult + 0.5), true
}

// formatTokens is the compact form: as is below 1000, whole k below 1M
// (rounded), one decimal M above.
func formatTokens(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 999_500:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1e6)
}

// agentFlag is one word of the flags column (spec §3.3.2). Group is the sort
// group the flag forces (0 = none).
type agentFlag struct {
	Word  string
	Role  Role
	Prio  int
	Group int
	Help  string // its hover label (busmon-kanban §7.2): fixed words, never the bus's text the word may carry
}

// agentFlags lists the agent's flags by priority. None of them changes the
// declared state: they are leases, counts and dispatcher records beside it.
// observedFresh is how long a pane observation counts: the dispatcher
// observes every 15 s, busmon reads every 5 s.
const observedFresh = 60 * time.Second

// busyUndeclared reports whether the dispatcher saw the agent at work while it
// does not declare working: shown beside the declared state, never instead.
// clientOutdated: a fresh observation says a newer client is installed than
// the one this agent's process runs (client reload spec). Observed, never
// declared: the state is untouched.
func clientOutdated(a *agentState, now time.Time) bool {
	return a.clientUpdate != nil && !a.obsAt.IsZero() && now.Sub(a.obsAt) <= observedFresh
}

// idleHint (auto-state): the agent reads working, declared or flipped, but a
// fresh observation has seen its pane ready (the host's idle or done, not busy)
// for display.idle_hint_after. A hint: it never relabels, rings or counts.
func idleHint(a *agentState, now time.Time) bool {
	return a.state == "working" && a.idleHintAfter > 0 && !a.obsBusy && (a.obsState == "idle" || a.obsState == "done") &&
		!a.obsAt.IsZero() && now.Sub(a.obsAt) <= observedFresh && !a.obsSince.IsZero() && now.Sub(a.obsSince) >= a.idleHintAfter
}

func busyUndeclared(a *agentState, now time.Time) bool {
	return a.obsBusy && a.state != "working" && !a.obsAt.IsZero() && now.Sub(a.obsAt) <= observedFresh
}

// modelDrift (v0.15.1 §7.2): the last doctor verdict says this process does
// not run the model roles.toml configures, or its model was refused. A
// verdict about another pid (the agent was relaunched since) says nothing.
func modelDrift(a *agentState) bool {
	return a.model != nil && healthcheck.ModelVerdictFails(a.model.Verdict) &&
		a.model.PID != 0 && a.model.PID == a.pid
}

// promptBlocked (v0.15 §13, agent-screen-blocked §3): the agent's own client
// is asking something in its terminal (a limit menu, a permission prompt),
// seen by the dispatcher as a blocked terminal ({p}:observed), while the
// agent itself declares neither blocked nor waiting and has no open ask. Only
// a person can answer it, there: the state column reads blocked, as a
// person's decision; the declared state is never rewritten.
func promptBlocked(a *agentState) bool {
	return attention.PromptBlocked(attnAgent(a), a.clock())
}

// obsFresh: the last observation is younger than its TTL. It is checked when
// shown, not when read, so a busmon whose reads fail stops showing a prompt
// once the reading it holds is too old.
func obsFresh(a *agentState, now time.Time) bool {
	return attnObs(a).Fresh(now)
}

// clock is the time an observation's freshness is judged at: the shell's
// snapshot time (judgedAt), so its View never reads the clock; the live time
// for a state no snapshot stamped (pollOnce's own reads).
func (a *agentState) clock() time.Time {
	if !a.judgedAt.IsZero() {
		return a.judgedAt
	}
	return time.Now()
}

// waitsForPerson: an open ask, or its terminal stopped at a prompt or a screen
// nobody recognises. A declared wait alone is its words, no decision
// (false-waiting).
func waitsForPerson(a *agentState) bool {
	return a.openAsk > 0 || promptBlocked(a) || screenStuck(a)
}

// popDoneAt is when agent's current episode was declared, if the
// dispatcher's pop-done mark names it (pop-auto-retire §7: the directive
// waits for master); zero otherwise, so a pop that worked since shows nothing.
func popDoneAt(marks map[string]string, agent string, s bus.AgentSnapshot) time.Time {
	if v, ok := marks[bus.PopDoneMark(agent)]; ok && s.TS > 0 && v == strconv.FormatInt(s.TS, 10) {
		return time.UnixMilli(s.TS)
	}
	return time.Time{}
}

// fitFlags is the row's first keep flags: after the first, a flag that does
// not fit whole in room cells (-1: no limit) is left to the agent's page,
// never cut, and none after it is drawn.
func fitFlags(fs []agentFlag, keep, room int) []Seg {
	flags, _ := fitFlagsOf(fs, keep, room)
	return flags
}

// fitFlagsOf is fitFlags and the flags it drew (their label's).
func fitFlagsOf(fs []agentFlag, keep, room int) ([]Seg, []agentFlag) {
	var flags []Seg
	for i, f := range fs {
		if i == keep {
			return flags, fs[:i]
		}
		if i > 0 {
			sep := " " + GlyphNone + " "
			if room >= 0 && Width(Line(flags).text()+sep+f.Word) > room {
				return flags, fs[:i]
			}
			flags = append(flags, Seg{Text: sep, Role: RoleMuted})
		}
		flags = append(flags, Seg{Text: f.Word, Role: f.Role})
	}
	return flags, fs
}

func agentFlags(a *agentState, pilot bool) []agentFlag {
	var fs []agentFlag
	add := func(w, help string, r Role, prio, group int) { fs = append(fs, agentFlag{w, r, prio, group, help}) }
	if p, why := presenceOf(a); p == bus.PresenceLost && why != "" { // its reason first (§10)
		add(why, "lost: its terminal is gone from the holder", RoleError, 0, 0)
	}
	if a.wake != nil {
		switch a.wake.Escalated {
		case "true":
			add("escalated", "escalated: a wake went unanswered, master was told", RoleError, 1, 1)
		case "pending":
			add("escalating", "escalating: a wake goes unanswered, master is about to be told", RoleError, 2, 1)
		}
	}
	if _, word, _, _ := stateLook(a); a.held && word != "quota" { // the state column already says quota
		add("held", "held: its provider's quota is held, no wake", RoleAttention, 2, 2)
	}
	if a.host.draft { // a line typed in its input, not sent (spec 4.5)
		add("draft", "draft: a line typed in its input, not sent", RoleAttention, 2, 0)
	}
	if a.host.skip != "" { // background work made the dispatcher skip an action (spec 4.3b)
		add("bg work", "bg work: background work made the dispatcher skip an action", RoleMuted, 6, 0)
	}
	if a.forYou {
		add("for you", "for you: its last message names you", RoleAttention, 2, 0)
	}
	if a.swapping {
		add("swapping", "swapping: agentbus swap is replacing it", RoleDispatch, 1, 1)
	}
	if a.reloading {
		add("reloading", "reloading: agentbus reload is restarting it", RoleDispatch, 1, 1)
	}
	if a.retiring {
		add("retiring", "retiring: it is being retired", RoleDispatch, 1, 1)
	}
	if a.repairing {
		add("self-repair", "self-repair: the dispatcher relaunches it", RoleDispatch, 1, 1)
	}
	if !a.popDoneAt.IsZero() && !a.retiring {
		add("done "+humanAge(a.clock().Sub(a.popDoneAt)), "done: a pop that declared its work done, for master to retire", RoleMuted, 4, 2)
	}
	if a.handoff {
		add("handoff", "handoff: it declared a hand-off, not taken yet", RoleDispatch, 3, 1)
	}
	if a.fallback != nil {
		add("fallback "+Preview(a.fallback.Profile), "fallback: it runs on a fallback profile", RoleDispatch, 3, 0)
	}
	if modelDrift(a) {
		add("model"+GlyphNotEqual, "model"+GlyphNotEqual+": it does not run the model roles.toml sets", RoleAttention, 4, 0)
	}
	if busyUndeclared(a, a.clock()) {
		add("busy", "busy: seen at work, not declared working", RoleOK, 3, 2)
	}
	if idleHint(a, a.clock()) {
		add("idle?", "idle?: declared working, its pane has looked idle a while", RoleMuted, 4, 2)
	}
	if clientOutdated(a, a.clock()) {
		add("update", "update: a newer client is installed than the one it runs", RoleAttention, 5, 0)
	}
	if a.gated > 0 {
		add(fmt.Sprintf("gate %d", a.gated), "gate: 4-eyes challenges open on it", RoleError, 3, 1)
	}
	if a.wake != nil {
		switch st := a.wake.State; st {
		case "deferred":
			add("deferred", "deferred: its wake waits for a better moment", RoleAttention, 4, 2)
		case "unobserved":
			add("unobserved", "unobserved: the dispatcher cannot see its pane", RoleAttention, 5, 2)
		case "prompting":
			add("waking", "waking: the dispatcher is waking it", RoleDispatch, 6, 2)
		case "prompted":
			add("woken", "woken: the dispatcher woke it", RoleDispatch, 7, 2)
		case "", "clear":
		default:
			add("wake:"+Preview(st), "wake: a wake state this busmon does not know", RoleMuted, 11, 0)
		}
	}
	if f, ok := wipFlag(a); ok { // wip-limit §3.5: beside the state, at the limit in attention
		fs = append(fs, f)
	}
	if pilot {
		add("pilot", "pilot: it holds the pilot lease", RoleAccent, 8, 0)
	}
	if a.armed {
		add("armed", "armed: it listens for messages", RoleMuted, 9, 0)
	}
	if a.stale > 0 {
		add(fmt.Sprintf("stale %d", a.stale), "stale: messages to it older than the dispatch horizon", RoleMuted, 10, 0)
	}
	if word, _, role := codeIntelLook(a.helper, a.clock()); word != "" { // code-intel §8: ✗ beside the attention flags, ✓ last
		prio := 12
		if role == RoleAttention {
			prio = 5
		}
		help := "code-intel " + GlyphDone + ": its code index serves"
		if role == RoleAttention {
			help = "code-intel " + GlyphCross + ": its code index is not working"
		}
		add(word, help, role, prio, 0)
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Prio < fs[j].Prio })
	return fs
}

// stateLook is the declared state's glyph, word, colour and sort group (spec
// §3.3.1). A report-only or armed-only agent declared nothing: "—", group 6.
// Bus facts that stop an agent whatever it declared come first: its open
// questions (waiting), then, for an agent that declared working or idle, its
// provider at its limit (quota) or the project pause (paused). The declared
// state stays in the detail; blocked, waiting and done are never covered.
func stateLook(a *agentState) (glyph, word string, role Role, group int) {
	// Item 22, cleaning-up-agents §3: a terminal gone from the holder is said
	// before anything the agent last declared, by its presence: lost (red,
	// group 1, its reason the first flag) when it owes something or is
	// required, stopped (grey, the no-state group) when it owes nothing.
	switch p, _ := presenceOf(a); p {
	case bus.PresenceLost:
		return GlyphDown, bus.PresenceLost, RoleError, 1
	case bus.PresenceStopped:
		return GlyphNone, bus.PresenceStopped, RoleDim, 6
	case bus.PresenceParked:
		return GlyphIdle, bus.PresenceParked, RoleMuted, 4
	}
	state := a.state
	if promptBlocked(a) { // its client's question, in its terminal: the person's to answer
		return GlyphBlocked, "blocked", RoleAttention, 0
	}
	if screenStuck(a) { // a screen nobody recognises, standing still: the person's to look at
		return GlyphBlocked, "stuck", RoleAttention, 0
	}
	if answered(a) {
		return GlyphIdle, "answered", RoleMuted, 4
	}
	if a.openAsk > 0 { // its own open questions make it waiting
		state = "waiting"
	}
	if state == "working" || state == "idle" || state == "" {
		switch {
		case a.held:
			return GlyphIdle, "quota", RoleAttention, 4
		case a.paused && a.registered:
			return GlyphIdle, "paused", RoleAttention, 4
		}
	}
	switch state {
	case "":
		return GlyphNone, GlyphDash, RoleMuted, 6
	case "waiting":
		if a.openAsk == 0 { // it asked nothing: its words only
			return GlyphIdle, "waiting", RoleMuted, 4
		}
		// a person's decision: above everything (group 0)
		return GlyphHuman, "waiting", RoleAttention, 0
	case "blocked":
		return GlyphBlocked, "blocked", RoleError, 1
	case "working":
		return GlyphWorking, "working", RoleOK, 3
	case "idle":
		return GlyphIdle, "idle", RoleMuted, 4
	case "done":
		return GlyphDone, "done", RoleDone, 5
	}
	return GlyphIdle, Preview(a.state), RoleMuted, 4
}

// queueMeasured reports a queue value that may move an agent between groups:
// measured, and its latest read did not fail.
func queueMeasured(a *agentState) bool { return a.queueKnown && !a.queueFailed }

// agentGroup is the comparator group (spec §3.3.4): 1 escalated/gated/blocked,
// 2 a wake in progress or a measured queue, 3 working, 4 idle and other
// states, 5 done, 6 no state declared. Silence never changes it.
func agentGroup(a *agentState, pilot bool) int {
	_, _, _, g := stateLook(a)
	best := g
	for _, f := range agentFlags(a, pilot) {
		if f.Group != 0 && f.Group < best {
			best = f.Group
		}
	}
	if queueMeasured(a) && a.waiting > 0 && best > 2 {
		best = 2
	}
	return best
}

// sortedAgentNames is the Agents panel order: attention first, names inside.
func sortedAgentNames(m map[string]*agentState, pilot string) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		gi, gj := agentGroup(m[names[i]], names[i] == pilot), agentGroup(m[names[j]], names[j] == pilot)
		if gi != gj {
			return gi < gj
		}
		return names[i] < names[j]
	})
	return names
}

// queueCell: "N msg" (wide) or "N", "·" for a measured zero, "—" before the
// first measurement, "N?" muted when the latest read failed.
func queueCell(a *agentState, tier Tier) Seg {
	if !a.queueKnown {
		return Seg{Text: GlyphDash, Role: RoleMuted}
	}
	if a.queueFailed {
		return Seg{Text: fmt.Sprintf("%d?", a.waiting), Role: RoleMuted}
	}
	if a.waiting == 0 {
		return Seg{Text: GlyphNone, Role: RoleDim}
	}
	if tier == TierWide {
		return Seg{Text: fmt.Sprintf("%d msg", a.waiting), Role: RoleAttention}
	}
	return Seg{Text: strconv.FormatInt(a.waiting, 10), Role: RoleAttention}
}

// dormantAfter: an agent silent this long, not listening, not the pilot and
// owed nothing is left out of the Agents panel and of @all (a shows it). Its
// declared state is never rewritten: it is hidden, not called offline.
const dormantAfter = bus.DormantAfter

func dormant(a *agentState, isPilot bool, now time.Time) bool {
	return !isPilot && !a.armed && a.waiting == 0 && !waitsForPerson(a) && !a.lastSeen.IsZero() && now.Sub(a.lastSeen) > dormantAfter
}

// visibleAgents is the Agents panel's roster: every agent with all, else the
// ones that are not dormant. It also returns how many were left out.
func visibleAgents(m map[string]*agentState, pilot string, all bool, now time.Time) ([]string, int) {
	names := sortedAgentNames(m, pilot)
	agents := names[:0:0]
	for _, n := range names { // a service is the Services footer's, never a row nor a count (agents-services-footer)
		if !isService(n) {
			agents = append(agents, n)
		}
	}
	names = agents
	if all {
		return names, 0
	}
	out := names[:0:0]
	for _, n := range names {
		if !dormant(m[n], n == pilot, now) {
			out = append(out, n)
		}
	}
	return out, len(names) - len(out)
}

// sinceCell is for how long the agent stands as its row says (stateSince), at
// every tier (busmon-agy-p1 item 5, the person: no dot bar): muted while fresh,
// amber once staleAfter is reached; a dash when it declared nothing.
func sinceCell(a *agentState, now time.Time) []Seg {
	at := stateSince(a)
	if at.IsZero() {
		return []Seg{{Text: GlyphDash, Role: RoleMuted}}
	}
	age := max(0, now.Sub(at))
	role := RoleMuted
	if age >= staleAfter {
		role = RoleAttention
	}
	return []Seg{{Text: humanAge(age), Role: role}}
}

// agentCols are the column widths per tier (trailing gap included); what the
// agent does takes the rest. client to flags are X's; flags ends with the
// background badge's slot (bgSlot).
type agentCols struct{ glyph, icon, name, state, ctx, updated, client, queue, mem, cpu, flags int }

// agentCtxW is the context's column: its bar, a blank, "100%" and its gap.
const agentCtxW = ctxBarW + 1 + ctxPctCells

func agentColsFor(tier Tier) agentCols {
	c := agentCols{glyph: 2, name: 15, state: 9, ctx: agentCtxW, updated: 7, client: 8, queue: 9, mem: 8, cpu: 6, flags: 20 + bgSlot}
	switch tier {
	case TierMedium:
		c.flags = 12 + bgSlot
	case TierNarrow:
		c.name, c.ctx, c.flags = 10, ctxPctCells, 12+bgSlot
	}
	return c
}

// agentDoingLeast is the least X leaves to what the agent does; under it the
// context's bar goes, its figure stays, and then the flags take what is left.
const agentDoingLeast = 16

// agentColsFit is agentColsFor for a row of width cells, with X's columns
// (more) or not. With icons on (busmon-icons §4), the medium and wide tiers keep
// a two-cell icon column, which what the agent does pays for.
func agentColsFit(icons string, tier Tier, width int, more bool) agentCols {
	c := agentColsFor(tier)
	if icons != iconsOff && icons != "" && tier != TierNarrow {
		c.icon = 2
	}
	if !more {
		c.client, c.queue, c.mem, c.cpu, c.flags = 0, 0, 0, 0, 0
		return c
	}
	left := func() int {
		return width - c.glyph - c.icon - c.name - c.state - c.ctx - c.updated - c.client - c.queue - c.mem - c.cpu - c.flags
	}
	if left() < agentDoingLeast {
		c.ctx = ctxPctCells
	}
	if left() < 0 { // about 80 columns: each column at its least, the flags take what is left
		c.name, c.state, c.queue, c.mem, c.cpu = min(c.name, 12), 8, 8, 7, 5
		if n := left(); n < 0 {
			c.flags = max(0, c.flags+n)
		}
	}
	return c
}

// cell fits a multi-segment value to a column of n cells with one trailing space.
func cell(segs []Seg, n int) Line {
	if n <= 0 {
		return nil
	}
	return append(FitLine(segs, n-1), Seg{Text: " "})
}

// ctxAlert is the threshold for a fill whose dispatcher did not publish its
// own (AGENT_BUS_CONTEXT_ALERT, read once at start; 0 = off).
var ctxAlert = bus.ContextAlertDefault // set in main from the environment and config.toml

// knownFill is the agent's context fill when published and not aged, and
// the threshold it is judged against (0 = the alert is off).
func knownFill(a *agentState) (pct, alert float64, ok bool) {
	if a.ctxFill == nil || !a.ctxFill.Known() {
		return 0, 0, false
	}
	return a.ctxFill.Pct, a.ctxFill.AlertAt(ctxAlert), true
}

// ctxUrgent is dispatch.context_urgent (read once at start): the context
// ramp turns red there.
var ctxUrgent = 90.0 // set in main from the environment and config.toml

// ctxBarW is the context fill's bar (tui-rendering §4.5).
const ctxBarW = 10

// ctxPctCells is the context's column without its bar: "100%" and its gap.
const ctxPctCells = 5

// ctxRamp is the context fill's ramp: amber from the alert threshold, red
// from the urgent one; none with the alert off.
func ctxRamp(alert float64) rampSpec {
	if alert <= 0 {
		return thresholdRamp(0, 0)
	}
	return thresholdRamp(alert, ctxUrgent)
}

// ctxGauge is the context bar at pct (busmon-agy-p1 item 3): the header's
// thin gauge (thinGauge, no pace mark), its fill on the context ramp of alert,
// cell by cell where RGB is drawn; no solid track behind it.
func ctxGauge(pct, alert float64) Line {
	r := ctxRamp(alert)
	role := r.role(pct)
	return inked(thinGauge(pct, -1, ctxBarW, role, false), ctxBarW, role, r)
}

// ctxPctRole is the fill's percent: plain text below the alert, then the
// ramp's band (attention, error at the urgent threshold).
func ctxPctRole(pct, alert float64) Role {
	if r := ctxRamp(alert).role(pct); r != RoleGauge {
		return r
	}
	return RoleText
}

// ctxCell is the context's column in n cells, its figure at the right: when the
// fill is known, the bar on the context ramp and the percent (tui-rendering
// §4.5); else the raw tokens, else "?", never a percent.
func ctxCell(a *agentState, n int) Line {
	at := func(l Line, s Seg) Line {
		return append(append(l, Seg{Text: strings.Repeat(" ", max(0, n-1-l.Width()-Width(s.Text)))}), s)
	}
	if pct, alert, ok := knownFill(a); ok {
		var bar Line
		if n > ctxPctCells {
			bar = ctxGauge(pct, alert)
		}
		return at(bar, Seg{Text: fmt.Sprintf("%.0f%%", pct), Role: ctxPctRole(pct, alert)})
	}
	if t, ok := parseCtx(a.ctxRaw); ok {
		return at(nil, Seg{Text: formatTokens(t), Role: RoleText})
	}
	return at(nil, Seg{Text: "?", Role: RoleMuted})
}

// agentHeader names the rows' columns, X's with them.
func agentHeader(icons string, tier Tier, width int) Line {
	c := agentColsFit(icons, tier, width, true)
	ctx := "context"
	if c.ctx <= len(ctx) {
		ctx = "ctx"
	}
	l := Line{col("", c.glyph+c.icon, RoleDim)}
	for _, h := range []struct {
		word string
		w    int
	}{{"agent", c.name}, {"state", c.state}, {ctx, c.ctx}, {"since", c.updated}, {"client", c.client}, {"waiting", c.queue},
		{"memory", c.mem}, {"cpu", c.cpu}, {"flags", c.flags}} {
		if h.w > 0 {
			l = append(l, col(h.word, h.w, RoleDim))
		}
	}
	if l.Width() < width {
		l = append(l, Seg{Text: "doing", Role: RoleDim})
	}
	return FitLine(l, width)
}

// flagsCell is where a row draws its flags (and its bg badge), in the row's
// cells, and what it drew there: the hover label's target (busmon-kanban §7.2).
type flagsCell struct {
	x, w  int
	flags []agentFlag
	badge bool
}

// agentRowCell is one agent in exactly width cells (the list adds its gutter),
// with X's columns when more, and its flags cell; w is 0 when it shows nothing.
func agentRowCell(icons, name string, a *agentState, pilot bool, tier Tier, width int, now time.Time, more bool) (Line, flagsCell) {
	c := agentColsFit(icons, tier, width, more)
	st, why := standingOf(a, now)
	look := standings[st]
	w := col(look.word, c.state, look.role)
	if waitsForPerson(a) {
		w.Fade = fadeLevel(now) // only the word fades; the sign and the line stay still
	}
	g := col(look.sign, c.glyph, look.role)
	if pulsing(a, now) {
		g.Fade = fadeLevel(now) // working, and its pane seen running a turn: both facts, or it stays still
	}
	l := Line{g}
	if c.icon > 0 {
		l = append(l, iconPair(agentIcon(icons, a.client, a.provider), a.provider))
	}
	l = append(l, col(Preview(name), c.name, RoleText), w)
	l = append(l, cell(ctxCell(a, c.ctx), c.ctx)...)
	l = append(l, cell(sinceCell(a, now), c.updated)...)
	var fc flagsCell
	if more {
		l = append(l, cell([]Seg{clientCell(a)}, c.client)...)
		l = append(l, cell([]Seg{queueCell(a, tier)}, c.queue)...)
		l = append(l, cell(memCell(a, now), c.mem)...)
		l = append(l, cell(cpuCell(a, now), c.cpu)...)
		if c.flags > bgSlot {
			keep := 1
			if tier == TierWide {
				keep = 2
			}
			flags, shown := fitFlagsOf(agentFlags(a, pilot), keep, c.flags-bgSlot-1) // the badge's slot and their gap out
			badge := bgBadge(a, now)                                                 // its own slot at the flags' end (agents-bg-flags)
			fc = flagsCell{x: l.Width(), flags: shown, badge: len(badge) > 0}
			l = append(l, cell(flags, c.flags-bgSlot)...)
			l = append(l, cell(badge, bgSlot)...)
			if len(shown) > 0 || fc.badge {
				fc.w = max(0, min(l.Width(), width)-fc.x)
			}
		}
	}
	switch {
	case l.Width() >= width: // X on a narrow row: its columns take it all
	case st == standHeld:
		l = append(l, Seg{Text: why, Role: RoleText})
	case st == standOff:
		l = append(l, Seg{Text: why, Role: RoleMuted})
	case a.auto: // a turn flip keeps the agent's last message: not its word now (auto-state)
		l = append(l, Seg{Text: Preview(a.message) + " (turn)", Role: RoleMuted})
	default:
		l = append(l, Seg{Text: Preview(a.message), Role: RoleMuted})
	}
	return FitLine(l, width), fc
}

// clientCell is the client's name without what every one of them says.
func clientCell(a *agentState) Seg {
	c := strings.TrimSuffix(strings.TrimSuffix(Preview(a.client), "-code"), "-cli")
	if c == "" {
		return Seg{Text: "?", Role: RoleMuted}
	}
	return Seg{Text: c, Role: RoleText}
}

// fadePeriod is one slow breath of the waiting word: faint, full, faint.
const fadePeriod = 3 * time.Second

// fadeFrame is how often the fade redraws: ten steps a second is smooth enough.
const fadeFrame = 100 * time.Millisecond

// pulsing: the agent declared working and the dispatcher saw its pane busy,
// fresh (tokens spec, "honest" animation): one fact alone never pulses.
func pulsing(a *agentState, now time.Time) bool {
	return a.state == "working" && a.obsBusy && !a.obsAt.IsZero() && now.Sub(a.obsAt) <= observedFresh
}

// fadeLevel is the waiting word's intensity at now, 20 to 100 percent, eased
// in and out (a raised cosine, like CSS ease-in-out between 0.2 and 1).
func fadeLevel(now time.Time) int {
	return rampLevel(float64(now.UnixMilli()%fadePeriod.Milliseconds()) / float64(fadePeriod.Milliseconds()))
}

// rampLevel is the fade's curve at phase (0 to 1 over a cycle): 20 to 100
// percent and back, a raised cosine. The agents' dots and the idle view's
// breath share it (idle-dot-smooth).
func rampLevel(phase float64) int {
	return 20 + int(math.Round(80*(1-math.Cos(2*math.Pi*phase))/2))
}

// asksFor lists the agents waiting for a person's decision, sorted: the
// header badge and the bell count them.
func asksFor(m map[string]*agentState) []string {
	var out []string
	for n, a := range m {
		if waitsForPerson(a) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// waitingQuestions is the header's "N waiting for you": the open questions of
// every agent's open ask, and one for an agent stopped in its terminal.
func waitingQuestions(m map[string]*agentState) int {
	n := 0
	for _, a := range m {
		switch {
		case a.openAsk > 0:
			n += a.openAsk
		case promptBlocked(a), screenStuck(a):
			n++
		}
	}
	return n
}

// openQuestionCount is the open questions across open asks.
func openQuestionCount(asks []bus.Ask) int {
	n := 0
	for _, a := range asks {
		n += a.Open()
	}
	return n
}

// iconPair is an icon and the blank cell busmon writes after it, one unit two
// cells wide in the provider's colour (busmon-icons §4); no icon is two blank
// cells, so names stay in one column.
func iconPair(icon, provider string) Seg {
	if icon == "" {
		return Seg{Text: "  "}
	}
	return Seg{Text: icon + " ", Role: providerRole(provider, RoleText)}
}

// screenStuck (agent-screen-blocked §3): the dispatcher's observation of the
// agent's current process reads its screen as unknown (settled, its client's
// signature reads neither ready, nor busy, nor a prompt) and that screen has
// not changed for dispatch.stuck_after; the agent declares neither blocked
// nor waiting and has no open ask. It reads stuck: the person's to look at.
func screenStuck(a *agentState) bool {
	return attention.ScreenStuck(attnAgent(a), a.clock())
}

// stuckWords is what busmon says of a stuck agent: never "prompt".
func stuckWords(a *agentState) string {
	return "may be waiting for you: its screen has not changed for " + humanAge(a.obsAt.Sub(a.obsScreenSince))
}

// attentionWords heads the agent's page when the person must look at its
// terminal: blocked on its client's prompt, or stuck; "" otherwise.
func attentionWords(a *agentState) string {
	switch {
	case promptBlocked(a):
		return blockedWords
	case screenStuck(a):
		return stuckWords(a)
	}
	return ""
}
