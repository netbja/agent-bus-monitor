package main

import (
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
	switch act {
	case ActOpen: // enter: the drawer opens; on its open row, the page (the whole history); on a heading, its section folds
		if s, ok := nowHeading(key); ok {
			m.toggleNowSection(s)
			return nil, true
		}
		if g, ok := strings.CutPrefix(key, nowGroupKey); ok {
			m.toggleNowGroup(g)
			return nil, true
		}
		if !isRow {
			return nil, true
		}
		if m.ui.now.drawer == key { // enter closes the drawer; v opens the page (busmon-future step 1b §4)
			m.ui.now.drawer = ""
			m.refresh()
			return nil, true
		}
		m.ui.now.drawer = key
		m.refresh()
		return nil, true
	case ActNowPage: // v: the row's full page, as today's enter opened it
		if !isRow {
			return nil, true
		}
		return m.nowPage(r), true
	case ActEscape:
		switch {
		case m.ui.now.drawer != "":
			m.ui.now.drawer = ""
		case m.ui.now.filter != "":
			m.ui.now.setFilter("")
		default:
			return nil, false
		}
		m.refresh()
		return nil, true
	case ActCompose: // i: with the drawer open, the cursor into its box; with none, the input line
		if m.ui.now.drawer == "" || !isRow || m.ui.now.drawer != key {
			return nil, false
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
	case ActShowDone:
		m.ui.now.done = !m.ui.now.done
		m.refresh()
		return nil, true
	case ActNowFold: // space: the selected row's section, or the heading's, or a Waiting group
		if s, ok := nowHeading(key); ok {
			m.toggleNowSection(s)
		} else if g, ok := strings.CutPrefix(key, nowGroupKey); ok {
			m.toggleNowGroup(g)
		} else if isRow {
			m.toggleNowSection(r.Section)
			l.Select(nowSecKey + r.Section.String())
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

// selectNowNeedsYou selects Now's first Needs you row that is no merge (the
// decide chip's click, §9), its section unfolded; false when it has none.
func (m *Model) selectNowNeedsYou() bool {
	return m.selectNowRow(func(r nowRow) bool { return r.Section == nowNeedsYou && !nowMerge(r) })
}

// selectNowRow selects Now's first row ok accepts that the filter shows,
// its section unfolded; false when none.
func (m *Model) selectNowRow(ok func(nowRow) bool) bool {
	for _, r := range m.nowM.Rows {
		if ok(r) && parseNowFilter(m.ui.now.filter).shows(r) {
			if m.ui.now.folded(r.Section) {
				m.toggleNowSection(r.Section)
			}
			m.focusTab(PanelNow)
			m.refresh()
			m.lists.now.Select(r.Key)
			return true
		}
	}
	return false
}

// nowHeading is the section a heading's key names.
func nowHeading(key string) (nowSection, bool) {
	name, ok := strings.CutPrefix(key, nowSecKey)
	if !ok {
		return 0, false
	}
	for s := nowNeedsYou; s <= nowDone; s++ {
		if s.String() == name {
			return s, true
		}
	}
	return 0, false
}

func (m *Model) toggleNowSection(s nowSection) {
	if m.ui.now.toggled == nil {
		m.ui.now.toggled = map[nowSection]bool{}
	}
	m.ui.now.toggled[s] = !m.ui.now.toggled[s]
	m.refresh()
}

// toggleNowGroup opens or folds Waiting's group of tasks after blocker.
func (m *Model) toggleNowGroup(blocker string) {
	if m.ui.now.groups == nil {
		m.ui.now.groups = map[string]bool{}
	}
	m.ui.now.groups[blocker] = !m.ui.now.groups[blocker]
	m.refresh()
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
		if it.Key == r.Key || nowJoins(r, it.Key) {
			return m.openForYouItem(it)
		}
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
	case "task", "plan", "ask", "plan-draft", "promote", "base":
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
		if it.Key == r.Key || nowJoins(r, it.Key) {
			return true
		}
	}
	return false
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

// nowReplyKey is a key while the drawer's box has the cursor (§4.4): enter
// sends on the For you path, Ctrl+O moves the text to the compose window,
// esc takes the cursor out.
func (m *Model) nowReplyKey(act Action, k Key) tea.Cmd {
	r, ok := m.nowRowByKey(m.ui.now.drawer)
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
