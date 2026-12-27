package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// ui-ctrl-l (the person, 1798395307989-0): Ctrl+L empties what is being
// typed, whole; the thread stays and nothing is sent.

var kCtrlL = tea.Key{Code: 'l', Mod: tea.ModCtrl}

// The chat: a draft of several lines goes whole, wherever the cursor is; the
// thread, the recipient and the window stay, nothing is sent.
func TestCtrlLEmptiesTheChatDraft(t *testing.T) {
	f := &fakeWriter{}
	m := recallChat(t, f)
	m = keys(t, typeText(t, m, "first line"), kEnter)
	m = keys(t, typeText(t, m, "second line"), kEnter)
	m = keys(t, typeText(t, m, "third"), kUp, kLeft)
	if got := text(m); got != "first line\nsecond line\nthird" {
		t.Fatalf("the draft: %q", got)
	}
	m, cmd := pressCmd(t, m, kCtrlL)
	m = chatRun(t, m, cmd)
	c := m.ui.compose
	if c == nil || text(m) != "" || c.area.cur != 0 {
		t.Fatalf("after Ctrl+L: %+v", c)
	}
	if c.recipient() != "coder" || c.focus != chatCompose {
		t.Errorf("recipient %q, state %v", c.recipient(), c.focus)
	}
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "run the suite") || !strings.Contains(pane, "on it") {
		t.Errorf("the thread is not on screen any more:\n%s", pane)
	}
	if len(f.sent) != 0 {
		t.Errorf("sent %q", f.sent)
	}
	if m = typeText(t, m, "new"); text(m) != "new" {
		t.Errorf("typed after: %q", text(m))
	}
}

// A pasted block goes with its placeholder; one Ctrl+Z brings the draft back,
// the block whole.
func TestCtrlLTakesAPastedBlockAndUndoBringsItBack(t *testing.T) {
	m := composeWith(t, "see ")
	m = step(t, m, tea.PasteMsg{Content: "one\ntwo\nthree"})
	m = typeText(t, m, " ok")
	want := "see one\ntwo\nthree ok"
	if text(m) != want || len(m.ui.compose.area.spans) != 1 {
		t.Fatalf("the draft: %q, %d placeholders", text(m), len(m.ui.compose.area.spans))
	}
	m = keys(t, m, kCtrlL)
	if a := &m.ui.compose.area; text(m) != "" || len(a.text) != 0 || len(a.spans) != 0 {
		t.Fatalf("after Ctrl+L: %q shown %q, %d placeholders", text(m), string(a.text), len(a.spans))
	}
	m = keys(t, m, kCtrlZ)
	if text(m) != want || len(m.ui.compose.area.spans) != 1 {
		t.Fatalf("after Ctrl+Z: %q, %d placeholders", text(m), len(m.ui.compose.area.spans))
	}
}

// A selection goes with the text: the next letter is plain text.
func TestCtrlLEndsASelection(t *testing.T) {
	m := keys(t, composeWith(t, "hello"), tea.Key{Code: tea.KeyLeft, Mod: tea.ModShift}, kCtrlL)
	if text(m) != "" || selected(m) != "" || m.ui.compose.area.mark {
		t.Fatalf("after Ctrl+L: %q, selected %q", text(m), selected(m))
	}
}

// A pasted image is its path in the text: it goes with it, and pasting the
// same image again puts it back. The attached row (the chip) and the mode are
// not typed: they stay.
func TestCtrlLAndAttachments(t *testing.T) {
	m := composeWith(t, "look ")
	img := pastedImageMsg{path: "/tmp/a/20261227-120000-0badc0de.png", hash: "h1"}
	m = step(t, m, img)
	if !strings.Contains(text(m), img.path) {
		t.Fatalf("no path in %q", text(m))
	}
	m.ui.compose.setChip(&contextChip{ctx: "pr:841", label: "PR #841"})
	m = keys(t, m, kCtrlN, kCtrlL)
	c := m.ui.compose
	if text(m) != "" {
		t.Fatalf("after Ctrl+L: %q", text(m))
	}
	if c.chip == nil || c.mode != bus.IntentQuestion {
		t.Errorf("chip %+v, mode %q: want both kept", c.chip, c.mode)
	}
	img.dup = true
	if m = step(t, m, img); !strings.Contains(text(m), img.path) {
		t.Errorf("the image pasted again is not in %q (%s)", text(m), m.ui.flash)
	}
}

// On an empty text it does nothing, and adds no step to undo.
func TestCtrlLOnAnEmptyText(t *testing.T) {
	m := keys(t, composeWith(t, "abc"), kCtrlL, kCtrlL, kCtrlZ)
	if text(m) != "abc" {
		t.Fatalf("one Ctrl+Z after two Ctrl+L: %q", text(m))
	}
}

// input.enter_sends: an Enter still pending when Ctrl+L comes is text, and
// goes with the rest; its late tick sends nothing.
func TestCtrlLDropsAPendingEnter(t *testing.T) {
	f := &fakeWriter{}
	m := recallChat(t, f)
	m.cfg.settings.EnterSends = true
	setEnterSends(true)
	t.Cleanup(func() { setEnterSends(false) })
	m = keys(t, typeText(t, m, "not this"), kEnter)
	p := m.ui.compose.pend
	if p == nil {
		t.Fatal("Enter is not pending")
	}
	m = keys(t, m, kCtrlL)
	m = stepCmd(t, m, deferTickMsg{p.seq})
	if text(m) != "" || len(f.sent) != 0 {
		t.Fatalf("text %q, sent %q", text(m), f.sent)
	}
}

// The emptied draft stays empty when the window is closed and opened again.
func TestCtrlLEmptiesTheKeptDraft(t *testing.T) {
	m := chatShell(t, 140, 45, &fakeWriter{}, t.TempDir())
	m = typeText(t, openChat(t, m, "coder"), "old words")
	m = keys(t, m, kEsc) // the draft is kept
	m = openChat(t, m, "coder")
	if text(m) != "old words" {
		t.Fatalf("the kept draft: %q", text(m))
	}
	m = keys(t, m, kCtrlL, kEsc)
	if m = openChat(t, m, "coder"); text(m) != "" {
		t.Fatalf("the draft came back: %q", text(m))
	}
}

// The @ popup: the text goes, and the popup with it.
func TestCtrlLClosesTheFilePopup(t *testing.T) {
	m := typeText(t, composeWith(t, "read "), "@do")
	if m.ui.compose.at == nil {
		t.Fatal("no popup")
	}
	if m = keys(t, m, kCtrlL); text(m) != "" || m.ui.compose.at != nil {
		t.Fatalf("after Ctrl+L: %q, popup %+v", text(m), m.ui.compose.at)
	}
}

// The window's other uses: an ask's free answer, an idea, a memory.
func TestCtrlLInTheOtherWindows(t *testing.T) {
	t.Run("answer", func(t *testing.T) {
		m := fixtureShell(t, 140, 40)
		m.openAnswerCompose(m.snap.asks[0], m.snap.asks[0].Questions[0], "")
		m = keys(t, typeText(t, m, "maybe"), kCtrlL)
		if c := m.ui.compose; c == nil || c.kind != composeAnswer || text(m) != "" {
			t.Fatalf("after Ctrl+L: %+v", c)
		}
	})
	t.Run("idea", func(t *testing.T) {
		m, _ := ideasShell(t, "charlie")
		m = keys(t, typeText(t, keys(t, m, kF6, 'a'), "an idea"), kCtrlL)
		if c := m.ui.compose; c == nil || c.kind != composeIdea || text(m) != "" {
			t.Fatalf("after Ctrl+L: %+v", c)
		}
	})
	t.Run("memory", func(t *testing.T) {
		m := keys(t, memShell(t, memStore(t)), kDown, 'a')
		m = keys(t, typeText(t, m, "words"), kCtrlL)
		if c := m.ui.compose; c == nil || c.kind != composeMemory || text(m) != "" {
			t.Fatalf("after Ctrl+L: %+v", c)
		}
	})
}

// The one-line input: the message, Activity's filter and the palette's line,
// whole from any place of the cursor; the line keeps the keyboard, its kept
// draft is empty too.
func TestCtrlLEmptiesTheLine(t *testing.T) {
	fw := &fakeWriter{}
	open := func() Model { return shellWith(t, 140, 40, shellConfig{w: fw}, false) }
	for _, c := range []struct {
		name string
		open []any
		text string
		kind lineKind
	}{
		{"message", []any{'i'}, "@coder review lot 2", lineMessage},
		{"filter", []any{'3', 'f'}, "coder", lineFilter},
		{"palette", []any{'/'}, "hea", lineMessage},
	} {
		m := typeText(t, keys(t, open(), c.open...), c.text)
		if m.ui.line != c.kind || !strings.HasSuffix(m.ui.edit, c.text) {
			t.Fatalf("%s: line %v %q", c.name, m.ui.line, m.ui.edit)
		}
		m = keys(t, m, kLeft, kLeft, kCtrlL)
		if m.ui.line != c.kind || lineShown(m) != "|" {
			t.Errorf("%s: after Ctrl+L line %v %q", c.name, m.ui.line, lineShown(m))
		}
		if c.name == "message" {
			if m = keys(t, m, kEsc, 'i'); m.ui.edit != "" {
				t.Errorf("the draft came back: %q", m.ui.edit)
			}
		}
	}
	if len(fw.sent) != 0 {
		t.Errorf("sent %q", fw.sent)
	}
}

// The Board drawer's reply box is the same line.
func TestCtrlLEmptiesTheReplyBox(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	m.selectCardKey("task:acl-sync-3")
	m = keys(t, typeText(t, keys(t, m, 'r'), "on it"), kCtrlL)
	if m.ui.line != lineNowReply || m.ui.edit != "" {
		t.Fatalf("after Ctrl+L: line %v %q", m.ui.line, m.ui.edit)
	}
}

// The agent selector: its filter goes, every agent is listed again, and the
// draft behind it is untouched.
func TestCtrlLEmptiesTheSelectorsFilter(t *testing.T) {
	m := chatShell(t, 140, 40, &fakeWriter{}, t.TempDir())
	m = keys(t, typeText(t, openChat(t, m, "coder"), "my draft"), kCtrlA)
	all := len(m.chatPickRows(m.ui.compose))
	m = typeText(t, m, "fore")
	if n := len(m.chatPickRows(m.ui.compose)); n >= all {
		t.Fatalf("the filter keeps %d of %d", n, all)
	}
	m = keys(t, m, kCtrlL)
	c := m.ui.compose
	if c.focus != chatPick || c.agentQ != "" || len(m.chatPickRows(c)) != all {
		t.Fatalf("state %v, filter %q, %d rows of %d", c.focus, c.agentQ, len(m.chatPickRows(c)), all)
	}
	if text(m) != "my draft" {
		t.Errorf("the draft: %q", text(m))
	}
}

// A message selected in the thread has the keyboard, not the text: the key
// clears neither.
func TestCtrlLInHistoryClearsNothing(t *testing.T) {
	m := keys(t, typeText(t, recallChat(t, &fakeWriter{}), "my draft"), kTab)
	if m.ui.compose.focus != chatHistory {
		t.Fatalf("state %v", m.ui.compose.focus)
	}
	n := len(m.ui.compose.chat.entries)
	m = keys(t, m, kCtrlL)
	if text(m) != "my draft" || len(m.ui.compose.chat.entries) != n {
		t.Fatalf("draft %q, %d entries of %d", text(m), len(m.ui.compose.chat.entries), n)
	}
}

// One meaning per mode, in the help everywhere; the line's footer names it, the
// chat's has no room for it at 120 columns (TestChatFooter), as for ctrl+z.
func TestCtrlLIsShownAndBoundOnce(t *testing.T) {
	for mode, foot := range map[Mode]bool{ModeCompose: false, ModeInput: true, ModeFilter: true, ModeChatPick: false} {
		var got []Action
		for _, b := range bindings(mode) {
			if b.match != nil && b.match(Key{Code: keyCtrlL}) {
				got = append(got, b.Act)
				if b.Help == "" || (b.Hint != "") != foot {
					t.Errorf("mode %v: hint %q, help %q", mode, b.Hint, b.Help)
				}
			}
		}
		if !slices.Equal(got, []Action{ActClearText}) {
			t.Errorf("mode %v: Ctrl+L is %v", mode, got)
		}
	}
	m := keys(t, shellWith(t, 140, 40, shellConfig{}, false), 'i')
	if s := screen(m); !strings.Contains(s, "^L clear") && !strings.Contains(s, "Ctrl+L clear") {
		t.Errorf("the line's footer does not name the key:\n%s", s)
	}
}
