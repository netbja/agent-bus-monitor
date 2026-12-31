package main

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// The queue strip (busmon-queue-triage §3): the shell's header chips, a
// partition of For you, so the strip and the panel never disagree.

// queueStrip is what waits, by chip: decide (asks, stall rows, waits,
// gates; plan tasks are no rows, home-inbox-drawer §3.3), merge (merge rows that are a PR, never merge:unknown)
// and unread (unreadItems, as the old badge).
type queueStrip struct {
	decide, merge, unread int
	chat                  int    // master's messages to the person the chat has not shown (chatUnseen)
	master                string // its name, the chip's word
}

// headerHit is what a click on a header item does (§3.2).
type headerHit int

const (
	hitNone  headerHit = iota
	hitInbox           // "◆ N for you": what T does (redesign plan §4.1)
	hitUnread
	hitChat   // "master N new": the chat on master (board-plan-refinements §7)
	hitHealth // the health pill: F5, and its label (busmon-kanban §7.2)
	// The services' icons: a click or a resting pointer shows their label.
	hitBus
	hitDispatch
	hitMissions
	// A gauge's provider icon and an agent's flags cell: a label only.
	hitProvider
	hitFlags
	hitLSP     // the lsp badge: a label only, a line per server (lsp_badge.go)
	hitTheme   // the light or dark switch (theme_toggle.go)
	hitChevron // the chat's chevron: what c does on the page (chat_close.go)
)

// headerSpan is an admitted header item's place, for the click hit-test.
type headerSpan struct {
	row, x, w int
	hit       headerHit
	key       string // hitProvider's provider
}

type stripChip struct {
	line Line
	hit  headerHit
}

// stripChips are the strip's chips in their fixed order, a chip at 0 left
// out; below the wide tier a chip loses its word ("◆2", "✉ 2": the envelope
// keeps its space, dev-review §C 1).
func stripChips(q queueStrip, icons string, wide bool) []stripChip {
	var out []stripChip
	for _, c := range []struct {
		n     int
		glyph string
		word  string
		role  Role
		hit   headerHit
	}{
		{q.decide + q.merge, GlyphGate, "for you", RoleAttention, hitInbox},
		{q.unread, GlyphUnread, "unread", RoleAttention, hitUnread},
	} {
		if c.n <= 0 {
			continue
		}
		text := fmt.Sprintf("%s%d", c.glyph, c.n)
		if c.hit == hitUnread {
			text = fmt.Sprintf("%s %d", c.glyph, c.n)
		}
		if wide {
			text = fmt.Sprintf("%s %d %s", c.glyph, c.n, c.word)
		}
		out = append(out, stripChip{Line{{Text: text, Role: c.role}}, c.hit})
	}
	if q.chat > 0 { // §7: the orange "master N new", "master N" below the wide tier
		text := fmt.Sprintf("%s %d", Preview(q.master), q.chat)
		if wide {
			text += " new"
		}
		out = append(out, stripChip{Line{{Text: text, Role: RoleAttention, Bold: true}}, hitChat})
	}
	return out
}

// decisionsWord is "1 decision", "N decisions".
func decisionsWord(n int) string {
	if n == 1 {
		return "1 decision"
	}
	return fmt.Sprintf("%d decisions", n)
}

// stripLine is the strip drawn alone (the tour's header page).
func stripLine(q queueStrip, icons string, wide bool) Line {
	var l Line
	for i, c := range stripChips(q, icons, wide) {
		if i > 0 {
			l = append(l, Seg{Text: "  "})
		}
		l = append(l, c.line...)
	}
	return l
}

// headerAt is the header item at (x, row), its hit hitNone when none is.
func (m *Model) headerAt(x, row int) headerSpan {
	_, spans := headerLayout(m.headerData(), m.width, m.headTier(), m.layout.Header.H)
	for _, s := range spans {
		if s.row == row && x >= s.x && x < s.x+s.w {
			return s
		}
	}
	return headerSpan{}
}

// headerClick runs the action of the header item at (x, row), if any (§3.2).
func (m *Model) headerClick(x, row int) tea.Cmd {
	switch s := m.headerAt(x, row); s.hit {
	case hitInbox:
		return m.forYouJump()
	case hitUnread:
		return m.goNextUnread()
	case hitChat:
		m.openMasterChat()
	case hitHealth: // its label shows and F5 opens (busmon-kanban §7.2)
		return tea.Batch(m.setHover(s.hit, s.x, s.row), m.push(page{kind: ovHealth}))
	case hitBus, hitDispatch, hitMissions, hitLSP: // the label, for terminals without motion reports
		return m.setHover(s.hit, s.x, s.row)
	case hitTheme:
		return m.toggleTheme()
	case hitChevron:
		m.toggleChat()
	case hitProvider:
		return m.showHover(hoverTarget{hit: s.hit, x: s.x, y: m.layout.Header.Y + s.row, key: s.key})
	}
	return nil
}
