package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// settings-key-capture (2): Enter on attach.prefix arms a capture, "press a
// key… (Esc cancels)"; the next key press is read by its own name
// (msg.String(), canonical), judged at once by the setting's rule and the
// per-client free-key check, and written only when both pass. A refused key
// keeps the old value, says why and stays armed. Esc cancels, and Esc,
// ctrl+c, ctrl+z, ctrl+s and ctrl+q are never captured, each with its
// reason. e switches to the text entry (SSH, tmux: a key the terminal
// does not pass through).
func TestSettingsAttachPrefixCapture(t *testing.T) {
	dir := t.TempDir()
	roles := filepath.Join(dir, "roles.toml")
	body := "schema_version = 2\n[defaults]\nprofile = \"p0\"\n[profiles.p0]\nclient = \"claude-code\"\nprovider = \"x\"\nmodel = \"m\"\noptions = { permission = \"manual\" }\n[roles.coder]\ntier = \"boot\"\n"
	if err := os.WriteFile(roles, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1", "ROLES_TOML": roles})
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	m = showGroup(t, m, config.GroupDisplay)
	m = press(t, selectSetting(t, m, "attach.prefix"), tea.Key{Code: tea.KeyEnter})
	s := m.rd.top().set
	if s.edit != "attach.prefix" || !s.capture {
		t.Fatalf("Enter did not arm the capture: edit %q capture %v", s.edit, s.capture)
	}
	if body := tokLinesText(m.rd.top().body); !strings.Contains(body, "press a key") || !strings.Contains(body, "Esc cancels") || !strings.Contains(body, "e types it") {
		t.Fatalf("the armed row:\n%s", body)
	}
	before := configText(t, getenv)
	// Never captured, each with its reason; nothing written, still armed.
	for _, c := range []struct {
		k    tea.Key
		want string
	}{
		{tea.Key{Code: 'z', Mod: tea.ModCtrl}, "ctrl+z is never captured: it suspends"},
		{tea.Key{Code: 's', Mod: tea.ModCtrl}, "ctrl+s is never captured: flow control"},
		{tea.Key{Code: 'q', Mod: tea.ModCtrl}, "ctrl+q is never captured: flow control"},
		{tea.Key{Code: 'x', Mod: tea.ModAlt}, "alt+x cannot be the attach prefix"},              // out of scope: f1-f12, ctrl+<letter>
		{tea.Key{Code: tea.KeyF12, Mod: tea.ModShift}, "shift+f12 cannot be the attach prefix"}, // a modifier the rule has no name for
		{tea.Key{Code: ']', Mod: tea.ModCtrl}, "ctrl+] is not verified free for claude"},        // the per-client check (Claude Code binds it)
	} {
		m = press(t, m, c.k)
		s = m.rd.top().set
		if !strings.Contains(s.err, c.want) || !s.capture || s.edit != "attach.prefix" || configText(t, getenv) != before {
			t.Fatalf("%v: err %q capture %v edit %q file %q", c.k, s.err, s.capture, s.edit, configText(t, getenv))
		}
	}
	// Esc cancels: nothing written, the editor closed.
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	if s = m.rd.top().set; s.edit != "" || s.capture || s.err != "" || configText(t, getenv) != before {
		t.Fatalf("Esc: edit %q capture %v err %q", s.edit, s.capture, s.err)
	}
	// F12, free for Claude Code: written at once, in its canonical form.
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	m = press(t, m, tea.Key{Code: tea.KeyF12})
	if s = m.rd.top().set; !strings.Contains(configText(t, getenv), `prefix = "f12"`) || s.edit != "" || s.capture {
		t.Fatalf("F12: file %q edit %q capture %v err %q", configText(t, getenv), s.edit, s.capture, s.err)
	}
	// e: the text entry, starting from the current value.
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	m = press(t, m, 'e')
	if s = m.rd.top().set; s.capture || s.edit != "attach.prefix" || s.text != "f12" {
		t.Fatalf("e: capture %v edit %q text %q", s.capture, s.edit, s.text)
	}
	if body := tokLinesText(m.rd.top().body); !strings.Contains(body, "[ f12") {
		t.Fatalf("the text entry:\n%s", body)
	}
}

// An accepted key disarms the capture at once (reviewer-codex): while its
// write is in flight, a second key starts no second write, and the first
// key is what lands.
func TestSettingsAttachPrefixCaptureOneWrite(t *testing.T) {
	dir := t.TempDir()
	roles := filepath.Join(dir, "roles.toml")
	body := "schema_version = 2\n[defaults]\nprofile = \"p0\"\n[profiles.p0]\nclient = \"codex\"\nprovider = \"x\"\nmodel = \"m\"\n[roles.coder]\ntier = \"boot\"\n"
	if err := os.WriteFile(roles, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1", "ROLES_TOML": roles})
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	m = showGroup(t, m, config.GroupDisplay)
	m = press(t, selectSetting(t, m, "attach.prefix"), tea.Key{Code: tea.KeyEnter})
	next, write := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF12}))
	m = next.(Model)
	if write == nil {
		t.Fatal("F12 started no write")
	}
	if s := m.rd.top().set; s.capture || !s.busy {
		t.Fatalf("still armed during the write: capture %v busy %v", s.capture, s.busy)
	}
	for _, k := range []tea.Key{{Code: tea.KeyF11}, {Code: 'x', Mod: tea.ModCtrl}} {
		next, cmd := m.Update(tea.KeyPressMsg(k))
		m = next.(Model)
		if cmd != nil {
			if _, ok := cmd().(settingsMsg); ok {
				t.Fatalf("%v during the write started a second one", k)
			}
		}
	}
	next, _ = m.Update(write())
	m = next.(Model)
	if file := configText(t, getenv); !strings.Contains(file, `prefix = "f12"`) || m.rd.top().set.edit != "" {
		t.Fatalf("file %q edit %q", file, m.rd.top().set.edit)
	}
}
