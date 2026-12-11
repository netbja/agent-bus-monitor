package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The shell's small dialogs (busmon Charm spec, "Reading": they stay dialogs
// over the screen): the pause popup before a waking send, the reminder, the
// recap summary's confirmation. The removal (d then y) keeps its form: a
// question in the flash, the next key answers it.

// retryKind is the send a pause dialog replays once the person chooses.
type retryKind int

const (
	retryLine    retryKind = iota // the input line's Enter
	retryCompose                  // the compose window's Ctrl+S (a message or a free answer)
	retryAnswer                   // an ask's option, by key or click
)

type pauseRetry struct {
	kind retryKind
	opt  int // retryAnswer: the option
}

// pauseDialog is the open pause popup: Resume now, Send anyway, Cancel.
type pauseDialog struct {
	rec   bus.PauseRecord
	key   string
	retry pauseRetry
	sel   int // 0 Resume now, 1 Send anyway, 2 Cancel (the default)
}

// resumeMsg is the result of "Resume now".
type resumeMsg struct {
	err   error
	key   string
	retry pauseRetry
}

// pauseGate opens the popup when a waking send meets a running pause, and
// reports whether it did (the caller stops; the popup replays the send). A
// failed pause read, a pause already over, or a send the person already
// chose to make (key) passes.
func (m *Model) pauseGate(key string, retry pauseRetry) bool {
	if m.ui.pauseAck == key {
		return false
	}
	p := m.snap.pause
	if m.snap.pauseFailed || p == nil || !m.now.Before(p.UntilTime()) {
		return false
	}
	m.ui.pausePopup = &pauseDialog{rec: *p, key: key, retry: retry, sel: 2}
	return true
}

// pauseRect is the popup's place on this screen.
func (m *Model) pauseDialogRect() Rect { return pauseRect(m.width, m.height, m.layout.Header.H) }

// pressPause performs a button.
func (m *Model) pressPause(i int) tea.Cmd {
	d := m.ui.pausePopup
	m.ui.pausePopup = nil
	switch i {
	case 0:
		if d.rec.Suspended() { // the same as Z then y; the draft waits for the project to be back
			m.ui.flash, m.ui.flashErr = "resuming the project; send again once it is back", false
			return m.startSleep(true) // says so instead when a run already goes
		}
		w, ctx, self := m.cfg.w, m.cfg.ctx, m.cfg.self
		if w == nil {
			return nil
		}
		if ctx == nil {
			ctx = context.Background()
		}
		return func() tea.Msg {
			c, cancel := context.WithTimeout(ctx, pollBudget)
			defer cancel()
			_, err := w.Resume(c, self, "Resumed from busmon by "+self+".")
			return resumeMsg{err: err, key: d.key, retry: d.retry}
		}
	case 1:
		m.ui.pauseAck = d.key
		return m.replay(d.retry)
	}
	m.ui.flash, m.ui.flashErr = "not sent: the project is paused", false
	return nil
}

// gotResume: the pause is over, the send goes; a failed resume sends nothing.
func (m *Model) gotResume(msg resumeMsg) tea.Cmd {
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = "resume failed, nothing sent: "+Preview(msg.err.Error()), true
		return nil
	}
	m.snap.pause = nil
	m.ui.pauseAck = msg.key
	return m.replay(msg.retry)
}

// replay sends again what the pause stopped, through its own path.
func (m *Model) replay(r pauseRetry) tea.Cmd {
	switch r.kind {
	case retryLine:
		if m.ui.line == lineMessage {
			return m.sendLine()
		}
	case retryCompose:
		if m.ui.compose != nil {
			return m.composeSend()
		}
	case retryAnswer:
		return m.answer(r.opt)
	}
	return nil
}

// pauseKey is a key while the popup is open; Ctrl-C still quits (above).
func (m *Model) pauseKey(k Key) tea.Cmd {
	d := m.ui.pausePopup
	switch {
	case k.Code == keyEscape:
		return m.pressPause(2)
	case k.Code == keyEnter:
		return m.pressPause(d.sel)
	case k.Code == keyLeft || k.Code == keyBacktab:
		d.sel = (d.sel + 2) % 3
	case k.Code == keyRight || k.Code == keyTab:
		d.sel = (d.sel + 1) % 3
	case k.Code == keyRune:
		switch k.Rune {
		case 'r', 'R':
			return m.pressPause(0)
		case 's', 'S':
			return m.pressPause(1)
		case 'c', 'C':
			return m.pressPause(2)
		}
	}
	return nil
}

// pauseClick presses a clicked button; every click is the popup's while it
// is open (it is modal).
func (m *Model) pauseClick(x, y int) tea.Cmd {
	btns := drawPausePopup(newGrid(m.width, m.height), m.pauseDialogRect(), m.ui.pausePopup.rec, m.ui.pausePopup.sel, m.now)
	for i, b := range btns {
		if b.W > 0 && y == b.Y && x >= b.X && x < b.X+b.W {
			return m.pressPause(i)
		}
	}
	return nil
}

// askRemove is d on the selected row: it names what would go and waits for
// y. Agents: forgotten (agentbus agents forget); untracked threads: closed
// by a reply from the person; a tracked request is only explained.
func (m *Model) askRemove() {
	key := m.lists.of(m.ui.focus).Selected()
	switch {
	case m.ui.focus == PanelAgents && key != "":
		a := m.snap.agents[key]
		if a == nil {
			return
		}
		if why := liveReason(a, m.now); why != "" {
			m.ui.flash, m.ui.flashErr = key+" "+why+": not removed", true
			return
		}
		m.askRemoval(&pendingRemoval{key: "agent:" + key, label: key}, "Forget agent "+key+"?", "its state, usage and queue go", "Forget")
	case m.ui.focus == PanelNow && reqRowKey(key): // Now's x on a thr: row (busmon-three-tabs §4.5)
		ths := m.reqThreadsOf(key)
		var closable []reqThread
		for _, t := range ths {
			if t.Kind != kindChallenge && t.Request == nil {
				closable = append(closable, t)
			}
		}
		if len(closable) == 0 {
			if len(ths) > 0 {
				m.ui.flash, m.ui.flashErr = "a review ends with a verdict or agentbus gate close", true
			}
			return
		}
		t := closable[0]
		title := fmt.Sprintf("Close the %s to %s?", t.Kind, t.Target)
		if len(closable) > 1 {
			title = fmt.Sprintf("Close %d threads %s%s%s?", len(closable), t.From, GlyphArrowR, t.Target)
		}
		m.askRemoval(&pendingRemoval{key: key, label: t.Target, threads: closable}, title, "their history is kept", "Close")
	case strings.HasPrefix(key, "req:"):
		m.ui.flash, m.ui.flashErr = "a tracked request is closed by its owner (agentbus request done or block)", true
	}
}

// removeMsg is the result of a confirmed removal: the threads closed (ids),
// the first error.
type removeMsg struct {
	key string
	ids []string
	err error
}

// askRemoval asks before a removal (the confirm dialog, busmon-confirm-dialog):
// yes removes c, Keep keeps it.
func (m *Model) askRemoval(c *pendingRemoval, title, detail, yes string) {
	m.openConfirm(&confirmDialog{Title: title, Body: []string{detail}, Yes: yes, No: "Keep",
		OnYes: func(m *Model) tea.Cmd { return m.removePending(c) },
		OnNo: func(m *Model) tea.Cmd {
			m.ui.flash, m.ui.flashErr = "not removed", false
			return nil
		}})
}

// removePending removes c, in a command: the agent forgotten, or each
// thread closed by a reply from the person.
func (m *Model) removePending(c *pendingRemoval) tea.Cmd {
	w, ctx, self := m.cfg.w, m.cfg.ctx, m.cfg.self
	if w == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	threads := c.threads
	return func() tea.Msg {
		cc, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		if name, ok := strings.CutPrefix(c.key, "agent:"); ok {
			_, err := w.ForgetAgent(cc, name)
			return removeMsg{key: c.key, err: err}
		}
		out := removeMsg{key: c.key}
		for _, t := range threads { // each thread once
			to := t.From
			if !bus.ValidName(to) {
				to = t.Target
			}
			if _, err := w.HumanClose(cc, self, to, t.ID, "closed from busmon by "+self); err != nil {
				out.err = err
				break
			}
			out.ids = append(out.ids, t.ID)
		}
		return out
	}
}

// gotRemove: the agent or the thread leaves the shell's copy at once (the
// next poll confirms it); a failure says why.
func (m *Model) gotRemove(msg removeMsg) {
	name, isAgent := strings.CutPrefix(msg.key, "agent:")
	switch {
	case msg.err != nil && isAgent:
		m.ui.flash, m.ui.flashErr = "forget failed: "+Preview(msg.err.Error()), true
	case msg.err != nil:
		m.ui.flash, m.ui.flashErr = "close failed: "+Preview(msg.err.Error()), true
	case isAgent:
		agents := make(map[string]*agentState, len(m.snap.agents))
		for n, a := range m.snap.agents {
			if n != name {
				agents[n] = a
			}
		}
		m.snap.agents = agents // a copy: the snapshot's maps are never written
		m.ui.flash, m.ui.flashErr = GlyphDone+" "+name+" forgotten", false
	default:
		closed := map[string]bool{}
		for _, id := range msg.ids {
			closed[id] = true
		}
		var kept []openThread
		for _, t := range m.snap.threads {
			if !closed[t.ID] {
				kept = append(kept, t)
			}
		}
		m.snap.threads = kept
		// The replies the next poll will read, so the view folds them now
		// (a copy: the snapshot's slices are never written).
		hist := append([]bus.Event(nil), m.snap.cmdHistory...)
		for _, id := range msg.ids {
			hist = append(hist, bus.Event{Kind: "cmd", Type: bus.CmdReply, From: m.cfg.self, Ref: id, NoWake: true, Human: true})
		}
		m.snap.cmdHistory = hist
		m.ui.flash, m.ui.flashErr = GlyphDone+" thread closed", false
		if len(msg.ids) > 1 {
			m.ui.flash = fmt.Sprintf("%s %d threads closed", GlyphDone, len(msg.ids))
		}
	}
}

// reminderDialog is the open reminder: the decisions due, oldest first.
type reminderDialog struct {
	items []attentionItem
	sel   int
}

// busyForModal: something the person is in the middle of; a reminder or an
// automatic recap waits for it to end.
func (m *Model) busyForModal() bool {
	return m.overScreen() || m.rd.open() || m.ui.line != lineNone || strings.TrimSpace(m.ui.msgDraft) != "" ||
		m.ui.idle // the idle view: a due modal waits until it is left (foureyes)
}

// overScreen: a window or question is open over the screen, and owns the
// mouse: no header label under it either (busmon-kanban §7.2, reviewer-codex).
func (m *Model) overScreen() bool {
	return m.ui.compose != nil || m.ui.askChoose != nil || m.ui.pausePopup != nil || m.ui.reminder != nil || m.ui.tour != nil ||
		m.ui.walk != nil || // the walk's gap between two pages (busmon-queue-triage §4.5)
		m.ui.del != nil || // the Projects page's delete confirmation
		m.ui.dialog != nil || // a yes/no question (busmon-confirm-dialog)
		m.ui.merge != nil || // m's confirm or p's picker
		m.ui.promote != nil || // the typed promotion's confirm
		m.ui.acl != nil || // the broker ACL's confirm
		m.ui.base != nil // the delivery base's dialog
}

// maybeReminder opens the reminder when decisions are due (PopupAfter) and
// the person is not busy; it snoozes what it shows.
func (m *Model) maybeReminder() tea.Cmd {
	s := m.cfg.settings
	if s.PopupAfter <= 0 || m.sig.recapLoading || m.sig.recapPending || m.busyForModal() {
		return nil
	}
	items := dueAttention(decisions(m.forYou), m.cache_(), m.now, s.PopupAfter)
	if len(items) == 0 {
		return nil
	}
	reminderOrder(items)
	m.ui.reminder = &reminderDialog{items: items}
	return m.snooze(items)
}

// reminderOrder sorts the reminder's items oldest first; then the merge rows,
// in their own slots, ready first, then oldest (merge-ready §5): every other
// row keeps its place.
func reminderOrder(items []attentionItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].At.Equal(items[j].At) {
			return items[i].At.Before(items[j].At)
		}
		if items[i].Agent != items[j].Agent {
			return items[i].Agent < items[j].Agent
		}
		return items[i].Key < items[j].Key
	})
	var slots []int
	var merges []attentionItem
	for i, it := range items {
		if it.Rank == rankMerge {
			slots, merges = append(slots, i), append(merges, it)
		}
	}
	sort.SliceStable(merges, func(i, j int) bool { return merges[i].Ready && !merges[j].Ready })
	for k, i := range slots {
		items[i] = merges[k]
	}
}

// pruneReminder keeps the open reminder to what still waits for the person:
// an item the poll no longer lists as a decision (an ask answered, from here
// or elsewhere; a wait answered) leaves it at once, the selection stays on
// its item while it remains, and with none left the reminder closes. Nothing
// new joins an open reminder: what falls due later opens the next one.
func (m *Model) pruneReminder() {
	d := m.ui.reminder
	if d == nil {
		return
	}
	still := map[string]bool{}
	for _, it := range decisions(m.forYou) {
		still[it.Key] = true
	}
	selected := ""
	if d.sel < len(d.items) {
		selected = d.items[d.sel].Key
	}
	kept := d.items[:0:0]
	for _, it := range d.items {
		if still[it.Key] {
			kept = append(kept, it)
		}
	}
	if len(kept) == 0 {
		m.ui.reminder = nil
		return
	}
	d.items, d.sel = kept, 0
	for i, it := range kept {
		if it.Key == selected {
			d.sel = i
		}
	}
}

// cache_ is the local cache the shell keeps (snoozes, last visit).
func (m *Model) cache_() *busmonCache {
	if m.sig.cache == nil {
		m.sig.cache = &busmonCache{Project: m.cfg.project, Snoozes: map[string]int64{}}
	}
	return m.sig.cache
}

// snooze snoozes items for Snooze and saves the cache in a command.
func (m *Model) snooze(items []attentionItem) tea.Cmd {
	c := m.cache_()
	for _, it := range items {
		c.snooze(it.Key, m.now.Add(m.cfg.settings.Snooze))
	}
	return m.saveCache("reminder snooze not saved")
}

// cacheSavedMsg is a cache write's result: a failure becomes a header note.
type cacheSavedMsg struct {
	err  error
	note string
}

// saveCache writes a copy of the cache in a command (file I/O never runs in
// Update).
func (m *Model) saveCache(note string) tea.Cmd {
	path := m.cfg.cachePath
	if path == "" {
		return nil
	}
	c := m.cacheSnapshot()
	return func() tea.Msg { return cacheSavedMsg{err: c.save(path), note: note} }
}

// reminderKey: arrows choose; Enter acts on the item (an ask answers, a wait
// writes to the agent, a gate opens its thread); i writes to a waiting
// agent; Esc snoozes them all.
func (m *Model) reminderKey(k Key) tea.Cmd {
	d := m.ui.reminder
	switch {
	case k.Code == keyEscape:
		items := d.items
		m.ui.reminder = nil
		return m.snooze(items)
	case k.Code == keyUp || k.Code == keyBacktab || k.Code == keyRune && k.Rune == 'k':
		d.sel = (d.sel + len(d.items) - 1) % len(d.items)
	case k.Code == keyDown || k.Code == keyTab || k.Code == keyRune && k.Rune == 'j':
		d.sel = (d.sel + 1) % len(d.items)
	case k.Code == keyEnter:
		return m.reminderAct()
	case k.Code == keyRune && (k.Rune == 'm' || k.Rune == 'p' || k.Rune == 'x'): // a merge row: merge, a problem (merge-ready §6), or already merged
		if it := d.items[d.sel]; it.Rank == rankMerge && it.Key != mergeUnknownKey {
			switch k.Rune {
			case 'm':
				return m.openMergeYes(it.Head)
			case 'x':
				return m.openMergeSaid(it.Head)
			}
			return m.openMergeProblem(it.Head)
		}
	case k.Code == keyRune && k.Rune == 'i':
		if it := d.items[d.sel]; it.Rank != rankAsk && it.Rank != rankHealth { // a health row names a check, no agent to write to
			m.ui.reminder = nil
			m.openMessageCompose("", it.Agent)
		}
	}
	return nil
}

// reminderAct closes the reminder and opens what its selected item announces:
// an ask its answer page, the health page, a merge, a gate's thread, or for a
// declared wait the compose window to its agent.
func (m *Model) reminderAct() tea.Cmd {
	it := m.ui.reminder.items[m.ui.reminder.sel]
	m.ui.reminder = nil
	switch it.Rank {
	case rankAsk:
		return m.pushAsk(it.AskID)
	case rankHealth:
		return m.push(page{kind: ovHealth})
	case rankMerge:
		if it.Key != mergeUnknownKey {
			return m.push(page{kind: ovMerge, key: it.Head})
		}
	case rankGate:
		ref := strings.TrimPrefix(it.Key, "gate:"+it.Agent+":")
		return m.pushMessage(bus.Event{ID: ref, Kind: "cmd", Type: bus.CmdChallenge, From: it.By, Target: it.Agent, Message: it.Text}, it.At)
	case rankReport: // a --needs report: its line, where the person reads and answers it
		if id, ok := lineKeyID(it.Key); ok {
			return m.openFeedLine(id)
		}
	}
	m.openMessageCompose("", it.Agent) // a declared wait: Enter answers it like i
	return nil
}

// reminderHint is the reminder's footer: on a merge row its keys (merge-ready
// §5), the longest form within room columns, else the items' own.
func reminderHint(d *reminderDialog, room int) string {
	if it := d.items[d.sel]; it.Rank == rankMerge && it.Key != mergeUnknownKey {
		var hint string
		for _, words := range [][]string{
			{"enter detail", "m merge", "p problem", "x merged", "i message master", "esc later"},
			{"enter detail", "m merge", "p problem", "x merged", "i message master", "esc"},
			{"enter detail", "m merge", "p problem", "x merged", "i master", "esc"},
			{"enter", "m merge", "p problem", "x merged", "i master", "esc"},
			{"m merge", "p problem", "x merged", "i master", "esc"},
			{"m merge", "p problem", "x merged", "esc"},
		} {
			if hint = strings.Join(words, " "+GlyphNone+" "); (Line{{Text: hint}}).Width() <= room {
				break
			}
		}
		return hint
	}
	return "enter or click act " + GlyphNone + " i message " + GlyphNone + " esc later"
}

// reminderItemLines is one item's height in the reminder: its heading, two
// lines of text (a merge row's title wraps to two, merge-ready §5), a blank
// line (drawReminder). One height for every row keeps reminderItemAt one formula.
const reminderItemLines = 4

// reminderClick (popup-click): a click on an item's heading or text acts on
// it as Enter does; anywhere else it does nothing, the reminder stays modal.
func (m *Model) reminderClick(x, y int) tea.Cmd {
	i, ok := m.reminderItemAt(x, y)
	if !ok {
		return nil
	}
	m.ui.reminder.sel = i
	return m.reminderAct()
}

// reminderItemAt is the item drawReminder draws at (x, y), inside the frame.
func (m *Model) reminderItemAt(x, y int) (int, bool) {
	r := m.reminderRect()
	line := y - (r.Y + 1)
	if r.W < 20 || r.H < 3 || x <= r.X || x >= r.X+r.W-1 || line < 0 || line >= r.H-2 || line%reminderItemLines == reminderItemLines-1 {
		return 0, false
	}
	i := line / reminderItemLines
	return i, i < len(m.ui.reminder.items)
}

// reminderRect is the reminder's place: centred, its items' height.
func (m *Model) reminderRect() Rect {
	d := m.ui.reminder
	h := min(m.height-m.layout.Header.H, reminderItemLines*len(d.items)+2)
	w := min(80, m.width-2)
	return Rect{(m.width - w) / 2, max(m.layout.Header.H, (m.height-h)/2), w, h}
}

func (m Model) drawReminder(g *grid) {
	d, r := m.ui.reminder, m.reminderRect()
	if r.W < 20 || r.H < 3 {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		drawLine(g, r.X, y, r.W, nil, false)
	}
	title := Line{{Text: fmt.Sprintf("Waiting for you %s %d", GlyphNone, len(d.items)), Role: RoleText}}
	var footer Line
	if m.mergeLooking() { // merge rows: how old the pass they come from is (merge-popup-stale)
		if c := mergeChecked(m.snap.mergeQ, m.now); c != "" {
			footer = Line{S(RoleMuted, "merge queue "+c)}
		}
	}
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: title, Footer: footer,
		Label: Line{{Text: reminderHint(d, r.W-title.Width()-9), Role: RoleMuted}}, Focused: true, Hue: RoleAttention})
	var lines []Line
	for i, it := range d.items {
		marker := S(RoleText, "  ")
		if i == d.sel {
			marker = S(RoleAccent, GlyphSelect+" ")
		}
		age := humanAge(max(0, m.now.Sub(it.At)))
		if it.Rank == rankMerge && it.Key != mergeUnknownKey {
			t1, t2 := mergeTitleLines(it, r.W-4)
			lines = append(lines, append(Line{marker}, mergeHeading(it, age)...), t1, t2, nil)
			continue
		}
		k := forYouKinds[it.Rank]
		lines = append(lines, Line{marker, S(RoleAttention, k.word+" "+Preview(it.Agent)+" "+GlyphNone+" "+age)},
			Line{S(RoleText, "    "), S(RoleText, Preview(it.Text))}, nil, nil)
	}
	for i, l := range trimEnd(lines) {
		if i >= r.H-2 {
			break
		}
		drawLine(g, r.X+2, r.Y+1+i, r.W-4, l, false)
	}
}

// askSummary asks before the recap's summary request (the confirm dialog,
// busmon-confirm-dialog): Send writes it through the send path, its success
// closing the recap; Cancel returns to the recap.
func (m *Model) askSummary() {
	m.openConfirm(&confirmDialog{Title: "Send summary request?", Yes: "Send", No: "Cancel",
		Body: []string{"This sends a message to " + Preview(m.recapTarget()) + " and uses its tokens."},
		OnYes: func(m *Model) tea.Cmd {
			since := "the most recent available history"
			if !m.cfg.priorVisit.IsZero() {
				since = m.cfg.priorVisit.Local().Format(time.RFC3339)
			}
			body := "Summarise where the project stands for me: what was done since " + since +
				", what is in progress, what you expect from me. Answer on the bus with agentbus reply."
			m.ui.summarySent = true
			return m.send(m.recapTarget(), body, true, false)
		}})
}
