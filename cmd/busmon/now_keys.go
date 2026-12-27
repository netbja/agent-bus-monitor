package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Now's keys (busmon-three-tabs §4.4, §4.5, §4.6). nowKey takes a panel act
// on the Now tab, done false for the shell's own meaning.
func (m *Model) nowKey(act Action) (tea.Cmd, bool) {
	l := &m.lists.now
	key := l.Selected()
	r, isRow := m.nowRowByKey(key)
	if m.queueKey(act) { // Q, [ ], and the drawer's own keys while it has the focus (board-v3-plan §4)
		return nil, true
	}
	if m.ui.now.gone != "" { // the selected card left the board (board-redesign §3.2, Q6)
		switch act {
		case ActDown, ActUp: // from its empty slot: the card now there, or the one above
			i := l.selIdx
			if act == ActUp {
				i--
			}
			l.setSel(l.nearestSelectable(i))
			return nil, true
		case ActOpen, ActNowPage, ActAsk, ActNowMerge, ActAttach, ActAskOrWrite, ActNowClose,
			ActPriorityUp, ActPriorityDown, ActWorktree, ActChat, ActNowReply:
			m.ui.flash, m.ui.flashErr = "the selected card left the board", true
			return nil, true
		}
	}
	switch act {
	case ActOpen: // enter: a group unfolds (busmon-kanban §5); a card's first item's Jump (board-redesign §3.2)
		if m.boardToggle(key) {
			return nil, true
		}
		if !isRow {
			return nil, true
		}
		if m.layout.Tier == TierNarrow && !m.ui.now.detail { // the narrow tier: the detail over the list, esc returns
			m.ui.now.detail = true
			m.refresh()
			return nil, true
		}
		if a, _, ok := m.boardEnter(key); ok {
			return m.panelKey(a), true
		}
		return nil, true
	case ActColPrev, ActColNext: // ← → h l: the previous or next column with a card (§5)
		m.boardStep(act == ActColNext)
		return nil, true
	case ActNowPage: // v: the row's full page, as today's enter opened it
		if !isRow {
			return nil, true
		}
		return m.nowPage(r), true
	case ActEscape:
		switch {
		case m.ui.now.detail:
			m.ui.now.detail = false
		case m.ui.now.filter != "":
			m.ui.now.setFilter("")
		default:
			return nil, false
		}
		m.refresh()
		return nil, true
	case ActNowReply: // r: the cursor into the detail pane's box; i stays the input line (board-redesign B)
		if !isRow {
			return nil, true
		}
		if nowMerge(r) {
			m.ui.flash, m.ui.flashErr = "a merge is not answered in the box: v opens it, the typed yes merges", true
			return nil, true
		}
		if key == aclNowKey {
			m.ui.flash, m.ui.flashErr = "the broker ACL is answered in its own box: v opens it, the typed yes applies the lines", true
			return nil, true
		}
		m.openLine(lineNowReply, "")
		return nil, true
	case ActAsk: // !: this row's ask; elsewhere the oldest
		if id := nowAsk(r); isRow && id != "" {
			return m.pushAsk(id), true
		}
		return nil, false
	case ActShowDone: // d: the Done column, a sixth (§3.2)
		m.ui.now.done = !m.ui.now.done
		if m.ui.now.done {
			m.boardSelect(boardDone, "")
		} else if m.ui.now.col == boardDone {
			m.boardSelect(boardBlocked, "")
		}
		m.refresh()
		return nil, true
	case ActNowFold: // space: a group card, folded or unfolded (§5)
		if !m.boardToggle(key) {
			m.ui.flash, m.ui.flashErr = "space folds or unfolds a group card", true
		}
		return nil, true
	case ActFilter:
		m.openLine(lineNowFilter, m.ui.now.filter)
		return nil, true
	case ActNowClose: // x: an untracked thread, after y (Requests' d)
		if !strings.HasPrefix(key, "thr:") || !isRow || !nowUntracked(r) {
			m.ui.flash, m.ui.flashErr = "x closes an untracked thread; a review ends with a verdict, a request with request done", true
			return nil, true
		}
		m.askRemove()
		return nil, true
	case ActCopy:
		if isRow {
			return m.copy(CopyText(nowCopyText(r)), "row"), true
		}
		return nil, true
	}
	return nil, false
}

// selectNowRow selects the Board's first card ok accepts that the filter
// shows, in drawing order, its group unfolded; false when none.
func (m *Model) selectNowRow(ok func(nowRow) bool) bool {
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	for _, c := range boardColsOf(m.ui.now.done) {
		cards := []boardCard{}
		for _, it := range b.Cols[c] {
			cards = append(cards, it.Cards...)
		}
		if c == boardInProgress { // the Queue's cards after its own; a card with an item is never in it
			cards = append(append(cards, b.Queued...), b.Other...)
		}
		for _, card := range cards {
			if ok(card.Row) {
				m.focusTab(PanelNow)
				return m.selectCardKey(card.Row.Key)
			}
		}
	}
	return false
}

// nowUntracked: every record of r is a thread (no task, no gate, no ask).
func nowUntracked(r nowRow) bool {
	for _, rec := range r.Records {
		if rec.Kind != "thread" {
			return false
		}
	}
	return len(r.Records) > 0
}

// nowCopyText is the row as y copies it: its line's words and its records.
func nowCopyText(r nowRow) string {
	parts := []string{r.Subject, r.Owner, r.State}
	if r.Note != "" {
		parts = append(parts, r.Note)
	}
	out := strings.Join(parts, "  ")
	for _, rec := range r.Records {
		out += "\n" + rec.Kind + " " + rec.ID + ": " + rec.Word
	}
	return out
}

// nowPage opens the row's full page: the request's diagnostics, the task,
// the plan task, the ask, the merge page or the thread, as the Board,
// Requests and For you opened them.
func (m *Model) nowPage(r nowRow) tea.Cmd {
	switch kind, id, _ := strings.Cut(r.Key, ":"); kind {
	case "task":
		if r.request != nil {
			return m.push(page{kind: ovRequest, key: "req:" + id})
		}
		return m.push(page{kind: ovTask, key: id})
	case "plan":
		return m.push(page{kind: ovPlanTask, key: id})
	case "ask":
		return m.pushAsk(id)
	case "acl": // the confirm box with the lines (acl-sync §6)
		return m.openACLConfirm()
	case "promote": // the typed promotion's dialog (promote_keys.go)
		return m.openPromotion()
	case "base": // the delivery base offer's dialog (deliverybase.go), For you's row before
		return m.openBaseOffer()
	case "cleanup": // the overlay: what qualifies (cleanup.go)
		return m.openCleanup()
	case "plan-draft": // the Plan tab on the draft, where the yes is typed (busmon-future §4.2)
		m.focusTab(PanelPlan)
		if m.snap.planState.loaded {
			m.ui.planDraft = true
		}
		m.refresh()
		return nil
	}
	if id := nowAsk(r); id != "" {
		return m.pushAsk(id)
	}
	for _, it := range m.forYou { // a merge, a wait, a gate, a report: the item's own page (For you is gone, busmon-future §4.3)
		if nowJoinsItem(r, it) {
			return m.openForYouItem(it)
		}
	}
	if it, ok := m.mergeRow(strings.TrimPrefix(r.Key, "merge:")); ok { // with master: no For you item any more
		return m.openForYouItem(it)
	}
	if id, ok := strings.CutPrefix(r.Key, "thr:"); ok { // the thread's root entry
		for _, e := range m.snap.cmdHistory {
			if e.ID == id {
				return m.pushMessage(e, bus.IDTime(e.ID))
			}
		}
	}
	m.ui.flash, m.ui.flashErr = "no page for this row", true
	return nil
}

// nowHasPage says whether nowPage opens a page for r: what its enter on the
// open row does, and the row hint's word ("history", else "fold"). The ACL
// row's box is no page: v opens it.
func (m *Model) nowHasPage(r nowRow) bool {
	switch kind, id, _ := strings.Cut(r.Key, ":"); kind {
	case "task", "plan", "ask", "plan-draft", "promote", "base", "cleanup":
		return true
	case "acl":
		return false
	case "thr":
		for _, e := range m.snap.cmdHistory {
			if e.ID == id {
				return true
			}
		}
	}
	if nowAsk(r) != "" {
		return true
	}
	for _, it := range m.forYou {
		if nowJoinsItem(r, it) {
			return true
		}
	}
	_, ok := m.mergeRow(strings.TrimPrefix(r.Key, "merge:"))
	return ok
}

// nowJoins: a For you key one of r's records stands for.
func nowJoins(r nowRow, key string) bool {
	for _, rec := range r.Records {
		if rec.ID == key || (rec.Kind == "merge" && strings.HasSuffix(key, rec.ID)) {
			return true
		}
	}
	return false
}

// nowJoinsItem: For you's item it is r's, by key, by a record's id, or a
// merge item by its head: the queue keys an item by its PR or its branch
// (attention.MergeKey), the merge record by the head (board-redesign §4.1's
// merge row: the merge item's page).
func nowJoinsItem(r nowRow, it attentionItem) bool {
	if it.Key == r.Key || nowJoins(r, it.Key) {
		return true
	}
	return it.Rank == rankMerge && it.Head != "" && slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" && rec.ID == it.Head })
}

// nowReplyKey is a key while the drawer's box has the cursor (§4.4): enter
// sends on the For you path, Ctrl+O moves the text to the compose window,
// esc takes the cursor out.
func (m *Model) nowReplyKey(act Action, k Key) tea.Cmd {
	r, ok := m.nowRowByKey(m.ui.now.selKey)
	switch {
	case !ok:
		m.leaveLine(false)
	case act == ActEscape:
		m.leaveLine(false)
	case act == ActComposeOpen:
		text := strings.TrimSpace(m.ui.edit)
		m.leaveLine(false)
		if id := nowAsk(r); id != "" { // the answer's compose window, the text in it (reviewer-codex)
			if a, ok := findAsk(m.snap.asks, id); ok {
				a = m.withLocalAnswers(a)
				for _, q := range a.Questions {
					if q.Answer == nil {
						m.openAnswerCompose(a, q, text)
						return nil
					}
				}
			}
			m.ui.flash, m.ui.flashErr = "this ask is closed: your text is in the input line's draft", true
			m.ui.msgDraft = text
			return nil
		}
		m.openMessageCompose("@"+nowTarget(r)+" "+text, "")
	case act == ActSend:
		body := strings.TrimSpace(m.ui.edit)
		if body == "" {
			m.ui.flash, m.ui.flashErr = "nothing to send", true
			return nil
		}
		if id := nowAsk(r); id != "" {
			return m.nowAnswer(id, body)
		}
		if nowMerge(r) {
			m.ui.flash, m.ui.flashErr = "a merge is not answered in the box: v opens it, the typed yes merges", true
			return nil
		}
		if r.Key == aclNowKey { // never a message: the broker ACL takes the typed yes in its box
			m.ui.flash, m.ui.flashErr = "the broker ACL is answered in its own box: v opens it, the typed yes applies the lines", true
			return nil
		}
		m.leaveLine(false)
		tgt := nowTarget(r)
		if tgt != "" && m.pauseGate(draftKey(tgt, body), pauseRetry{kind: retryLine}) {
			return nil
		}
		return m.send(tgt, body, true, false)
	default:
		m.editLine(k)
	}
	return nil
}

// nowTarget is who the box writes to: the row's owner (the reply key's
// target), master when it has none.
func nowTarget(r nowRow) string {
	if r.Owner != "" && r.Owner != "you" {
		return r.Owner
	}
	return "master"
}

// nowAnswer sends body as the free answer to the ask's first open question,
// the compose window's path (followAsk, then answerCmd): the same fields as
// from For you (§4.4).
func (m *Model) nowAnswer(askID, body string) tea.Cmd {
	a, ok := findAsk(m.snap.asks, askID)
	if !ok {
		m.ui.flash, m.ui.flashErr = "this ask is closed: your text is kept", true
		return nil
	}
	a = m.withLocalAnswers(a)
	for _, q := range a.Questions {
		if q.Answer != nil {
			continue
		}
		fa, _, live := followAsk(m.snap.asks, a.ID, q.ID)
		if !live {
			break
		}
		fa = m.withLocalAnswers(fa)
		if m.pauseGate("answer|"+fa.ID+"|"+q.ID+"|"+body, pauseRetry{kind: retryLine}) {
			return nil
		}
		key := fa.ID + "|" + q.ID
		if m.rd.sending[key] {
			return nil
		}
		m.rd.sending[key] = true
		m.leaveLine(false)
		for _, fq := range fa.Questions {
			if fq.ID == q.ID {
				return m.answerCmd(fa, fq, "", body)
			}
		}
	}
	m.ui.flash, m.ui.flashErr = "this question changed or closed: your text is kept", true
	return nil
}

// boardEnter is what enter does on the card keyed key (board-redesign §3.2):
// its first item's key, as an act and the footer's word: an ask's !, a
// merge's m, a prompt's t (an agent waiting in its terminal), a thread's c;
// any other item (one For you opened with enter, a wait not in a terminal)
// its page, v. ok false: a card with no item, enter does nothing.
func (m *Model) boardEnter(key string) (act Action, word string, ok bool) {
	c, found := m.boardCardOf(key)
	if !found || len(c.Attn) == 0 {
		return ActNone, "", false
	}
	switch c.Attn[0].Jump {
	case "!":
		return ActAsk, "answer", true
	case "m":
		return ActNowMerge, "merge", true
	case "t":
		if cardWaitAgent(c) != "" {
			return ActAttach, "terminal", true
		}
	case "c":
		return ActChat, "chat", true
	}
	return ActNowPage, "page", true
}
