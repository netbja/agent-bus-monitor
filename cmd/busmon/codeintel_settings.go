package main

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
)

// The settings page's code intelligence rows (code-intel-busmon-toggle):
// code_intel.enabled and code_intel.roles, the person's (PersonEdit), each
// with this project's own row ([project.<p>] in config.toml) above the
// machine's, for the projects without their own.

// codeIntelKeys are the keys with a project row, in the page's order.
var codeIntelKeys = []string{"code_intel.enabled", "code_intel.roles"}

// projectRowSuffix marks a project row's key: no registry key, its base is.
const projectRowSuffix = " (project)"

// codeIntelProjectKey is the base key of a project row ("", false for any
// other row).
func codeIntelProjectKey(key string) (string, bool) {
	base, ok := strings.CutSuffix(key, projectRowSuffix)
	if !ok || !isCodeIntelKey(base) {
		return "", false
	}
	return base, true
}

// isCodeIntelKey: one of codeIntelKeys, the machine's row.
func isCodeIntelKey(key string) bool {
	for _, k := range codeIntelKeys {
		if k == key {
			return true
		}
	}
	return false
}

// codeIntelLabels are the machine rows' words once a project row stands
// above them, and the project rows'.
var codeIntelLabels = map[string][2]string{
	"code_intel.enabled": {"Code intelligence (this project)", "Code intelligence, projects without their own"},
	"code_intel.roles":   {"Code intelligence roles (this project)", "Code intelligence roles, projects without their own"},
}

// projectCodeIntelRows puts each code_intel key's project row above its
// machine row and relabels the machine's; without a project, the machine's
// alone.
func projectCodeIntelRows(groups []settingGroup, getenv func(string) string, project string) []settingGroup {
	if project == "" {
		return groups
	}
	f := config.Load(config.Path(getenv), "config.toml")
	for gi := range groups {
		for _, key := range codeIntelKeys {
			i := -1
			for ri, r := range groups[gi].Rows {
				if r.Key == key {
					i = ri
				}
			}
			if i < 0 {
				continue
			}
			machine := &groups[gi].Rows[i]
			machine.Label = codeIntelLabels[key][1]
			res := config.ProjectValue(f, nil, project, key)
			row := settingRow{Key: key + projectRowSuffix, Label: codeIntelLabels[key][0], ReadBy: machine.ReadBy, Applies: machine.Applies,
				Kind: machine.Kind, List: machine.List, Default: "the machine's (below)", Editable: true,
				Value: settingValue(res.Key, res.Value)}
			if res.Key.List {
				row.Items = listItems(res.Value)
			}
			if strings.HasSuffix(res.Source, "[project."+project+"]") {
				row.From, row.Source, row.Set, row.InFile, row.FileHeld = fromFile, res.Source, true, true, true
				row.Note = "this project's own, in [project." + project + "] of config.toml: enter changes it, d removes it (the machine's applies); yours only"
			} else {
				row.From, row.Source = fromDefault, "the machine's ("+res.Source+")"
				row.Note = "enter writes this project's own into [project." + project + "] of config.toml; yours only"
			}
			groups[gi].Rows = append(groups[gi].Rows[:i], append([]settingRow{row}, groups[gi].Rows[i:]...)...)
		}
	}
	return groups
}

// codeIntelRefusal is why busmon writes no code_intel value now: read-only,
// or an agent runs it (its AGENT_BUS_AGENT, a registered agent among its
// ancestors, an ancestry that cannot be read); "" for the person.
func (m *Model) codeIntelRefusal() string {
	if m.readOnly() {
		return readOnlyLine
	}
	return agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "setting code intelligence", "busmon")
}

// codeIntelProjectKeyPress is Enter or d on a project row: Enter flips
// enabled or opens the roles' editor, d asks y before removing the
// project's line.
func (m *Model) codeIntelProjectKeyPress(act Action, s *settingsPage, row settingRow, base string) tea.Cmd {
	if act != ActOpen && act != ActReset {
		return nil
	}
	if why := m.codeIntelRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	path, project := config.Path(m.settingsGetenv()), m.cfg.project
	switch {
	case act == ActReset && !row.InFile:
		m.ui.flash, m.ui.flashErr = row.Label+": this project has no value of its own", true
	case act == ActReset:
		s.confirm = row.Key
	case row.Kind == config.Bool:
		v := row.Value != "on"
		return m.settingsCmd(func() error { return config.SetProjectAsPerson(path, project, base, v) }, row.Key)
	default:
		key, _ := config.Lookup(base)
		s.edit, s.text, s.err = row.Key, editText(key, row.Value), ""
	}
	return nil
}

// codeIntelProjectEditKey is a key while a project row's list is typed:
// Enter writes it into the project's table.
func (m *Model) codeIntelProjectEditKey(k Key, s *settingsPage, base string) tea.Cmd {
	switch k.Code {
	case keyBackspace:
		if r := []rune(s.text); len(r) > 0 {
			s.text = string(r[:len(r)-1])
		}
	case keyRune:
		if len(s.text) < 400 && k.Rune >= ' ' && k.Rune != 0x7f {
			s.text += string(k.Rune)
		}
	case keyEnter:
		if why := m.codeIntelRefusal(); why != "" {
			s.edit, s.err = "", ""
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		key, _ := config.Lookup(base)
		v, why := parseSetting(key, s.text)
		if why != "" {
			s.err = why
			return nil
		}
		name, path, project := s.edit, config.Path(m.settingsGetenv()), m.cfg.project
		return m.settingsCmd(func() error { return config.SetProjectAsPerson(path, project, base, v) }, name)
	}
	return nil
}

// codeIntelUnset is d's y on a project row.
func (m *Model) codeIntelUnset(path, base, name string) tea.Cmd {
	if why := m.codeIntelRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	project := m.cfg.project
	return m.settingsCmd(func() error { return config.UnsetProjectAsPerson(path, project, base) }, name)
}

// groupResetRefusal is why D may not remove keys: one of them is a
// code_intel line (the machine's or this project's) and busmon may not
// write those now (codeIntelRefusal); "" otherwise (foureyes r1 F1).
func (m *Model) groupResetRefusal(keys []string) string {
	for _, key := range keys {
		if _, project := codeIntelProjectKey(key); project || isCodeIntelKey(key) {
			return m.codeIntelRefusal()
		}
	}
	return ""
}

// unsetSettingAsPerson removes key's line as the person: a project row's
// from project's table, any other from the machine's (foureyes r1 F2: a
// project row's key is no registry key).
func unsetSettingAsPerson(path, project, key string) error {
	if base, ok := codeIntelProjectKey(key); ok {
		return config.UnsetProjectAsPerson(path, project, base)
	}
	return config.UnsetAsPerson(path, key)
}
