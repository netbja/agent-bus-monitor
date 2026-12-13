package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The signal inventory (busmon Charm spec, "Signals"): every one driven by
// the snapshot and the tick, none by a draw. The bell rings once per new
// waiting declaration, new ask id and new observed-prompt episode, unless
// bell = false; the waiting fade is a fadeMsg scheduled only while an agent
// waits, with fade on and a palette that has the shades; the recap opens by
// itself after AutoAfter away; the reminder after PopupAfter, never over the
// compose window or another dialog.

// signalState is what the signals remember, behind a pointer like the lists.
type signalState struct {
	rung          map[string]string // agent -> the waiting declaration rung for
	rungAsks      map[string]bool   // ask ids rung for
	bells         int               // bells rung (what the tests count)
	sounds        int               // sounds played (sound.go)
	started       time.Time         // the first poll: the U page's skeleton shows for skeletonFor after it
	tourHold      bool              // a bell rang on this update: the tour waits for the next
	tourShown     bool              // the tour opened by itself this session
	fading        bool              // a fadeMsg is scheduled
	recap         recapModel        // the last recap built
	recapLoading  bool
	recapPending  bool // built, opens once the person is not busy
	recapAutoDone bool // the first poll's automatic check is done
	sinceLoading  bool // the since-left read is in flight
	cache         *busmonCache
	readDirty     bool      // a read mark waits for the cache's save
	seenPending   []string  // report notices the person opened, for {p}:seen
	mergeDueAt    time.Time // busmon's last due mark of the merge queue (merge_said.go)
}

func newSignals(c *busmonCache) *signalState {
	return &signalState{rung: map[string]string{}, rungAsks: map[string]bool{}, cache: c}
}

// sinceMsg is the since-left read (busmon-kanban §6).
type sinceMsg struct{ s sinceLeft }

// recapMsg is a recap built by recapCmd.
type recapMsg struct{ model recapModel }

// ring decides the signals after a poll, as busmon always has: one per new
// ask id (its waiting declaration covered), per new waiting declaration
// without an ask, per observed-prompt episode (its since). It returns the
// events they are (busmon-sounds): prompt for a blocked pane, decision for
// the rest.
func (m *Model) ring() []string {
	s := m.sig
	var events []string
	ring := func(e string) {
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	seen := map[string]bool{}
	for _, n := range asksFor(m.snap.agents) {
		seen[n] = true
		a := m.snap.agents[n]
		key, event := "status:"+a.stateAt.String(), "decision"
		if promptBlocked(a) { // one ring per blocked episode of its tab
			key, event = "prompt:"+a.obsSince.String(), "prompt"
		}
		switch {
		case a.askID != "":
			if !s.rungAsks[a.askID] {
				s.rungAsks[a.askID] = true
				ring("decision")
			}
			s.rung[n] = key
		case s.rung[n] != key:
			s.rung[n] = key
			ring(event)
		}
	}
	for n := range s.rung {
		if !seen[n] {
			delete(s.rung, n)
		}
	}
	return events
}

// bell is the terminal bell, written raw (a terminal marks the tab even when it
// is hidden).
func (m *Model) bell() tea.Cmd {
	m.sig.bells++
	return tea.Raw("\a")
}

// animated: the waiting word fades, the U page shimmers, a gauge slides or
// About's packet travels now.
func (m *Model) animated() bool {
	if !m.cfg.settings.Fade || !th.Animated() {
		return false
	}
	if len(asksFor(m.snap.agents)) > 0 || m.tokensSkeleton() || m.barView().moving() || m.notice.cur != nil || m.aboutPlaying() {
		return true
	}
	for _, a := range m.snap.agents {
		if pulsing(a, m.now) {
			return true
		}
	}
	return false
}

// scheduleFade schedules the next fade frame while one is due and none is.
func (m *Model) scheduleFade() tea.Cmd {
	if m.ui.idle { // no fade frame under the idle view (§6), but the breath's own, when set under 1 s
		if m.sig.fading || !m.idleFrames() {
			return nil
		}
		m.sig.fading = true
		return tea.Tick(idleBreathFrame, func(t time.Time) tea.Msg { return fadeMsg(t) })
	}
	if !m.animated() || m.sig.fading {
		return nil
	}
	m.sig.fading = true
	return tea.Tick(fadeFrame, func(t time.Time) tea.Msg { return fadeMsg(t) })
}

// afterPoll are the signals of a new snapshot.
func (m *Model) afterPoll() tea.Cmd {
	var cmds []tea.Cmd
	if events := m.ring(); len(events) > 0 {
		if cmd, signalled := m.signal(events); signalled {
			m.sig.tourHold = true // the tour never opens over a bell or a sound
			cmds = append(cmds, cmd)
		}
	}
	cmds = append(cmds, m.scheduleFade(), m.autoRecap())
	return tea.Batch(cmds...)
}

// afterUpdate opens what waited for the person to be free: the recap, then
// the reminder.
func (m *Model) afterUpdate() tea.Cmd {
	if m.width == 0 {
		return nil
	}
	m.maybeTour()
	m.maybeOpenRecap()
	var frames tea.Cmd
	if m.notice.advance(m.now, m.noticeHeld()) { // its frames, from the moment it shows
		frames = m.scheduleFade()
	}
	var save tea.Cmd
	if m.sig.readDirty {
		m.sig.readDirty = false
		save = m.saveCache("local busmon cache not saved")
	}
	m.pruneReminder()
	reminder := m.maybeReminder()
	return tea.Batch(save, m.writeSeen(), reminder, m.mergeDue(), frames)
}

// seenWriter is the writer's read receipt (report-one-row §5 B), optional so
// a writer without it keeps working.
type seenWriter interface {
	MarkSeen(ctx context.Context, person string, ids ...string) error
}

// writeSeen sends the pending read receipts in a command; a failure is a
// header note, never retried: the local mark stays the person's state.
func (m *Model) writeSeen() tea.Cmd {
	ids := m.sig.seenPending
	m.sig.seenPending = nil
	w, ok := innerWriter(m.cfg.w).(seenWriter)
	if len(ids) == 0 || !ok || m.cfg.self == "" || m.readOnly() { // read-only: no receipt, quietly (readonly.go)
		return nil
	}
	ctx, self := m.cfg.ctx, m.cfg.self
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		cc, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		return cacheSavedMsg{err: w.MarkSeen(cc, self, ids...), note: "read receipt not written"}
	}
}

// autoRecap, once, at the first poll: it records this visit and builds the
// recap when the last one is AutoAfter old or more.
func (m *Model) autoRecap() tea.Cmd {
	s := m.sig
	if s.recapAutoDone {
		return nil
	}
	s.recapAutoDone = true
	prior, after := m.cfg.priorVisit, m.cfg.settings.AutoAfter
	m.cache_().LastVisit = m.now.UnixMilli()
	save := m.saveCache("last visit not saved")
	if prior.IsZero() || after <= 0 || m.now.Sub(prior) < after {
		return save
	}
	return tea.Batch(save, m.showSinceLeft()) // Activity on since-left, no window (busmon-kanban §6)
}

// toggleSinceLeft is R: Activity on the since-left filter, or back to the
// normal filter when it is on (busmon-kanban §5, §6).
func (m *Model) toggleSinceLeft() tea.Cmd {
	if m.ui.since != nil {
		m.ui.since = nil
		m.lists.activity.Resume() // the feed, live again
		m.refresh()
		return nil
	}
	return m.showSinceLeft()
}

// showSinceLeft focuses Activity and reads what happened since the last
// visit, in a command (it reads the bus); until it lands the header says so.
func (m *Model) showSinceLeft() tea.Cmd {
	m.focusPanel(PanelActivity)
	m.ui.since = &sinceLeft{Since: m.cfg.priorVisit, Now: m.now, Empty: "reading since you left" + GlyphEllipsis}
	m.refresh()
	r, ok := innerWriter(m.cfg.w).(sinceReader)
	if !ok || m.cfg.st == nil {
		m.ui.since.Empty = "the bus history reader is unavailable"
		return nil
	}
	if m.sig.sinceLoading {
		return nil
	}
	m.sig.sinceLoading = true
	ctx, st, since, now, human := m.cfg.ctx, m.cfg.st, m.cfg.priorVisit, m.now, m.cfg.self
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		return sinceMsg{s: readSinceLeft(c, r, st, since, now, human)}
	}
}

// gotSince shows the read, unless R took the filter off meanwhile.
func (m *Model) gotSince(msg sinceMsg) {
	m.sig.sinceLoading = false
	if m.ui.since != nil {
		s := msg.s
		m.ui.since = &s
		m.lists.activity.ClearSelection() // the next fill selects its newest line
	}
}

// requestRecap builds the recap in a command (it reads the bus).
func (m *Model) requestRecap(auto bool) tea.Cmd {
	s := m.sig
	if s.recapLoading {
		return nil
	}
	r, ok := innerWriter(m.cfg.w).(recapReader)
	if !ok || m.cfg.st == nil {
		s.recap = buildRecap(recapInput{Now: m.now, Since: m.cfg.priorVisit, Human: m.cfg.self,
			Errors: map[string]error{"Bus": fmt.Errorf("recap reader unavailable")}})
		s.recapPending = true
		return nil
	}
	s.recapLoading = true
	if auto {
		m.ui.flash, m.ui.flashErr = "building project recap"+GlyphEllipsis, false
	}
	ctx, st, since, human, unread := m.cfg.ctx, m.cfg.st, m.cfg.priorVisit, m.cfg.self, m.unreadEvents()
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		return recapMsg{model: readRecap(c, r, st, since, human, unread)}
	}
}

// unreadEvents are the Activity entries still unread for the person.
func (m *Model) unreadEvents() []bus.Event {
	var out []bus.Event
	for _, fl := range m.feed.feed {
		if fl.sep || fl.mark != markUnread {
			continue
		}
		if len(fl.personNotices) == 0 {
			out = append(out, fl.ev)
			continue
		}
		for _, n := range append([]bus.Event{fl.ev}, fl.notices...) { // a report row: its notices to the person
			if slices.Contains(fl.personNotices, n.ID) && !m.feed.unread.read[n.ID] {
				out = append(out, n)
			}
		}
	}
	return out
}

func (m *Model) gotRecap(msg recapMsg) {
	s := m.sig
	s.recap, s.recapLoading, s.recapPending = msg.model, false, true
	if m.ui.flash == "building project recap"+GlyphEllipsis {
		m.ui.flash = ""
	}
}

// maybeOpenRecap opens a built recap as a reader page once the person is free.
func (m *Model) maybeOpenRecap() {
	s := m.sig
	if !s.recapPending || m.busyForModal() {
		return
	}
	s.recapPending = false
	m.push(page{kind: ovRecap, title: "Where was I?", recapAll: s.recap, sel: -1}) // buildPage filters it for the tier

}

// recapTarget is who the summary request goes to.
func (m *Model) recapTarget() string { return m.sig.recap.Target }

// recapKey: arrows (and Tab, n p) move along the selectable rows, pgup and
// pgdn by the page's visible rows, home and g to the first, end and G to the
// last (busmon-three-tabs §7.2); Enter opens one over the recap (Esc returns
// to it), o shows or folds the For you items older than a day, Y copies the
// selected item's report, Esc closes. It reports whether the key was the
// recap's: any other (q, F5, F6, F7, /) keeps its meaning on every page.
func (m *Model) recapKey(act Action, k Key) (tea.Cmd, bool) {
	p := m.rd.top()
	switch {
	case k.Code == keyEscape:
		m.pop()
	case k.Code == keyUp || k.Code == keyBacktab || k.Code == keyLeft || k.Code == keyRune && (k.Rune == 'k' || k.Rune == 'p'):
		m.moveRecap(p, -1)
	case k.Code == keyDown || k.Code == keyTab || k.Code == keyRight || k.Code == keyRune && (k.Rune == 'j' || k.Rune == 'n'):
		m.moveRecap(p, 1)
	case act == ActPageUp:
		m.recapTo(p, p.sel-m.readerRows(), -1)
	case act == ActPageDown:
		m.recapTo(p, p.sel+m.readerRows(), 1)
	case act == ActFirst:
		m.recapTo(p, 0, 1)
	case act == ActLast:
		m.recapTo(p, len(p.recap.Rows)-1, -1)
	case k.Code == keyEnter:
		return m.activateRecapRow(p), true
	case k.Code == keyRune && k.Rune == 'o':
		p.recapOlder, p.dirty = !p.recapOlder, true
		m.refresh()
	case k.Code == keyRune && k.Rune == 'Y':
		if r, ok := recapSelected(p); ok && r.ReportID != "" && r.Report.ID == "" { // never the envelope (reviewer-codex)
			m.ui.flash, m.ui.flashErr = "report "+r.ReportID+" "+reportGone(r)+": nothing to copy", true
			m.refresh()
			return nil, true
		}
		return m.copy(p.threadPlain, "report"), true
	default:
		return nil, false
	}
	return nil, true
}

// recapTo selects the selectable row nearest i, clamped to the rows: the
// first at or after it going down (dir 1), at or before it going up (-1),
// else the nearest the other way; the page follows the selection.
func (m *Model) recapTo(p *page, i, dir int) {
	rows := p.recap.Rows
	if len(rows) == 0 {
		return
	}
	i = clamp(i, 0, len(rows)-1)
	for _, d := range []int{dir, -dir} {
		for j := i; j >= 0 && j < len(rows); j += d {
			if rows[j].Selectable {
				m.selectRecap(p, j)
				return
			}
		}
	}
}

// selectRecap selects row i and scrolls the page to keep it in view.
func (m *Model) selectRecap(p *page, i int) {
	p.sel, p.dirty = i, true
	m.refresh()
	if line := p.recapLine; line < p.top || line >= p.top+m.readerRows() {
		p.top = max(0, line-3)
		m.clampPage(p)
	}
}

func (m *Model) moveRecap(p *page, step int) {
	rows := p.recap.Rows
	i := p.sel
	for n := 0; n < len(rows); n++ {
		i = (i + step + len(rows)) % len(rows)
		if rows[i].Selectable {
			m.selectRecap(p, i)
			return
		}
	}
}

// reportGone says why a report notice's report is not at hand: the read
// failed, or the stream no longer keeps it (reviewer-codex).
func reportGone(r recapRow) string {
	if r.ReportUnread {
		return "could not be read"
	}
	return "no longer retained"
}

// verdictRole is the role a verdict's decision is shown in: an inconclusive
// one muted, since it is not the person's to act on (master fixes its cause,
// verdict-inconclusive §5); else role.
func verdictRole(decision string, role Role) Role {
	if decision == bus.Inconclusive {
		return RoleMuted
	}
	return role
}

// readRecapRow reads every entry r stands for and clears its dot on the page
// (the recap was built before; its rows carry the dot they had then).
func (m *Model) readRecapRow(p *page, r recapRow) {
	if !r.Unread {
		return
	}
	for _, id := range r.IDs {
		m.markRead(id)
	}
	for _, rows := range [][]recapRow{p.recapAll.Rows, p.recap.Rows} {
		for i := range rows {
			if rows[i].Key == r.Key {
				rows[i].Unread = false
			}
		}
	}
	p.dirty = true
}

// recapSelected is the recap row under the cursor.
func recapSelected(p *page) (recapRow, bool) {
	if p == nil || p.sel < 0 || p.sel >= len(p.recap.Rows) {
		return recapRow{}, false
	}
	return p.recap.Rows[p.sel], true
}

// activateRecapRow opens what a recap row names, over the recap.
func (m *Model) activateRecapRow(p *page) tea.Cmd {
	if p.sel < 0 || p.sel >= len(p.recap.Rows) || !p.recap.Rows[p.sel].Selectable {
		return nil
	}
	r := p.recap.Rows[p.sel]
	if r.Kind == "summary" {
		if p.recap.SummaryDisabled == "" {
			m.askSummary(m.recapTarget())
		}
		return nil
	}
	if r.Kind == "thread" {
		m.readRecapRow(p, r) // the notices themselves, every merged one: never only the report shown (foureyes)
	}
	return m.openRecapRow(r)
}

// openRecapRow opens what a recap row, or a since-left line, names.
func (m *Model) openRecapRow(r recapRow) tea.Cmd {
	switch r.Kind {
	case "ask":
		return m.pushAskOf(r.Agent)
	case "agent":
		return m.pushAgent(r.Agent)
	case "board":
		if _, ok := m.snap.board[r.Task]; ok {
			return m.push(page{kind: ovTask, key: r.Task})
		}
	case "thread":
		if r.Report.ID != "" { // a report notice opens its report's full text
			return m.pushMessage(r.Report, bus.IDTime(r.Report.ID))
		}
		if r.ReportID != "" { // its report is trimmed or unread: say so, keep the preview, never the envelope
			var b body
			why := "This report is no longer retained (the report stream keeps about the last 1000)."
			if r.ReportUnread {
				why = "This report could not be read (the report stream was unavailable); try again later."
			}
			b.seg(RoleMuted, why).text("\n\n").text(Preview(r.Text))
			return m.push(page{kind: ovMessage, title: "Report " + r.ReportID, body: b.Lines(), fixed: true})
		}
		return m.pushMessage(r.Event, bus.IDTime(r.Event.ID))
	case "verdict":
		if v := r.Verdict; v != nil {
			var b body
			b.seg(verdictRole(v.Decision, RoleAttention), strings.ToUpper(v.Decision)).text("\n").seg(RoleMuted, v.Reviewer+" reviewed "+v.Author).text("\n\n").text(Preview(v.Message))
			return m.push(page{kind: ovMessage, title: "Verdict " + GlyphNone + " " + v.Subject, body: b.Lines(), fixed: true})
		}
	case "swap":
		if r.Swap != nil {
			return m.push(page{kind: ovMessage, title: "Swap " + GlyphNone + " " + r.Swap.Role, body: []Line{{S(RoleText, Preview(swapDescription(*r.Swap)))}}, fixed: true})
		}
	case "services":
		return m.servicesCmd(0)
	case "pause":
		return m.push(page{kind: ovMessage, title: "Project pause", body: []Line{{S(RoleText, Preview(r.Detail))}}, fixed: true})
	}
	return nil
}
