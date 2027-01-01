package main

import (
	"fmt"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// View is pure (busmon Charm spec, "Architecture"): it reads only the model
// and paints it; refresh, on the update path, has already built every row.
func (m Model) View() tea.View {
	v := tea.NewView(m.frame())
	v.AltScreen = true
	// Every motion is reported: a resting pointer shows a header label
	// (busmon-kanban §7.2); in the idle view any motion, or coming back to the
	// window, wakes it (idle view §3).
	v.MouseMode = tea.MouseModeAllMotion
	if m.ui.idle {
		v.ReportFocus = true
	}
	m.mergeDrew()
	m.cardDrew()
	return v
}

// grid paints the screen onto cells with the layout's geometry: the base,
// then the top over it.
func (m Model) grid() *grid {
	g, top := m.baseGrid()
	if top {
		m.drawTop(g)
	}
	return g
}

// baseGrid is everything under the window, the dialogs and the footer row
// (compose-input-latency §4 A); top is false for a screen that has none
// over it (too small, the idle view).
func (m Model) baseGrid() (*grid, bool) {
	g := newGrid(m.width, m.height)
	l := m.layout
	if l.Tier == TierTooSmall || m.width == 0 {
		msg := fmt.Sprintf("terminal too small (%dx%d)", m.width, m.height)
		drawLine(g, 0, m.height/2, m.width, Line{{Text: strings.Repeat(" ", max(0, (m.width-Width(msg))/2)) + msg, Role: RoleAttention}}, false)
		return g, false
	}
	if m.ui.idle { // the idle view instead of the dashboard (idleview_draw.go)
		return m.idleGrid(), false
	}
	hd := m.headerData()
	header := headerRows(hd, m.width, m.headTier(), l.Header.H)
	for i := 0; i < l.Header.H && i < len(header); i++ {
		drawLine(g, 0, l.Header.Y+i, m.width, header[i], false)
	}
	if b := l.Banner; b.H > 0 {
		drawLine(g, b.X, b.Y, b.W, m.alertLine(b.W), false) // the one alert line (busmon-future §3)
	}
	if b := l.Drain; b.H > 0 {
		for i, row := range cutDrainRows(m.drainRows(), b.H) {
			drawLine(g, b.X, b.Y+i, b.W, FitLine(row, b.W), false)
		}
	}
	if l.Tabs.H > 0 {
		drawLine(g, 0, l.Tabs.Y, l.Tabs.W, tabBarNotes(narrowPanels, l.Active, l.Tabs.W, true, m.tabNotes()), false)
	}
	reading := m.rd.open() && !m.inWindow() // a window is over the Board, which stays drawn
	for _, p := range l.Visible {
		if reading && (p == l.Active || p == PanelReleases || l.Tier == TierNarrow) {
			continue // the reader has the lower zone (narrow: the view)
		}
		lst := *m.lists.of(p) // drawn from a copy: View leaves the model as it found it
		lst.draw(g)
		if p == PanelNow { // the columns inside the frame (busmon-kanban §4)
			m.drawBoard(g, lst.BottomRect())
		}
		if p == PanelPlan {
			if br := lst.BottomRect(); br.H > 0 { // the selected task's detail under the list (views-redesign §4.1)
				drawPlanDetail(g, br.X+1, br.Y, br.W-2, m.planTabDetail(br.W-2)) // one cell each side
			}
			if rr := lst.RightRect(); rr.W > 1 { // the inspector at the tree's right, after a cell of gap (board-v3-plan §5.2)
				lines := m.planInspectorLines(rr.W - 1)
				drawPlanDetail(g, rr.X+1, rr.Y, rr.W-1, lines[:min(len(lines), rr.H)])
			}
		}
	}
	if m.rd.open() {
		m.drawReader(g)
	}
	if l.Input.H > 0 && (!reading || m.ui.line == lineMessage) { // Ctrl+P on a page: the line over it
		drawLine(g, l.Input.X, l.Input.Y, l.Input.W, m.inputRow(l.Input.W), false)
		if row := m.completionRow(l.Input.W); row != nil && l.Input.Y > 0 { // over the row above
			drawLine(g, l.Input.X, l.Input.Y-1, l.Input.W, row, false)
		}
		rows := m.paletteLines(l.Input.W, l.Input.Y) // the palette's list, ending right above the line
		for i, row := range rows {
			drawLine(g, l.Input.X, l.Input.Y-len(rows)+i, l.Input.W, row, false)
		}
	}
	if c := m.ui.beside; c != nil && l.Chat.W > 0 { // with the keyboard, drawTop's
		m.drawChat(g, c)
	}
	// The header label over the panels and under every window and dialog
	// drawn next, whatever overScreen lists (busmon-kanban §7.2, foureyes).
	m.drawHover(g, hd)
	return g, true
}

// drawTop draws over the base: the footer row (a typed key clears its
// flash), then the window and the dialogs, the pause popup on top.
func (m Model) drawTop(g *grid) {
	l := m.layout
	footer := footerHintsOn(m.mode(), m.ui.focus, l.Tier, l.Footer.W, m.pageOffers, m.pageHint)
	if c := m.ui.compose; c != nil && c.kind == composeMessage {
		// chat-ui-v2-plan C4 (T§9): the chat's own footer has its keys, its
		// flash and the notice's room; the shell's row stays blank under it,
		// and is back when the chat closes.
		footer = nil
	} else if m.ui.flash != "" {
		role := RoleOK
		if m.ui.flashErr {
			role = RoleError
		}
		footer = FitLine(Line{{Text: " " + m.ui.flash, Role: role}}, l.Footer.W)
	} else if n := m.noticeLine(l.Footer.W); n != nil {
		footer = m.footerWithNotice(n)
	}
	drawLine(g, 0, l.Footer.Y, l.Footer.W, footer, false)
	// The window and the dialogs over everything, footer included; the
	// pause popup on top.
	if m.ui.compose != nil {
		m.drawCompose(g)
	}
	switch {
	case m.ui.reminder != nil:
		m.drawReminder(g)
	}
	if m.ui.merge != nil {
		m.drawMergeDialog(g)
	}
	if m.ui.promote != nil {
		m.drawPromoteDialog(g)
	}
	if m.ui.acl != nil {
		m.drawACLDialog(g)
	}
	if m.ui.base != nil {
		m.drawBaseDialog(g)
	}
	if m.cleanupOn() {
		m.drawCleanup(g)
	}
	if m.ui.tour != nil {
		m.drawTour(g)
	}
	if m.ui.del != nil {
		m.drawDeletePanel(g)
	}
	if d := m.ui.pausePopup; d != nil {
		drawPausePopup(g, m.pauseDialogRect(), d.rec, d.sel, m.now)
	}
	if m.ui.about != nil { // About over everything but a question (busmon-about-modal)
		m.drawAbout(g)
	}
	if m.ui.wt != nil { // the worktree overlay, as About (busmon-worktree-overlay)
		m.drawWorktree(g)
	}
	if m.ui.dialog != nil { // last: it dims everything under it
		drawConfirmDialog(g, m.ui.dialog, m.width, m.height)
	}
}

// headerData is the header's facts from the snapshot. The shell's strip is a
// partition of For you (busmon-queue-triage §3).
func (m Model) headerData() headerData {
	s := m.snap
	return headerData{icons: m.cfg.settings.Icons, dev: m.cfg.settings.Dev, project: m.cfg.project, badge: m.now.Before(m.ui.badgeUntil), health: s.health, guardian: s.guardian, dispatch: s.dispatch,
		missions: s.missions, missionsArmed: s.conductorArmed || s.missionRun != nil, run: s.missionRun, pilot: s.pilot, self: m.cfg.self, update: s.update, codex: s.codexUpdate, note: s.configNote,
		background: backgroundChip(s.agents, s.pilot, m.now), strip: m.stripOfShell(),
		unread: activityUnread(m.feed.feed), pause: s.pause, holds: s.holds, quotaDrain: s.quotaDrain, pace: s.pace, budgets: s.budgets, bars: m.barView(),
		plan: s.plan, now: m.now, shell: true, theme: m.themeShown(), chevron: m.chatChevron(), others: othersSummary(m.others, m.cfg.project, time.Now()),
		lsp: lspBadgeLine(s.lsp, s.agents, m.now, th.depth == finedraw.DepthNone)}
}

// stripOfShell is the header's strip: master's chat's open cards, and
// master's messages the chat has not shown.
func (m Model) stripOfShell() queueStrip {
	q := m.inboxStrip(activityUnread(m.feed.feed))
	q.chat, q.master = m.chatUnseen(), m.masterName()
	return q
}

// tabNotes are the tab bar's notes after a tab's name: what came into
// Activity while it was not shown, "3 new" (plan-tab-r3 item 1).
func (m *Model) tabNotes() map[PanelID]string {
	if m.feed == nil {
		return nil
	}
	n := 0
	for i := len(m.feed.feed) - 1; i >= 0 && m.feed.feed[i].seq > m.ui.activitySeen; i-- {
		if !m.feed.feed[i].sep {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return map[PanelID]string{PanelActivity: fmt.Sprintf("%d new", n)}
}

// tabBarNotes is "1 Board  2 Plan  3 Activity" with the active tab
// highlighted and a note after an inactive tab's name, " · 3 new"; the notes
// go first when the bar is too wide, before any name shortens.
func tabBarNotes(tabs []PanelID, active PanelID, width int, focused bool, notes map[PanelID]string) Line {
	short := map[PanelID]string{PanelAgents: "Agt", PanelActivity: "Act", PanelPlan: "Pln", PanelNow: "Brd"}
	names := make([]string, len(tabs))
	for i, p := range tabs {
		names[i] = panelLabel(p)
	}
	label := func(i int) string { // the block, a blank cell each side
		if n := notes[tabs[i]]; n != "" && tabs[i] != active {
			return fmt.Sprintf(" %d %s %s %s ", i+1, names[i], GlyphNone, n)
		}
		return fmt.Sprintf(" %d %s ", i+1, names[i])
	}
	total := func() int {
		n := 0
		for i := range tabs {
			n += Width(label(i)) + 1 // and the blank column after it
		}
		return n
	}
	if total() > width { // too wide: the notes go first
		notes = nil
	}
	// Too wide: shorten the longest name first, one at a time, until the
	// bar fits (A11's sixth view must not shorten every label).
	for total() > width {
		longest := -1
		for i, p := range tabs {
			if names[i] != short[p] && (longest < 0 || Width(names[i]) > Width(names[longest])) {
				longest = i
			}
		}
		if longest < 0 {
			break
		}
		names[longest] = short[tabs[longest]]
	}
	// tab-style blocks: each label " 1 Activity " is a block, padded by a
	// blank cell on each side in its own colour (busmon-tab-pad, the person),
	// then one blank column before the next. The active tab is a pill in its panel's colour,
	// dimmed like the frame when the panel has not the focus; an inactive
	// one is grey on the tab background (plain text without true colour).
	var l Line
	for i, p := range tabs {
		block := label(i)
		if p == active {
			fade := 0
			if !focused {
				fade = frameFade
			}
			l = append(l, Seg{Text: block, Role: panelHue[p], Bold: true, Pill: true, Fade: fade, Tab: true})
		} else {
			l = append(l, Seg{Text: block, Role: RoleMuted, Off: true, Tab: true})
		}
		l = append(l, Seg{Text: " ", Role: RoleText, Tab: true})
	}
	return l
}

// tabLabels are the tab bar's labels, one per tab (its block and its blank
// column): the spans a click hits.
func tabLabels(tabs []PanelID, active PanelID, width int, notes map[PanelID]string) []string {
	l := tabBarNotes(tabs, active, width, true, notes)
	out := make([]string, 0, len(tabs))
	for i := 0; i+1 < len(l); i += 2 {
		out = append(out, l[i].Text+l[i+1].Text)
	}
	return out
}

// fillAgents gives the Agents list its rows, sort and frame: today's rows
// at m.now. A fade frame runs it alone (compose-input-latency R2): the
// rows carry the waiting word's and the pulse's fade level.
func (m *Model) fillAgents() {
	l, s := m.layout, m.snap
	ag := &m.lists.agents
	view := m.agentsShown()
	r := m.agentRoster(view)
	m.lists.agentNames = r.key
	icons, width := m.cfg.settings.Icons, listRowW(l.Agents)
	ag.bare, ag.keep = l.Tier != TierNarrow, 0
	var items []ListItem
	for _, name := range r.names {
		a := s.agents[name]
		row, _ := agentRowCell(icons, name, a, name == s.pilot, l.Tier, width, m.now, m.ui.agentsMore)
		items = append(items, ListItem{Key: name, Line: row, Selectable: true})
		if name == m.ui.agentOpen && ag.bare {
			lines, _ := agentOpened(a, icons, width, m.now)
			for i, line := range lines {
				items = append(items, ListItem{Key: expandKey(i), Line: line})
			}
			ag.keep = len(lines)
		}
	}
	if len(items) == 0 && view != agentsLine {
		what := "no agent has published yet"
		if len(r.why) > 0 {
			what = "nobody is held or at work"
		}
		items = []ListItem{{Line: Line{{Text: what, Role: RoleMuted}}}}
	}
	ag.SetHeader(nil)
	if m.ui.agentsMore {
		ag.SetHeader(agentHeader(icons, l.Tier, width))
	}
	ag.SetItems(items)
	if !m.ui.agentsTouched && len(r.names) > 0 {
		ag.First() // the top (most urgent) agent, until the person moves
	}
	ag.viewport()
	if ag.bare {
		head, _ := m.agentsHead(r, l.Agents.W)
		ag.SetFrame(head, nil)
		return
	}
	ag.SetFrame(Line{{Text: "Agents", Role: RoleText}}, Line{{Text: agentsLabel(len(r.names), r.count[standWorking], r.count[standHeld], r.hidden, m.ui.showAll, ag.Scroll()), Role: RoleMuted}})
}

// fillLists gives every list its place, focus, rows and frame.
func (m *Model) fillLists() {
	l, now := m.layout, m.now
	rowW := listRowW
	for _, p := range shellPanels {
		lst := m.lists.of(p)
		lst.rect, lst.focused = l.rect(p), m.ui.focus == p
	}

	m.fillAgents()

	// Master's line over the Plan (Activity lists master's words already,
	// busmon-agy-p2-6); the Board draws its own over the For you line
	// (boardTop), the counts are its column headers.
	lower := rowW(l.Lower)
	m.lists.plan.SetTop([]Line{m.masterLine(lower)})
	act := &m.lists.activity
	var feedItems []ListItem
	admitted, events := admittedEvents(m.feed.feed, m.ui.filter)
	act.SetTop(nil)
	for _, fl := range m.feed.feed {
		if m.ui.filter.match(fl) {
			feedItems = append(feedItems, ListItem{Key: fl.id, Line: m.feed.rows.row(fl, l.Tier, lower, now), Selectable: !fl.sep})
		}
	}
	m.feed.rows.sweep()
	act.SetHeader(activityHeader(l.Tier, lower))
	act.SetItems(m.withExpansion(PanelActivity, feedItems, lower))
	if seen, left := act.holdSelection(m.ui.expandIn == PanelActivity && m.ui.expanded != "" && m.ui.expanded == act.Selected()); left { // new lines or a smaller frame: the selection stays in view
		at := m.feed.seq
		if fl, ok := m.feedLine(seen); ok {
			at = fl.seq // what came after the last line in view counts as new
		}
		m.ui.pause.Pause(at)
	}
	if act.JumpPending() { // follow off, End/G or the start: what comes after the jump is new
		m.ui.pause.Resume()
		m.ui.pause.Pause(m.feed.seq)
	}
	m.ui.pause.Recount(admitted)
	at, al := activityFrame(&m.ui.pause, len(admitted), events, m.ui.filter, l.Lower.W)
	title := m.lowerTitle(PanelActivity, at)
	if !m.ui.filter.empty() { // the filter stays whole, its × too: a click clears it
		title = m.lowerTitleBeside(PanelActivity, at, al, at[1:].Width())
	}
	act.SetFrame(title, al)

	m.fillBoard(lower)   // the Board, the first tab (busmon-kanban §4)
	m.fillPlanTab(lower) // the roadmap, the second tab (views-redesign §4)
	m.fillReleases()     // V's release list over it (r7 §B10.6)

	m.keepInView()
	for _, p := range shellPanels {
		m.lists.of(p).viewport()
	}
}

// lowerTitle is the tabbed panel's title: its tab bar, then what follows the
// panel's name in its own title (Activity's auto-scroll state). The narrow
// tier has its tab bar above the view: the title is the panel's own.
func (m *Model) lowerTitle(p PanelID, own Line) Line {
	return m.lowerTitleBeside(p, own, nil, 0)
}

// lowerTitleBeside is lowerTitle leaving room for the frame's label, which
// stays whole (reviewer-codex on board-plan-b: the Board's counts were cut at
// 120 columns). The suffix's first keep cells stay too (foureyes r2: the
// strip's window): the tabs get what those leave, and the rest of the suffix
// is cut.
func (m *Model) lowerTitleBeside(p PanelID, own, label Line, keep int) Line {
	room := m.layout.Lower.W - 4 // the frame's title and label, x+2 through x+w-3
	if w := label.Width(); w > 0 {
		room -= w + 5 // a space each side of the label and of the title (frameTitle), one cell between
	}
	if m.layout.Tier == TierNarrow {
		if label == nil {
			return own
		}
		return FitLine(own, room)
	}
	var suffix Line
	if len(own) > 1 {
		suffix = own[1:]
	}
	need := suffix.Width()
	if label != nil && keep < need {
		need = keep + 1 // and the ellipsis FitLine puts after what it keeps
	}
	// The tabs get what the suffix leaves, so a name shortens rather than
	// being cut by the frame (reviewer-codex).
	focused := m.ui.focus == p
	t := tabBarNotes(lowerTabs, p, room-need, focused, m.tabNotes())
	if label != nil && t.Width()+suffix.Width() > room {
		suffix = FitLine(suffix, room-t.Width())
	}
	return append(t, suffix...)
}

// forYouKinds are the For you row's mark and word by rank.
var forYouKinds = map[int]struct {
	glyph, word string
	role        Role
}{
	rankAsk:    {"?", verbAnswer, RoleAttention}, // the Work model's verbs (correction 1)
	rankHealth: {GlyphBlocked, verbCheck, RoleAttention},
	rankWait:   {GlyphHuman, verbAnswer, RoleAttention},
	rankGate:   {GlyphGate, verbReview, RoleDispatch},
	rankReport: {GlyphDotFull, verbAnswer, RoleAttention}, // read for a --needs read report (forYouParts)
	rankUnread: {GlyphUnread, "unread", RoleAccent},
}

// forYouRow is one For you item in exactly width cells: its mark and kind,
// the agent, the text, and its age on the right.
func forYouRow(it attentionItem, width int, now time.Time) Line {
	head, text, age := forYouParts(it, now)
	l := append(head, FitLine(text, max(0, width-head.Width()-age.Width()))...)
	return FitLine(append(l, age...), width)
}

// forYouAgeCells is the room an age takes in a row: a space and up to four
// cells ("59m", "23h", "12d").
const forYouAgeCells = 5

// forYouNatural is a row's width uncut: what the wide tier sizes For you by.
// The age counts as its fixed room, never its text, so the split does not
// move when "9m" becomes "10m" (b1 review, foureyes).
func forYouNatural(it attentionItem) int {
	head, text, _ := forYouParts(it, time.Time{})
	w := head.Width() + text.Width()
	if !it.At.IsZero() {
		w += forYouAgeCells
	}
	return w
}

func forYouParts(it attentionItem, now time.Time) (head, text, age Line) {
	k := forYouKinds[it.Rank]
	if it.Unread { // an ask whose line is unread: the row carries the mark
		k.glyph, k.role = GlyphUnread, forYouKinds[rankUnread].role
	}
	if it.Rank == rankReport && it.Needs == bus.NeedsRead {
		k.word = verbRead
	}
	t := Preview(it.Text)
	switch { // a --needs report folded into this item (triage-dedupe §3)
	case it.Rank == rankReport:
	case it.Needs == bus.NeedsAnswer:
		t += " " + GlyphNone + " needs your answer"
	case it.Needs == bus.NeedsRead:
		t += " " + GlyphNone + " to read"
	}
	switch it.Rank {
	case rankAsk:
		if it.Count > 1 {
			t += fmt.Sprintf(" (%d questions)", it.Count)
		}
	case rankGate:
		if it.By != "" {
			t = "by " + Preview(it.By) + "  " + t
		}
	}
	if !it.At.IsZero() {
		age = Line{{Text: " " + humanAge(now.Sub(it.At)), Role: RoleMuted}}
	}
	head = Line{col(k.glyph, 2, k.role), col(k.word, 7, k.role), col(Preview(it.Agent), 10, RoleText)}
	text = Line{{Text: t, Role: RoleText}}
	if it.Bar != "" { // a report's actions (§5.4): shown here, run on its page
		text = append(text, Seg{Text: "  " + it.Bar, Role: RoleAccent})
	}
	return head, text, age
}
