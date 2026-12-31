package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

const trueColor = 1 << 24

// themeShell is a shell started as main starts it: its settings read from
// getenv and flags, its theme resolved from them on a terminal of colors.
func themeShell(t *testing.T, w, h, colors int, noColor bool, getenv func(string) string, flags settingsFlags, cfg shellConfig) Model {
	t.Helper()
	saved := th
	t.Cleanup(func() { th = saved; setEnterSends(false) }) // the fixtures' own (shellWith applies this shell's)
	cfg.settings = loadBusmonSettings(getenv, flags)
	cfg.settings.PopupAfter, cfg.settings.IdleView = 0, 0 // no window of its own over the fixture's open questions
	cfg.getenv, cfg.flags = getenv, flags
	cfg.retheme = func(name string) (*Theme, error) { return ResolveTheme(name, "", "", noColor, colors) }
	now, err := cfg.retheme(cfg.settings.Theme)
	if err != nil {
		t.Fatal(err)
	}
	th = now
	return shellWith(t, w, h, cfg, false)
}

func fileTheme(getenv func(string) string) string {
	return config.Resolver{Files: []*config.File{config.Load(config.Path(getenv), "config.toml")}}.Get("display.theme").Value.(string)
}

// clickTheme clicks the header's switch and runs the write it starts.
func clickTheme(t *testing.T, m Model) Model {
	t.Helper()
	x, y := chipX(t, m, hitTheme)
	next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	return run(t, next.(Model), cmd)
}

// painted is m's painted screen without the message line's words.
func painted(m Model) string {
	m.ui.flash, m.ui.flashErr = "", false
	m.refresh()
	return m.frameGrid().render(m.paint)
}

// A click switches the running screen, every cell of it as a busmon started
// in that theme draws it, and writes display.theme; the next one goes back.
func TestThemeClick(t *testing.T) {
	getenv := settingsEnv(t, "# mine\n[display]\nlimit = 30\n", "", nil)
	m := themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{})
	dark := painted(m)
	if x, y := chipX(t, m, hitTheme); y != 0 || string([]rune(strings.Split(screen(m), "\n")[y])[x]) != GlyphDark {
		t.Fatalf("no %s on the first line:\n%s", GlyphDark, screen(m))
	}
	x, y := chipX(t, m, hitTheme)
	next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m = next.(Model); th.Palette() != PaletteLight || fileTheme(getenv) != "auto" {
		t.Fatal("the screen waits for the write")
	}
	m = run(t, m, cmd)
	if fileTheme(getenv) != "light" || !strings.HasPrefix(configText(t, getenv), "# mine\n") || !strings.Contains(configText(t, getenv), "limit = 30") {
		t.Fatalf("config.toml: %q", configText(t, getenv))
	}
	if !strings.Contains(m.ui.flash, "light theme, saved") || m.ui.flashErr || !strings.Contains(screen(m), GlyphLight) {
		t.Fatalf("flash %q:\n%s", m.ui.flash, screen(m))
	}
	light := painted(m)
	if fresh := painted(themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{})); light != fresh || light == dark {
		t.Fatal("the switched screen is not the one a busmon started in light draws")
	}
	m = clickTheme(t, m)
	if fileTheme(getenv) != "dark" || painted(m) != dark {
		t.Fatalf("back to dark: %q", configText(t, getenv))
	}
}

// The keyboard's way: /theme, from the panels, even when the header has no
// room for the icon.
func TestThemeCommand(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {60, 24}} {
		getenv := settingsEnv(t, "", "", nil)
		m := themeShell(t, size[0], size[1], trueColor, false, getenv, settingsFlags{}, shellConfig{})
		m = typeText(t, m, "/theme")
		m2, cmd := pressCmd(t, m, kEnter)
		m = run(t, m2, cmd)
		if th.Palette() != PaletteLight || fileTheme(getenv) != "light" {
			t.Errorf("%v: theme %v, file %q", size, th.Palette(), fileTheme(getenv))
		}
	}
}

// Over the open chat the switch works too, and the text being typed stays.
func TestThemeClickOverChat(t *testing.T) {
	getenv := settingsEnv(t, "", "", nil)
	m := themeShell(t, 150, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{w: &fakeWriter{}})
	m = typeText(t, openChat(t, m, "coder"), "half a word")
	m = clickTheme(t, m)
	if th.Palette() != PaletteLight || m.ui.compose == nil || !strings.Contains(screen(m), "half a word") {
		t.Fatalf("chat:\n%s", screen(m))
	}
}

// --theme or the environment decides at each start: the screen switches, no
// file is written, and the line says which one wins.
func TestThemeForced(t *testing.T) {
	for name, c := range map[string]struct {
		flags settingsFlags
		env   map[string]string
		says  string
	}{
		"flag": {settingsFlags{Theme: "dark"}, nil, "--theme"},
		"env":  {settingsFlags{}, map[string]string{"AGENT_BUS_BUSMON_THEME": "dark"}, "AGENT_BUS_BUSMON_THEME"},
		"both": {settingsFlags{Theme: "dark"}, map[string]string{"AGENT_BUS_BUSMON_THEME": "light"}, "--theme"},
	} {
		getenv := settingsEnv(t, "[display]\ntheme = \"dark\"\n", "", c.env)
		m := clickTheme(t, themeShell(t, 160, 45, trueColor, false, getenv, c.flags, shellConfig{}))
		if th.Palette() != PaletteLight || configText(t, getenv) != "[display]\ntheme = \"dark\"\n" {
			t.Errorf("%s: palette %v, file %q", name, th.Palette(), configText(t, getenv))
		}
		if !strings.Contains(m.ui.flash, "not saved") || !strings.Contains(m.ui.flash, c.says+" ") {
			t.Errorf("%s: flash %q", name, m.ui.flash)
		}
		if m = clickTheme(t, m); th.Palette() != PaletteDark {
			t.Errorf("%s: no way back", name)
		}
	}
}

// Two quick clicks: one write at a time, and the file ends as the screen.
func TestThemeQuickClicks(t *testing.T) {
	getenv := settingsEnv(t, "", "", nil)
	m := themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{})
	x, y := chipX(t, m, hitTheme)
	click := tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
	next, first := m.Update(click)
	next, second := next.(Model).Update(click)
	m = run(t, next.(Model), second) // were it a write, it would land before the first
	next, again := m.Update(first())
	if m = run(t, next.(Model), again); th.Palette() != PaletteDark || fileTheme(getenv) != "dark" || m.ui.themeSaving {
		t.Fatalf("screen %v, file %q", th.Palette(), fileTheme(getenv))
	}
}

// A write that fails keeps the theme on screen and says it is not saved; the
// next click may write again.
func TestThemeWriteFails(t *testing.T) {
	getenv := settingsEnv(t, "[display\n", "", nil)
	m := clickTheme(t, themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{}))
	if th.Palette() != PaletteLight || !m.ui.flashErr || !strings.Contains(m.ui.flash, "not saved") || configText(t, getenv) != "[display\n" {
		t.Fatalf("flash %q, file %q", m.ui.flash, configText(t, getenv))
	}
	if err := os.WriteFile(filepath.Join(getenv("XDG_CONFIG_HOME"), "agentbus", "config.toml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if clickTheme(t, m); fileTheme(getenv) != "dark" {
		t.Fatal("no write after a failed one")
	}
}

// Without true colour the two themes share their colours: the choice is
// saved, the icon turns, and the line says why nothing else moved.
func TestThemeFewColours(t *testing.T) {
	for name, c := range map[string]struct {
		colors  int
		noColor bool
	}{"16 colours": {16, false}, "NO_COLOR": {trueColor, true}} {
		getenv := settingsEnv(t, "", "", nil)
		m := clickTheme(t, themeShell(t, 160, 45, c.colors, c.noColor, getenv, settingsFlags{}, shellConfig{}))
		if fileTheme(getenv) != "light" || !strings.Contains(m.ui.flash, "same colours") || !strings.Contains(screen(m), GlyphLight) {
			t.Errorf("%s: file %q, flash %q", name, fileTheme(getenv), m.ui.flash)
		}
	}
}

// Read-only (a stopped project), nothing is written and nothing switches, as
// for every other setting.
func TestThemeReadOnly(t *testing.T) {
	getenv := settingsEnv(t, "", "", nil)
	m := themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{from: "trading"})
	m.snap.dispatch = "stopped"
	if !m.readOnly() {
		t.Fatal("the fixture is not read-only")
	}
	if m = clickTheme(t, m); th.Palette() != PaletteDark || m.ui.flash != readOnlyLine || configText(t, getenv) != "" {
		t.Fatalf("palette %v, flash %q", th.Palette(), m.ui.flash)
	}
}

// The label says what is on and what a click does; no icon when busmon has no
// way to switch.
func TestThemeLabel(t *testing.T) {
	m := themeShell(t, 160, 45, trueColor, false, settingsEnv(t, "", "", nil), settingsFlags{}, shellConfig{})
	x, y := chipX(t, m, hitTheme)
	if s := screen(moveTo(t, m, x, y)); !strings.Contains(s, "theme "+GlyphDash+" dark now; a click or /theme switches to light") {
		t.Fatalf("label:\n%s", s)
	}
	m.cfg.retheme = nil
	if d := m.headerData(); d.theme != "" {
		t.Fatal("an icon that does nothing")
	}
}

// The header's icon by display.icons and theme: with nerd a filled moon or sun
// and its blank cell, else ☾ or ☼ alone; in the text's colour. Every cell of it
// names the theme under the pointer and switches on a click.
func TestThemeIconByMode(t *testing.T) {
	for _, c := range []struct{ mode, theme, other, cells string }{
		{iconsOff, "dark", "light", "☾"}, {iconsOff, "light", "dark", "☼"},
		{iconsFont, "dark", "light", "☾"}, {iconsFont, "light", "dark", "☼"},
		{iconsNerd, "dark", "light", "\U000f0f65 "}, {iconsNerd, "light", "dark", "\U000f05a8 "},
	} {
		t.Run(c.mode+" "+c.theme, func(t *testing.T) {
			if known := slices.Contains(IconGlyphs, strings.TrimSpace(c.cells)); known != (c.mode == iconsNerd) {
				t.Errorf("%q in IconGlyphs: %v", c.cells, known) // the width and pairing tests walk that list
			}
			for i := range []rune(c.cells) {
				getenv := settingsEnv(t, "[display]\ntheme = \""+c.theme+"\"\nicons = \""+c.mode+"\"\n", "", nil)
				m := themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{})
				lines, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
				at := slices.IndexFunc(spans, func(s headerSpan) bool { return s.hit == hitTheme })
				if at < 0 {
					t.Fatalf("no icon: %q", lines[0].text())
				}
				s := spans[at]
				if got := string([]rune(lines[s.row].text())[s.x : s.x+s.w]); got != c.cells {
					t.Fatalf("the icon's cells are %q, want %q", got, c.cells)
				}
				if j := slices.IndexFunc(lines[s.row], func(g Seg) bool { return strings.Contains(g.Text, c.cells) }); j < 0 || lines[s.row][j].Role != RoleText {
					t.Fatalf("the icon is not in the text's colour: %+v", lines[s.row])
				}
				x, y := s.x+i, m.layout.Header.Y+s.row
				if got := screen(moveTo(t, m, x, y)); !strings.Contains(got, "theme "+GlyphDash+" "+c.theme+" now; a click or /theme switches to "+c.other) {
					t.Fatalf("cell %d: label:\n%s", i, got)
				}
				next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				if run(t, next.(Model), cmd); fileTheme(getenv) != c.other {
					t.Fatalf("a click on cell %d: theme %q", i, fileTheme(getenv))
				}
			}
		})
	}
}

// F1 shows the two icons display.icons draws, and no other's.
func TestThemeIconHelp(t *testing.T) {
	defer func(m string) { iconMode = m }(iconMode)
	for mode, want := range map[string][]string{iconsOff: {"☼", "☾"}, iconsFont: {"☼", "☾"}, iconsNerd: {"\U000f05a8 ", "\U000f0f65 "}} {
		iconMode = mode
		help := plainOf(helpText())
		for _, g := range []string{"☼", "☾", "\U000f05a8 ", "\U000f0f65 "} {
			if strings.Contains(help, g) != slices.Contains(want, g) {
				t.Errorf("%s: F1 has %q: %v", mode, g, !slices.Contains(want, g))
			}
		}
	}
}

// themeRoomModes are the header's icon without and with its blank cell.
var themeRoomModes = map[string]string{iconsOff: "☾", iconsNerd: "\U000f0f65"}

// At every width and tier the icon, when drawn, is its span, alone on its
// cells; it takes room from the clock and the chat's chevron only, and it is there from 100 columns on.
func TestThemeIconRoom(t *testing.T) {
	for mode, glyph := range themeRoomModes {
		t.Run(mode, func(t *testing.T) { themeIconRoom(t, mode, glyph) })
	}
}

func themeIconRoom(t *testing.T, mode, glyph string) {
	m := themeShell(t, 160, 45, trueColor, false, settingsEnv(t, "", "", nil), settingsFlags{}, shellConfig{})
	m.cfg.settings.Icons = mode
	cells := map[string]int{iconsOff: 1, iconsNerd: 2}[mode]
	clock := m.now.Format("15:04:05")
	for w := 20; w <= 260; w++ {
		for _, tier := range []Tier{TierNarrow, TierMedium, TierWide} {
			d := m.headerData()
			with, spans := headerLayout(d, w, tier, 2)
			d.theme = ""
			without, _ := headerLayout(d, w, tier, 2)
			n := 0
			for _, s := range spans {
				if s.hit != hitTheme {
					continue
				}
				n++
				if got := []rune(with[s.row].text()); s.row != 0 || s.w != cells || string(got[s.x]) != glyph || strings.TrimSpace(string(got[s.x+1:s.x+cells])) != "" {
					t.Fatalf("width %d: the span is not the icon: %+v %q", w, s, string(got))
				}
			}
			if with[0].Width() != w || with[1].text() != without[1].text() {
				t.Fatalf("width %d tier %v: %q", w, tier, with[0].text())
			}
			strip := func(l Line) string {
				return strings.Join(strings.Fields(strings.NewReplacer(glyph, "", clock, "", d.chevron, "").Replace(l.text())), " ")
			}
			if a, b := strip(with[0]), strip(without[0]); a != b {
				t.Fatalf("width %d tier %v: the icon moved more than the clock and the chevron:\n%s\n%s", w, tier, a, b)
			}
			if w >= 100 && n != 1 {
				t.Errorf("width %d tier %v: %d icons in %q", w, tier, n, with[0].text())
			}
		}
	}
}

// The launch's badge is two cells wider than the plain name it becomes a few
// seconds later: at no width does the icon or the clock come only then.
func TestThemeIconStaysWhenTheBadgeEnds(t *testing.T) {
	for mode, glyph := range themeRoomModes {
		t.Run(mode, func(t *testing.T) { themeIconStays(t, mode, glyph) })
	}
}

func themeIconStays(t *testing.T, mode, glyph string) {
	m := themeShell(t, 160, 45, trueColor, false, settingsEnv(t, "", "", nil), settingsFlags{}, shellConfig{})
	m.cfg.settings.Icons = mode
	clock := m.now.Format("15:04:05")
	for w := 20; w <= 260; w++ {
		for _, tier := range []Tier{TierNarrow, TierMedium, TierWide} {
			d := m.headerData()
			d.badge = true
			launch := headerRows(d, w, tier, 2)[0].text()
			d.badge = false
			later := headerRows(d, w, tier, 2)[0].text()
			for _, part := range []string{glyph, clock} {
				if strings.Contains(launch, part) != strings.Contains(later, part) {
					t.Errorf("width %d tier %v: %s\n%s\n%s", w, tier, part, launch, later)
				}
			}
		}
	}
}

// A terminal too small to draw the page has no icon to click.
func TestThemeTooSmall(t *testing.T) {
	getenv := settingsEnv(t, "", "", nil)
	m := themeShell(t, 160, 45, trueColor, false, getenv, settingsFlags{}, shellConfig{})
	x, y := chipX(t, m, hitTheme)
	m = step(t, m, tea.WindowSizeMsg{Width: 20, Height: 4})
	for _, at := range [][2]int{{x, y}, {0, 0}, {19, 0}} {
		next, cmd := m.Update(tea.MouseClickMsg{X: at[0], Y: at[1], Button: tea.MouseLeft})
		m = run(t, next.(Model), cmd)
	}
	if th.Palette() != PaletteDark || configText(t, getenv) != "" {
		t.Fatal("a click on nothing switched the theme")
	}
}
