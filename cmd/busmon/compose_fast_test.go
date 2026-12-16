package main

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// compose-input-latency step 1 (§4 A): a key that only edits the window's
// field runs no refresh and redraws nothing under the window; any other key
// takes the full path. Held by counters, never a clock (§7).

var (
	kCtrlZ = tea.Key{Code: 'z', Mod: tea.ModCtrl}
	kCtrlY = tea.Key{Code: 'y', Mod: tea.ModCtrl}
	kDel   = tea.Key{Code: tea.KeyDelete}
)

// fieldEditKeys are the allowlist's keys (§4 A: insert, delete, move,
// select, undo, redo), each on a window holding "hello world".
var fieldEditKeys = map[string]any{
	"letter": 'a', "non-ASCII": 'é', "enter in the text": kEnter, "backspace": kBackspce, "delete": kDel,
	"left": kLeftPlain, "right": kRight, "up": kUp, "down": kDown, "home": kHome, "end": kEnd, "pgup": kPgUp, "pgdn": kPgDn,
	"shift+left": kShiftLeft, "shift+end": kShiftEnd, "ctrl+z": kCtrlZ, "ctrl+y": kCtrlY,
}

// noFrame is a message after which the test draws no frame.
type noFrame struct{ msg tea.Msg }

// counted is the refreshes run and the bases built so far.
func counted(m Model) (int, int) { return m.cache.refreshes, m.cache.bases }

func TestFieldEditSkipsTheRefresh(t *testing.T) {
	pinLocal(t)
	for name, k := range fieldEditKeys {
		m := composeWith(t, "hello world")
		_ = m.View()
		r, b := counted(m)
		m = keys(t, m, k)
		_ = m.View()
		if r2, b2 := counted(m); r2 != r || b2 != b {
			t.Errorf("%s: refreshes %d→%d, bases %d→%d, want none", name, r, r2, b, b2)
		}
	}
	inTo := func(t *testing.T) Model { // the recipient field focused, its completions listed
		m := composeWith(t, "hello world")
		m = keys(t, m, kBacktab)
		if c := m.ui.compose; !c.onTo || len(m.toCompletionsOf(c)) == 0 {
			t.Fatalf("not in the recipient with its completions: onTo %v, %q", c.onTo, m.toCompletionsOf(c))
		}
		return m
	}
	for name, k := range map[string]any{"@ (its popup)": '@', "tab (the recipient)": kTab, "esc (close)": kEsc, "ctrl+n (the mode)": kCtrlN,
		"enter in the recipient": kEnter, "down on its completions": kDown, "up on its completions": kUp} {
		m := composeWith(t, "hello world")
		switch name {
		case "down on its completions", "up on its completions":
			m = inTo(t)
		case "enter in the recipient": // a name with no completion: Enter only leaves the field
			m = inTo(t)
			for range len(m.ui.compose.to.value()) {
				m = keys(t, m, kBackspce)
			}
			if m = keys(t, m, 'z', 'q'); len(m.toCompletionsOf(m.ui.compose)) != 0 {
				t.Fatalf("zq has completions: %q", m.toCompletionsOf(m.ui.compose))
			}
		}
		_ = m.View()
		r, b := counted(m)
		m = keys(t, m, k)
		_ = m.View()
		if r2, b2 := counted(m); r2 == r || b2 == b {
			t.Errorf("%s: refreshes %d→%d, bases %d→%d, want both raised (the full path)", name, r, r2, b, b2)
		}
	}
}

// The frame after a field edit is cell for cell the full path's (§6), over
// a sequence of every allowlisted key, a flash cleared by the first key, the
// recipient field, and a poll, a tail event and a resize between keys (a
// stale base is never shown).
func TestFieldEditFrameEqualsTheFullPath(t *testing.T) {
	pinLocal(t)
	// Two models built apart: a copy of one would share its compose window,
	// feed and caches, and the full twin's key would edit the fast one's
	// text too, hiding a fast path that drops or changes an edit (r2).
	fast, full := composeWith(t, "hello world"), composeWith(t, "hello world")
	full.cfg.fullPath = true // the twin: every key through refresh and a fresh base
	if fast.ui.compose == full.ui.compose || fast.feed == full.feed || fast.motion == full.motion {
		t.Fatal("the twins share state")
	}
	fast.cache, full.cache = newViewCache(), newViewCache()
	fast.ui.flash, full.ui.flash = "a flash the first key clears", "a flash the first key clears"
	_, _ = fast.View(), full.View() // the base kept with the flash on screen
	snap := shellFixture(shellNow)
	snap.board = map[string]bus.BoardEntry{"late-task": {Owner: "coder", State: "accepted", Updated: shellNow.Unix()}}
	seq := []any{'x', 'é', kEnter, 'y', kLeftPlain, kLeftPlain, kShiftLeft, kShiftLeft, 'Z', kBackspce, kDel, kHome, kEnd, kUp, kDown,
		kPgUp, kPgDn, kShiftEnd, kCtrlZ, kCtrlZ, kCtrlY,
		pollMsg{snap: snap, at: shellNow}, 'p',
		tailMsg{events: []bus.Event{{ID: fmt.Sprintf("%d-0", shellNow.UnixMilli()+1), Kind: "cmd", Type: "report", From: "coder", Target: "master", Message: "late"}}}, 'q',
		tea.WindowSizeMsg{Width: 130, Height: 44}, 'r', kBackspce,
		// Each between two keys with no frame drawn for it (Bubble Tea may
		// skip one): the key after it must not draw over the old base.
		noFrame{pollMsg{snap: shellFixture(shellNow), at: shellNow.Add(time.Minute)}}, 's',
		noFrame{tailMsg{events: []bus.Event{{ID: fmt.Sprintf("%d-0", shellNow.UnixMilli()+2), Kind: "cmd", Type: "report", From: "coder", Target: "master", Message: "later"}}}}, 't',
		noFrame{tea.WindowSizeMsg{Width: 120, Height: 40}}, 'u',
		kTab, 'c', 'o', kBackspce, // the recipient field (the Tab itself takes the full path)
	}
	for i, s := range seq {
		if nf, ok := s.(noFrame); ok {
			fast, full = step(t, fast, nf.msg), step(t, full, nf.msg)
			continue
		}
		var msg tea.Msg = s
		switch k := s.(type) {
		case rune:
			msg = tea.KeyPressMsg(tea.Key{Code: k, Text: string(k)})
		case tea.Key:
			msg = tea.KeyPressMsg(k)
		}
		fast, full = step(t, fast, msg), step(t, full, msg)
		if a, b := fast.View().Content, full.View().Content; a != b {
			t.Fatalf("step %d (%T %v): the fast frame differs from the full path's\nfast:\n%s\nfull:\n%s", i, s, s, fast.grid().plain(), full.grid().plain())
		}
	}
	if a, b := fast.ui.compose.area.value(), full.ui.compose.area.value(); a != b || a == "" {
		t.Errorf("the twins' texts: fast %q, full %q", a, b)
	}
	if fast.cache.refreshes >= full.cache.refreshes {
		t.Errorf("the fast twin refreshed %d times, the full %d", fast.cache.refreshes, full.cache.refreshes)
	}
}
