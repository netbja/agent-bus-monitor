package main

import (
	"context"
	"fmt"
	"os"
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
	// worktrees is the checkout's linked worktrees (busmon-worktree-overlay):
	// their disk use and the orphans no open board entry holds.
	worktrees wtScan
}

type buildHostMsg struct {
	serial int
	f      buildHost
}

// buildHostCmd reads the facts for the Health page with that serial.
func (m *Model) buildHostCmd(serial int) tea.Cmd {
	src, project, check := m.cfg.about, m.cfg.project, m.cfg.settings.UpdateCheck
	wts, held, ctx := m.cfg.worktrees, heldBranchSet(m.snap.board), m.cfg.ctx
	if ctx == nil {
		ctx = context.Background()
	}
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
		f.worktrees = wtScan{Err: "no checkout of this project known here"}
		if wts != nil {
			if repo, _, err := wts(); err != nil {
				f.worktrees = wtScan{Err: err.Error()}
			} else {
				f.worktrees = scanWorktrees(ctx, repo, held, wtGitEnv(os.Environ()))
			}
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
	row("worktrees", worktreesRow(f.worktrees))
	return out
}

// worktreesRow is Health's worktrees line: how many, their disk use, the
// orphans (no open board entry holds their branch); what was not read says
// unknown, never none.
func worktreesRow(s wtScan) Line {
	if s.Err != "" {
		return Line{S(RoleMuted, "worktrees unknown: "+Preview(s.Err))}
	}
	text := fmt.Sprintf("%d worktrees", s.Count)
	if s.Count == 1 {
		text = "1 worktree"
	}
	if s.SizeKnown {
		text += " · " + wtBytes(s.Bytes)
	} else {
		text += " · disk use unknown"
	}
	out := Line{S(RoleText, text)}
	switch {
	case !s.OrphansKnown:
		out = append(out, S(RoleMuted, " · orphans unknown (the board is not read)"))
	case len(s.Orphans) == 0:
		out = append(out, S(RoleMuted, " · no orphan"))
	default:
		names := s.Orphans[:min(len(s.Orphans), 6)]
		more := ""
		if n := len(s.Orphans) - len(names); n > 0 {
			more = fmt.Sprintf(" +%d", n)
		}
		what := fmt.Sprintf(" · %d orphans: ", len(s.Orphans))
		if len(s.Orphans) == 1 {
			what = " · 1 orphan: "
		}
		out = append(out, S(RoleAttention, what+Preview(strings.Join(names, ", "))+more))
	}
	return out
}

// wtBytes is a disk use: B, KB, MB, then GB with one decimal.
func wtBytes(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return humanBytes(n)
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
