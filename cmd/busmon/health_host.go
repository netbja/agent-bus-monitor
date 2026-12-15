package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Health's "This build and host" (busmon-about-modal §4): what About showed
// before it became a modal, kept here: the update check's cached state, a
// newer Codex with its install command, and the project's holder (its
// terminals, its build, the older builds draining). Read once when F5 opens,
// in a command, never polled.

// buildHost are the lines, read or not yet.
type buildHost struct {
	loaded              bool
	update, codex, hold string
}

type buildHostMsg struct {
	serial int
	f      buildHost
}

// buildHostCmd reads the facts for the Health page with that serial.
func (m *Model) buildHostCmd(serial int) tea.Cmd {
	src, project, check := m.cfg.about, m.cfg.project, m.cfg.settings.UpdateCheck
	return func() tea.Msg {
		f := buildHost{loaded: true, update: "update unknown", hold: "?"}
		switch {
		case !check:
			f.update = "update check off (updates.check)"
		case src.update != nil:
			f.update = src.update()
		}
		if src.codex != nil {
			f.codex = src.codex()
		}
		if src.holder != nil {
			f.hold = src.holder(project)
		}
		return buildHostMsg{serial: serial, f: f}
	}
}

func (m *Model) gotBuildHost(msg buildHostMsg) {
	for i := range m.rd.pages {
		if p := &m.rd.pages[i]; p.serial == msg.serial && p.kind == ovHealth {
			p.host, p.dirty = msg.f, true
			m.refresh()
		}
	}
}

// buildHostSection is the section's lines under Health's checks.
func buildHostSection(f buildHost, width int) []Line {
	out := []Line{nil, listSection("This build and host")}
	row := func(label string, value Line) {
		out = append(out, FitLine(append(Line{S(RoleMuted, "  "+Fit(label, 10))}, value...), width))
	}
	if !f.loaded {
		row("", Line{S(RoleMuted, "reading"+GlyphEllipsis)})
		return out
	}
	u := updateRow(f.update)
	row("updates", Line{S(u.Role, Preview(u.Value))})
	if f.codex != "" {
		c := codexRow(f.codex)
		row("codex", Line{S(c.Role, Preview(c.Value)), S(c.NoteRole, "  "+Preview(c.Note))})
	}
	role := RoleText
	if f.hold == "?" {
		role = RoleMuted
	} else if strings.Contains(f.hold, "draining") {
		role = RoleAttention
	}
	row("holder", Line{S(role, Preview(f.hold))})
	return out
}

// updateRow is the update check's cached state, marked: up to date, a
// newer release, or muted when nothing is known.
func updateRow(state string) aboutRow {
	r := aboutRow{Label: "updates", Value: state, Role: RoleMuted}
	switch {
	case strings.HasPrefix(state, "up to date"):
		r.Value, r.Role = GlyphDone+" "+state, RoleOK
	case strings.HasPrefix(state, "update ") && strings.Contains(state, " available"):
		r.Value, r.Role = GlyphUp+" "+state, RoleAttention
	}
	return r
}
