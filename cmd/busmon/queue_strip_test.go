package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// busmon-queue-triage §3: the queue strip replaces the shell's two badges.

func stripHeader(q queueStrip) headerData {
	return headerData{project: "p", health: health{ok: true}, shell: true, strip: q, now: hdrNow}
}

// segOf is the segment of l whose text contains s.
func segOf(l Line, s string) (Seg, bool) {
	for _, g := range l {
		if strings.Contains(g.Text, s) {
			return g, true
		}
	}
	return Seg{}, false
}

// board-redesign §4.2: decide + merge are one count, "◆ N for you".
func TestStripChipsOrderWordsAndRoles(t *testing.T) {
	q := queueStrip{decide: 2, merge: 1, unread: 3}
	wide := headerRows(stripHeader(q), 160, TierWide, 2)[0]
	text := wide.text()
	y, u := strings.Index(text, GlyphGate+" 3 for you"), strings.Index(text, GlyphUnread+" 3 unread")
	if y < 0 || u < 0 || y > u {
		t.Fatalf("wide chips missing or out of order (for you, unread): %q", text)
	}
	for s, want := range map[string]Role{"3 for you": RoleAttention, "3 unread": RoleAttention} {
		if g, ok := segOf(wide, s); !ok || g.Role != want {
			t.Fatalf("chip %q role = %v, want %v", s, g.Role, want)
		}
	}
	if strings.Contains(text, "decision") || strings.Contains(text, "merge") {
		t.Fatalf("a decide or merge chip is still drawn: %q", text)
	}
	for _, tier := range []Tier{TierMedium, TierNarrow} {
		w := map[Tier]int{TierMedium: 100, TierNarrow: 60}[tier]
		got := headerRows(stripHeader(q), w, tier, 2)[0].text()
		if !strings.Contains(got, GlyphGate+"3  "+GlyphUnread+" 3") {
			t.Fatalf("tier %d: compact chips, gap 2: %q", tier, got)
		}
	}
	none := headerRows(stripHeader(queueStrip{unread: 3}), 160, TierWide, 2)[0].text()
	if strings.Contains(none, GlyphGate) || !strings.Contains(none, GlyphUnread+" 3 unread") {
		t.Fatalf("a chip at 0 is not drawn: %q", none)
	}
}

// §4.2: the header's count is master's chat's open cards, and its click is
// the chat on master at the oldest of them.
func TestHeaderCountIsTheInbox(t *testing.T) {
	m := keys(t, inboxAway(t), '2') // the chip is drawn off the Board (board-v3-plan §3.4)
	q := m.headerData().strip
	if n := len(m.inboxOpen()); n != 3 || q.decide+q.merge != n {
		t.Fatalf("count %d (decide %d, merge %d), open cards %d, want 3", q.decide+q.merge, q.decide, q.merge, n)
	}
	x, y := chipX(t, m, hitInbox)
	m = clickAt(t, m, x, y)
	if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "master" {
		t.Fatalf("the click is not the chat on master: %+v", c)
	}
	if l := focusedCard(m); !strings.Contains(l, "master · request (1/") {
		t.Fatalf("focused card in view %q, want the oldest", l)
	}
}

// chipX is the column of the strip chip hit at header row 0.
func chipX(t *testing.T, m Model, hit headerHit) (int, int) {
	t.Helper()
	_, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
	for _, s := range spans {
		if s.hit == hit {
			return s.x + s.w/2, m.layout.Header.Y + s.row
		}
	}
	t.Fatalf("no header span for hit %d: %+v", hit, spans)
	return 0, 0
}

func stripFixture(t *testing.T) Model {
	t.Helper()
	m := rowsFixture(t, false, false)
	s := m.snap
	s.guardian = tourGuardian()
	s.mergeQ.Items[0].Mergeable = true // the person's m may merge it: For you's, the merge chip's (busmon-kanban §3.4)
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	return keys(t, m, '2') // the "for you" chip is drawn off the Board, whose banner says the count (board-v3-plan §3.4)
}

func TestHeaderChipClicks(t *testing.T) {
	t.Run("for you", func(t *testing.T) {
		m := stripFixture(t)
		m.focusPanel(PanelAgents)
		m.refresh()
		x, y := chipX(t, m, hitInbox)
		m = clickAt(t, m, x, y)
		if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "master" {
			t.Fatalf("for you: not the chat on master: %+v", c)
		}
	})
	t.Run("unread", func(t *testing.T) {
		m := stripFixture(t)
		first, _ := m.feed.unread.next(m.feed.feed)
		if first.ev.Kind != "notify" {
			t.Fatalf("fixture: the oldest unread is %+v", first.ev)
		}
		x, y := chipX(t, m, hitUnread)
		m = clickAt(t, m, x, y)
		if top := m.rd.top(); top == nil || top.ev.ID != first.ev.ID || !m.ui.filter.empty() { // a notice has no chat: its page (dev-review §C 3)
			t.Fatalf("unread: page %+v, filter %q", top, m.ui.filter.raw)
		}
	})
	t.Run("health", func(t *testing.T) {
		m := stripFixture(t)
		x, y := chipX(t, m, hitHealth)
		m = clickAt(t, m, x, y)
		if !m.rd.open() || m.rd.top().kind != ovHealth {
			t.Fatalf("health pill: F5's page, got open=%v", m.rd.open())
		}
	})
	t.Run("a chip closes the reader first", func(t *testing.T) {
		m := stripFixture(t)
		m = keys(t, m, tea.Key{Code: tea.KeyF5})
		if !m.rd.open() {
			t.Fatal("F5 did not open")
		}
		x, y := chipX(t, m, hitInbox)
		m = clickAt(t, m, x, y)
		if c := m.ui.compose; m.rd.open() || c == nil || c.chat == nil {
			t.Fatalf("reader open=%v compose %+v", m.rd.open(), c)
		}
	})
	t.Run("not a chip", func(t *testing.T) {
		m := stripFixture(t)
		focus := m.ui.focus
		m = clickAt(t, m, 1, m.layout.Header.Y) // the project name
		if m.rd.open() || m.ui.focus != focus {
			t.Fatalf("a click on the project did something: open=%v focus %v", m.rd.open(), m.ui.focus)
		}
		x, y := chipX(t, m, hitHealth)
		if m.layout.Header.H < 2 {
			t.Fatalf("header %d rows", m.layout.Header.H)
		}
		m = clickAt(t, m, x, y+1) // row 1, under the health pill
		if m.rd.open() || m.ui.focus != focus {
			t.Fatalf("a click under the pill did something: open=%v focus %v", m.rd.open(), m.ui.focus)
		}
	})
}

// Each span covers exactly its chip's drawn text, at every tier.
func TestHeaderSpansCoverTheirChips(t *testing.T) {
	for _, w := range []int{140, 100, 60} {
		m := rowsFixture(t, false, false)
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 40})
		s := m.snap
		s.guardian = tourGuardian()
		m = step(t, m, pollMsg{snap: s, at: shellNow})
		m = keys(t, m, '2') // every chip drawn: the Board's banner takes the "for you" one (board-v3-plan §3.4)
		d := m.headerData()
		chips := map[headerHit]string{}
		for _, c := range stripChips(d.strip, d.icons, w >= wideMinWidth) {
			chips[c.hit] = c.line.text()
		}
		chips[hitHealth] = guardianSeg(d.guardian, w).text()
		n := len(chips)
		// The services' items carry their hover labels (busmon-kanban §7.2).
		compact := w < 80
		chips[hitBus] = healthSeg(d.health, d.now, compact).text()
		chips[hitDispatch] = dispatchSeg(d.dispatch, compact).text()
		chips[hitMissions] = missionsSegOf(d.missions, d.missionsArmed, d.run, compact, "").text()
		_, spans := headerLayout(d, m.width, m.layout.Tier, m.layout.Header.H)
		strip := 0
		for _, sp := range spans {
			if !labelled(sp.hit) || sp.hit == hitHealth {
				strip++
			}
		}
		if strip != n {
			t.Fatalf("width %d: %d spans for %d chips: %+v", w, strip, n, spans)
		}
		for _, sp := range spans {
			row := []rune(m.grid().rowText(m.layout.Header.Y + sp.row))
			if got := string(row[sp.x : sp.x+sp.w]); got != chips[sp.hit] {
				t.Fatalf("width %d: span %+v covers %q, want %q", w, sp, got, chips[sp.hit])
			}
		}
	}
}

func TestTourHeaderPageShowsTheStrip(t *testing.T) {
	if tourVersion < 9 {
		t.Fatalf("tourVersion %d: the header page changed, bump it", tourVersion)
	}
	for _, p := range tourBook {
		if p.title != "The header" {
			continue
		}
		if p.since < 9 {
			t.Fatalf("the header page's since = %d, want at least 9 so it is seen again", p.since)
		}
		var text string
		for _, b := range p.blocks {
			for _, r := range b.rows {
				text += r.label("charlie").text() + " "
				for _, d := range r.desc {
					text += d.text + " "
				}
				text += "\n"
			}
		}
		for _, want := range []string{GlyphGate + "3  " + GlyphUnread + " 3", GlyphGate + " the open cards in master's chat", GlyphUnread + " unread"} {
			if !strings.Contains(text, want) {
				t.Fatalf("the header page lacks %q:\n%s", want, text)
			}
		}
		return
	}
	t.Fatal("no header page")
}
