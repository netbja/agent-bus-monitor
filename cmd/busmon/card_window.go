package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A card opened in a window over the Board's columns (redesign plan §4.2,
// uxB2). It is a page of the reader (page.win): a question's is the ask page
// (ovAsk), every other card's its facts and actions (ovCard). Opening one
// sends nothing: no option is chosen, and only an answer the screen draws
// whole is sent (windowDrawn).

// noOption is an ask page's option while none is chosen.
const noOption = -1

// windowMinW is the narrowest window over the columns; under it the window
// takes the reader's zone.
const windowMinW = 40

// allKeysW is a footer width with room for every key; its line is built that wide.
const allKeysW = 2048

// noteTitles remembers the first line of each request the feed holds, so a
// title stays when its line leaves the feed.
func (m *Model) noteTitles() {
	if m.ui.now.titles == nil {
		m.ui.now.titles = map[string]string{}
	}
	known, want := m.ui.now.titles, map[string]bool{}
	for _, r := range m.snap.requests {
		if r.Tracked && r.ID != "" && known[r.ID] == "" {
			want[r.ID] = true
		}
	}
	if len(want) == 0 {
		return
	}
	for _, l := range m.feed.feed {
		if !l.sep && l.ev.Kind == "cmd" && want[l.ev.ID] { // an id is its stream's alone
			known[l.ev.ID] = nowFirstLine(cmp.Or(l.ev.Full, l.ev.Message))
		}
	}
}

// taskTitle is row r's title: its plan task's, else its request's first line;
// "" when neither is known. Agent-written text: scrubbed and inert.
func (m *Model) taskTitle(r nowRow) string {
	title := ""
	if p := m.snap.planState; p.loaded && r.planIdx >= 0 && r.planIdx < len(p.rows) {
		t := p.rows[r.planIdx].Task
		title = nowTitle(t.ID, t.Title)
	}
	if strings.TrimSpace(title) == "" && r.request != nil {
		title = m.ui.now.titles[r.request.ID]
	}
	return strings.TrimSpace(Preview(nowScrub(nowFirstLine(title))))
}

// cardName is a card's first line: its title, else its id (cardTitle).
func (m *Model) cardName(r nowRow) string {
	return cmp.Or(m.taskTitle(r), Preview(m.cardTitle(r)))
}

// cardStateWord is a card's state in a word or two: its row's, else its
// column's name.
func cardStateWord(c boardCard) string {
	return cmp.Or(strings.TrimSpace(c.Row.State), strings.ToLower(c.Col.String()))
}

// selectedLine is the selected card in full on one line of w cells:
// "▶ <title>  <owner> · <state> · <id>". The title is cut before the rest.
func (m *Model) selectedLine(w int) Line {
	key := m.ui.now.selKey
	if m.ui.now.qFocus {
		key = m.ui.now.qSel
	}
	c, ok := m.boardCardOf(key)
	if !ok || m.ui.now.gone != "" && !m.ui.now.qFocus {
		return nil
	}
	sep, id := " "+GlyphNone+" ", Preview(m.cardTitle(c.Row))
	tail := cardStateWord(c)
	if o := c.Row.Owner; o != "" && o != id {
		tail = Preview(o) + sep + tail
	}
	title := m.cardName(c.Row)
	if title != id {
		tail += sep + id
	}
	room := max(1, w-Width(GlyphSelect)-3-Width(tail))
	return FitLine(Line{{Text: GlyphSelect + " ", Role: RoleAccent}, {Text: Truncate(title, room), Role: RoleText, Bold: true},
		{Text: "  " + tail, Role: RoleMuted}}, w)
}

// openCard opens the card keyed key in a window: its question, or its facts
// and actions. It sends nothing.
func (m *Model) openCard(key string) tea.Cmd {
	c, ok := m.boardCardOf(key)
	if !ok {
		return nil
	}
	if id := cardQuestion(c); id != "" {
		if cmd, ok := m.pushAskWindow(key, id, ""); ok {
			return cmd
		}
	}
	return m.push(page{kind: ovCard, key: key, card: key, win: true})
}

// cardQuestion is the ask card c's first entry stands for, "" when it is
// another kind of entry.
func cardQuestion(c boardCard) string {
	if len(c.Attn) == 0 || c.Attn[0].Jump != "!" {
		return ""
	}
	return cmp.Or(nowAsk(c.Row), c.Attn[0].Key)
}

// pushAskWindow opens ask id of the card keyed key in a window, no option
// chosen, or the one labelled choice; false when the ask is not known.
func (m *Model) pushAskWindow(key, id, choice string) (tea.Cmd, bool) {
	a, ok := findAsk(m.snap.asks, id)
	if !ok || len(a.Questions) == 0 {
		return nil, false
	}
	if a.Open() > 0 && isCleanupAsk(a, m.snap.pilot) { // as every way to an ask's page (pushAskChoice)
		return m.openCleanup(), true
	}
	a = m.withLocalAnswers(a)
	q, opt := max(firstOpenQuestion(a, 0), 0), noOption
	if choice != "" {
		opt = slices.IndexFunc(a.Questions[q].Options, func(o bus.AskOption) bool { return strings.EqualFold(o.Label, choice) })
	}
	return m.push(page{kind: ovAsk, key: id, card: key, win: true, ask: askPanel{id: id, q: q, opt: opt}}), true
}

// firstOption is the option an ask page starts question q on: the recommended
// one, or none in a window.
func (p *page) firstOption(q bus.AskQuestionState) int {
	if p.win {
		return noOption
	}
	return recommendedIndex(q.AskQuestion)
}

// inWindow: the top page is a window over the columns.
func (m *Model) inWindow() bool {
	p := m.rd.top()
	return p != nil && p.win
}

// windowAreas are the places a window may take: the columns (with the lines
// under them), then the whole zone of the reader when it does not fit there,
// above the input line, which stays drawn.
func (m *Model) windowAreas(zone Rect) []Rect {
	if in := m.layout.Input; in.H > 0 {
		zone.H = min(zone.H, max(0, in.Y-zone.Y))
	}
	v, in := m.boardV, m.lists.now.BottomRect()
	if m.layout.Active != PanelNow || len(v.cols) == 0 {
		return []Rect{zone}
	}
	last := v.cols[len(v.cols)-1]
	cols := Rect{in.X, in.Y + v.y0(), last.x + last.w, in.H - v.y0()}
	if cols.W < windowMinW || cols.H < 3 {
		return []Rect{zone}
	}
	return []Rect{cols, zone}
}

// buildWindow builds window p's body for the first place that holds it whole,
// else for the last one, which cuts it (and then answers nothing).
func (m *Model) buildWindow(p *page, zone Rect, body func(w, rows int, last bool) []Line) {
	areas := m.windowAreas(zone)
	for i, a := range areas {
		p.body = body(max(20, a.W-4), a.H-2, i == len(areas)-1)
		p.at0 = a
		p.at0.H = min(a.H, len(p.body)+2)
		if len(p.body) <= a.H-2 {
			return
		}
	}
}

// windowDrawn: the screen drawn now shows the top window's every line, read
// from the cells: a clipped window, a terminal too small and anything drawn
// over it all count.
func (m *Model) windowDrawn() bool {
	p, r := m.rd.top(), m.readerRect()
	if p == nil || !p.win || p.top != 0 || len(p.body) == 0 || len(p.body) > r.H-2 || r.W < 6 || r.X+r.W > m.width || r.Y+r.H > m.height {
		return false
	}
	now, want := m.grid(), newGrid(m.width, m.height)
	m.drawReader(want)
	for y := r.Y; y < r.Y+r.H; y++ {
		row := Rect{r.X, y, r.W, 1}
		if now.textIn(row) != want.textIn(row) {
			return false
		}
	}
	return true
}

// pageBtn is a button of a window: its body line, its cells and its act.
type pageBtn struct {
	line, x, w int
	act        Action
}

// windowActs are the card's actions: What to do's, as the footer offers them on
// the Board for that card when it has the room. A question's window is the answer to !, and a
// retro's y, n and x choose in it: neither is a button there. With no card, the
// ones the Board offers are another card's: a question's window keeps v alone.
func (m *Model) windowActs(p *page) []binding {
	if _, card := m.boardCardOf(p.card); !card && p.kind == ovAsk {
		all := bindings(ModeShell)
		i := slices.IndexFunc(all, func(b binding) bool { return b.Act == ActNowPage })
		b := all[i]
		b.Hint = "page"
		return []binding{b}
	}
	b := *m
	b.rd, b.ui.compose, b.ui.line = newReader(), nil, lineNone
	var out []binding
	for _, x := range b.boardTodoIn(allKeysW) { // all of them, whatever room the footer has
		if p.kind == ovAsk && (x.Act == ActAsk || x.Act == ActRetro) {
			continue
		}
		if w := b.pageHint(x.Act); w != "" {
			x.Hint = w
		}
		out = append(out, x)
	}
	return out
}

// buttonLines are acts as buttons in w cells from body line at, and where
// each is.
func buttonLines(acts []binding, w, at int) ([]Line, []pageBtn) {
	var out []Line
	var btns []pageBtn
	var cur Line
	for _, b := range acts {
		text := "[" + b.Keys + " " + b.Hint + "]"
		if len(cur) > 0 && cur.Width()+2+Width(text) > w {
			out, cur = append(out, cur), nil
		}
		if len(cur) > 0 {
			cur = append(cur, Seg{Text: "  "})
		}
		btns = append(btns, pageBtn{line: at + len(out), x: cur.Width(), w: Width(text), act: b.Act})
		cur = append(cur, Seg{Text: "[", Role: RoleDim}, Seg{Text: b.Keys, Role: RoleAccent, Bold: true}, Seg{Text: " " + b.Hint, Role: RoleText}, Seg{Text: "]", Role: RoleDim})
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	for i := range out {
		out[i] = FitLine(out[i], w)
	}
	return out, btns
}

// cardWindow is a card's window: its title, id, group, owner and state, what it
// waits for, what a merge merges, then its actions.
func (m *Model) cardWindow(p *page, c boardCard, w int) []Line {
	out := wrapPlain(m.cardName(c.Row), w, RoleText, true)
	out = append(out, nil)
	field := func(label, value string) {
		if value != "" {
			out = append(out, FitLine(Line{{Text: Fit(label+":", inspectorLabel), Role: RoleMuted}, {Text: Preview(value), Role: RoleText}}, w))
		}
	}
	field("Task", m.cardTitle(c.Row))
	field("Group", m.cardGroup(c.Row.Key))
	field("Owner", c.Row.Owner)
	field("State", cardStateWord(c))
	out = append(append(out, nil, Line{{Text: "What it waits for", Role: RoleMuted, Bold: true}}), m.whatBlocks(c, w)...)
	for _, rec := range c.Row.Records {
		if rec.Kind != "merge" {
			continue
		}
		if it, ok := m.mergeItemOf(rec.ID); ok {
			pr := Preview(it.Title)
			if it.Number > 0 {
				pr = fmt.Sprintf("PR %d %s %s", it.Number, GlyphNone, pr)
			}
			out = append(out, nil, Line{{Text: "What it merges", Role: RoleMuted, Bold: true}})
			out = append(out, wrapPlain(pr, w, RoleText, false)...)
			out = append(out, FitLine(Line{{Text: Preview(it.Branch), Role: RoleText}, {Text: " at " + shortHead(it.Head), Role: RoleMuted}}, w))
			break
		}
	}
	out = append(out, nil)
	lines, btns := buttonLines(m.windowActs(p), w, len(out))
	p.btns = btns
	return append(out, lines...)
}

// cardGroup is the title of the plan group whose task claims the card keyed
// key, "" none.
func (m *Model) cardGroup(key string) string {
	ids := m.board.PlanOf[key]
	if len(ids) == 0 {
		return ""
	}
	p := m.snap.planState
	for _, row := range p.rows {
		if row.Task.ID != ids[0] {
			continue
		}
		for _, g := range p.file.Groups {
			if g.ID == row.Task.Group {
				return cmp.Or(g.Title, g.ID)
			}
		}
		return row.Task.Group
	}
	return ""
}

// askWindow is a question's window in w cells: its card, today's ask page
// with the draft of its free answer, then the card's other actions. A context
// too long for rows is cut, and says so: the question and its options are what
// an answer needs on screen.
func (m *Model) askWindow(p *page, a bus.Ask, w, rows int, last bool) []Line {
	var head []Line
	if c, ok := m.boardCardOf(p.card); ok {
		words := []string{Preview(m.cardTitle(c.Row))}
		if c.Row.Owner != "" {
			words = append(words, Preview(c.Row.Owner))
		}
		head = []Line{FitLine(Line{{Text: strings.Join(append(words, cardStateWord(c)), " "+GlyphNone+" "), Role: RoleMuted}}, w), nil}
	}
	view, buttons := askView{win: true, context: -1}, true
	if q := a.Questions[p.ask.q]; q.Answer == nil {
		view.draft = m.answerDraft(a.ID, q.ID)
		view.retro = a.From == bus.RetroSender
	}
	build := func() []Line {
		body, spans := askPanelView(a, p.ask, w, &view)
		for len(body) > 0 && len(body[len(body)-1]) == 0 {
			body = body[:len(body)-1]
		}
		out := append(slices.Clone(head), body...)
		for i := range spans {
			spans[i].from += len(head)
			spans[i].to += len(head)
		}
		lines, btns := buttonLines(m.windowActs(p), w, len(out)+1)
		p.spans, p.btns = spans, nil
		if buttons && len(lines) > 0 {
			p.btns = btns
			out = append(append(out, nil), lines...)
		}
		return out
	}
	out := build()
	if over := len(out) - rows; over > 0 && view.contextN > over+1 {
		view.context = view.contextN - over - 1 // one line says the cut
		out = build()
	} else if over > 0 && view.contextN > 1 {
		view.context = 0
		out = build()
	}
	if last && len(out) > rows { // no larger place: what only repeats the Board goes before the question is cut
		head = nil
		out = build()
	}
	if last && len(out) > rows { // the keys act without their buttons
		buttons = false
		out = build()
	}
	return out
}

// windowKey is a key while a window is open, done false for the page's own
// table. A key joined to Esc (Alt) does nothing: it was two keys.
func (m *Model) windowKey(k Key) (tea.Cmd, bool) {
	p := m.rd.top()
	if k.Alt {
		return nil, true
	}
	if p.kind == ovAsk && k.Code == keyRune && retroChoice[k.Rune] != "" && m.windowRetro(p, retroChoice[k.Rune]) {
		return nil, true
	}
	if lookup(ModeShell, PanelNow, m.layout.Tier, k) == ActChat { // the window stays: beside it, or why not
		m.toggleChat()
		return nil, true
	}
	table := lookup(m.mode(), m.ui.focus, m.layout.Tier, k)
	if table == ActTriage {
		return m.windowNext(p), true
	}
	if table != ActNone {
		return nil, false
	}
	acts := m.windowActs(p)
	for _, b := range acts {
		if b.match(k) {
			return m.windowAct(p, b.Act, k.Rune), true
		}
	}
	act := lookup(ModeShell, PanelNow, m.layout.Tier, k)
	if act == ActPriorityDown && slices.ContainsFunc(acts, func(b binding) bool { return b.Act == ActPriorityUp }) { // + - are one pair, under +
		return m.windowAct(p, act, k.Rune), true
	}
	return nil, true
}

// askWindowKey is a key of the ask's table in its window: what chooses there
// answers nothing, and only enter sends the option chosen. done false for the
// keys that are the page's.
func (m *Model) askWindowKey(p *page, a bus.Ask, act Action, k Key) (done bool) {
	switch act {
	case ActAskPick:
		m.chooseOption(p, a, int(k.Rune-'1'))
		return true
	case ActAskOther:
		m.chooseOption(p, a, len(a.Questions[p.ask.q].Options))
		return true
	case ActUp:
		m.chooseOption(p, a, p.ask.opt-1)
		return true
	case ActDown:
		m.chooseOption(p, a, min(p.ask.opt+1, len(a.Questions[p.ask.q].Options)))
		return true
	case ActPageUp, ActFirst:
		m.chooseOption(p, a, 0)
		return true
	case ActPageDown, ActLast:
		m.chooseOption(p, a, len(a.Questions[p.ask.q].Options))
		return true
	case ActSend:
		if p.ask.opt < 0 {
			m.ui.flash, m.ui.flashErr = "nothing sent: choose an option first", false
			return true
		}
	}
	return false
}

// windowRetro chooses the option labelled choice of p's retro question; false
// when p's is no retro's.
func (m *Model) windowRetro(p *page, choice string) bool {
	a, ok := m.pageAsk(p)
	if !ok || a.From != bus.RetroSender {
		return false
	}
	if i := slices.IndexFunc(a.Questions[p.ask.q].Options, func(o bus.AskOption) bool { return strings.EqualFold(o.Label, choice) }); i >= 0 {
		p.ask.opt, p.dirty = i, true
		m.refresh()
	}
	return true
}

// windowAct runs act on the window's card, on the Board: the window closes
// first, and the card is the one selected.
func (m *Model) windowAct(p *page, act Action, r rune) tea.Cmd {
	key, ask := p.card, p.ask
	whole := p.kind == ovAsk && act == ActNowPage // v: the ask's own page, at this question, not the task's
	m.closeReader()
	if whole {
		cmd := m.pushAsk(ask.id)
		if t := m.rd.top(); t != nil && t.kind == ovAsk && t.ask.id == ask.id && t.ask.q != ask.q {
			if a, ok := m.pageAsk(t); ok && ask.q < len(a.Questions) {
				t.ask.q, t.ask.opt = ask.q, t.firstOption(a.Questions[ask.q])
				t.dirty = true
				m.refresh()
			}
		}
		return cmd
	}
	if m.lists.now.Selected() != key && !m.selectCardKey(key) {
		m.ui.flash, m.ui.flashErr = "the selected card left the board", true
		return nil
	}
	if act == ActRetro {
		cmd, _ := m.boardRetroKey(r)
		return cmd
	}
	return m.panelKey(act)
}

// windowNext is T in a window: the entry after the window's card's.
func (m *Model) windowNext(p *page) tea.Cmd {
	key := p.card
	m.closeReader()
	for i, c := range m.inboxOpen() {
		if c.row.Key == key {
			m.ui.now.youAt, m.ui.now.youIdx = youKey(c), i
			break
		}
	}
	return m.youNext()
}

// chooseOption chooses option n of the window's question; it answers nothing.
func (m *Model) chooseOption(p *page, a bus.Ask, n int) {
	q := a.Questions[p.ask.q]
	switch {
	case q.Answer != nil:
		return
	case a.From == bus.RetroSender && !bus.PromoteQuestion(q.ID):
		m.ui.flash, m.ui.flashErr = "a retro question takes a typed answer: y, n or x, then enter", false
		return
	case n > len(q.Options):
		m.ui.flash, m.ui.flashErr = fmt.Sprintf("no option %d: 1-%d", n+1, len(q.Options)+1), true
		return
	}
	p.ask.opt, p.dirty = max(0, n), true
	m.refresh()
}

// windowClick is a click while a window is open: an option is chosen, a button
// acts, and outside the window closes, its draft kept.
func (m *Model) windowClick(x, y int) tea.Cmd {
	p, r := m.rd.top(), m.readerRect()
	if !r.contains(x, y) {
		m.closeReader()
		return nil
	}
	line, col := p.top+y-(r.Y+1), x-(r.X+2)
	if y <= r.Y || y >= r.Y+r.H-1 || col < 0 || line >= len(p.body) {
		return nil
	}
	for _, b := range p.btns {
		if b.line == line && col >= b.x && col < b.x+b.w {
			return m.windowAct(p, b.act, 0)
		}
	}
	if p.kind != ovAsk {
		return nil
	}
	if a, ok := m.pageAsk(p); ok {
		for i, s := range p.spans {
			if line >= s.from && line < s.to {
				m.chooseOption(p, a, i)
			}
		}
	}
	return nil
}
