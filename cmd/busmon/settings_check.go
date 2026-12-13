package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// A list key with options (notify.events, notify.quiet_exempt,
// sound.events; notify.targets from notify.toml) is a checklist under its
// row (config-closed-sets §3.4): ↑↓ move, Space toggles, Enter writes the
// checked values in the options' order, Esc leaves the file as it is. It
// has no filter, so Space is never text.

// checkItem is one line of a checklist.
type checkItem struct {
	value, label string
	on           bool
	// unknown: a value in the file that is not an option ([!]), dropped at
	// Enter and never checked again.
	unknown bool
	// note follows a value that is not an option but is kept while checked
	// (a target notify.toml lacks).
	note string
}

// checkList is an open checklist and its cursor.
type checkList struct {
	items []checkItem
	sel   int
}

// newCheckList is opts, each checked when current holds it, then current's
// other values: kept and checked with note when note is set (notify.targets,
// whose rule takes any name), else shown [!] to be dropped.
func newCheckList(opts []config.Option, current []string, note string) *checkList {
	l := &checkList{}
	is := func(v string) bool {
		return slices.ContainsFunc(opts, func(o config.Option) bool { return o.Value == v })
	}
	for _, o := range opts {
		label := o.Label
		if label == o.Value {
			label = ""
		}
		l.items = append(l.items, checkItem{value: o.Value, label: label, on: slices.Contains(current, o.Value)})
	}
	var seen []string
	for _, v := range current {
		if is(v) || slices.Contains(seen, v) {
			continue
		}
		seen = append(seen, v)
		if note != "" {
			l.items = append(l.items, checkItem{value: v, on: true, note: note})
		} else {
			l.items = append(l.items, checkItem{value: v, unknown: true})
		}
	}
	return l
}

// values are the checked values, in the list's order (the options' first).
func (l *checkList) values() []string {
	out := []string{}
	for _, it := range l.items {
		if it.on { // an unknown value is never on: Space skips it
			out = append(out, it.value)
		}
	}
	return out
}

// checkListKey is a key while the checklist is open (Esc is the editor's).
func (m *Model) checkListKey(s *settingsPage, k Key, name, path string) tea.Cmd {
	l := s.check
	switch {
	case k.Code == keyUp:
		l.sel = max(0, l.sel-1)
	case k.Code == keyDown:
		l.sel = max(0, min(len(l.items)-1, l.sel+1))
	case k.Code == keyRune && k.Rune == ' ':
		if l.sel < len(l.items) && !l.items[l.sel].unknown {
			l.items[l.sel].on = !l.items[l.sel].on
		}
	case k.Code == keyEnter:
		v := l.values()
		if why := settingRefusal(m.settingsGetenv(), name, v); why != "" {
			s.err = why
			return nil
		}
		return m.settingsCmd(func() error { return config.SetAsPerson(path, name, v) }, name)
	}
	return nil
}

// settingsCheckList opens row's checklist: the key's options, or for
// notify.targets notify.toml's targets (config cannot read notify.toml),
// checked as the row's values are.
func (m *Model) settingsCheckList(s *settingsPage, key *config.Key, row settingRow) *checkList {
	if row.Key == "notify.targets" {
		var opts []config.Option
		for _, r := range s.refs {
			if !slices.ContainsFunc(opts, func(o config.Option) bool { return o.Value == r.name }) {
				opts = append(opts, config.Option{Value: r.name, Label: r.name})
			}
		}
		return newCheckList(opts, row.Items, "(not in notify.toml)")
	}
	return newCheckList(key.Choices(), row.Items, "")
}

// lines are the checklist under its row, then its keys; every line fits
// width.
func (l *checkList) lines(width int) []Line {
	indent := "      "
	var out []Line
	for i, it := range l.items {
		mark, role := "  ", RoleText
		if i == l.sel {
			mark, role = GlyphSelect+" ", RoleAccent
		}
		box := "[ ] "
		if it.on {
			box = "[x] "
		}
		line := Line{S(RoleText, indent), S(role, mark)}
		switch {
		case it.unknown:
			line = append(line, S(RoleAttention, "[!] "+Preview(it.value)+": not a known value, dropped when you press Enter"))
		default:
			line = append(line, S(role, box), Seg{Text: Preview(it.value), Role: role, Bold: i == l.sel})
			if it.label != "" {
				line = append(line, S(RoleMuted, "  "+Preview(it.label)))
			}
			if it.note != "" {
				line = append(line, S(RoleAttention, " "+it.note))
			}
		}
		out = append(out, FitLine(line, width))
	}
	out = append(out, FitLine(Line{S(RoleText, indent), S(RoleMuted, GlyphUp+GlyphDownArrow+" move "+GlyphNone+" space checks or unchecks "+GlyphNone+" enter writes the checked ones "+GlyphNone+" esc cancels")}, width))
	return out
}
