package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// codeIntelShell is the settings shell for project demo, its ancestry
// reading ancestor (err: unreadable).
func codeIntelShell(t *testing.T, getenv func(string) string, ancestor string, err error) Model {
	t.Helper()
	var themed string
	m := settingsShell(t, getenv, &themed)
	m.cfg.project = "demo"
	m.cfg.ancestor = func(context.Context) (string, error) { return ancestor, err }
	return press(t, m, 'C')
}

// code-intel-busmon-toggle: the Services group shows code_intel.enabled and
// code_intel.roles, each with this project's own row above the machine's
// (delivery.base's layout); the machine rows are editable (PersonEdit),
// read_only_roles stays off the page's editor.
func TestCodeIntelRowsOnThePage(t *testing.T) {
	getenv := settingsEnv(t, "[code_intel]\nroles = [\"coder\"]\n[project.demo.code_intel]\nenabled = true\n", "", nil)
	m := codeIntelShell(t, getenv, "", nil)
	groups := m.rd.top().set.groups
	var keys []string
	for _, g := range groups {
		for _, r := range g.Rows {
			if strings.HasPrefix(r.Key, "code_intel.") {
				keys = append(keys, r.Key)
			}
		}
	}
	want := []string{"code_intel.enabled (project)", "code_intel.enabled", "code_intel.roles (project)", "code_intel.roles"}
	if strings.Join(keys, "|") != strings.Join(want, "|") {
		t.Fatalf("rows %q, want %q", keys, want)
	}
	pe := settingRowOf(t, groups, "code_intel.enabled (project)")
	if pe.Value != "on" || !strings.Contains(pe.Source, "[project.demo]") || !pe.Set || pe.From != fromFile {
		t.Errorf("project enabled: %+v", pe)
	}
	me := settingRowOf(t, groups, "code_intel.enabled")
	if me.Value != "off" || !me.Editable || me.PersonOnly || !strings.Contains(me.Label, "projects without their own") {
		t.Errorf("machine enabled: %+v", me)
	}
	pr := settingRowOf(t, groups, "code_intel.roles (project)")
	if pr.Value != "coder" || pr.Set || !strings.Contains(pr.Source, "the machine's") {
		t.Errorf("project roles (the machine's): %+v", pr)
	}
	if mr := settingRowOf(t, groups, "code_intel.roles"); !mr.Editable || mr.PersonOnly {
		t.Errorf("machine roles: %+v", mr)
	}
}

// The person, at busmon: Enter flips this project's enabled into its
// [project.demo] table, the machine's line untouched; Enter on its roles
// edits them there; d then y removes the project's line, the machine's
// applying again; the machine row flips the machine's value.
func TestCodeIntelSetByThePerson(t *testing.T) {
	getenv := settingsEnv(t, "# mine\n", "", nil)
	m := codeIntelShell(t, getenv, "", nil)
	enter := tea.Key{Code: tea.KeyEnter}
	m = press(t, selectSetting(t, m, "code_intel.enabled (project)"), enter)
	if txt := configText(t, getenv); txt != "# mine\n\n[project.demo.code_intel]\nenabled = true\n" {
		t.Fatalf("project enabled written:\n%s\nflash %q", txt, m.ui.flash)
	}
	if r := settingRowOf(t, m.rd.top().set.groups, "code_intel.enabled (project)"); r.Value != "on" || !r.Set {
		t.Fatalf("row after the write: %+v", r)
	}
	// The flash says when it applies: the launcher's, as the machine's row.
	if k, _ := config.Lookup("code_intel.enabled"); m.ui.flash != "saved: applies "+k.Applies().String() {
		t.Fatalf("flash %q", m.ui.flash)
	}
	m = press(t, selectSetting(t, m, "code_intel.roles (project)"), enter)
	if s := m.rd.top().set; s.edit != "code_intel.roles (project)" {
		t.Fatalf("roles not edited: %+v", s)
	}
	for range 60 {
		m = press(t, m, tea.Key{Code: tea.KeyBackspace})
	}
	for _, r := range "coder, master" {
		m = press(t, m, r)
	}
	m = press(t, m, enter)
	if txt := configText(t, getenv); !strings.Contains(txt, "roles = [\"coder\", \"master\"]") || m.rd.top().set.edit != "" {
		t.Fatalf("roles written:\n%s\nedit %q err %q", txt, m.rd.top().set.edit, m.rd.top().set.err)
	}
	m = press(t, selectSetting(t, m, "code_intel.enabled (project)"), 'd')
	m = press(t, m, 'y')
	if txt := configText(t, getenv); strings.Contains(txt, "enabled") || !strings.Contains(txt, "roles = ") {
		t.Fatalf("d removed:\n%s", txt)
	}
	if r := settingRowOf(t, m.rd.top().set.groups, "code_intel.enabled (project)"); r.Value != "off" || r.Set {
		t.Fatalf("row after d: %+v", r)
	}
	m = press(t, selectSetting(t, m, "code_intel.enabled"), enter)
	if txt := configText(t, getenv); !strings.Contains(txt, "[code_intel]\nenabled = true\n") {
		t.Fatalf("machine enabled:\n%s", txt)
	}
}

// busmon run by an agent (its AGENT_BUS_AGENT, a registered agent among its
// ancestors, or an ancestry that cannot be read) writes no code_intel value,
// the machine's or a project's, and says why.
func TestCodeIntelRefusedToAnAgent(t *testing.T) {
	for _, c := range []struct {
		name     string
		env      map[string]string
		ancestor string
		err      error
		why      string
	}{
		{"its own name", map[string]string{"AGENT_BUS_AGENT": "coder"}, "", nil, "not coder's"},
		{"an agent ancestor", nil, "agent-bus-monitor/coder", nil, "runs under the agent agent-bus-monitor/coder"},
		{"unreadable ancestry", nil, "", errors.New("no /proc"), "cannot check"},
	} {
		t.Run(c.name, func(t *testing.T) {
			getenv := settingsEnv(t, "# mine\n", "", c.env)
			m := codeIntelShell(t, getenv, c.ancestor, c.err)
			for _, key := range []string{"code_intel.enabled (project)", "code_intel.enabled", "code_intel.roles (project)", "code_intel.roles"} {
				m.ui.flash = ""
				m = press(t, selectSetting(t, m, key), tea.Key{Code: tea.KeyEnter})
				if s := m.rd.top().set; s.edit != "" || !m.ui.flashErr || !strings.Contains(m.ui.flash, c.why) {
					t.Errorf("%s: edit %q flash %q", key, s.edit, m.ui.flash)
				}
				m = press(t, selectSetting(t, m, key), 'd')
				if s := m.rd.top().set; s.confirm != "" {
					t.Errorf("%s: d waits for y under an agent", key)
					m = press(t, m, 'n')
				}
			}
			if txt := configText(t, getenv); txt != "# mine\n" {
				t.Fatalf("written under an agent:\n%s", txt)
			}
		})
	}
}

// Each write checks the refusal again at the act that writes (the delivery
// base's rule): d's y on either row, and Enter on the roles' editor, write
// nothing once the caller is an agent.
func TestCodeIntelWriteChecksTheRefusalAgain(t *testing.T) {
	text := "[code_intel]\nenabled = true\n[project.demo.code_intel]\nenabled = true\n"
	env := map[string]string{}
	base := settingsEnv(t, text, "", nil)
	getenv := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return base(k)
	}
	for _, key := range []string{"code_intel.enabled (project)", "code_intel.enabled"} {
		delete(env, "AGENT_BUS_AGENT")
		m := codeIntelShell(t, getenv, "", nil)
		m = press(t, selectSetting(t, m, key), 'd')
		if m.rd.top().set.confirm != key {
			t.Fatalf("%s: d does not wait for y", key)
		}
		env["AGENT_BUS_AGENT"] = "coder"
		m = press(t, m, 'y')
		if !m.ui.flashErr || !strings.Contains(m.ui.flash, "not coder's") || configText(t, base) != text {
			t.Fatalf("%s: flash %q\n%s", key, m.ui.flash, configText(t, base))
		}
	}
	for _, key := range []string{"code_intel.roles (project)", "code_intel.roles"} {
		delete(env, "AGENT_BUS_AGENT")
		m := codeIntelShell(t, getenv, "", nil)
		m = press(t, selectSetting(t, m, key), tea.Key{Code: tea.KeyEnter})
		if m.rd.top().set.edit != key {
			t.Fatalf("%s not edited", key)
		}
		env["AGENT_BUS_AGENT"] = "coder"
		m = press(t, m, tea.Key{Code: tea.KeyEnter})
		if !m.ui.flashErr || !strings.Contains(m.ui.flash, "not coder's") || m.rd.top().set.edit != "" || configText(t, base) != text {
			t.Fatalf("%s Enter: flash %q edit %q\n%s", key, m.ui.flash, m.rd.top().set.edit, configText(t, base))
		}
	}
}

// D (reset group, foureyes r1 F1/F2): busmon run by an agent resets no
// group holding a code_intel line, at D and again at y; the person's D
// removes the group's machine lines and this project's own code_intel lines
// (UnsetProjectAsPerson), nothing else.
func TestCodeIntelGroupReset(t *testing.T) {
	text := "# mine\n[board]\nwip_limit = 3\n[code_intel]\nenabled = true\nroles = [\"coder\"]\n[project.demo.code_intel]\nenabled = true\n[project.demo.board]\nwip_limit = 1\n"
	for _, c := range []struct {
		name     string
		env      map[string]string
		ancestor string
		err      error
		why      string
	}{
		{"its own name", map[string]string{"AGENT_BUS_AGENT": "coder"}, "", nil, "not coder's"},
		{"an agent ancestor", nil, "agent-bus-monitor/coder", nil, "runs under the agent agent-bus-monitor/coder"},
		{"unreadable ancestry", nil, "", errors.New("no /proc"), "cannot check"},
	} {
		t.Run("D under "+c.name, func(t *testing.T) {
			getenv := settingsEnv(t, text, "", c.env)
			m := codeIntelShell(t, getenv, c.ancestor, c.err)
			m = press(t, selectSetting(t, m, "code_intel.enabled"), 'D')
			if s := m.rd.top().set; s.reset != nil || !m.ui.flashErr || !strings.Contains(m.ui.flash, c.why) {
				t.Fatalf("D: reset %v flash %q", s.reset, m.ui.flash)
			}
			m = press(t, m, 'y')
			if configText(t, getenv) != text {
				t.Fatalf("written:\n%s", configText(t, getenv))
			}
		})
	}
	t.Run("D under an agent, the machine's line alone", func(t *testing.T) {
		only := "[code_intel]\nenabled = true\n"
		getenv := settingsEnv(t, only, "", map[string]string{"AGENT_BUS_AGENT": "coder"})
		m := codeIntelShell(t, getenv, "", nil)
		m = press(t, selectSetting(t, m, "code_intel.enabled"), 'D')
		if s := m.rd.top().set; s.reset != nil || !strings.Contains(m.ui.flash, "not coder's") {
			t.Fatalf("D: reset %v flash %q", s.reset, m.ui.flash)
		}
		if m = press(t, m, 'y'); configText(t, getenv) != only {
			t.Fatalf("written:\n%s", configText(t, getenv))
		}
	})
	t.Run("y checks again", func(t *testing.T) {
		env := map[string]string{}
		base := settingsEnv(t, text, "", nil)
		getenv := func(k string) string {
			if v, ok := env[k]; ok {
				return v
			}
			return base(k)
		}
		m := codeIntelShell(t, getenv, "", nil)
		m = press(t, selectSetting(t, m, "code_intel.enabled"), 'D')
		if m.rd.top().set.reset == nil {
			t.Fatalf("D does not wait for y: flash %q", m.ui.flash)
		}
		env["AGENT_BUS_AGENT"] = "coder"
		m = press(t, m, 'y')
		if !m.ui.flashErr || !strings.Contains(m.ui.flash, "not coder's") || configText(t, base) != text {
			t.Fatalf("flash %q\n%s", m.ui.flash, configText(t, base))
		}
	})
	t.Run("the person", func(t *testing.T) {
		getenv := settingsEnv(t, text, "", nil)
		m := codeIntelShell(t, getenv, "", nil)
		m = press(t, selectSetting(t, m, "code_intel.enabled"), 'D')
		m = press(t, m, 'y')
		want := "# mine\n[board]\n[code_intel]\n[project.demo.code_intel]\n[project.demo.board]\nwip_limit = 1\n"
		if got := configText(t, getenv); got != want || m.rd.top().set.err != "" {
			t.Fatalf("D as the person:\n%s\nwant\n%s\nerr %q flash %q", got, want, m.rd.top().set.err, m.ui.flash)
		}
	})
}
