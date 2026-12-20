package dispatch

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// Auto-clear (lifecycle spec, part B): after an agent declared its hand-off
// (agentbus handoff), the dispatcher may type the literal /clear into its
// pane, the one exception to "it types only the wake line", under the rule
// below; then the ordinary wake brings the agent back to its hand-off.

// clearClients are the clients whose /clear semantics are known: it ends the
// conversation and keeps the process, argv and environment, starting a new
// session (which the SessionStart hook proves, part D).
var clearClients = map[string]bool{"claude-code": true}

// ClearFacts is everything DecideClear judges, read by the caller.
type ClearFacts struct {
	On         bool              // AGENT_BUS_AUTO_CLEAR
	Record     bus.Handoff       // the agent's declared hand-off
	Snap       bus.AgentSnapshot // its current snapshot
	Paused     bool              // {p}:pause
	Swapping   bool              // a swap or reload intent
	Held       bool              // its provider is held: a cleared agent would wake into a held quota
	OpenAsk    bool              // read, no longer a veto: its answer wakes the agent, and the wake voided the hand-off (handoff-clear D2)
	Gates      []bus.GateRef     // the gates ON the agent; those it only opened never hold it (handoff-clear D1)
	Armed      bool
	WakeState  string // its wake record's state
	Marked     bool   // already cleared once for this record's session
	Inspection Inspection
	// ContextEscalated: the agent's context episode has escalated (the
	// context-escalate mark is set): its declared text no longer holds the
	// /clear, observed work still does (background-work-visible §4b).
	ContextEscalated bool
}

// BackgroundSkip is the background work that holds this /clear, or "": the
// inspection's, without the declared source once the context has escalated.
func (f ClearFacts) BackgroundSkip() string {
	in := f.Inspection
	in.Background = f.background()
	return in.BackgroundSkip()
}

// background is the judgement this /clear reads (see BackgroundSkip).
func (f ClearFacts) background() *agentstate.Judgement {
	j := f.Inspection.Background
	if f.ContextEscalated && j != nil {
		w := j.WithoutDeclared()
		return &w
	}
	return j
}

// ClearDecision: Clear, or why not; WaitGates when only gates hold it.
type ClearDecision struct {
	Clear     bool
	Reason    string
	WaitGates []bus.GateRef
}

// DecideClear is part B's rule, cheapest first. IdentSession alone never
// authorises a clear: the record must stand for the snapshot's verified pid
// and start, and the pane must show that same process, ready.
func DecideClear(f ClearFacts) ClearDecision {
	no := func(why string) ClearDecision { return ClearDecision{Reason: why} }
	switch {
	case !f.On:
		return no("auto-clear is off")
	case !clearClients[f.Snap.Client]:
		return no("client " + f.Snap.Client + " has no known /clear")
	}
	if void, why := f.Record.VoidFor(f.Snap, true); void {
		return no("hand-off void: " + why)
	}
	switch {
	case f.Paused:
		return no("paused")
	case f.Swapping:
		return no("a swap or reload is in progress")
	case f.Held:
		return no("its provider is held")
	case len(f.Gates) > 0:
		return ClearDecision{Reason: "a review gate is open", WaitGates: f.Gates}
	case f.Snap.State != "idle" || f.Snap.TS < f.Record.At: // the declaration itself is an idle at At
		return no(health.NotIdleReason) // the agent's own to fix: the stall guard tells it how
	case f.Armed:
		return no("armed")
	case f.WakeState == "prompting":
		return no("a wake is being typed")
	case f.Marked:
		return no("already cleared for this session")
	}
	in := f.Inspection
	switch {
	case in.Err != nil:
		return no("inspection failed: " + in.Err.Error())
	case !identityOK(&f.Snap, in):
		return no("its verified process is not the pane's")
	case in.Focused:
		return no("the pane is focused")
	case in.State == "blocked":
		return no("the pane is blocked on a prompt")
	case in.Busy || !in.Ready:
		return no("the pane is not ready")
	}
	if why := f.BackgroundSkip(); why != "" { // a /clear would lose it (herdr exit 4.3b)
		return no(why)
	}
	return ClearDecision{Clear: true}
}

// ClearConfig is the auto-clear's switch and bounds.
type ClearConfig struct {
	On    bool          // dispatch.auto_clear: on by default, AGENT_BUS_AUTO_CLEAR=0 turns it off
	Proof time.Duration // how long the new session may take to be proved (30 s)
	// StallAfter is P, dispatch.clear_stall_after read at each call (it
	// applies live): with no proof, master is woken at 2×P and the person
	// told at 3×P, which settles the clear (no-silent-wait S1). nil or 0:
	// neither, and the 30 s hint settles the clear as before.
	StallAfter func() time.Duration
	Notify     func(ctx context.Context, title, body string) error
	// Decisions keeps each agent's last clear decision, for the clear-stall
	// health check (stall guard); nil keeps none.
	Decisions *ClearDecisions
}

// ClearDecisions is the clear pass's last reason per agent ("cleared" once
// it typed /clear), in memory only: a deferred clear used to leave no trace.
// It is kept per record (handoff-clear D5): a new hand-off logs its first
// reason whatever the last record's was.
type ClearDecisions struct {
	mu sync.Mutex
	m  map[string]clearNoted
}

// clearNoted is one agent's last reason and the record it was for.
type clearNoted struct{ record, reason string }

// NewClearDecisions is an empty record.
func NewClearDecisions() *ClearDecisions { return &ClearDecisions{m: map[string]clearNoted{}} }

// recordKey names a hand-off record: its report and its time.
func recordKey(rec bus.Handoff) string { return rec.Report + "@" + strconv.FormatInt(rec.At, 10) }

// note records agent's reason for record and reports whether it changed
// (another reason, or another record).
func (c *ClearDecisions) note(agent, record, reason string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.m[agent]; n.record == record && n.reason == reason {
		return false
	}
	c.m[agent] = clearNoted{record: record, reason: reason}
	return true
}

// forget drops agent's entry: its record is void (handoff-clear D5).
func (c *ClearDecisions) forget(agent string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, agent)
}

// Last is agent's last recorded reason, "" when none yet.
func (c *ClearDecisions) Last(agent string) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[agent].reason
}

// clearEnd and clearNote are the {p}:quota once-marks of a clear's outcome:
// exactly one terminal message per cleared session (resume, rebuild or
// escalation), and one notice beside a rebuild.
func clearEnd(agent string) string  { return "clear-end:" + agent }
func clearNote(agent string) string { return "clear-note:" + agent }

// The no-proof ladder's once-marks (no-silent-wait S1), episode the cleared
// session: the 30 s hint, master's wake at 2×P, the person's notice at 3×P.
func clearLate(agent string) string   { return "clear-late:" + agent }
func clearMaster(agent string) string { return "clear-master:" + agent }
func clearPerson(agent string) string { return "clear-person:" + agent }
func clearWait(agent string) string   { return "clear-wait:" + agent }

// clearPass proves the clears in flight, then clears the agents whose
// declared hand-off passes DecideClear. A lost lease is ErrNotHolder.
func (l *loop) clearPass(ctx context.Context, snaps map[string]bus.AgentSnapshot) (err error) {
	l.cleared = map[string]bool{}
	recs, err := l.b.Handoffs(ctx)
	if err != nil {
		return err
	}
	marks, err := l.b.QuotaMarks(ctx)
	if err != nil {
		return err
	}
	now, err := l.b.ServerNowMS(ctx)
	if err != nil {
		return err
	}
	l.bgPassStart("auto-clear")
	defer func() { // this pass's skips: the episodes and their notice (background-work-visible §4a)
		if err == nil {
			err = l.bgEpisodes(ctx, "auto-clear", marks, now)
		}
	}()
	pending := map[string]bool{}
	for field, v := range marks {
		a, ok := strings.CutPrefix(field, "clear:")
		if !ok || !bus.ValidName(a) {
			continue
		}
		c, ok := bus.ParseClearMark(v)
		if !ok {
			continue
		}
		pending[a] = true
		rec, has := recs[a]
		if err := l.proveClear(ctx, a, c, rec, has, snaps[a], marks, now); err != nil {
			if errors.Is(err, bus.ErrNotHolder) {
				return err
			}
			l.logError(a, "clear proof", err)
		}
	}
	if !l.cfg.Clear.On || len(recs) == 0 {
		return nil
	}
	names := make([]string, 0, len(recs))
	for a := range recs {
		if !pending[a] {
			names = append(names, a)
		}
	}
	sort.Strings(names)
	var asks []bus.Ask
	var armed map[string]string
	for _, a := range names {
		snap, ok := snaps[a]
		if !ok {
			continue
		}
		if asks == nil {
			if asks, err = l.b.Asks(ctx); err != nil {
				return err
			}
			if armed, err = l.b.ArmedAgents(ctx); err != nil {
				return err
			}
		}
		if err := l.tryClear(ctx, a, recs[a], snap, asks, armed, contextEscalatedNow(marks, a, recs[a], snap)); err != nil {
			if errors.Is(err, bus.ErrNotHolder) {
				return err
			}
			l.logError(a, "clear", err)
		}
	}
	return nil
}

// contextEscalatedNow: agent's context episode escalated in its current
// session (the mark holds that episode's session, as contextalert compares
// it), the hand-off's or the snapshot's; a mark left from an earlier
// session does not count (foureyes).
func contextEscalatedNow(marks map[string]string, agent string, rec bus.Handoff, snap bus.AgentSnapshot) bool {
	v := marks[bus.ContextEscalateMark(agent)]
	return v != "" && (v == rec.Session || v == snap.Session)
}

// tryClear judges one record and, when the rule passes, reserves, re-inspects
// and types /clear.
func (l *loop) tryClear(ctx context.Context, a string, rec bus.Handoff, snap bus.AgentSnapshot, asks []bus.Ask, armed map[string]string, escalated bool) error {
	f := ClearFacts{On: true, Record: rec, Snap: snap, Held: l.heldBy(a, &snap), ContextEscalated: escalated}
	if void, _ := rec.VoidFor(snap, true); void {
		return nil // no longer a hand-off: nothing to clear, nothing to say
	}
	if !clearClients[snap.Client] {
		l.deferClear(a, rec, DecideClear(f).Reason) // judged by DecideClear's cheap rules without reading the pane
		return nil
	}
	var err error
	if f.Swapping, err = l.b.Swapping(ctx, a); err != nil {
		return err
	}
	for _, k := range asks {
		f.OpenAsk = f.OpenAsk || k.From == a && k.Open() > 0
	}
	reviews, err := l.b.ReviewsOfSince(ctx, a, bus.DefaultHorizon) // only gates younger than 24 h (rule 4)
	if err != nil {
		return err
	}
	f.Gates = reviews.Gating // a gate it opened closes with a verdict addressed to it: that wake would void the hand-off (D1)
	_, f.Armed = armed[a]
	if w, ok, err := l.b.Wake(ctx, a); err != nil {
		return err
	} else if ok {
		f.WakeState = w.State
	}
	f.Inspection = l.rt.Inspect(ctx, snap.Pane)
	d := DecideClear(f)
	if why := f.BackgroundSkip(); why != "" && d.Reason == why {
		l.backgroundSkip(ctx, a, "auto-clear", why, f.background(), snap.PID)
	}
	if len(d.WaitGates) > 0 {
		l.deferClear(a, rec, d.Reason)
		return l.clearWaits(ctx, a, rec, d.WaitGates)
	}
	if !d.Clear {
		l.deferClear(a, rec, d.Reason)
		return nil
	}
	at, ok, err := l.b.FencedReserveClear(ctx, l.token, a, rec)
	if errors.Is(err, bus.ErrHandoffNotOwnReport) { // a record written around the declaration (D6)
		l.deferClear(a, rec, "hand-off report is not its own")
		return nil
	}
	if err != nil || !ok {
		return err
	}
	// Re-inspect right before typing: ready, unfocused, the same process.
	f.Inspection = l.rt.Inspect(ctx, snap.Pane)
	if d := DecideClear(f); !d.Clear {
		l.log(map[string]any{"agent": a, "action": "clear-aborted", "reason": d.Reason})
		return l.b.FencedQuotaDel(ctx, l.token, bus.ClearMark(a)) // nothing typed: the next pass judges again
	}
	l.cleared[a] = true
	if err := l.rt.Clear(ctx, snap.Pane); err != nil {
		if errors.Is(err, termhost.ErrNotLanded) { // pasted, no CR: the person must know
			if nerr := l.notLanded(ctx, a, "clear"); nerr != nil {
				return nerr
			}
		}
		return err // typed or not, unknown: the proof settles it, or escalates once
	}
	l.cfg.Clear.Decisions.note(a, recordKey(rec), "cleared")
	l.log(map[string]any{"agent": a, "action": "clear", "session": rec.Session, "reserved_at": at})
	return nil
}

// deferClear records why a hand-off was not cleared this pass and logs it
// once per record and change of reason, never once per pass (stall guard,
// handoff-clear D5).
func (l *loop) deferClear(agent string, rec bus.Handoff, reason string) {
	if l.cfg.Clear.Decisions == nil {
		return
	}
	if l.cfg.Clear.Decisions.note(agent, recordKey(rec), reason) {
		l.log(map[string]any{"agent": agent, "action": "clear-deferred", "reason": reason, "record": rec.Report})
	}
}

// waitItemsMax bounds the items a directive or a notice names; the rest are
// counted.
const waitItemsMax = 10

// waitList names agent's gates and asks, only those whose every part is a
// token (handoff-clear D3: a gate's ref and challenger are free text any
// agent user writes), at most waitItemsMax; any other is counted, ending
// "and <n> unlisted: agentbus gate <agent>". "" when there is nothing.
func waitList(agent string, gates []bus.GateRef, asks []string) string {
	var items []string
	unlisted := 0
	add := func(ok bool, item string) {
		if ok && len(items) < waitItemsMax {
			items = append(items, item)
			return
		}
		unlisted++
	}
	for _, g := range gates {
		add(g.Printable(), g.Line(agent))
	}
	for _, id := range asks {
		add(bus.ValidStreamID(id), "ask "+id)
	}
	if unlisted > 0 {
		items = append(items, fmt.Sprintf("and %d unlisted: agentbus gate %s", unlisted, agent))
	}
	return strings.Join(items, "; ")
}

// clearWaits tells the escalation target, once per record (its report, D5),
// which gates on the agent hold a declared hand-off, so it can close or
// answer them.
func (l *loop) clearWaits(ctx context.Context, a string, rec bus.Handoff, gates []bus.GateRef) error {
	to := l.cfg.EscalateTo
	if to == a || !bus.ValidName(to) {
		return nil
	}
	note := fmt.Sprintf("auto-clear: %s declared a hand-off (report %s) but waits on open review gates: %s. Close them (agentbus gate close) or answer them.",
		a, rec.Report, waitList(a, gates, nil))
	_, err := l.b.FencedCmdOnce(ctx, l.token, clearWait(a), rec.Report, dispatchFrom, to, bus.CmdDirective, note, true)
	return err
}

// waitsOn is the resume directive's clause (handoff-clear D3): what the new
// session waits for that no longer held its clear, the gates it opened and
// its open asks, read now; "" when none.
func (l *loop) waitsOn(ctx context.Context, a string) (string, error) {
	reviews, err := l.b.ReviewsOfSince(ctx, a, bus.DefaultHorizon)
	if err != nil {
		return "", err
	}
	asks, err := l.b.Asks(ctx)
	if err != nil {
		return "", err
	}
	var open []string
	for _, k := range asks {
		if k.From == a && k.Open() > 0 {
			open = append(open, k.ID)
		}
	}
	sort.Strings(open)
	list := waitList(a, append(reviews.Gating, reviews.Opened...), open)
	if list == "" {
		return "", nil
	}
	return ". You wait on: " + list + ". Their answers wake you.", nil
}

// proveClear settles one clear in flight: proved (same process, a new proved
// session, nothing written since the reservation) sends the resume directive;
// a turn that ran around the clear sends the rebuild directive; no proof in
// time escalates once. Each outcome is one message per session.
func (l *loop) proveClear(ctx context.Context, a string, c bus.ClearReservation, rec bus.Handoff, has bool,
	snap bus.AgentSnapshot, marks map[string]string, now int64) error {
	sess, at, report := c.Session, c.At, c.Report
	sameRecord := has && rec.Session == sess
	if marks[clearEnd(a)] == sess { // settled: forget the clear once its record is gone
		if !sameRecord {
			return l.b.FencedQuotaDel(ctx, l.token, bus.ClearMark(a))
		}
		return nil
	}
	if sameRecord {
		proved := snap.PID == rec.PID && snap.PIDStart == rec.PIDStart && snap.IdentSession != "" && snap.IdentSession != sess
		// A status after the reservation's boundary means a turn ran: told
		// apart by stream id, not by millisecond (reviewer-codex).
		wrote := false
		if proved {
			var err error
			if wrote, err = l.b.StatusAfter(ctx, a, c.StatusID, c.Added); err != nil {
				return err
			}
		}
		switch {
		case proved && !wrote:
			waits, err := l.waitsOn(ctx, a)
			if err != nil { // the clause only informs: a failed read never keeps a cleared agent from its hand-off
				l.logError(a, "clear-waits", err)
				waits = ""
			}
			text := fmt.Sprintf("context cleared: re-run your boot steps (load your role's skills, read the memory index), then read your hand-off: agentbus reports %s%s", report, waits)
			if _, err := l.b.FencedCmdOnce(ctx, l.token, clearEnd(a), sess, dispatchFrom, a, bus.CmdDirective, text, false); err != nil {
				return err
			}
			l.log(map[string]any{"agent": a, "action": "clear-proved"})
			if err := l.b.FencedDeleteHandoff(ctx, l.token, a, rec); err != nil {
				return err
			}
			return l.b.FencedQuotaDel(ctx, l.token, bus.ClearMark(a))
		case proved: // a status after the reservation: a turn ran
			return l.clearRebuild(ctx, a, sess, report)
		}
		return l.clearLadder(ctx, a, sess, report, now-at)
	}
	// The record is gone or replaced: the agent wrote after the reservation.
	return l.clearRebuild(ctx, a, sess, report)
}

func (l *loop) clearProof() time.Duration {
	if l.cfg.Clear.Proof > 0 {
		return l.cfg.Clear.Proof
	}
	return 30 * time.Second
}

func (l *loop) clearRebuild(ctx context.Context, a, sess, report string) error {
	text := fmt.Sprintf("your context was cleared after a turn your hand-off does not cover: read agentbus reports %s, check your last status and reports, then publish a fresh hand-off if work is in flight", report)
	if _, err := l.b.FencedCmdOnce(ctx, l.token, clearEnd(a), sess, dispatchFrom, a, bus.CmdDirective, text, false); err != nil {
		return err
	}
	if to := l.cfg.EscalateTo; to != a && bus.ValidName(to) {
		note := fmt.Sprintf("auto-clear: %s ran a turn its hand-off does not cover around the clear; told to rebuild from its reports.", a)
		if _, err := l.b.FencedCmdOnce(ctx, l.token, clearNote(a), sess, dispatchFrom, to, bus.CmdDirective, note, true); err != nil {
			return err
		}
	}
	l.log(map[string]any{"agent": a, "action": "clear-rebuild"})
	return l.b.FencedQuotaDel(ctx, l.token, bus.ClearMark(a))
}

// clearLadder: no proof yet, age ms after the reservation (no-silent-wait
// S1). Every rung due and not yet sent fires, each once per session, in
// order: a late pass skips none. The 30 s hint (a non-waking note and the
// desktop) no longer settles the clear, so a proof that comes later still
// sends the resume; master is woken at 2×P; the person is told at 3×P with
// the exact step, which settles the clear. With P off, the hint settles it
// as before.
func (l *loop) clearLadder(ctx context.Context, a, sess, report string, age int64) error {
	p := time.Duration(0)
	if f := l.cfg.Clear.StallAfter; f != nil {
		p = f()
	}
	if age > l.clearProof().Milliseconds() {
		mark := clearLate(a)
		if p <= 0 {
			mark = clearEnd(a)
		}
		if err := l.clearEscalate(ctx, a, sess, mark); err != nil || p <= 0 {
			return err
		}
	}
	if p <= 0 {
		return nil
	}
	if to := l.cfg.EscalateTo; age > 2*p.Milliseconds() && to != a && bus.ValidName(to) {
		text := fmt.Sprintf("%s's pane shows no new session %s after /clear: look at it (agentbus screen %s); if it is at its prompt, ask the person to type in it: agentbus reports %s",
			a, time.Duration(age)*time.Millisecond/time.Second*time.Second, a, report)
		sent, err := l.b.FencedCmdOnce(ctx, l.token, clearMaster(a), sess, dispatchFrom, to, bus.CmdDirective, text, false)
		if err != nil {
			return err
		}
		if sent {
			l.log(map[string]any{"agent": a, "action": "clear-master"})
		}
	}
	if age > 3*p.Milliseconds() {
		msg := fmt.Sprintf("%s did not resume after /clear: in %s's pane type: agentbus reports %s (look first: agentbus screen %s)", a, a, report, a)
		sent, err := l.b.FencedNotifyOnceForPerson(ctx, l.token, clearPerson(a), sess, dispatchFrom, msg)
		if err != nil {
			return err
		}
		if sent {
			l.log(map[string]any{"agent": a, "action": "clear-person"})
		}
		return l.b.FencedQuotaSet(ctx, l.token, clearEnd(a), sess) // settled: a later proof sends nothing
	}
	return nil
}

// clearEscalate: no proof in time. One notice to the escalation target, and
// one to the desktop, once per session under mark.
func (l *loop) clearEscalate(ctx context.Context, a, sess, mark string) error {
	to := l.cfg.EscalateTo
	if to == a || !bus.ValidName(to) {
		to = a // nobody else to tell: the agent gets it when it drains
	}
	note := fmt.Sprintf("auto-clear of %s not confirmed in %s; look at its pane.", a, l.clearProof())
	sent, err := l.b.FencedCmdOnce(ctx, l.token, mark, sess, dispatchFrom, to, bus.CmdDirective, note, true)
	if err != nil || !sent {
		return err
	}
	l.log(map[string]any{"agent": a, "action": "clear-escalated"})
	if n := l.cfg.Clear.Notify; n != nil {
		if err := n(ctx, "agentbus "+l.b.Project(), note); err != nil {
			l.logError(a, "desktop notify", err)
		}
	}
	return nil
}
