package main

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// The quick light or dark switch (ui-theme-toggle): the header's icon and
// /theme. The screen changes at once, then display.theme is written as
// /follow writes its setting. --theme and the environment win over the file
// at every start, so under either one nothing is written.

// themeSavedMsg is the switch's write of display.theme done (name: the value).
type themeSavedMsg struct {
	name string
	err  error
}

func themeName(light bool) string {
	if light {
		return "light"
	}
	return "dark"
}

// themeShown is the theme on screen, which the header's switch names; "" when
// busmon has no way to switch.
func (m Model) themeShown() string {
	if m.cfg.retheme == nil || th == nil {
		return ""
	}
	return themeName(th.light)
}

// themeIcon is theme's icon in the display.icons mode: nerd's, wider than a
// cell, with the blank cell it spills into; else one cell of text.
func themeIcon(mode, theme string) string {
	light := theme == themeName(true)
	switch {
	case mode == iconsNerd && light:
		return nfSun + " "
	case mode == iconsNerd:
		return nfMoon + " "
	case light:
		return GlyphLight
	}
	return GlyphDark
}

// themeLabel is the icon's hover label, theme on screen.
func themeLabel(theme string) string {
	light := theme == themeName(true)
	return "theme " + GlyphDash + " " + theme + " now; a click or /theme switches to " + themeName(!light)
}

// themeForcedBy is what sets the theme above config.toml, "" for nothing.
func (m Model) themeForcedBy() string {
	if m.cfg.flags.Theme != "" {
		return "--theme"
	}
	env, ok := strings.CutPrefix(config.Resolver{Getenv: m.settingsGetenv()}.Get("display.theme").Source, "env ")
	if !ok {
		return ""
	}
	return env
}

// toggleTheme draws the screen in the other theme and saves it.
func (m *Model) toggleTheme() tea.Cmd {
	if m.cfg.retheme == nil || m.refuseReadOnly() { // a config.toml write (readonly.go)
		return nil
	}
	name := themeName(!th.light)
	t, err := m.cfg.retheme(name)
	if err != nil {
		m.ui.flash, m.ui.flashErr = "display.theme: "+err.Error(), true
		return nil
	}
	th, m.cfg.settings.Theme, m.paint = t, name, newPainter(t)
	m.gen++ // the rows are drawn again in its colours
	if by := m.themeForcedBy(); by != "" {
		m.ui.flash, m.ui.flashErr = name+" theme, not saved: "+by+" decides at the next start"+themeSame(), false
		return nil
	}
	if m.ui.themeSaving { // gotThemeSaved writes the last choice
		return nil
	}
	return m.saveTheme()
}

// themeSame says why a switch changed nothing but the icon.
func themeSame() string {
	if th.Animated() {
		return ""
	}
	return "; the same colours here, without true colour"
}

// saveTheme writes the theme on screen, one write at a time.
func (m *Model) saveTheme() tea.Cmd {
	m.ui.themeSaving = true
	path, name := config.Path(m.settingsGetenv()), m.cfg.settings.Theme
	return func() tea.Msg {
		if path == "" {
			return themeSavedMsg{name: name, err: errors.New("no config.toml to write (no HOME)")}
		}
		return themeSavedMsg{name: name, err: config.Set(path, "display.theme", name)}
	}
}

// gotThemeSaved takes the write's end: the theme changed since is written
// next. No settings page is open here: a header click and every palette
// command close it first.
func (m *Model) gotThemeSaved(msg themeSavedMsg) tea.Cmd {
	m.ui.themeSaving = false
	name := m.cfg.settings.Theme
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = name+" theme, not saved: "+msg.err.Error(), true
		return nil
	}
	if name != msg.name {
		return m.saveTheme()
	}
	m.ui.flash, m.ui.flashErr = name+" theme, saved (C sets auto again)"+themeSame(), false
	return nil
}
