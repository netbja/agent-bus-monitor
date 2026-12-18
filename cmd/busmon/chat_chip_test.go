package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// board-plan K2 (refinements §7): c on a card puts the card's chip above
// the chat's input, "⌗ task · agent · column · last step"; ⌫ on an empty
// input or a click on its ✕ removes it; what is sent is only the
// <kind>:<id>, never the chip's words.

const chipCard = "task:busmon-charm-b" // coder's, In progress

// chipRow is the screen's row holding the card chip's mark, "" none.
func chipRow(m Model) (string, int) {
	for y, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(l, GlyphChipCard+" ") {
			return l, y
		}
	}
	return "", -1
}

// openCardChat selects key on the Board and presses c.
func openCardChat(t *testing.T, key string) (Model, *fakeWriter) {
	t.Helper()
	m, fw := boardShell(t, 160, 45, nil)
	if !m.selectCardKey(key) {
		t.Fatalf("no card %s", key)
	}
	m = press(t, m, 'c')
	if m.ui.compose == nil || m.ui.compose.to.value() != "@coder" {
		t.Fatalf("c: %+v", m.ui.compose)
	}
	return m, fw
}

func TestBoardCPutsTheCardChipAboveTheInput(t *testing.T) {
	pinLocal(t)
	m, fw := openCardChat(t, chipCard)
	cm := m.ui.compose
	if cm.chip == nil || cm.chip.ctx != chipCard {
		t.Fatalf("the chip: %+v", cm.chip)
	}
	row, y := chipRow(m)
	if !strings.Contains(row, GlyphChipCard+" busmon-charm-b · coder · In progress · ") || !strings.Contains(row, GlyphRemove) {
		t.Fatalf("the chip's row %q\n%s", row, screen(m))
	}
	_, _, _, in := m.chatZones(cm)
	if y != in.Y-2 { // above the composer's box (chat-ui-v2-plan C4)
		t.Fatalf("the chip at row %d, the input at %d:\n%s", y, in.Y, screen(m))
	}
	if rows := strings.Split(screen(m), "\n"); !strings.Contains(rows[y-1], "────") {
		t.Fatalf("the rule is not above the chip (it took the rule's row?):\n%s", screen(m))
	}
	if cm.area.lead != 0 {
		t.Fatalf("a card chip leads the text: lead %d", cm.area.lead)
	}
	m = sendCompose(t, typeText(t, m, "go"))
	got := sentBy(fw)
	if !strings.Contains(got, " go ") || !strings.HasSuffix(got, "context="+chipCard) {
		t.Fatalf("sent %q", got)
	}
	for _, w := range []string{GlyphChipCard, "In progress", "busmon-charm-b ·"} {
		if strings.Contains(got, w) {
			t.Fatalf("the chip's words %q went out: %q", w, got)
		}
	}
}

// ⌫ removes the chip only on an empty input: with text it deletes text.
func TestCardChipBackspaceOnEmptyInput(t *testing.T) {
	pinLocal(t)
	m, fw := openCardChat(t, chipCard)
	m = typeText(t, m, "a")
	m = keys(t, m, tea.Key{Code: tea.KeyHome}, kBackspce)
	if m.ui.compose.chip == nil || m.ui.compose.area.value() != "a" {
		t.Fatalf("⌫ at the start of a text: chip %v text %q", m.ui.compose.chip, m.ui.compose.area.value())
	}
	m = keys(t, m, tea.Key{Code: tea.KeyEnd}, kBackspce)
	if m.ui.compose.chip == nil || m.ui.compose.area.value() != "" {
		t.Fatalf("⌫ deleting the text: chip %v text %q", m.ui.compose.chip, m.ui.compose.area.value())
	}
	m = keys(t, m, kBackspce)
	if m.ui.compose.chip != nil {
		t.Fatal("⌫ on an empty input kept the chip")
	}
	if row, _ := chipRow(m); row != "" {
		t.Fatalf("the chip still drawn: %q", row)
	}
	m = sendCompose(t, typeText(t, m, "go"))
	if got := sentBy(fw); strings.Contains(got, "context=task:") {
		t.Fatalf("a removed chip was sent: %q", got)
	}
}

// A click on the chip's ✕ removes it; a click elsewhere on its row does not.
func TestCardChipCrossClick(t *testing.T) {
	pinLocal(t)
	m, _ := openCardChat(t, chipCard)
	row, y := chipRow(m)
	x := strings.Index(row, GlyphChipCard) // bytes before it are one cell each: borders and spaces are not, count runes
	x = len([]rune(row[:x]))
	m = step(t, m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.ui.compose == nil || m.ui.compose.chip == nil {
		t.Fatal("a click on the chip's mark removed it")
	}
	cx := len([]rune(row[:strings.LastIndex(row, GlyphRemove)]))
	m = step(t, m, tea.MouseClickMsg{X: cx, Y: y, Button: tea.MouseLeft})
	if m.ui.compose == nil || m.ui.compose.chip != nil {
		t.Fatalf("a click on ✕: %+v", m.ui.compose)
	}
}

// A card whose name is no valid context gets no chip: nothing is attached
// that could not be sent (the hostile name of TestBoardCAndWPrefill).
func TestBoardCNoChipForAnInvalidContext(t *testing.T) {
	pinLocal(t)
	m, _ := openCardChat(t, "task:"+hostileTask)
	if m.ui.compose.chip != nil {
		t.Fatalf("chip %+v", m.ui.compose.chip)
	}
}

// The chip's words are agent-written: a hostile owner, state or phrase is
// drawn inert, on one line; the context stays the card's key alone.
func TestCardChipWordsInert(t *testing.T) {
	c := boardCard{Col: boardInProgress, Owner: "co\x1b[2Jder", Row: nowRow{Key: "task:parser", Subject: "parser",
		State: "accepted\n‮evil", Phrase: "step\x1b]8;;x\x07 two"}}
	ch, ok := cardChip(c)
	if !ok || ch.ctx != "task:parser" {
		t.Fatalf("chip %+v ok %v", ch, ok)
	}
	if !strings.HasPrefix(ch.card, "parser · ") || !strings.Contains(ch.card, " · In progress · ") {
		t.Fatalf("the chip's words %q", ch.card)
	}
	for _, r := range ch.card {
		if r == '\n' || r == '\r' || removedControl(r) {
			t.Fatalf("the chip's words hold %U: %q", r, ch.card)
		}
	}
}

// ⌫ that removes the chip takes the fast path (a field key) and still draws
// the full path's frame: the input moves down into the chip's row.
func TestCardChipBackspaceFrameEqualsTheFullPath(t *testing.T) {
	pinLocal(t)
	fast, _ := openCardChat(t, chipCard)
	full, _ := openCardChat(t, chipCard)
	full.cfg.fullPath = true
	fast.cache, full.cache = newViewCache(), newViewCache()
	_, _ = fast.View(), full.View()
	for i, k := range []tea.Key{kBackspce, {Code: 'x', Text: "x"}} {
		fast, full = step(t, fast, tea.KeyPressMsg(k)), step(t, full, tea.KeyPressMsg(k))
		if a, b := fast.View().Content, full.View().Content; a != b {
			t.Fatalf("key %d: the fast frame differs\nfast:\n%s\nfull:\n%s", i, fast.grid().plain(), full.grid().plain())
		}
	}
	if fast.ui.compose.chip != nil {
		t.Fatal("the chip stayed")
	}
	if fast.cache.refreshes >= full.cache.refreshes {
		t.Errorf("the fast twin refreshed %d times, the full %d: no fast path was tested", fast.cache.refreshes, full.cache.refreshes)
	}
}

// Ctrl+O with a request's page open under the window attaches its board entry, by
// the page's key alone (board-redesign-4: the For you panel that read it
// went), not the Board card selected under the page.
func TestComposeContextAttachesThePageUnderTheWindow(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	if !m.selectCardKey(chipCard) {
		t.Fatalf("no card %s", chipCard)
	}
	const other = "fx-width"                           // another task's request
	m.push(page{kind: ovRequest, key: "req:" + other}) // its page, as v opens it
	m.openMessageCompose("", "coder")                  // the window over the page
	m = keys(t, m, kCtrlO)
	if c := m.ui.compose; c == nil || c.chip == nil || c.chip.ctx != "board:"+other {
		t.Fatalf("Ctrl+O over %s's page: chip %+v", other, m.ui.compose.chip)
	}
}
