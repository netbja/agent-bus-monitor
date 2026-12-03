package main

import (
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The settings page's delivery base rows (delivery-base-ui §2): this
// project's base and where it comes from, then the machine's, for the
// projects without their own.

// projectBaseKey is the project's row: no registry key, never in config.toml.
const projectBaseKey = "delivery.base (project)"

// projectBaseRows puts the project's row above delivery.base and relabels the
// machine's; without a project, the machine's alone.
func projectBaseRows(groups []settingGroup, getenv func(string) string, project string) []settingGroup {
	for gi := range groups {
		i := -1
		for ri, r := range groups[gi].Rows {
			if r.Key == "delivery.base" {
				i = ri
			}
		}
		if i < 0 {
			continue
		}
		machine := &groups[gi].Rows[i]
		machine.Label = "Delivery base, projects without their own"
		if project == "" {
			continue
		}
		row := settingRow{Key: projectBaseKey, Label: "Delivery base (this project)", ReadBy: machine.ReadBy, Applies: machine.Applies,
			Kind: config.String, Default: "the machine's (below)", From: fromDefault}
		tpl, has, terr := rolecfg.DeliveryBase(getenv, project)
		base, source, err := forge.ProjectDeliveryBase(getenv, project)
		switch {
		case err != nil:
			row.Value, row.Source, row.From = "unknown", "template", fromRefused
			row.Note = err.Error() + ": agentbus deliver refuses without --base"
		case has:
			row.Value, row.Source, row.From, row.Set = base, source, fromFile, true
			row.Note = "the template's [delivery] base: enter sets another (its diff, then y), d removes it (the machine's applies); yours only"
			machine.Note = "this project uses its template's " + tpl
		default:
			row.Value, row.Source = base, "the machine's ("+source+")"
			row.Note = "enter writes a [delivery] base into this project's template (its diff, then y); yours only"
		}
		if terr == nil && !hasTemplate(getenv, project) {
			row.Note = "no template for " + project + ": agentbus init or start writes it"
		}
		groups[gi].Rows = append(groups[gi].Rows[:i], append([]settingRow{row}, groups[gi].Rows[i:]...)...)
	}
	return groups
}

// hasTemplate: project has a template on this machine.
func hasTemplate(getenv func(string) string, project string) bool {
	_, err := os.Stat(rolecfg.TemplatePath(getenv, project))
	return err == nil
}

// projectBaseKeyPress is a key on the project's row: Enter types a branch, d
// plans its removal; both write only through the dialog's y.
func (m *Model) projectBaseKeyPress(act Action, s *settingsPage, row settingRow) tea.Cmd {
	switch act {
	case ActOpen:
		if why := m.baseRefusal(); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		tpl, _, _ := rolecfg.DeliveryBase(m.env, m.cfg.project)
		s.edit, s.text, s.err = projectBaseKey, tpl, ""
	case ActReset:
		if _, has, _ := rolecfg.DeliveryBase(m.env, m.cfg.project); !has {
			m.ui.flash, m.ui.flashErr = "the template names no base: nothing to remove", true
			return nil
		}
		return m.openBaseDialog(nil, []string{""})
	}
	return nil
}

// projectBaseEditKey is a key while the branch is typed: Enter opens the
// dialog on it, Esc leaves.
func (m *Model) projectBaseEditKey(k Key, s *settingsPage) tea.Cmd {
	switch k.Code {
	case keyEscape:
		s.edit, s.err = "", ""
	case keyBackspace:
		if r := []rune(s.text); len(r) > 0 {
			s.text = string(r[:len(r)-1])
		}
	case keyRune:
		if len(s.text) < 100 && k.Rune > ' ' && k.Rune != 0x7f {
			s.text += string(k.Rune)
		}
	case keyEnter:
		b := strings.TrimSpace(s.text)
		if !config.ValidBranchName(b) {
			s.err = "not a branch name: " + b
			return nil
		}
		s.edit, s.err = "", ""
		return m.openBaseDialog(nil, []string{b})
	}
	return nil
}
