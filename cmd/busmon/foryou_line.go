package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The For you line (redesign plan §4.1): what waits for the person, one entry
// each, oldest first, on one row over the Board's columns: "For you 3  T
// ◆ merge <title>  ◆ answer <title>  ◆ read <title>". T, or a click on an
// entry, goes to it. Its entries are the open cards of master's chat
// (inboxOpen), its count the Board's one count.

// youSpan is a drawn entry's cells, from its ◆ through its title.
type youSpan struct {
	x, w int
	key  string // youKey
}

// youKey is an entry's identity: its row and its item, since a merge of two
// tasks is an item on each.
func youKey(c inboxCard) string { return c.row.Key + "\x00" + c.key }

// youWord says what the person does with entry c, one word.
func youWord(c inboxCard) string {
	switch c.item.Kind {
	case "merge":
		return "merge"
	case "report":
		return "read"
	case "plan":
		return "yours"
	case "draft", "promote":
		return "approve"
	case "base", "cleanup", "acl":
		return "decide"
	case "foryou":
		if c.item.Need == "wait" {
			return "prompt"
		}
		return "review"
	}
	if c.item.Need == "review" {
		return "review"
	}
	return "answer"
}

// youTitle is entry c's title: its card's, the plan task's title or the card's
// id; with no card, the ask's title, the report's first line, the waiting
// agent's name, or its row's subject (a draft, a promotion).
func (m *Model) youTitle(c inboxCard) string {
	title := ""
	if _, ok := m.boardCardOf(c.row.Key); ok {
		title = m.cardName(c.row)
	} else {
		switch c.item.Kind {
		case "ask":
			if a, ok := findAsk(m.snap.asks, c.askID); ok {
				title = a.Title
			}
		case "report":
			title = strings.TrimPrefix(c.say, c.agent+" needs you: ")
		case "foryou":
			if c.item.Need == "wait" {
				title = c.agent
			}
		}
		if strings.TrimSpace(title) == "" {
			title = c.row.Subject
		}
	}
	if t := Preview(nowScrub(nowFirstLine(title))); strings.TrimSpace(t) != "" {
		return t
	}
	return Preview(m.cardTitle(c.row))
}

// youUnread are the sources of the line whose last read failed, or that were
// never read: the asks, the merge queue.
func (m *Model) youUnread() []string {
	var out []string
	s := m.snap
	down := !s.polled || !s.health.ok
	if down || s.asksFailed {
		out = append(out, "questions")
	}
	if down || !s.mergeQRead || s.mergeQErr != "" || s.mergeQ.Reason != "" || s.mergeQ.ItemsAt == 0 {
		out = append(out, "merges")
	}
	return out
}

const (
	youIndent   = 2  // the column headers' text starts there too
	youAgents   = 2  // the unobserved agents named beside the entries; more are counted
	youTitleMin = 12 // the cells an entry's title keeps before the entry is counted in "+n more"
)

// youLine is the For you line in w cells and its entries' places. A word is
// never cut; the titles share what is left, and the entries with no room for
// one are counted. With no entry it says what is not known, and that nothing
// waits only when every source was read.
func (m *Model) youLine(w int) (Line, []youSpan) {
	cards := m.inboxOpen()
	unread := m.youUnread()
	l := Line{{Text: strings.Repeat(" ", youIndent)}}
	if len(cards) == 0 {
		if unknown := append(unread, m.unobserved(m.board)...); len(unknown) > 0 {
			return FitLine(append(l, Seg{Text: "For you ?", Role: RoleAttention, Bold: true},
				Seg{Text: " not known: " + strings.Join(unknown, ", "), Role: RoleMuted}), w), nil
		}
		return FitLine(append(l, Seg{Text: "Nothing waits for you", Role: RoleMuted}), w), nil
	}
	l = append(l, Seg{Text: fmt.Sprintf("For you %d", m.board.forYouCount()), Role: RoleAttention, Bold: true})
	l = append(l, Seg{Text: "  T", Role: RoleAccent, Bold: true})
	if agents := m.unobserved(m.board); len(agents) > youAgents {
		unread = append(unread, fmt.Sprintf("%d agents", len(agents)))
	} else {
		unread = append(unread, agents...)
	}
	if len(unread) > 0 { // the count is what is known: say what it leaves out, a working agent whose terminal was not seen too
		l = append(l, Seg{Text: "  ? " + strings.Join(unread, ", "), Role: RoleMuted})
	}
	titles := make([]string, len(cards))
	for i, c := range cards {
		titles[i] = m.youTitle(c)
	}
	more := func(n int) string {
		if n == len(cards) {
			return ""
		}
		return fmt.Sprintf("  +%d more", len(cards)-n)
	}
	mark := func(i int) string { return GlyphGate + " " + youWord(cards[i]) + " " }
	n, widths := len(cards), []int(nil)
	for ; n > 0; n-- {
		room, need := w-l.Width()-Width(more(n)), 0
		full := make([]int, n)
		for i := range n {
			room -= 2 + Width(mark(i))
			full[i] = Width(titles[i])
			need += min(full[i], youTitleMin)
		}
		if need <= room {
			widths = shareCells(full, room)
			break
		}
	}
	var at []youSpan
	for i := range n {
		l = append(l, Seg{Text: "  "})
		x := l.Width()
		l = append(l, Seg{Text: mark(i), Role: RoleAttention, Bold: true}, Seg{Text: Truncate(titles[i], widths[i]), Role: RoleText})
		at = append(at, youSpan{x: x, w: l.Width() - x, key: youKey(cards[i])})
	}
	if s := more(n); s != "" {
		l = append(l, Seg{Text: s, Role: RoleMuted})
	}
	return FitLine(l, w), at
}

// shareCells shares room among texts full cells wide: a short one takes its
// own width, the longer ones an equal part of the rest.
func shareCells(full []int, room int) []int {
	out := make([]int, len(full))
	order := make([]int, len(full))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return full[a] - full[b] })
	for k, i := range order {
		out[i] = min(full[i], room/(len(order)-k))
		room -= out[i]
	}
	return out
}

// The rows the columns keep before a row goes over them, the Queue's line
// included: one card for the diagnosis, two for the blanks, three for
// master's sentence.
const (
	topKeepDiag   = boardColHead + cardLines + 1
	topKeepBlank  = boardColHead + 2*cardLines + 1
	topKeepMaster = boardColHead + 3*cardLines + 1
)

// boardTop lays out the rows over the columns, h rows in all (redesign plan
// §4.1): master's sentence, the diagnosis, the For you line. When rows are
// short master's sentence goes first, then the blanks, then the diagnosis; the
// line stays: no card is drawn without it.
func (m *Model) boardTop(v *boardView, w, h int) {
	v.top, v.you, v.youY = nil, nil, -1
	if h <= 0 {
		return
	}
	left := h - 1
	var over []Line
	if d := diagLine(boardDiagnosis(m.diagInputOf()), w-youIndent); len(d) > 0 && left-1 >= topKeepDiag { // one diagnosis for the Board and the Plan (board-plan-refinements §5)
		over = append(over, append(Line{{Text: strings.Repeat(" ", youIndent)}}, d...))
		left--
	}
	blank := left-2 >= topKeepBlank
	if blank {
		left -= 2
		if s := m.masterSentence(w); left-len(s) >= topKeepMaster {
			over = append(s, over...)
		}
	}
	v.top = over
	if blank && len(over) > 0 {
		v.top = append(v.top, nil)
	}
	line, at := m.youLine(w)
	v.youY, v.you = len(v.top), at
	v.top = append(v.top, line)
	if blank {
		v.top = append(v.top, nil)
	}
}

// masterSentence is master's last words to the person on two lines of w cells
// at most (masterLine's words, uncut by its quote's length); nil while it has
// said nothing.
func (m *Model) masterSentence(w int) []Line {
	name := m.masterName()
	head := Line{{Text: strings.Repeat(" ", youIndent)}, {Text: name, Role: RoleText, Bold: true}}
	if masterDown(m.snap.agents, name) {
		return []Line{FitLine(append(head[:1:1], Seg{Text: "master down", Role: RoleError, Bold: true}), w)}
	}
	msg, unread, ok := m.masterWords()
	if !ok {
		return nil
	}
	if unread {
		head = append(head, Seg{Text: " " + GlyphUnread, Role: RoleAttention})
	}
	head = append(head, Seg{Text: ": ", Role: RoleDim})
	lead := head.Width() - youIndent
	var out []Line
	for i, s := range wrapWords(strings.Repeat("x", max(1, lead-1))+" "+msg, w-2*youIndent, 2) { // the x: the name's cells on the first line
		if i == 0 {
			_, s, _ = strings.Cut(s, " ")
			out = append(out, FitLine(append(head, Seg{Text: s, Role: RoleText}), w))
			continue
		}
		out = append(out, FitLine(Line{head[0], {Text: s, Role: RoleText}}, w))
	}
	return out
}

// youNext is T: the entry after the one it last went to, wrapping, the oldest
// first; when that one is gone, the one now in its place.
func (m *Model) youNext() tea.Cmd {
	cards := m.inboxOpen()
	if len(cards) == 0 {
		m.ui.flash, m.ui.flashErr = "nothing waits for you", false
		if unknown := append(m.youUnread(), m.unobserved(m.board)...); len(unknown) > 0 { // as the line says
			m.ui.flash = "what waits for you is not known: " + strings.Join(unknown, ", ")
		}
		return nil
	}
	u := &m.ui.now
	i := u.youIdx
	if u.youAt == "" {
		i = 0
	} else if j := slices.IndexFunc(cards, func(c inboxCard) bool { return youKey(c) == u.youAt }); j >= 0 {
		i = j + 1
	}
	return m.youGo(youKey(cards[i%len(cards)]))
}

// youGo goes to the entry keyed key, on the Board: its card selected, or with
// no card its question's window (redesign plan §4.1), or the chat at it: what
// is not a question, and every entry where the chat goes over the page, which
// draws its question whole. It opens and shows, it never answers.
func (m *Model) youGo(key string) tea.Cmd {
	cards := m.inboxOpen()
	i := slices.IndexFunc(cards, func(c inboxCard) bool { return youKey(c) == key })
	if i < 0 {
		return nil
	}
	c, u := cards[i], &m.ui.now
	u.youAt, u.youIdx = key, i
	m.focusTab(PanelNow)
	u.detail = false // the narrow tier: the columns, where the card is
	m.refresh()
	if _, ok := m.boardCardOf(c.row.Key); ok {
		if m.selectCardKey(c.row.Key) {
			return nil
		}
		if u.filter != "" { // the filter hides it
			u.setFilter("")
			m.ui.flash, m.ui.flashErr = "the Board's filter is cleared: it hid this card", false
			m.refresh()
			if m.selectCardKey(c.row.Key) {
				return nil
			}
		}
	}
	if c.askID != "" && m.chatWide() {
		if cmd, ok := m.pushAskWindow(c.row.Key, c.askID, ""); ok {
			return cmd
		}
	}
	return m.openItemChat(c.row.Key, c.item)
}
