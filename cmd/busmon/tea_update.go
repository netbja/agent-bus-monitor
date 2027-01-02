package main

import (
	"cmp"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Navigation and the lists' mouse (busmon Charm spec, step b2): keys go
// through keys.go's tables (ModeShell, ModeFilter), the lists keep
// listState's rules, and every change ends in refresh.

// mode is who owns the keyboard in the shell: the compose window, the input
// line, the reader (its ask mode), else the panels. The dialogs take their
// keys before any table (key).
func (m *Model) mode() Mode {
	switch {
	case m.ui.tour != nil:
		return ModeTour
	case m.ui.del != nil:
		return ModeProjectDelete
	case m.cleanupOn():
		return ModeCleanup
	case m.ui.compose != nil && m.ui.compose.at != nil:
		return ModeComposeFile
	case m.ui.compose != nil:
		return chatMode(m.ui.compose) // the chat's state: Compose, History or Decision (chat-v3-plan §2.2)
	case m.ui.line.filterLike():
		return ModeFilter
	case m.ui.line == lineMessage, m.ui.line == lineNowReply:
		return ModeInput
	case m.rd.open() && m.rd.top().kind == ovAsk:
		return ModeShellAsk
	case m.inWindow():
		return ModeCard
	case m.rd.open() && m.rd.top().kind == ovSettings:
		return ModeSettings
	case m.rd.open() && m.rd.top().kind == ovNotifySetup:
		return ModeNotifySetup
	case m.rd.open() && m.rd.top().kind == ovProjects:
		return ModeProjects
	case m.rd.open():
		return ModeOverlay
	}
	return ModeShell
}

// key performs a key press. Ctrl-C quits everywhere; an open dialog, a
// pending choice or removal takes the key first.
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := keyOfTea(msg)
	if k.Code == keyCtrlC {
		m.chatDropAway() // a suspended chat's draft is saved, as on every way out (chat-v3-plan §2.1)
		return tea.Quit
	}
	if m.afterMergeY(k) { // the end of a yes to merge just given (merge_y.go)
		return nil
	}
	if m.afterCard(k) { // the end of an Enter on the chat's card (chat_card.go)
		return nil
	}
	m.ui.keyPasted = m.cardInput(k.Code == keyUp || k.Code == keyDown || k.Code == keyLeft || k.Code == keyRight)
	pre := m.composeInput() // a pending Enter or Tab becomes text first (compose_enter.go)
	cmd := m.keyOn(k, msg)
	return tea.Batch(pre, cmd)
}

// keyOn is key after the window's deferred keys were read.
func (m *Model) keyOn(k Key, msg tea.KeyPressMsg) tea.Cmd {
	var cmd tea.Cmd
	fast := false
	esc := m.ui.esc // the Esc before this key, if it was one of a pair (chat_close.go)
	m.ui.esc = escMark{}
	switch {
	case m.ui.dialog != nil: // a yes/no question: above everything it was opened over
		cmd = m.dialogKey(k)
	case m.ui.about != nil: // About owns the keys while open (busmon-about-modal)
		cmd = m.aboutKey(k)
	case m.ui.wt != nil: // the worktree overlay owns the keys while open (busmon-worktree-overlay)
		cmd = m.worktreeKey(k)
	case m.ui.pausePopup != nil:
		cmd = m.pauseKey(k)
	case m.ui.tour != nil:
		cmd = m.tourKey(k)
	case m.ui.merge != nil: // m's confirm or p's picker, opened over the reminder or the merge page
		cmd = m.mergeDialogKey(k, msg.IsRepeat)
	case m.ui.promote != nil: // the typed promotion (promote_keys.go), over Now or the ask page
		cmd = m.promoteDialogKey(k)
	case m.ui.acl != nil: // v's confirm on Now's ACL row
		cmd = m.aclDialogKey(k)
	case m.ui.base != nil: // the delivery base's diff and y (deliverybase.go)
		cmd = m.baseDialogKey(k)
	case m.cleanupOn(): // the cleanup table (cleanup.go)
		cmd = m.cleanupKeyPress(k)
	case m.ui.reminder != nil:
		cmd = m.reminderKey(k)
	case m.ui.askChoose != nil:
		cmd = m.chooseKey(k)
	case m.ui.del != nil:
		cmd = m.deleteKey(k)
	case m.settingsCapturing() != nil: // the raw press, read by its own name (settings-key-capture (2))
		cmd = m.captureKey(msg)
	default:
		fast = m.fieldEdit(k) // read before the key changes the window
		var done bool
		if cmd, done = m.chatEsc(k, esc); !done {
			cmd = m.modeKey(k)
		}
	}
	m.syncPause()
	if fast { // nothing under the window changed: no refresh, the base kept (compose-input-latency §4 A)
		m.fieldEdited = true
		return cmd
	}
	m.refresh()
	return cmd
}

// fieldEdit reports whether k, in the window's mode, only edits the focused
// field (compose-input-latency §4 A): an allowlist, never a guess. It
// inserts text (a rune but @, which opens its popup; Enter in the text),
// deletes (Backspace, Del), moves the cursor or extends a selection (the
// arrows, Home, End, PgUp, PgDn, with Shift or not), undoes, redoes or empties it. A key
// bound to anything else (send, close, Tab, Ctrl+A, the mode, the chip, a
// paste) takes the full path, as does every key in another mode (the agent
// selector's included).
func (m *Model) fieldEdit(k Key) bool {
	c := m.ui.compose
	if m.cfg.fullPath || c == nil || m.mode() != ModeCompose {
		return false
	}
	switch lookup(ModeCompose, m.ui.focus, m.layout.Tier, k) {
	case ActUndo, ActRedo, ActClearText:
		return true
	case ActNone:
	default:
		return false
	}
	if k == (Key{Code: keyDown}) && c.area.value() == "" && c.chat != nil && len(m.chatItems(c.chat)) > 0 {
		return false // it goes to the card, or opens its page
	}
	switch k.Code {
	case keyRune:
		return k.Rune != '@'
	case keyEnter:
		return true
	case keyBackspace, keyDelete, keyLeft, keyRight, keyUp, keyDown, keyHome, keyEnd, keyPgUp, keyPgDn, keyCtrlJ:
		return true
	}
	return false
}

// modeKey is a key for whoever owns the keyboard (mode).
func (m *Model) modeKey(k Key) tea.Cmd {
	mode := m.mode()
	act := lookup(mode, m.ui.focus, m.layout.Tier, k)
	if mode == ModeOverlay { // a page key shared by two pages resolves by the page (reply-key-r)
		act = lookupOn(mode, m.ui.focus, m.layout.Tier, k, m.pageOffers)
	}
	if act == ActQuit { // q (Ctrl-C quit above, in key): asked first (busmon-quit-confirm)
		return m.askQuit()
	}
	if mode == ModeShell && m.ui.focus == PanelNow && k.Code == keyRune && retroChoice[k.Rune] != "" {
		if cmd, ok := m.boardRetroKey(k.Rune); ok { // a retro card's y n x (board-plan-chat-r3 §3 C12)
			return cmd
		}
	}
	if act != ActNone || mode == ModeCompose || mode == ModeComposeFile || mode == ModeChatHistory || mode == ModeChatDecision || mode == ModeChatPick || mode == ModeInput {
		m.ui.flash, m.ui.flashErr = "", false
	}
	switch mode {
	case ModeComposeFile:
		return m.composeFileKey(act, k)
	case ModeChatHistory, ModeChatDecision, ModeChatPick:
		return m.chatStateKey(act, k)
	case ModeCompose:
		c := m.ui.compose
		cmd := m.composeKey(act, k)
		typedAt := act == ActNone && k.Code == keyRune && k.Rune == '@' // AltGr's @ (Swiss French) is typed too
		return tea.Batch(cmd, m.atFollow(c, typedAt))
	case ModeInput, ModeFilter:
		return m.lineKey(act, k)
	}
	if m.rd.open() {
		return m.readerKey(act, k)
	}
	return m.runPanelAct(act)
}

// runPanelAct is the panel half of modeKey (palette spec §4.1): ActQuit is
// tea.Quit, any other action goes to panelKey. A key on the panels and a
// palette command of the same action take this one path.
func (m *Model) runPanelAct(act Action) tea.Cmd {
	if act == ActQuit {
		return tea.Quit
	}
	return m.panelKey(act)
}

// panelKey is a key on the panels (ModeShell).
func (m *Model) panelKey(act Action) tea.Cmd {
	l := m.lists.of(m.ui.focus)
	var cmd tea.Cmd
	if m.ui.focus == PanelAgents && movesSelection(act) {
		m.ui.agentsTouched = true
	}
	if cmd, done := m.agentsKey(act); done { // the agents' strip (agents_view.go)
		return cmd
	}
	if m.ui.focus == PanelNow && movesSelection(act) { // j k and the arrows: the drawer follows (board-plan-refinements §4.1)
		m.ui.now.moved = true
	}
	if m.ui.focus == PanelNow { // its drawer, folds, filter and row keys (busmon-three-tabs §4.5)
		if cmd, done := m.nowKey(act); done {
			return cmd
		}
	}
	if m.ui.focus == PanelReleases && m.releasesKey(act) { // esc closes its open month (plan-lifecycle §B5), else the list
		return nil
	}
	if m.ui.planFull && act == ActEscape { // the Plan full screen: back to the tab it came from (r7 §B10.7)
		m.togglePlanFull()
		return nil
	}
	if m.ui.focus == PanelPlan { // its folds and filter (plan-lifecycle §B9)
		if cmd, done := m.planKey(act); done {
			return cmd
		}
	}
	switch act {
	case ActNextPanel, ActPrevPanel:
		m.cyclePanel(act == ActNextPanel)
	case ActTab1, ActTab2, ActTab3, ActTab4:
		cmd = m.switchTab(int(act - ActTab1))
	case ActTabNext, ActTabPrev: // the Kanban's are workKanbanKey's
		m.stepTab(act == ActTabNext)
	case ActUp:
		l.Move(-1)
	case ActDown:
		l.Move(1)
	case ActPageUp, ActPageDown:
		if !m.boardPage(act == ActPageDown) {
			l.Move(map[bool]int{true: 1, false: -1}[act == ActPageDown] * max(1, l.rows()))
		}
	case ActFirst:
		l.First()
	case ActLast:
		l.Last()
	case ActLive:
		m.lists.activity.Resume()
		if !m.lists.activity.Follows() { // G jumps once but stays put: say why (busmon-three-fixes 2)
			m.ui.flash, m.ui.flashErr = "auto-scroll is off (display.follow): /follow or the settings (Shift+C) turn it on", false
		}
	case ActPriorityUp, ActPriorityDown:
		cmd = m.setPriority(act == ActPriorityUp)
	case ActOpen:
		cmd = m.openTracked(m.ui.focus, false)
	case ActCopy:
		cmd = m.copySelected()
	case ActServices:
		cmd = m.servicesCmd(0)
	case ActHealth:
		cmd = m.push(page{kind: ovHealth})
	case ActPalette:
		m.openPalette()
	case ActIdeas:
		cmd = m.push(page{kind: ovIdeas})
	case ActMemory:
		cmd = m.push(page{kind: ovMemory})
	case ActHelp:
		cmd = m.push(page{kind: ovHelp})
	case ActPlan:
		m.togglePlanFull()
	case ActPlanDraft:
		m.togglePlanDraft()
	case ActShowDone: // the Plan tab: its done tasks (views-redesign §4); Now's d is nowKey's
		switch m.ui.focus {
		case PanelPlan:
			if m.planDraftShown() { // a draft: nothing done (onboarding §12.1)
				m.ui.flash, m.ui.flashErr = proposedWhy, true
				break
			}
			m.planRelist(func() { m.ui.planDone = !m.ui.planDone })
		}
	case ActTokens:
		cmd = m.push(page{kind: ovTokens})
	case ActReleases:
		m.toggleReleases()
	case ActSettings:
		cmd = m.openSettings()
	case ActProjects:
		cmd = m.openProjects()
	case ActBack:
		cmd = m.goBack()
	case ActStartServices:
		cmd = m.askServiceStart()
	case ActOtherProject:
		cmd = m.openBusiestOther()
	case ActHistory:
		cmd = m.openHistory()
	case ActAbout:
		cmd = m.openAbout()
	case ActWorktree:
		cmd = m.openWorktree()
	case ActAsk:
		agent := ""
		if sel := m.lists.agents.Selected(); m.ui.focus == PanelAgents && m.snap.agents[sel] != nil && m.snap.agents[sel].openAsk > 0 {
			agent = sel
		}
		cmd = m.pushAskOf(agent)
	case ActAskOrWrite:
		cmd = m.askOrWrite()
	case ActChat:
		m.toggleChat()
	case ActNowMerge:
		m.nowMerge()
	case ActRetro: // n on a card that is no retro's (boardRetroKey takes a retro card's)
		m.ui.flash, m.ui.flashErr = "y n x answer a retro: this card has none", true
	case ActSleep:
		cmd = m.sleepKey()
	case ActNextUnread:
		cmd = m.goNextUnread()
	case ActCopyList:
		cmd = m.copyActivity()
	case ActMarkAllRead:
		m.askMarkAll("")
	case ActMarkToggle:
		m.toggleMark()
	case ActMarkUndo:
		m.undoMarks()
	case ActShowAll:
		m.ui.showAll = !m.ui.showAll
	case ActAttach:
		switch m.ui.focus {
		case PanelAgents:
			cmd = m.attachCmd(m.lists.agents.Selected())
		case PanelNow: // a card waiting in its agent's terminal (board round 2 item 1); any other card: nothing
			if c, ok := m.boardCardOf(m.lists.now.Selected()); ok {
				cmd = m.attachCmd(cmp.Or(cardWaitAgent(c), m.cardRetroTerm(c))) // a retro prompt's terminal too (§3 C11)
			}
		}
	case ActFilter:
		if m.ui.line == lineMessage {
			m.leaveLine(true)
		}
		m.openLine(lineFilter, m.ui.filter.raw)
	case ActCompose:
		if m.focusChat() {
			break // beside the page: its input
		}
		if m.composeHasDraft() { // a window draft is never flattened into the line
			m.openMessageCompose("", "")
		} else {
			m.openLine(lineMessage, m.ui.msgDraft)
		}
	case ActComposeAt:
		m.openLine(lineMessage, "@")
	case ActComposeOpen:
		to := ""
		if m.ui.focus == PanelAgents {
			to = m.lists.agents.Selected()
		}
		line := ""
		if !m.composeHasDraft() {
			line, m.ui.msgDraft = strings.TrimSpace(m.ui.msgDraft), ""
		}
		m.openMessageCompose(line, to)
	case ActDelete:
		m.askRemove()
	case ActTriage:
		cmd = m.forYouJump()
	case ActEscape:
		m.escape()
	}
	return cmd
}

// open is Enter (or a click on the selected row) in list p: an Activity line,
// or a For you unread line, expands in place, then opens in the reader; an
// agent, a task, a request, an ask, a wait or a gate opens its page.
func (m *Model) open(p PanelID) tea.Cmd {
	key := m.lists.of(p).Selected()
	if key == "" {
		return nil
	}
	switch p {
	case PanelActivity:
		fl, ok := m.feedLine(key)
		if !ok {
			return nil
		}
		if m.ui.expanded == key && m.ui.expandIn == p {
			return m.pushMessage(fl.ev, fl.at)
		}
		m.expand(p, key)
	case PanelAgents:
		return m.pushAgent(key)
	case PanelPlan:
		return m.openPlanRow(key)
	case PanelReleases:
		return m.openRelease(key)
	}
	return nil
}

// openForYouItem pushes a For you item's page (Enter on its row): an
// unread line's message page straight away (Enter expands
// it first), nothing for merge:unknown.
func (m *Model) openForYouItem(it attentionItem) tea.Cmd {
	serial := m.rd.serial
	cmd := m.openForYouPage(it)
	if p := m.rd.top(); p != nil && p.serial != serial { // the item's page: it keeps the item (triage-dedupe §5)
		p.item, p.dirty = &it, true
		m.refresh()
	}
	return cmd
}

// openForYouPage pushes the item's page.
func (m *Model) openForYouPage(it attentionItem) tea.Cmd {
	key := it.Key
	switch it.Rank {
	case rankAsk:
		return m.pushAsk(it.AskID)
	case rankWait:
		return m.pushAgent(it.Agent)
	case rankHealth: // the stall guard: F5 says what and why
		return m.push(page{kind: ovHealth})
	case rankMerge: // the PR, who approved it and what they checked; y copies the URL
		if key != mergeUnknownKey {
			return m.push(page{kind: ovMerge, key: it.Head})
		}
	case rankGate: // the challenge thread: its ref is the root
		ref := strings.TrimPrefix(key, "gate:"+it.Agent+":")
		return m.pushMessage(bus.Event{ID: ref, Kind: "cmd", Type: bus.CmdChallenge, From: it.By, Target: it.Agent, Message: it.Text}, it.At)
	case rankUnread, rankReport: // a report's item opens its line, as an unread one (triage-dedupe §3)
		if id, ok := lineKeyID(key); ok {
			return m.openFeedLine(id)
		}
	}
	return nil
}

// feedLine is the Activity line of a list key.
func (m *Model) feedLine(key string) (feedLine, bool) {
	for _, fl := range m.feed.feed {
		if fl.id == key && !fl.sep {
			return fl, true
		}
	}
	return feedLine{}, false
}

// copySelected is y in a panel: the selected row's text.
func (m *Model) copySelected() tea.Cmd {
	key := m.lists.of(m.ui.focus).Selected()
	if key == "" {
		return nil
	}
	s := m.snap
	switch m.ui.focus {
	case PanelAgents:
		if a := s.agents[key]; a != nil {
			return m.copy(agentDetailPlain(a), "status message")
		}
	case PanelActivity:
		if fl, ok := m.feedLine(key); ok {
			return m.copy(fl.text, "line")
		}
	case PanelNow:
		if r, ok := m.nowRowByKey(key); ok {
			return m.copy(CopyText(nowCopyText(r)), "row")
		}
	}
	return nil
}

// movesSelection is a key that moves a list's selection: in Agents it stops
// the selection following the top row; a Tab passing through does not.
func movesSelection(act Action) bool {
	switch act {
	case ActUp, ActDown, ActPageUp, ActPageDown, ActFirst, ActLast:
		return true
	}
	return false
}

// editFilter is the filter line: Enter applies, Esc cancels, Backspace and
// typed characters edit.
func (m *Model) editFilter(act Action, k Key) {
	switch {
	case act == ActSend && m.ui.line == lineHistFilter:
		if p := m.rd.top(); p != nil && p.kind == ovHistory {
			p.histFilter, p.sel, p.dirty = parseFilter(m.ui.edit), 0, true
		}
		if p := m.rd.top(); p != nil && p.kind == ovServiceLog && p.slog != nil { // a word (services-restart-buttons §4)
			p.slog.word, p.top, p.dirty = strings.TrimSpace(m.ui.edit), 0, true
		}
		m.leaveLine(false)
		m.refresh()
	case act == ActSend && m.ui.line == linePlanFilter: // the Plan tab's own filter (plan-lifecycle §B7)
		f := strings.TrimSpace(m.ui.edit)
		m.leaveLine(false)
		m.setPlanFilter(f)
	case act == ActSend && m.ui.line == lineNowFilter: // Now's own filter (busmon-three-tabs §4.6)
		m.ui.now.setFilter(strings.TrimSpace(m.ui.edit))
		m.leaveLine(false)
		m.refresh()
	case act == ActSend:
		m.ui.filter = parseFilter(m.ui.edit)
		m.leaveLine(false)
		m.focusPanel(PanelActivity)
	case act == ActEscape:
		m.leaveLine(false)
	default:
		m.editLine(k)
	}
}

// focusPanel moves the focus; a tabbed panel's list becomes its tab, and the
// narrow tier shows the focused view.
func (m *Model) focusPanel(p PanelID) {
	m.ui.focus, m.ui.view = p, p
	if isLowerTab(p) {
		m.ui.tab = p
	}
}

// focusTab focuses tab p (a tab bar's click, the digits).
func (m *Model) focusTab(p PanelID) {
	m.chatDropAway() // the person went elsewhere: a suspended chat's draft is saved (chat-v3-plan §2.1)
	m.focusPanel(p)
}

// frameOrder is Tab's cycle at every width (busmon-kanban, kanban-5): Agents,
// Board, Plan, Activity, wrapping; never the release list, an overlay V
// opens and esc closes (plan-lifecycle r7 §B10.6).
var frameOrder = []PanelID{PanelAgents, PanelNow, PanelPlan, PanelActivity}

// cyclePanel is Tab and Shift-Tab: the next or previous frame of frameOrder.
func (m *Model) cyclePanel(forward bool) {
	order := frameOrder
	i := 0
	for j, p := range order {
		if p == m.ui.focus {
			i = j
		}
	}
	step := 1
	if !forward {
		step = len(order) - 1
	}
	next := order[(i+step)%len(order)]
	m.focusTab(next)
}

// switchTab is a digit: the tabbed panel's tab, or the narrow tier's view.
func (m *Model) switchTab(n int) tea.Cmd {
	tabs := lowerTabs
	if m.layout.Tier == TierNarrow {
		tabs = narrowPanels
	}
	if n < len(tabs) {
		m.focusTab(tabs[n])
	}
	return nil
}

// stepTab moves the focus to the lower panel's next or previous tab, wrapping
// as a terminal's own next and previous tab do (busmon-keys).
func (m *Model) stepTab(next bool) {
	focus := m.ui.focus
	i := slices.Index(lowerTabs, focus)
	if i < 0 {
		return
	}
	step := 1
	if !next {
		step = len(lowerTabs) - 1
	}
	m.focusTab(lowerTabs[(i+step)%len(lowerTabs)])
}

// askOrWrite is w: the open question as ! opens it, or, with none open, the
// compose window to master (an unsent draft is kept as it is).
func (m *Model) askOrWrite() tea.Cmd {
	if r, ok := m.nowRowByKey(m.lists.now.Selected()); ok && m.ui.focus == PanelNow && cardSuggest(r) != "" && m.writeToCard() { // its suggested act says more than its warning
		return nil
	}
	if m.nowNudge() || m.writeToCard() {
		return nil
	}
	if len(openAsks(m.snap.asks)) > 0 {
		agent := ""
		if sel := m.lists.agents.Selected(); m.ui.focus == PanelAgents && m.snap.agents[sel] != nil && m.snap.agents[sel].openAsk > 0 {
			agent = sel
		}
		return m.pushAskOf(agent)
	}
	m.openMessageCompose("", "master")
	return nil
}

// escape clears the focused selection, then Activity's pause, then the
// filter, as busmon's Esc always has. Esc never quits.
func (m *Model) escape() {
	act := &m.lists.activity
	switch l := m.lists.of(m.ui.focus); {
	case m.ui.expanded != "":
		m.collapse()
	case l.Selected() != "":
		l.ClearSelection()
	case !act.Live() && act.Follows(): // follow off: there is no live to return to
		act.Resume()
	case !m.ui.filter.empty():
		m.ui.filter = feedFilter{}
	}
}

// syncPause keeps Activity's pause cursor with its list, as the list's
// onChange did: leaving live starts counting new lines, live stops it.
func (m *Model) syncPause() {
	switch act := &m.lists.activity; {
	case act.Live():
		m.ui.pause.Resume()
	case !m.ui.pause.Paused():
		m.ui.pause.Pause(m.feed.seq)
	}
}

// goNextUnread is u and the header's envelope (dev-review §C 3): the chat on
// the sender of the oldest unread entry, scrolled to it; again, the next
// one, and the oldest again after the last. Nothing unread: a flash.
// Activity's filter is left as it is.
func (m *Model) goNextUnread() tea.Cmd {
	m.refresh()
	fl, ok := m.feed.unread.next(m.feed.feed)
	if !ok {
		m.ui.flash = "nothing unread"
		return nil
	}
	m.feed.unread.at = fl.seq
	return m.openUnread(fl)
}

// wheel scrolls the list under the pointer three rows (listState.ScrollBy); it
// does not move the focus.
func (m *Model) wheel(ms tea.Mouse) {
	if m.ui.tour != nil {
		return
	}
	delta := 3
	switch ms.Button {
	case tea.MouseWheelUp:
		delta = -3
	case tea.MouseWheelDown:
	default:
		return
	}
	if m.ui.pausePopup == nil && m.atWheel(ms.X, ms.Y, delta) {
		return // the @ popup's list
	}
	if c := m.ui.compose; c != nil && c.focus == chatPick && m.ui.pausePopup == nil && m.ui.dialog == nil && m.chatPane().contains(ms.X, ms.Y) {
		m.chatPickWheel(c, delta) // the selector's own list (W2)
		return
	}
	if c := m.chatState(); c != nil && c.chat != nil && m.ui.pausePopup == nil && m.ui.dialog == nil && (m.ui.compose == c || m.ui.compose == nil && !m.overChat()) &&
		m.chatPane().contains(ms.X, ms.Y) { // the chat's thread, the composer keeping the keyboard (chat-v3-plan §5)
		m.chatScrollBy(c, delta)
		m.layoutCompose()
		return
	}
	if m.cleanupOn() && !m.overCleanup() { // the wheel moves its selection
		act := Key{Code: keyDown}
		if delta < 0 {
			act.Code = keyUp
		}
		m.cleanupKeyPress(act)
		m.refresh()
		return
	}
	if m.cleanupOn() || m.ui.compose != nil && !m.chatTyping() || m.ui.pausePopup != nil || m.ui.reminder != nil || m.ui.dialog != nil || m.ui.about != nil || m.ui.wt != nil || m.ui.merge != nil || m.ui.promote != nil || m.ui.acl != nil {
		return // a window or a dialog is over the screen
	}
	if m.rd.open() && m.readerRect().contains(ms.X, ms.Y) {
		m.readerWheel(delta < 0)
		return
	}
	p, ok := m.panelAt(ms.X, ms.Y)
	if !ok {
		return
	}
	if p == PanelAgents {
		m.ui.agentsTouched = true
	}
	m.lists.of(p).ScrollBy(delta)
	m.syncPause()
	m.refresh()
	return
}

// click: a header chip or the health pill runs its action (busmon-queue-triage
// §3.2), a tab label switches the tab, a frame's title row focuses its
// panel, a row is selected (opened when already selected) and the scrollbar
// column pages towards the click (listState.click).
func (m *Model) click(ms tea.Mouse) tea.Cmd {
	m.ui.esc = escMark{}
	if ms.Button != tea.MouseLeft {
		return nil
	}
	defer m.holdAgentOpen()()
	m.clickLeavesChat(ms.X, ms.Y)
	switch {
	case m.ui.dialog != nil: // modal: its buttons, else outside is no
		cmd := m.dialogClick(ms.X, ms.Y)
		m.refresh()
		return cmd
	case m.ui.pausePopup != nil: // modal: a click is the popup's
		return m.pauseClick(ms.X, ms.Y)
	case m.ui.tour != nil: // modal too
		cmd := m.tourClick(ms.X, ms.Y)
		m.refresh()
		return cmd
	case m.ui.merge != nil: // modal: the buttons of an ordinary PR's confirm (merge_y.go)
		cmd := m.mergeClick(ms.X, ms.Y)
		m.refresh()
		return cmd
	case m.ui.promote != nil, m.ui.acl != nil, m.ui.about != nil, m.ui.wt != nil: // modal: a click does nothing, the keys answer it
		return nil
	case m.cleanupOn(): // modal: a click selects a row, never answers it
		m.cleanupClick(ms.X, ms.Y)
		m.refresh()
		return nil
	case m.ui.reminder != nil: // modal: a click on an item acts on it
		cmd := m.reminderClick(ms.X, ms.Y)
		m.refresh()
		return cmd
	case m.ui.compose != nil && m.ui.compose.kind == composeAnswer && m.inWindow() && !composeRect(m.width, m.height, m.layout.Header.H).contains(ms.X, ms.Y):
		m.closeCompose() // outside the free answer and its window: both close, the draft kept
		if !m.readerRect().contains(ms.X, ms.Y) {
			m.closeReader()
		}
		m.refresh()
		return nil
	case m.ui.compose != nil:
		c := m.ui.compose
		if c.at != nil && m.atClick(ms.X, ms.Y) {
			m.refresh()
			return nil
		}
		if h := m.layout.Header; c.kind == composeMessage && ms.Y >= h.Y && ms.Y < h.Y+h.H && m.headerAt(ms.X, ms.Y-h.Y).hit == hitUnread { // the envelope over the open chat: the next unread (dev-review §C 3)
			cmd := m.goNextUnread()
			m.refresh()
			return cmd
		}
		if h := m.layout.Header; c.kind == composeMessage && ms.Y >= h.Y && ms.Y < h.Y+h.H && m.headerAt(ms.X, ms.Y-h.Y).hit == hitTheme { // the text being typed stays
			cmd := m.toggleTheme()
			m.refresh()
			return cmd
		}
		if h := m.layout.Header; c.kind == composeMessage && ms.Y >= h.Y && ms.Y < h.Y+h.H && m.headerAt(ms.X, ms.Y-h.Y).hit == hitChevron { // over the page too
			m.toggleChat()
			m.refresh()
			return nil
		}
		cmd := m.composeClick(ms.X, ms.Y)
		cmd = tea.Batch(cmd, m.atFollow(c, false)) // the cursor moved out of the token: the popup closes
		m.refresh()
		return cmd
	}
	if cmd, ok := m.besideClickAt(ms.X, ms.Y); ok {
		m.refresh()
		return cmd
	}
	if m.inWindow() {
		if h := m.layout.Header; ms.Y >= h.Y && ms.Y < h.Y+h.H && m.headerAt(ms.X, ms.Y-h.Y).hit == hitChevron { // as c: the window stays (windowKey)
			m.toggleChat()
			m.refresh()
			return nil
		}
		cmd := m.windowClick(ms.X, ms.Y)
		m.refresh()
		return cmd
	}
	if m.rd.open() {
		if m.readerRect().contains(ms.X, ms.Y) {
			return m.readerClick(ms.X, ms.Y)
		}
		m.closeReader() // a click on For you, Agents or a tab leaves the reader
	}
	l := m.layout
	if l.Header.H > 0 && ms.Y >= l.Header.Y && ms.Y < l.Header.Y+l.Header.H { // a strip chip, the health pill
		cmd := m.headerClick(ms.X, ms.Y-l.Header.Y)
		m.refresh()
		return cmd
	}
	if b, d := l.Banner, l.Drain; b.H > 0 && ms.Y == b.Y && m.drainAlertFirst() || d.H > 0 && ms.Y == d.Y { // the notice that a holder is draining, or the update's row (drain.go)
		cmd := m.openDrain()
		m.refresh()
		return cmd
	}
	if l.Tabs.H > 0 && ms.Y == l.Tabs.Y {
		if p, ok := tabAt(narrowPanels, l.Active, l.Tabs.W, 0, ms.X, m.tabNotes()); ok {
			m.focusTab(p)
			m.refresh()
		}
		return nil
	}
	p, ok := m.panelAt(ms.X, ms.Y)
	if !ok {
		return nil
	}
	if p == PanelAgents {
		m.ui.agentsTouched = true
		if l.Tier != TierNarrow {
			return m.agentsClick(l.Agents, ms.X, ms.Y)
		}
	}
	r := l.rect(p)
	if ms.Y == r.Y {
		if p == PanelActivity && m.filterAt(ms.X) { // the filter it names: cleared (dev-review §C 5)
			m.ui.filter = feedFilter{}
		}
		if l.Tier != TierNarrow && r == l.Lower {
			if tab, ok := tabAt(lowerTabs, p, r.W-4, r.X+3, ms.X, m.tabNotes()); ok {
				p = tab
			}
		}
		m.focusTab(p)
		m.refresh()
		return nil
	}
	if m.ui.focus != p {
		m.focusPanel(p)
		m.refresh() // the click lands on the geometry the focus gives
	}
	if p == PanelNow { // a card selects it, its ◆ mark acts (dev-review §B)
		return m.boardClick(r, ms.X, ms.Y)
	}
	lst := m.lists.of(p)
	var cmd tea.Cmd
	// A click on the selected row opens it as Enter does (expands, then the
	// reader); one on an expanded row's text opens the reader.
	switch i, ok := lst.itemAt(ms.X, ms.Y); {
	case ok && p == PanelPlan && m.planClickNumber(lst.items[i].Key, ms.X-r.X-1): // a task's number on its group's row (redesign build plan §5.1)
	case ok && p == PanelPlan && m.planToggleGroup(lst.items[i].Key): // a group's row opens or folds (redesign build plan §5.2)
	case ok && (isExpandKey(lst.items[i].Key) || lst.items[i].Key == lst.sel):
		cmd = m.openTracked(p, false)
	default:
		lst.click(ms.X, ms.Y)
	}
	if t := m.flagTarget(ms.X, ms.Y); t.hit != hitNone { // its label too, for terminals without motion reports (busmon-kanban §7.2)
		cmd = tea.Batch(cmd, m.showHover(t))
	}
	m.syncPause()
	m.refresh()
	return cmd
}

// panelAt is the visible panel whose frame holds (x, y); the last drawn
// first, so the release list over the Plan takes its own clicks.
func (m *Model) panelAt(x, y int) (PanelID, bool) {
	for _, p := range slices.Backward(m.layout.Visible) {
		r := m.layout.rect(p)
		if x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H {
			return p, true
		}
	}
	return 0, false
}

// tabAt is the tab whose label tabBar draws at column x, the bar starting at x0.
func tabAt(tabs []PanelID, active PanelID, width, x0, x int, notes map[PanelID]string) (PanelID, bool) {
	pos := x0
	for i, label := range tabLabels(tabs, active, width, notes) {
		w := Width(label)
		if x >= pos && x < pos+w {
			return tabs[i], true
		}
		pos += w
	}
	return 0, false
}

// copyActivity is Y on Activity: the lines the filter shows, as text.
func (m *Model) copyActivity() tea.Cmd {
	var lines []Line
	for _, it := range m.lists.activity.items {
		lines = append(lines, it.Line)
	}
	return m.copy(linesPlain(lines), "Activity list")
}
