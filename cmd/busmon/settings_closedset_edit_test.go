package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// config-closed-sets §3.4, step 3: how each closed set is edited on the page.

// fileValue is what config.toml alone resolves key to, "" when it sets none
// (a list as its comma-joined values).
func fileValue(t *testing.T, getenv func(string) string, key string) string {
	t.Helper()
	f := config.Load(config.Path(getenv), "config.toml")
	if !f.Has(key) {
		return ""
	}
	return config.Format(config.Resolver{Getenv: func(string) string { return "" }, Files: []*config.File{f}}.Get(key).Value)
}

// closedSetShell is the settings page on config.toml cfg, notify.toml
// targets (none when ""), the row of key selected.
func closedSetShell(t *testing.T, cfg, targets, key string) (Model, func(string) string) {
	t.Helper()
	getenv := settingsEnv(t, cfg, "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1", "XDG_STATE_HOME": t.TempDir()})
	if targets != "" {
		if err := os.WriteFile(filepath.Join(filepath.Dir(config.Path(getenv)), "notify.toml"), []byte(targets), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	return selectSetting(t, m, key), getenv
}

var kSpace = tea.Key{Code: ' ', Text: " "}

// Two options, not guarded (compose.at_path): Enter, or Space, writes the
// other value at once, like a Bool; no choice is left open.
func TestSettingsTwoOptionsFlip(t *testing.T) {
	m, getenv := closedSetShell(t, "", "", "compose.at_path")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := fileValue(t, getenv, "compose.at_path"); got != "relative" {
		t.Fatalf("Enter on absolute wrote %q, want relative", got)
	}
	if s := m.rd.top().set; s.edit != "" {
		t.Fatalf("a choice left open: %q", s.edit)
	}
	m = press(t, selectSetting(t, m, "compose.at_path"), kSpace)
	if got := fileValue(t, getenv, "compose.at_path"); got != "absolute" {
		t.Fatalf("Space on relative wrote %q, want absolute", got)
	}
}

// A guarded key with two options (notify.detail) is never flipped by one
// key: Enter or Space opens the choice, Space moves it, Esc writes nothing;
// Enter writes the value shown.
func TestSettingsGuardedOpensAChoice(t *testing.T) {
	for _, open := range []tea.Key{{Code: tea.KeyEnter}, kSpace} {
		m, getenv := closedSetShell(t, "", "", "notify.detail")
		m = press(t, m, open)
		s := m.rd.top().set
		if s.edit != "notify.detail" {
			t.Fatalf("%q on Detail opened %q", open.String(), s.edit)
		}
		m = press(t, m, kSpace)
		if got := lineText(settingControl(m.rd.top().set, settingRowOf(t, m.rd.top().set.groups, "notify.detail"))); !strings.Contains(got, "full") {
			t.Fatalf("Space did not move the choice to full: %q", got)
		}
		m = press(t, m, tea.Key{Code: tea.KeyEscape})
		if got := fileValue(t, getenv, "notify.detail"); got != "" {
			t.Fatalf("Space then Esc wrote detail %q", got)
		}
		m = press(t, selectSetting(t, m, "notify.detail"), open)
		m = press(t, m, kSpace)
		m = press(t, m, tea.Key{Code: tea.KeyEnter})
		if got := fileValue(t, getenv, "notify.detail"); got != "full" {
			t.Fatalf("Space then Enter wrote %q, want full", got)
		}
	}
}

// Three options (sentinel.reload): Space twice moves the choice twice and
// Esc writes nothing; ←→ still move it.
func TestSettingsChoiceSpaceCycles(t *testing.T) {
	m, getenv := closedSetShell(t, "", "", "sentinel.reload")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	m = press(t, m, kSpace)
	m = press(t, m, kSpace)
	if s := m.rd.top().set; s.edit != "sentinel.reload" || s.choice != 2 {
		t.Fatalf("Space twice from on: edit %q choice %d, want off (2)", s.edit, s.choice)
	}
	m = press(t, m, tea.Key{Code: tea.KeyLeft})
	if s := m.rd.top().set; s.choice != 1 {
		t.Fatalf("← from off: choice %d", s.choice)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	if got := fileValue(t, getenv, "sentinel.reload"); got != "" {
		t.Fatalf("Esc wrote %q", got)
	}
}

// A list with options (notify.events) opens a checklist: ↓ moves, Space
// toggles for-you, Enter writes the checked values in the options' order.
// Esc writes nothing.
func TestSettingsChecklistWrites(t *testing.T) {
	m, getenv := closedSetShell(t, "", "", "notify.events")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	s := m.rd.top().set
	if s.edit != "notify.events" || s.check == nil {
		t.Fatalf("Enter on Events: edit %q checklist %v", s.edit, s.check != nil)
	}
	view := m.grid().plain()
	for _, want := range []string{"[x] decision", "[x] prompt", "[ ] for-you"} {
		if !strings.Contains(view, want) {
			t.Fatalf("the checklist lacks %q:\n%s", want, view)
		}
	}
	for range 5 {
		m = press(t, m, tea.Key{Code: tea.KeyDown})
	}
	m = press(t, m, kSpace)
	if !strings.Contains(m.grid().plain(), "[x] for-you") {
		t.Fatalf("Space did not check for-you:\n%s", m.grid().plain())
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := fileValue(t, getenv, "notify.events"); got != "decision,stall,fail,blocked,prompt,for-you" {
		t.Fatalf("Enter wrote %q", got)
	}

	m = press(t, selectSetting(t, m, "notify.events"), tea.Key{Code: tea.KeyEnter})
	m = press(t, m, kSpace) // decision off
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	if got := fileValue(t, getenv, "notify.events"); got != "decision,stall,fail,blocked,prompt,for-you" {
		t.Fatalf("Esc changed the file: %q", got)
	}
	if s := m.rd.top().set; s.edit != "" || s.check != nil {
		t.Fatalf("Esc left the checklist open")
	}
}

// Everything unchecked is written as an empty list, which notify.events
// takes ("nothing is sent").
func TestSettingsChecklistEmpty(t *testing.T) {
	m, getenv := closedSetShell(t, "[sound]\nevents = [\"prompt\"]\n", "", "sound.events")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	m = press(t, m, tea.Key{Code: tea.KeyDown})
	m = press(t, m, kSpace) // prompt off
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if !strings.Contains(configText(t, getenv), "events = []") {
		t.Fatalf("config.toml %q", configText(t, getenv))
	}
}

// A value in the file that is not an option (for-youwqwD, the person's
// screenshot) shows [!] and is dropped at Enter; Space does not check it.
func TestSettingsChecklistUnknownValue(t *testing.T) {
	m, getenv := closedSetShell(t, "[notify]\nevents = [\"decision\", \"for-youwqwD\"]\n", "", "notify.events")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	view := m.grid().plain()
	if !strings.Contains(view, "[!] for-youwqwD") || !strings.Contains(view, "dropped when you press Enter") {
		t.Fatalf("the unknown value is not shown:\n%s", view)
	}
	if !strings.Contains(view, "[x] decision") || !strings.Contains(view, "[ ] stall") {
		t.Fatalf("the checklist does not start on the file's values:\n%s", view)
	}
	for range 6 { // the [!] entry, after the six options
		m = press(t, m, tea.Key{Code: tea.KeyDown})
	}
	m = press(t, m, kSpace)
	if !strings.Contains(m.grid().plain(), "[!] for-youwqwD") {
		t.Fatalf("Space changed the unknown entry:\n%s", m.grid().plain())
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := fileValue(t, getenv, "notify.events"); got != "decision" {
		t.Fatalf("Enter wrote %q, want decision", got)
	}
}

// notify.targets: the options are notify.toml's targets; a name the file
// lacks stays checked, marked, until the person unchecks it.
func TestSettingsChecklistTargets(t *testing.T) {
	targets := "[ntfy.phone]\ntopic = \"" + goldenTopic + "\"\n[discord.team]\nwebhook = \"https://discord.com/api/webhooks/1/goldenhook\"\n"
	m, getenv := closedSetShell(t, "[notify]\ntargets = [\"phone\", \"old-phone\"]\n", targets, "notify.targets")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	view := m.grid().plain()
	for _, want := range []string{"[x] phone", "[ ] team", "[x] old-phone (not in notify.toml)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("the targets checklist lacks %q:\n%s", want, view)
		}
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := fileValue(t, getenv, "notify.targets"); got != "phone,old-phone" {
		t.Fatalf("Enter with nothing changed wrote %q", got)
	}
	m = press(t, selectSetting(t, m, "notify.targets"), tea.Key{Code: tea.KeyEnter})
	m = press(t, m, tea.Key{Code: tea.KeyDown})
	m = press(t, m, kSpace) // team on
	m = press(t, m, tea.Key{Code: tea.KeyDown})
	m = press(t, m, kSpace) // old-phone off
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := fileValue(t, getenv, "notify.targets"); got != "phone,team" {
		t.Fatalf("Enter wrote %q, want phone,team", got)
	}
}

// The checklist on screen at 120x40 (Settings > Notifications > Events).
func TestSettingsChecklistGolden(t *testing.T) {
	pinLocal(t)
	m := notifyGolden(t, fixtureShell(t, 120, 40), "notify-targets")
	m = selectSetting(t, m, "notify.events")
	m = keys(t, m, kEnter, tea.Key{Code: tea.KeyDown})
	if m.rd.top().set.check == nil {
		t.Fatal("no checklist")
	}
	checkGolden(t, "settings-checklist-120x40.txt", m.grid().plain()+"\n")
}

// A refused line that is no list (events = "decision") keeps no values: the
// checklist starts on what applies (the default), with nothing marked [!].
func TestSettingsChecklistRefusedNotAList(t *testing.T) {
	m, _ := closedSetShell(t, "[notify]\nevents = \"decision\"\n", "", "notify.events")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	view := m.grid().plain()
	if strings.Contains(view, "[!]") || !strings.Contains(view, "[x] stall") || !strings.Contains(view, "[ ] for-you") {
		t.Fatalf("the checklist does not start on the default:\n%s", view)
	}
}

// Without a notify.toml no target is offered: the file's targets stay
// checked, marked, and Enter keeps them (never an empty list by default).
func TestSettingsChecklistTargetsNoFile(t *testing.T) {
	m, getenv := closedSetShell(t, "[notify]\ntargets = [\"phone\"]\n", "", "notify.targets")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if view := m.grid().plain(); !strings.Contains(view, "[x] phone (not in notify.toml)") {
		t.Fatalf("the target is not kept:\n%s", view)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := fileValue(t, getenv, "notify.targets"); got != "phone" {
		t.Fatalf("Enter wrote %q, want phone", got)
	}
}

// An unknown value written twice in the file shows once.
func TestSettingsChecklistUnknownOnce(t *testing.T) {
	m, _ := closedSetShell(t, "[notify]\nevents = [\"bogus\", \"bogus\"]\n", "", "notify.events")
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if n := strings.Count(m.grid().plain(), "[!] bogus"); n != 1 {
		t.Fatalf("[!] bogus shown %d times:\n%s", n, m.grid().plain())
	}
}
