package main

import (
	"fmt"
	"strings"
	"testing"
)

// config-closed-sets §3.3: the page's ←→ choices are the registry's Options,
// busmon keeps no list of its own. A closed set that was text (notify.detail,
// its only one on the page) is now chosen; a list key stays text until its checklist
// (step 3); a long set (person.language) keeps its filtered list.
func TestSettingsChoicesAreTheRegistrys(t *testing.T) {
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	groups := settingsGroups(getenv, settingsFlags{}, settingsPageGroups)
	for key, want := range map[string]string{
		"sound.mode":          "player,bell,off",
		"display.theme":       "auto,dark,light",
		"display.date_format": "relative,iso,clock12",
		"compose.at_path":     "absolute,relative",
		"notify.detail":       "summary,full",
		"sentinel.reload":     "on,propose,off",
	} {
		if got := strings.Join(rowChoices(settingRowOf(t, groups, key)), ","); got != want {
			t.Errorf("%s: choices %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{"notify.events", "notify.quiet_exempt", "sound.events", "person.language", "notify.quiet"} {
		if got := rowChoices(settingRowOf(t, groups, key)); got != nil {
			t.Errorf("%s: ←→ choices %v, want none", key, got)
		}
	}
}

// A PersonOnly closed set (delivery.single_approval) is not edited on the
// page: its options are its help, its value is drawn plain, never ‹ off ›.
func TestSettingsPersonOnlyChoicesNotDrawn(t *testing.T) {
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	groups := settingsGroups(getenv, settingsFlags{}, settingsPageGroups)
	for key, values := range map[string]string{"delivery.single_approval": "off or small", "delivery.same_provider_ok": "off, docs or small"} {
		h := settingHelp(settingRowOf(t, groups, key))
		if !strings.Contains(h, "edit config.toml yourself") || !strings.Contains(h, values) {
			t.Errorf("%s: help %q lacks the instruction or its values %q (reviewer-codex)", key, h, values)
		}
	}
	r := settingRowOf(t, groups, "delivery.single_approval")
	if r.Editable {
		t.Fatalf("row %+v", r)
	}
	if got := strings.Join(rowChoices(r), ","); got != "off,small" {
		t.Errorf("choices %q", got)
	}
	if got := lineText(settingControl(&settingsPage{}, r)); strings.Contains(got, GlyphChoiceL) {
		t.Errorf("a PersonOnly row drawn as a choice: %q", got)
	}
}

// Settings > Notifications at the directive's sizes: Detail, a closed set,
// drawn ‹ summary ›, then open with Enter (←→ moves, nothing written yet).
func TestSettingsClosedSetGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		m := notifyGolden(t, fixtureShell(t, size[0], size[1]), "notify-targets")
		p := m.rd.top()
		p.sel = -1
		for i, r := range p.set.rows() {
			if r.Key == "notify.detail" {
				p.sel = i
			}
		}
		if p.sel < 0 {
			t.Fatal("no Detail row in Notifications")
		}
		p.dirty = true
		m.refresh()
		checkGolden(t, fmt.Sprintf("settings-detail-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
		m = keys(t, m, kEnter)
		if m.rd.top().set.edit != "notify.detail" {
			t.Fatalf("%v: Enter on Detail opened %q", size, m.rd.top().set.edit)
		}
		checkGolden(t, fmt.Sprintf("settings-detail-open-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// A list key with Options (notify.events) is still edited as text in this
// step: Enter opens the line editor, neither ←→ nor the filtered list (its
// checklist is step 3).
func TestSettingsListKeyStaysText(t *testing.T) {
	m := notifyGolden(t, fixtureShell(t, 120, 40), "notify-targets")
	p := m.rd.top()
	p.sel = -1
	for i, r := range p.set.rows() {
		if r.Key == "notify.events" {
			p.sel = i
		}
	}
	if p.sel < 0 {
		t.Fatal("no Events row")
	}
	p.dirty = true
	m.refresh()
	m = keys(t, m, kEnter)
	s := m.rd.top().set
	if s.edit != "notify.events" || s.list != nil || s.text != "decision, stall, fail, blocked, prompt" {
		t.Fatalf("Enter on Events: edit %q list %v text %q", s.edit, s.list != nil, s.text)
	}
}
