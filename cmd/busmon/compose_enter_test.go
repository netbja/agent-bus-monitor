package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// board-plan-k K4 (busmon-kanban §9 deferred keys; the person's Q4, option
// 2): Enter sends in the compose window, unless input.enter_sends is off;
// Alt+Enter and Ctrl+J insert a new line; Ctrl+S always sends; keys that
// arrive as a paste never send.

var (
	kAltEnter = tea.Key{Code: tea.KeyEnter, Mod: tea.ModAlt}
	kCtrlJ    = tea.Key{Code: 'j', Mod: tea.ModCtrl}
)

// enterShell is the fixture shell with a writer, input.enter_sends as on.
func enterShell(t *testing.T, on bool) (Model, *fakeWriter) {
	t.Helper()
	pinLocal(t)
	fw := &fakeWriter{}
	cfg := shellConfig{w: fw}
	cfg.settings.EnterSends = on
	setEnterSends(on)
	t.Cleanup(func() { setEnterSends(false) })
	m := shellWith(t, 140, 40, cfg, false)
	stepInputs(t)
	m = typeText(t, keys(t, m, 'I'), "@cod") // the agent selector, its filter
	m = keys(t, m, kEnter)
	if c := m.ui.compose; c == nil || c.focus != chatCompose || c.recipient() != "coder" {
		t.Fatalf("not in the text to coder: %+v", c)
	}
	return m, fw
}

// inputStep is the time between two inputs: a person's keys by default, 0
// inside a burst (keys as a paste reach busmon together).
var inputStep = 100 * time.Millisecond

// stepInputs makes inputClock advance inputStep at each input.
func stepInputs(t *testing.T) {
	at := shellNow
	inputClock = func() time.Time { at = at.Add(inputStep); return at }
	t.Cleanup(func() { inputClock, inputStep = time.Now, 100*time.Millisecond })
}

// burst presses ks as one burst: each key's command is kept, none run, as
// when the keys reach Update before any 50 ms tick, all at once.
func burst(t *testing.T, m Model, cmds *[]tea.Cmd, ks ...any) Model {
	t.Helper()
	defer func() { inputStep = 100 * time.Millisecond }()
	for i, k := range ks {
		if i == 1 { // the burst's first key comes a person's step after the last input
			inputStep = 0
		}
		var msg tea.Msg
		switch k := k.(type) {
		case rune:
			msg = tea.KeyPressMsg(tea.Key{Code: k, Text: string(k)})
		case tea.Key:
			msg = tea.KeyPressMsg(k)
		case string:
			msg = tea.PasteMsg{Content: k}
		}
		next, cmd := m.Update(msg)
		m = next.(Model)
		*cmds = append(*cmds, cmd)
	}
	return m
}

// fire runs cmds in order and feeds back the deferred keys' ticks and the
// sends' outcomes (the rest is left behind).
func fire(t *testing.T, m Model, cmds []tea.Cmd) Model {
	t.Helper()
	for _, c := range cmds {
		for _, msg := range runAll(t, c, 200*time.Millisecond) {
			switch msg.(type) {
			case deferTickMsg, runTickMsg, sendResultMsg:
				next, more := m.Update(msg)
				m = fire(t, next.(Model), []tea.Cmd{more})
			}
		}
	}
	return m
}

func TestEnterSends(t *testing.T) {
	m, fw := enterShell(t, true)
	var cmds []tea.Cmd
	m = burst(t, typeText(t, m, "hello"), &cmds, kEnter)
	if len(fw.sent) != 0 || m.ui.compose.area.value() != "hello" {
		t.Fatalf("Enter acted at once: sent %q, text %q", fw.sent, m.ui.compose.area.value())
	}
	m = fire(t, m, cmds)
	if !slices.Equal(fw.sent, []string{"cmd coder hello"}) {
		t.Fatalf("sent %q", fw.sent)
	}
}

// para1\r\rpara2\r as keys: two new lines, the last Enter text too; the
// person's next Enter, once the run ended, sends.
func TestKeysPastedNeverSend(t *testing.T) {
	m, fw := enterShell(t, true)
	var cmds []tea.Cmd
	m = burst(t, m, &cmds, 'a', 'b', kEnter, kEnter, 'c', 'd', kEnter)
	if p := m.ui.compose.footHint(); !strings.Contains(p, "pasted as keys") {
		t.Errorf("no run hint while the keys arrive: %q", p)
	}
	m = fire(t, m, cmds)
	if got := m.ui.compose.area.value(); got != "ab\n\ncd\n" || len(fw.sent) != 0 {
		t.Fatalf("text %q, sent %q", got, fw.sent)
	}
	cmds = nil
	m = fire(t, burst(t, m, &cmds, kEnter), cmds)
	if !slices.Equal(fw.sent, []string{"cmd coder ab\n\ncd"}) {
		t.Fatalf("the Enter after the run: sent %q", fw.sent)
	}
}

// security r1: a line pasted as keys whose last key is its newline never
// sends: keys that arrive together are a run from the second one.
func TestALinePastedAsKeysWithItsNewlineNeverSends(t *testing.T) {
	m, fw := enterShell(t, true)
	var cmds []tea.Cmd
	m = fire(t, burst(t, m, &cmds, 'l', 's', ' ', '-', 'l', kEnter), cmds)
	if got := m.ui.compose; got == nil || got.area.value() != "ls -l\n" || len(fw.sent) != 0 {
		t.Fatalf("sent %q, compose %+v", fw.sent, got)
	}
	cmds = nil
	m = fire(t, burst(t, m, &cmds, kEnter), cmds)
	if !slices.Equal(fw.sent, []string{"cmd coder ls -l"}) {
		t.Fatalf("the person's Enter after it: sent %q", fw.sent)
	}
}

// codex r1: a bracketed paste's start turns a pending Enter into text, even
// when its body comes after the Enter's tick.
func TestAPasteStartTurnsAPendingEnterIntoText(t *testing.T) {
	m, fw := enterShell(t, true)
	var cmds []tea.Cmd
	m = burst(t, typeText(t, m, "before"), &cmds, kEnter)
	next, cmd := m.Update(tea.PasteStartMsg{})
	m, cmds = next.(Model), append(cmds, cmd)
	m = fire(t, m, cmds) // the Enter's tick, before the body
	if len(fw.sent) != 0 {
		t.Fatalf("sent before the paste's body: %q", fw.sent)
	}
	next, cmd = m.Update(tea.PasteMsg{Content: "body"})
	m = fire(t, next.(Model), []tea.Cmd{cmd})
	if got := m.ui.compose.area.value(); got != "before\nbody" || len(fw.sent) != 0 {
		t.Fatalf("text %q, sent %q", got, fw.sent)
	}
}

// A Tab inside a run is four spaces, never a focus move; alone it is the
// chat's next state (C5), the recipient and the text unchanged.
func TestTabInARunIsText(t *testing.T) {
	m, _ := enterShell(t, true)
	var cmds []tea.Cmd
	m = fire(t, burst(t, m, &cmds, 'x', kTab, 'y'), cmds)
	if c := m.ui.compose; c.area.value() != "x    y" || c.focus != chatCompose {
		t.Fatalf("text %q, state %v", c.area.value(), c.focus)
	}
	cmds = nil
	m = fire(t, burst(t, m, &cmds, kTab), cmds)
	if c := m.ui.compose; c.recipient() != "coder" || c.area.value() != "x    y" || c.chat != nil && c.focus != chatHistory && len(chatMessageKeys(c.chat)) > 0 {
		t.Fatalf("a Tab alone: state %v, recipient %q, text %q", c.focus, c.recipient(), c.area.value())
	}
}

// Alt+Enter and Ctrl+J insert a new line at once, whatever the setting.
func TestAltEnterAndCtrlJInsertANewLine(t *testing.T) {
	for _, on := range []bool{true, false} {
		m, fw := enterShell(t, on)
		var cmds []tea.Cmd
		m = fire(t, burst(t, m, &cmds, 'a', kAltEnter, 'b', kCtrlJ, 'c'), cmds)
		if got := m.ui.compose.area.value(); got != "a\nb\nc" || len(fw.sent) != 0 {
			t.Errorf("enter_sends %v: text %q, sent %q", on, got, fw.sent)
		}
	}
}

// Off: Enter is a new line at once, yes\r as keys sends nothing; Ctrl+S sends.
func TestEnterSendsOff(t *testing.T) {
	m, fw := enterShell(t, false)
	var cmds []tea.Cmd
	m = burst(t, m, &cmds, 'y', 'e', 's', kEnter)
	if got := m.ui.compose.area.value(); got != "yes\n" {
		t.Fatalf("text %q", got)
	}
	m = fire(t, m, cmds)
	if len(fw.sent) != 0 {
		t.Fatalf("sent %q", fw.sent)
	}
	cmds = nil
	m = fire(t, burst(t, m, &cmds, kCtrlS), cmds)
	if !slices.Equal(fw.sent, []string{"cmd coder yes"}) {
		t.Fatalf("Ctrl+S: sent %q", fw.sent)
	}
}

// Ctrl+S is not deferred: a pending Enter becomes text, the text is sent
// once, and the Enter's tick then sends nothing more.
func TestCtrlSWithAPendingEnter(t *testing.T) {
	m, fw := enterShell(t, true)
	var cmds []tea.Cmd
	m = fire(t, burst(t, typeText(t, m, "go"), &cmds, kEnter, kCtrlS), cmds)
	if !slices.Equal(fw.sent, []string{"cmd coder go"}) {
		t.Fatalf("sent %q", fw.sent)
	}
}

// A bracketed paste ending in a new line never sends, and is still on.
func TestABracketedPasteNeverSends(t *testing.T) {
	m, fw := enterShell(t, true)
	var cmds []tea.Cmd
	m = fire(t, burst(t, m, &cmds, "line one\nline two\n"), cmds)
	if len(fw.sent) != 0 || !strings.Contains(m.ui.compose.area.value(), "line two") {
		t.Fatalf("sent %q, text %q", fw.sent, m.ui.compose.area.value())
	}
	if m.View().DisableBracketedPasteMode {
		t.Fatal("bracketed paste is off")
	}
}

// Keys pasted with no bracketed paste seen this session: one hint, once,
// naming the setting; none after a bracketed paste was seen.
func TestBurstHintOnce(t *testing.T) {
	m, _ := enterShell(t, true)
	var cmds []tea.Cmd
	m = fire(t, burst(t, m, &cmds, 'a', kEnter, 'b'), cmds)
	if !strings.Contains(m.ui.flash, "input.enter_sends") {
		t.Fatalf("no hint after a burst: %q", m.ui.flash)
	}
	m.ui.flash = ""
	cmds = nil
	m = fire(t, burst(t, m, &cmds, 'c', kEnter, 'd'), cmds)
	if strings.Contains(m.ui.flash, "input.enter_sends") {
		t.Fatalf("the hint again: %q", m.ui.flash)
	}
	m2, _ := enterShell(t, true)
	cmds = nil
	m2 = fire(t, burst(t, m2, &cmds, "pasted", 'a', kEnter, 'b'), cmds)
	if strings.Contains(m2.ui.flash, "input.enter_sends") {
		t.Fatalf("a hint after a bracketed paste was seen: %q", m2.ui.flash)
	}
}

// The window's hints and the placeholder follow the setting.
func TestEnterHintsFollowTheSetting(t *testing.T) {
	for on, want := range map[bool]string{true: "Enter send", false: "Ctrl+S send"} {
		m, _ := enterShell(t, on)
		if g := strings.Join(strings.Fields(m.grid().plain()), " "); !strings.Contains(g, want) {
			t.Errorf("enter_sends %v: no %q in\n%s", on, want, m.grid().plain())
		}
	}
}

// The setting: a Bool, on by default, read by busmon.
func TestEnterSendsSetting(t *testing.T) {
	k, ok := config.Lookup("input.enter_sends")
	if !ok || k.Kind != config.Bool || k.Default != true || !strings.Contains(k.ReadBy, "busmon") {
		t.Fatalf("input.enter_sends: %+v %v", k, ok)
	}
}
