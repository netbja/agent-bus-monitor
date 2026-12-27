package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/plan"
)

// /cleanup (board-plan-chat-r3 §4 "PR 9's transport", §7.4). busmon counts
// the work that stands still; the person asks master for a cleanup; master
// answers with one ask, a question a row, its ids prefixed cleanup-; this
// overlay draws that ask as a table. Nothing is sent before a key, and each
// answer goes through answerCmd, as any ask's.

// A row's two options; its free answer is e's.
const (
	cleanupApply = "apply"
	cleanupKeep  = "keep"
)

const (
	cleanupBlockedFor = 48 * time.Hour
	cleanupStillFor   = 7 * 24 * time.Hour
	cleanupMin        = 10 // "Cleanup proposed" shows past it (D§PR9)
)

// nowCleanupKey is the "Cleanup proposed" item's row.
const nowCleanupKey = "cleanup:items"

// cleanupItem is a row of Now that qualifies for a cleanup.
type cleanupItem struct {
	Name  string    // its task or plan task
	Why   string    // cleanupBlocked, cleanupNoGate, cleanupMerged or cleanupStill
	Since time.Time // zero for a review: when its last gate closed is on no record
}

const (
	cleanupBlocked = "blocked"
	cleanupNoGate  = "review with no gate open"
	cleanupMerged  = "merged, still in review in the plan"
	cleanupStill   = "no movement"
)

// cleanupItems are the finished rows that qualify, each once: blocked over 48
// h, a review with no gate open, a plan task still in review whose request is
// done and merged (dev-review §A.3), a plan item with no movement for 7 days
// (its timeline's newest event). One whose time or merge is on no record does
// not qualify.
func cleanupItems(rows []nowRow, in nowInput) []cleanupItem {
	over := func(at time.Time, d time.Duration) bool { return at.Unix() > 0 && in.now.Sub(at) > d }
	var out []cleanupItem
	for _, r := range rows {
		_, name, _ := strings.Cut(r.Key, ":")
		it := cleanupItem{Name: name}
		for _, rec := range r.Records {
			at := rec.At
			if rec.Kind == "request" && r.request != nil {
				at = r.request.Updated // rec.At is when it was asked
			}
			switch {
			case rec.Word == "blocked" && (rec.Kind == "request" || rec.Kind == "board" || rec.Kind == "plan") && over(at, cleanupBlockedFor):
				it.Why, it.Since = cleanupBlocked, at
			case rec.Word == nowUnclosed && it.Why == "":
				it.Why = cleanupNoGate
			}
		}
		if i := r.planIdx; it.Why == "" && i >= 0 && in.plan.rows[i].State != plan.Done {
			row := in.plan.rows[i]
			if evs := planTimeline(in.plan, row); len(evs) > 0 {
				if at := msTime(evs[len(evs)-1].At); over(at, cleanupStillFor) {
					it.Name, it.Why, it.Since = row.Task.ID, cleanupStill, at
				}
				if at, ok := cleanupMergedAt(in.plan, row, evs); ok {
					it.Name, it.Why, it.Since = row.Task.ID, cleanupMerged, at
				}
			}
		}
		if it.Why != "" {
			out = append(out, it)
		}
	}
	return out
}

// cleanupMergedAt is when r's work merged, for a plan task left in review with
// every request linked to it done.
func cleanupMergedAt(p planState, r plan.Row, evs []plan.Event) (time.Time, bool) {
	if r.State != plan.InReview {
		return time.Time{}, false
	}
	for _, l := range plan.Links(r.Task, p.in.Facts[r.Task.ID], p.in) {
		if e, ok := p.in.Board[l.Task]; ok && e.State != "done" {
			return time.Time{}, false
		}
	}
	for _, e := range slices.Backward(evs) {
		if e.Kind == plan.EventMerged {
			return msTime(e.At), true
		}
	}
	return time.Time{}, false
}

// isCleanupAsk: a is master's cleanup ask, every question of it a row. pilot
// is the lease's driver, "" for none.
func isCleanupAsk(a bus.Ask, pilot string) bool {
	return a.From == cmp.Or(pilot, "master") && len(a.Questions) > 0 &&
		!slices.ContainsFunc(a.Questions, func(q bus.AskQuestionState) bool { return !strings.HasPrefix(q.ID, cleanupQuestion) })
}

// addCleanup is "Cleanup proposed", an item with no stage: while more than
// cleanupMin rows qualify and master's cleanup ask is not open, which is then
// the one entry (§7.4).
func (b *nowBuilder) addCleanup(items []cleanupItem) (nowRow, bool) {
	if len(items) <= cleanupMin || slices.ContainsFunc(b.in.asks, func(a bus.Ask) bool { return a.Open() > 0 && isCleanupAsk(a, b.in.pilot) }) {
		return nowRow{}, false
	}
	row := b.row(nowCleanupKey)
	row.Subject = "Cleanup proposed"
	row.Records = append(row.Records, nowRecord{Kind: "cleanup", ID: nowCleanupKey, Section: nowNeedsYou, Word: "decide",
		At: b.in.now, rank: rankMerge + 1, say: fmt.Sprintf("%d items qualify", len(items))})
	return b.finish(row), true
}

// cleanupDialog is the open overlay: master's cleanup ask as a table, or, with
// none open, what qualifies and Enter to ask master.
type cleanupDialog struct {
	ask  string          // the ask drawn, "" none yet
	sel  int             // the selected row
	top  int             // the first row drawn
	seen map[string]bool // by row (cleanupKey): drawn whole once, A's
	// shown is since when each row is drawn whole without a break: y's and n's.
	shown map[string]time.Time
	errs  map[string]string // by row: why its answer was not sent
	// enter is since when what Enter asks master is drawn whole without a
	// break: the Enter that opened this does not ask.
	enter   time.Time
	confirm *confirmDialog // A's question, while it is open
}

func cleanupKey(askID, qid string) string { return askID + "|" + qid }

// cleanupOn: the overlay is what the person sees and types in; an answer
// window it opened (e) hides it until it closes.
func (m *Model) cleanupOn() bool { return m.ui.cleanup != nil && m.ui.compose == nil }

// cleanupAsk is master's oldest cleanup ask with a row left to answer, the
// answers sent from here counted.
func (m *Model) cleanupAsk() (bus.Ask, bool) {
	for _, a := range openAsks(m.snap.asks) {
		if isCleanupAsk(a, m.snap.pilot) {
			if a = m.withLocalAnswers(a); a.Open() > 0 {
				return a, true
			}
		}
	}
	return bus.Ask{}, false
}

// openCleanup is /cleanup, and the page of both its items. It sends nothing.
func (m *Model) openCleanup() tea.Cmd {
	m.ui.cleanup = &cleanupDialog{seen: map[string]bool{}, shown: map[string]time.Time{}, errs: map[string]string{}}
	if a := m.ui.chatAway; a != nil {
		a.modal = awayAsk // e's answer window keeps the chat suspended too
	}
	m.cleanupSync()
	return nil
}

// cleanupSync follows the snapshot, on the update path: the table of the ask
// open now, its last row answered or its ask gone closes it, and the rows
// drawn whole are seen.
func (m *Model) cleanupSync() {
	d := m.ui.cleanup
	if d == nil {
		return
	}
	if c := d.confirm; c != nil {
		switch {
		case m.ui.dialog != c:
			d.confirm = nil
		case m.cleanupHidden() || !m.dialogFits(c): // a yes covers what the person could read
			m.ui.dialog, d.confirm = nil, nil
			m.cleanupSays("nothing sent: the question no longer fits, enlarge the terminal and press A again", true)
		}
	}
	a, ok := m.cleanupAsk()
	switch {
	case !ok && d.ask != "":
		m.ui.cleanup = nil
		return
	case !ok:
		if m.overCleanup() || !m.cleanupLayout().intro {
			d.enter = time.Time{}
		} else {
			d.enter = cmp.Or(d.enter, inputClock())
		}
		return
	case a.ID != d.ask:
		d.ask, d.top, d.sel = a.ID, 0, max(0, firstOpenQuestion(a, 0))
	}
	if !m.cleanupOn() || m.overCleanup() {
		clear(d.shown)
		return
	}
	d.sel = clamp(d.sel, 0, len(a.Questions)-1)
	d.top = clamp(d.top, 0, d.sel)
	l := m.cleanupLayout()
	for d.top < d.sel && !l.whole(d.sel) {
		d.top++
		l = m.cleanupLayout()
	}
	shown := map[string]time.Time{}
	for _, r := range l.rows {
		if k := cleanupKey(a.ID, a.Questions[r.i].ID); r.whole {
			d.seen[k] = true
			shown[k] = cmp.Or(d.shown[k], inputClock())
		}
	}
	d.shown = shown // a row cut or scrolled away since starts again
}

const cleanupTooSmall = "nothing sent: enlarge the terminal to read this first"

// cleanupHidden: the screen draws no window at all (baseGrid): too small, no
// size yet, or the idle view.
func (m *Model) cleanupHidden() bool {
	return m.width == 0 || m.layout.Tier == TierTooSmall || m.ui.idle
}

// overCleanup: the overlay is not what the person sees, something being drawn
// over it or in its place.
func (m *Model) overCleanup() bool {
	u := &m.ui
	return u.dialog != nil || u.about != nil || u.wt != nil || u.pausePopup != nil || u.tour != nil || u.del != nil || m.cleanupHidden()
}

// cleanupKeyPress is a key while the overlay is open.
func (m *Model) cleanupKeyPress(k Key) tea.Cmd {
	d := m.ui.cleanup
	act := lookup(ModeCleanup, m.ui.focus, m.layout.Tier, k)
	if act != ActNone {
		m.ui.flash, m.ui.flashErr = "", false
	}
	switch act {
	case ActQuit:
		return m.askQuit()
	case ActClose:
		m.ui.cleanup = nil
		return nil
	}
	if act != ActNone && m.overCleanup() { // no key acts on what is not drawn
		return m.cleanupSays(cleanupTooSmall, true)
	}
	a, table := m.cleanupAsk()
	if table && a.ID != d.ask { // another ask since the last frame: drawn first
		return nil
	}
	if !table {
		if act == ActCleanupAsk && d.ask == "" {
			if d.enter.IsZero() {
				return m.cleanupSays(cleanupTooSmall, true)
			}
			if inputClock().Sub(d.enter) < panelArm {
				d.enter = inputClock()
				return m.cleanupSays("this has just opened: press again to ask master", false)
			}
			return m.askCleanup()
		}
		return nil
	}
	switch act {
	case ActUp:
		d.sel = max(0, d.sel-1)
	case ActDown:
		d.sel = min(len(a.Questions)-1, d.sel+1)
	case ActCleanupApply:
		return m.cleanupRow(a, cleanupApply)
	case ActCleanupKeep:
		return m.cleanupRow(a, cleanupKeep)
	case ActCleanupEdit:
		if q := a.Questions[d.sel]; q.Answer == nil && !m.rd.sending[cleanupKey(a.ID, q.ID)] && !m.refuseReadOnly() {
			m.openAnswerCompose(a, q, "")
		}
	case ActCleanupAll:
		m.cleanupAll(a)
	}
	return nil
}

// cleanupRow answers the selected row, once the person could read it whole: a
// row a poll or an answer has just put there takes no key meant for the one
// before. A refused key starts the wait again: a held one answers no more.
func (m *Model) cleanupRow(a bus.Ask, choice string) tea.Cmd {
	d := m.ui.cleanup
	q := a.Questions[d.sel]
	k := cleanupKey(a.ID, q.ID)
	at, whole := d.shown[k]
	switch {
	case q.Answer != nil:
		return m.cleanupSays(Preview(q.Header)+" is answered", false)
	case !whole:
		return m.cleanupSays("this row does not fit: enlarge the terminal to read it", true)
	case inputClock().Sub(at) < panelArm:
		d.shown[k] = inputClock()
		return m.cleanupSays("this row has just come: press again", false)
	case !cleanupOffers(q, choice):
		return m.cleanupSays(`this row offers no "`+choice+`": e answers it`, true)
	}
	return m.cleanupSend(a.ID, []string{q.ID}, choice)
}

func cleanupOffers(q bus.AskQuestionState, choice string) bool {
	return slices.ContainsFunc(q.Options, func(o bus.AskOption) bool { return o.Label == choice })
}

func (m *Model) cleanupSays(text string, bad bool) tea.Cmd {
	m.ui.flash, m.ui.flashErr = text, bad
	return nil
}

// cleanupAll is A: apply to every open row seen, after a question that names
// each; a row not drawn yet stays open.
func (m *Model) cleanupAll(a bus.Ask) {
	if m.refuseReadOnly() {
		return
	}
	d := m.ui.cleanup
	var qids []string
	var body []string
	left := 0
	for _, q := range a.Questions {
		k := cleanupKey(a.ID, q.ID)
		if q.Answer != nil || m.rd.sending[k] {
			continue
		}
		if !d.seen[k] || !cleanupOffers(q, cleanupApply) {
			left++
			continue
		}
		qids = append(qids, q.ID)
		body = append(body, strings.TrimRight(Fit(Preview(q.Header)+": "+Preview(q.Question), min(76, m.width-10)), " "))
	}
	if len(qids) == 0 {
		m.cleanupSays("no row to apply", true)
		return
	}
	if left > 0 {
		body = append(body, textfmt.Count(left, "row")+" not seen, or with no apply: left open")
	}
	c := &confirmDialog{Title: "Apply " + textfmt.Count(len(qids), "row") + "?", Yes: "Apply", No: "Cancel", Body: body}
	c.OnYes = func(m *Model) tea.Cmd { return m.cleanupSend(a.ID, qids, cleanupApply) }
	if !m.dialogFits(c) {
		m.cleanupSays("the terminal is too small to name every row: enlarge it, or answer row by row", true)
		return
	}
	m.openConfirm(c)
	d.confirm = c
	c.focusYes = true // A already said it: Enter confirms (the PR 9 acceptance test's key)
}

// cleanupSend answers choice to the rows qids of ask id that are still open,
// each through answerCmd; the selection goes to the next open row.
func (m *Model) cleanupSend(id string, qids []string, choice string) tea.Cmd {
	if m.refuseReadOnly() {
		return nil
	}
	if m.cleanupHidden() { // a pause's yes, on a screen that draws nothing now
		return m.cleanupSays(cleanupTooSmall, true)
	}
	if m.pauseGate("cleanup|"+id+"|"+choice+"|"+strings.Join(qids, ","), pauseRetry{kind: retryCleanup, ask: id, qids: qids, choice: choice}) {
		return nil
	}
	a, ok := m.cleanupAsk()
	if !ok || a.ID != id {
		return m.cleanupSays("nothing sent: this cleanup ask changed or closed", true)
	}
	if m.cfg.w == nil {
		return m.cleanupSays("nothing sent: no bus", true)
	}
	var cmds []tea.Cmd
	for _, q := range a.Questions {
		k := cleanupKey(id, q.ID)
		if !slices.Contains(qids, q.ID) || q.Answer != nil || m.rd.sending[k] {
			continue
		}
		m.rd.sending[k] = true
		if d := m.ui.cleanup; d != nil {
			delete(d.errs, k)
		}
		cmds = append(cmds, m.answerCmd(a, q, choice, ""))
	}
	if d := m.ui.cleanup; d != nil {
		open := func(i int) bool {
			q := a.Questions[i]
			return q.Answer == nil && !m.rd.sending[cleanupKey(id, q.ID)]
		}
		for n := range a.Questions {
			if i := (d.sel + n) % len(a.Questions); open(i) {
				if k := cleanupKey(id, a.Questions[i].ID); i != d.sel && !d.shown[k].IsZero() {
					d.shown[k] = inputClock() // read it before the next key
				}
				d.sel = i
				break
			}
		}
	}
	return tea.Batch(cmds...)
}

// cleanupDirective starts the directive /cleanup sends master: what the
// overlay finds the last one by.
const cleanupDirective = "Cleanup pass (/cleanup): "

// askCleanup sends master the directive: the one thing Enter does, with no
// cleanup ask open.
func (m *Model) askCleanup() tea.Cmd {
	if m.refuseReadOnly() {
		return nil
	}
	if _, open := m.cleanupAsk(); open { // it came while the pause's question was open: its table is up
		return m.cleanupSays("nothing sent: master's cleanup ask is here", false)
	}
	if m.cleanupHidden() { // as cleanupSend
		return m.cleanupSays(cleanupTooSmall, true)
	}
	body := cleanupDirective + cleanupCount(m.nowM.Cleanup) + `. List them with the plan's hygiene, and ask me with one ask, a question a row, as "The cleanup pass" of the agent-bus-master skill says. Change nothing before I answer.`
	to := m.masterName()
	w, ctx, self := m.cfg.w, m.cfg.ctx, m.cfg.self
	switch {
	case m.ui.cleanupAsking:
		return m.cleanupSays("nothing sent: the last cleanup directive is still in progress", true)
	case w == nil:
		return m.cleanupSays("nothing sent: no bus", true)
	case m.snap.agents[to] == nil:
		return m.cleanupSays("unknown recipient: "+Preview(to), true)
	}
	key := draftKey(to, body)
	if m.pauseGate(key, pauseRetry{kind: retryCleanup}) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.ui.cleanup, m.ui.cleanupAsking = nil, true
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		_, err := w.HumanCmd(c, self, to, body) // busmon's words: never typed=yes, which answers master's open reports
		return cleanupAskedMsg{to: to, key: key, err: err}
	}
}

// cleanupAskedMsg is the directive's outcome. It has its own, apart from the
// one send path: that one spends the draft and closes the window it came from.
type cleanupAskedMsg struct {
	to, key string // its recipient, and its key for the pause
	err     error
}

func (m *Model) gotCleanupAsked(msg cleanupAskedMsg) {
	m.ui.cleanupAsking = false
	note := ""
	if m.snap.pauseFailed {
		note = " " + GlyphNone + " pause ?"
	}
	p := sendPlan{tgt: msg.to, directed: true, targets: []string{msg.to}}
	var res sendResult
	res, m.ui.flash, m.ui.flashErr = p.outcome([]error{msg.err}, note)
	if res != sendFailed && m.ui.pauseAck == msg.key {
		m.ui.pauseAck = "" // the acknowledgement was for this one send
	}
}

// cleanupAsked is when the person last asked, zero when the retained commands
// hold none.
func (m *Model) cleanupAsked() time.Time {
	var at time.Time
	for _, e := range m.snap.cmdHistory {
		if e.Type == bus.CmdDirective && e.From == m.cfg.self && strings.HasPrefix(e.Message, cleanupDirective) {
			if t := bus.IDTime(e.ID); t.After(at) {
				at = t
			}
		}
	}
	return at
}

// cleanupCount is items in words: "12 items qualify: 7 blocked over 48 h, …".
func cleanupCount(items []cleanupItem) string {
	n := map[string]int{}
	for _, it := range items {
		n[it.Why]++
	}
	s := textfmt.Count(len(items), "item") + " qualify"
	if len(items) == 1 {
		s = "1 item qualifies"
	}
	var parts []string
	for _, w := range []struct{ why, words string }{{cleanupBlocked, "blocked over 48 h"}, {cleanupNoGate, "in review with no gate open"}, {cleanupMerged, "merged but still in review in the plan"}, {cleanupStill, "in the plan with no movement for 7 days"}} {
		if n[w.why] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[w.why], w.words))
		}
	}
	if len(parts) > 0 {
		s += ": " + strings.Join(parts, ", ")
	}
	return s
}

// cleanupLay is the overlay's place and lines; rows are the table's rows drawn.
type cleanupLay struct {
	box   Rect
	title string
	lines []Line
	rows  []cleanupDrawn
	intro bool // no table, and all of what Enter does is drawn
}

// cleanupDrawn is a table row on the screen: question i, its first line and
// how many, and whether all of it is drawn.
type cleanupDrawn struct {
	i, y, h int
	whole   bool
}

func (l cleanupLay) whole(i int) bool {
	return slices.ContainsFunc(l.rows, func(r cleanupDrawn) bool { return r.i == i && r.whole })
}

// cleanupLayout places the overlay: what the drawing, a click and the rows
// seen all read.
func (m *Model) cleanupLayout() cleanupLay {
	d := m.ui.cleanup
	w := min(100, m.width-2)
	inner, room := w-4, m.height-2
	var l cleanupLay
	a, table := m.cleanupAsk()
	if inner < 16 || room < 1 {
		return l
	}
	if !table {
		l.title = "Cleanup"
		l.lines, l.intro = m.cleanupIntro(inner, room)
	} else {
		l.title = fmt.Sprintf("Cleanup %s %d left", GlyphNone, a.Open())
		blocks := make([][]Line, len(a.Questions))
		total := 0
		for i, q := range a.Questions {
			blocks[i] = m.cleanupRowLines(a.ID, q, i == d.sel, inner)
			total += len(blocks[i])
		}
		more := total > room // a last line says what is not drawn
		if more {
			room--
		}
		for i := clamp(d.top, 0, len(blocks)-1); i < len(blocks); i++ {
			b, free := blocks[i], room-len(l.lines)
			whole := len(b) <= free
			if !whole && len(l.rows) > 0 || free <= 0 { // only whole rows, but the first one drawn
				break
			}
			if !whole {
				b = b[:free]
			}
			l.rows = append(l.rows, cleanupDrawn{i: i, y: len(l.lines), h: len(b), whole: whole})
			l.lines = append(l.lines, b...)
		}
		if more {
			for len(l.lines) < room {
				l.lines = append(l.lines, nil)
			}
			text := ""
			if n := len(blocks) - len(l.rows) - d.top; n > 0 {
				text = fmt.Sprintf("%s %d more", GlyphDownArrow, n)
			} else if d.top > 0 {
				text = fmt.Sprintf("%s %d more", GlyphUp, d.top)
			}
			if len(l.rows) > 0 && !l.rows[0].whole {
				text = "this row does not fit: enlarge the terminal"
			}
			l.lines = append(l.lines, Line{S(RoleMuted, text)})
		}
	}
	h := len(l.lines) + 2
	l.box = Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
	return l
}

// cleanupRowLines are a row's lines at w: its header, master's words under it
// wrapped, and what became of its answer.
func (m *Model) cleanupRowLines(id string, q bus.AskQuestionState, sel bool, w int) []Line {
	k := cleanupKey(id, q.ID)
	mark, role := "  ", RoleText
	if sel {
		mark = GlyphPrompt + " "
	}
	head := Line{{Text: mark, Role: RoleAccent, Bold: true}, {Text: Preview(q.Header), Role: RoleAccent, Bold: sel}}
	switch why := m.ui.cleanup.errs[k]; {
	case q.Answer != nil:
		role = RoleMuted
		head = append(head, S(RoleOK, "  "+GlyphDone+" "+Preview(nowFirstLine(q.Answer.Value()))))
	case m.rd.sending[k]:
		head = append(head, S(RoleMuted, "  sending"+GlyphEllipsis))
	case why != "":
		head = append(head, S(RoleError, "  not sent: "+Preview(why)))
	}
	out := []Line{FitLine(head, w)}
	out = append(out, wrapSpans([]mdSpan{{text: DetailText(q.Question), role: role}}, w, "    ", "    ")...)
	if strings.TrimSpace(q.Context) != "" {
		out = append(out, wrapIndented(q.Context, w, "    ")...)
	}
	return out
}

// cleanupIntro is the overlay with no cleanup ask open: what qualifies, and
// what Enter does; false when a line of it other than the list is cut.
func (m *Model) cleanupIntro(w, room int) ([]Line, bool) {
	items := m.nowM.Cleanup
	head := wrapPlain(cleanupCount(items)+".", w, RoleText, true)
	if !m.snap.planState.loaded {
		head = append(head, wrapPlain("The plan is not read: its items are not counted.", w, RoleAttention, false)...)
	}
	foot := wrapPlain("Enter asks master for a verdict on each, in a table you answer row by row. Nothing changes before your answer.", w, RoleMuted, false)
	if at := m.cleanupAsked(); !at.IsZero() {
		foot = append(foot, wrapPlain("You asked master "+humanAge(m.now.Sub(at))+" ago: Enter asks again.", w, RoleAttention, false)...)
	}
	var list []Line
	for _, it := range items {
		text := it.Name + " " + GlyphNone + " " + it.Why
		if !it.Since.IsZero() {
			text += " " + humanAge(m.now.Sub(it.Since))
		}
		list = append(list, FitLine(Line{S(RoleText, "  "+Preview(text))}, w))
	}
	if free := max(0, room-len(head)-len(foot)-2); len(list) > free {
		n := max(0, free-1)
		list = append(list[:n:n], Line{S(RoleMuted, fmt.Sprintf("  +%d more", len(items)-n))})
	}
	out := append(head, nil)
	if len(list) > 0 {
		out = append(append(out, list...), nil)
	}
	out = append(out, foot...)
	return out[:min(len(out), room)], len(out) <= room
}

// cleanupClick selects the row clicked; it never answers.
func (m *Model) cleanupClick(x, y int) {
	if m.overCleanup() {
		return
	}
	l := m.cleanupLayout()
	for _, r := range l.rows {
		if (Rect{l.box.X + 1, l.box.Y + 1 + r.y, l.box.W - 2, r.h}).contains(x, y) {
			m.ui.cleanup.sel = r.i
		}
	}
}

// cleanupHas: the overlay's keys that do something now (the footer's).
func (m *Model) cleanupHas(act Action) bool {
	_, table := m.cleanupAsk()
	return table == (act != ActCleanupAsk)
}

// cleanupHint is the frame's keys, from the footer's table: a full screen
// overlay covers the footer. The arrows go without saying.
func (m *Model) cleanupHint() string {
	var keys []string
	for _, b := range cleanupBindings {
		if b.Hint != "" && b.Act != ActUp && (!b.OnPage || m.cleanupHas(b.Act)) {
			keys = append(keys, b.Keys+" "+b.Hint)
		}
	}
	return strings.Join(keys, " "+GlyphNone+" ")
}

func (m Model) drawCleanup(g *grid) {
	l := m.cleanupLayout()
	if l.box.W < 20 {
		return
	}
	drawModalBox(g, l.box, Frame{Title: Line{{Text: l.title, Role: RoleText}}, Focused: true, Hue: RoleAttention,
		Label: Line{{Text: m.cleanupHint(), Role: RoleMuted}}})
	for i, line := range l.lines {
		drawLine(g, l.box.X+2, l.box.Y+1+i, l.box.W-4, line, false)
	}
	keepSurface(g, l.box)
}
