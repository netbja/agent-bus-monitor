package main

import (
	"fmt"
	"slices"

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

func stripOf(items []attentionItem) queueStrip {
	var q queueStrip
	for _, it := range items {
		switch {
		case isDecide(it):
			q.decide++
		case isMergePR(it):
			q.merge++
		}
	}
	q.unread = unreadItems(items)
	return q
}

// isDecide and isMergePR are a decide or merge chip's rows: what it counts
// and what its click selects.
func isDecide(it attentionItem) bool  { return it.Rank < rankMerge }
func isMergePR(it attentionItem) bool { return it.Rank == rankMerge && it.Key != mergeUnknownKey }

// headerHit is what a click on a header item does (§3.2).
type headerHit int

const (
	hitNone headerHit = iota
	hitDecide
	hitMerge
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
// out; below the wide tier a chip loses its word ("♙2"). The decisions' glyph
// and word follow decisionGlyph and decisionsWord.
func stripChips(q queueStrip, icons string, wide bool) []stripChip {
	var out []stripChip
	for _, c := range []struct {
		n     int
		glyph string
		word  string
		role  Role
		hit   headerHit
	}{
		{q.decide, decisionGlyph(icons), "", RoleAttention, hitDecide},
		{q.merge, GlyphGate, "merge", RoleDispatch, hitMerge},
		{q.unread, GlyphDotFull, "unread", RoleAttention, hitUnread},
	} {
		if c.n <= 0 {
			continue
		}
		text := fmt.Sprintf("%s%d", c.glyph, c.n)
		if wide && c.word == "" {
			text = c.glyph + " " + decisionsWord(c.n)
		} else if wide {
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

// headerClick runs the action of the header item at (x, row), if any (§3.2).
func (m *Model) headerClick(x, row int) tea.Cmd {
	l := m.layout
	_, spans := headerLayout(m.headerData(), m.width, l.Tier, l.Header.H)
	for _, s := range spans {
		if s.row != row || x < s.x || x >= s.x+s.w {
			continue
		}
		switch s.hit {
		case hitDecide: // Now's first Needs you row (For you is gone, busmon-future §4.3)
			m.selectNowNeedsYou()
		case hitMerge:
			m.selectNowRow(nowMerge)
		case hitUnread:
			m.goNextUnread()
		case hitChat:
			m.openMasterChat()
		case hitHealth: // its label shows and F5 opens (busmon-kanban §7.2)
			return tea.Batch(m.setHover(s.hit, s.x, s.row), m.push(page{kind: ovHealth}))
		case hitBus, hitDispatch, hitMissions: // the label, for terminals without motion reports
			return m.setHover(s.hit, s.x, s.row)
		case hitProvider:
			return m.showHover(hoverTarget{hit: s.hit, x: s.x, y: l.Header.Y + s.row, key: s.key})
		}
		return nil
	}
	return nil
}

// forYouHas says For you lists a row ok accepts.
func (m *Model) forYouHas(ok func(attentionItem) bool) bool {
	return slices.ContainsFunc(m.forYou, ok)
}
