package main

import (
	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// The capture of a key setting (settings-key-capture (2)): Enter on the row
// arms it, and the next key press is the value, read by its own name
// (msg.String(), in config's canonical form), so any key the terminal
// passes is reachable, f8-f12 and every ctrl letter included, which busmon's
// key tables do not name. The key is judged at once by the setting's rule
// and busmon's per-client check (settingRefusal) and written only when both
// pass; a refused key keeps the old value, says why and the capture stays
// armed. An accepted one disarms it before its write runs. e switches to
// the text entry, for a key an SSH session or tmux does not pass through.

// captureKeys are the settings whose value is a key name.
var captureKeys = map[string]bool{"attach.prefix": true}

// neverCaptured are the keys a capture never takes, and why. ctrl+c is
// named, though it quits busmon before any capture sees it, so the hint can
// say it.
var neverCaptured = map[string]string{
	"ctrl+c": "it interrupts the program in a terminal (and quits busmon)",
	"ctrl+z": "it suspends the program in a terminal",
	"ctrl+s": "flow control: it freezes the terminal's output (XOFF)",
	"ctrl+q": "flow control: it resumes the terminal's output (XON)",
}

// settingsCapturing is the settings page whose capture is armed, nil when
// none is.
func (m *Model) settingsCapturing() *settingsPage {
	if m.mode() != ModeSettings {
		return nil
	}
	if s := m.rd.top().set; s != nil && s.capture { // cleared with edit, always
		return s
	}
	return nil
}

// captureKey is the key press an armed capture takes.
func (m *Model) captureKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.rd.top()
	s := p.set
	p.dirty = true
	defer m.keepSettingInView(p)
	name := config.CanonicalKey(msg.String())
	switch {
	case name == "esc": // cancels: the file as it was
		s.edit, s.capture, s.err = "", false, ""
		return nil
	case name == "e": // the text entry, from the value shown
		s.capture, s.err = false, ""
		key, _ := config.Lookup(s.edit)
		for _, r := range s.rows() {
			if r.Key == s.edit {
				s.text = editText(key, r.Value)
			}
		}
		return nil
	}
	if why, ok := neverCaptured[name]; ok {
		s.err = name + " is never captured: " + why
		return nil
	}
	if !config.AttachPrefixAllowed(name) {
		s.err = name + " cannot be the attach prefix: f1-f12 or ctrl+<letter>, not a reserved one"
		return nil
	}
	if why := settingRefusal(m.settingsGetenv(), s.edit, name); why != "" {
		s.err = why
		return nil
	}
	// Accepted: disarmed now, before the write runs, so a key pressed
	// while it is in flight reaches settingsKey's busy guard and starts no
	// second write (reviewer-codex). The row shows the key being written.
	s.capture, s.text = false, name
	key, path := s.edit, config.Path(m.settingsGetenv())
	return m.settingsCmd(func() error { return config.SetAsPerson(path, key, name) }, key)
}
