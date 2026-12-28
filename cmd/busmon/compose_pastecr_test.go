package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A terminal may send a paste's line breaks as a lone CR (tmux paste-buffer
// -p): it is the same block as with LF or CRLF, and it is sent with its lines.
func TestComposePasteLineBreaks(t *testing.T) {
	for name, paste := range map[string]string{
		"LF": "one\ntwo\n\nthree", "CRLF": "one\r\ntwo\r\n\r\nthree",
		"CR": "one\rtwo\r\rthree", "mixed": "one\rtwo\r\n\nthree",
	} {
		t.Run(name, func(t *testing.T) {
			pinLocal(t)
			fw := &fakeWriter{}
			m := keys(t, shellWith(t, 140, 40, shellConfig{w: fw}, false), 'I')
			m = typeText(t, m, "@cod")
			m = keys(t, m, kEnter)
			m = step(t, m, tea.PasteMsg{Content: paste})
			if v := m.grid().plain(); !strings.Contains(v, "[Pasted #1: one, 4 lines]") {
				t.Fatalf("no 4-line block on screen:\n%s", v)
			}
			if got := m.ui.compose.area.value(); got != "one\ntwo\n\nthree" {
				t.Fatalf("draft %q", got)
			}
			m, cmd := pressCmd(t, m, kCtrlS)
			if m = run(t, m, cmd); !slices.Equal(fw.sent, []string{"cmd coder one\ntwo\n\nthree"}) {
				t.Fatalf("sent %q flash %q", fw.sent, m.ui.flash)
			}
		})
	}
}

// The agent selector's filter takes a paste's first line, whatever ends it.
func TestChatPickPasteCRTakesTheFirstLine(t *testing.T) {
	pinLocal(t)
	m := keys(t, shellWith(t, 140, 40, shellConfig{w: &fakeWriter{}}, false), 'I')
	m = typeText(t, m, "@cod")
	m = step(t, m, tea.PasteMsg{Content: "er\rignored"})
	if got := m.ui.compose.agentQ; got != "coder" {
		t.Fatalf("filter %q", got)
	}
}

// A pasted CR ends a notification field, as a pasted newline does.
func TestNotifySetupPasteCREndsTheField(t *testing.T) {
	w := newSetupWorld(t, "")
	s := w.open(t, 1)
	hook := "https://discord.com/api/webhooks/42/pasted-secret"
	w.run(t, tea.PasteMsg{Content: hook + "\rrest"})
	if s.value("webhook") != hook || s.editing {
		t.Fatalf("paste: %q editing %v", s.value("webhook"), s.editing)
	}
}

// Ctrl+V with a text on the clipboard is a paste like the terminal's.
func TestComposeCtrlVLineBreaks(t *testing.T) {
	for name, text := range map[string]string{"LF": "one\ntwo", "CRLF": "one\r\ntwo", "CR": "one\rtwo"} {
		t.Run(name, func(t *testing.T) {
			m := composeClip(t, &fakeClip{env: map[string]string{"WAYLAND_DISPLAY": "w"}, tools: map[string]bool{"wl-paste": true},
				out: map[string][]byte{"wl-paste --list-types": []byte("text/plain\n"), "wl-paste --no-newline --type text": []byte(text)}})
			m = stepCmd(t, m, ctrlV)
			if got := m.ui.compose.area.value(); got != "one\ntwo" {
				t.Fatalf("text %q flash %q", got, m.ui.flash)
			}
			if v := m.grid().plain(); !strings.Contains(v, "[Pasted #1: one, 2 lines]") {
				t.Fatalf("no block on screen:\n%s", v)
			}
		})
	}
}
