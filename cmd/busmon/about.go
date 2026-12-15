package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
)

// About (A; busmon-about-modal, the person's validated design 2026-12-15): a
// static modal centred over the active view, the view kept under it and
// dimmed, as a confirm dialog is. The wordmark, the subtitle, six versions
// read from this build and this host, the repository and the licence; y
// copies the versions, Esc or q closes. It owns the keys and the mouse while
// open; the view under it keeps its focus, selection, filter and scroll, and
// busmon's polls go on. No animation: nothing schedules a frame for it. The
// update state, a newer Codex and the holder's terminals are Health's (F5,
// health_host.go).

// aboutModal is the open About: id names its read (a read of an earlier
// open is dropped).
type aboutModal struct {
	id       int
	versions aboutVersions
	loaded   bool
}

// aboutVersions are the rows the modal aligns and y copies.
type aboutVersions struct {
	Rows []aboutRow // busmon, agentbus, Protocol, Go, Platform, Redis
}

// aboutRow is a label, its value and an optional note after it (agentbus
// another build than busmon); Copy is the row's name in what y copies.
type aboutRow struct {
	Label, Value string
	Copy         string
	Role         Role // the value's colour
	Note         string
	NoteRole     Role
}

// copyText is what y copies: one "name value" a line.
func (v aboutVersions) copyText() string {
	lines := make([]string, 0, len(v.Rows))
	for _, r := range v.Rows {
		lines = append(lines, r.Copy+" "+r.Value)
	}
	return strings.Join(lines, "\n")
}

type aboutVersionsMsg struct {
	id int
	v  aboutVersions
}

// aboutSources is where About and Health's host facts read what busmon
// cannot know itself (a test replaces it).
type aboutSources struct {
	agentbus func() string                       // `agentbus version`'s line
	holder   func(project string) string         // the project's holder: its terminals and builds (Health)
	update   func() string                       // the update check's cached state (Health)
	codex    func() string                       // a newer Codex published, its line ("" = none; Health)
	runtime  func() (goVersion, platform string) // nil: this process's
}

// openAbout opens the modal over whatever is on screen and reads the
// versions in a command. A second A while it is open does nothing.
func (m *Model) openAbout() tea.Cmd {
	if m.ui.about != nil {
		return nil
	}
	m.ui.aboutSeq++
	id := m.ui.aboutSeq
	m.ui.about = &aboutModal{id: id}
	m.refresh()
	r, ctx, src := m.cfg.reader, m.cfg.ctx, m.cfg.about
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		redis := "?"
		if ri, ok := r.(redisInfoReader); ok {
			c, cancel := context.WithTimeout(ctx, 2*time.Second)
			if info, err := ri.RedisInfo(c); err == nil && info.Version != "" {
				redis = info.Version
			}
			cancel()
		}
		agentbus := "agentbus ?"
		if src.agentbus != nil {
			agentbus = src.agentbus()
		}
		goVer, platform := runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH
		if src.runtime != nil {
			goVer, platform = src.runtime()
		}
		return aboutVersionsMsg{id: id, v: aboutVersions{Rows: []aboutRow{
			{Label: "busmon", Copy: "busmon", Value: buildinfo.Version},
			agentbusRow(strings.TrimPrefix(agentbus, "agentbus version "), buildinfo.Version),
			{Label: "Protocol", Copy: "protocol", Value: fmt.Sprintf("v%d", bus.ProtocolVersion)},
			{Label: "Go", Copy: "go", Value: goVer},
			{Label: "Platform", Copy: "platform", Value: platform},
			{Label: "Redis", Copy: "redis", Value: redis},
		}}}
	}
}

func (m *Model) gotAboutVersions(msg aboutVersionsMsg) {
	if a := m.ui.about; a != nil && a.id == msg.id {
		a.versions, a.loaded = msg.v, true
		m.refresh()
	}
}

// aboutKey is a key while About is open: y copies, Esc or q closes, every
// other key is About's and does nothing.
func (m *Model) aboutKey(k Key) tea.Cmd {
	switch {
	case k.Code == keyEscape, k.Code == keyRune && k.Rune == 'q':
		m.ui.about = nil
		m.refresh()
	case k.Code == keyRune && k.Rune == 'y':
		if a := m.ui.about; a.loaded {
			return m.copy(a.versions.copyText(), "versions")
		}
		m.ui.flash, m.ui.flashErr = "the versions are still being read", true
		m.refresh()
	}
	return nil
}

// agentbusRow is the agentbus beside busmon, marked when it is another build
// (an unknown version says nothing).
func agentbusRow(v, busmon string) aboutRow {
	if v == "agentbus ?" {
		v = "?"
	}
	r := aboutRow{Label: "agentbus", Copy: "agentbus", Value: v}
	if v != "?" && v != busmon {
		r.Note, r.NoteRole = GlyphNotEqual+" busmon", RoleAttention
	}
	return r
}

// aboutLogo is the wordmark, two rows of half blocks: AGENT-BUS. Every row
// is aboutLogoW cells.
var aboutLogo = [2]string{
	"▄▀█ █▀▀ █▀▀ █▄ █ ▀█▀ ▄▄ █▄▄ █ █ █▀",
	"█▀█ █▄█ ██▄ █ ▀█  █     █▄█ █▄█ ▄█",
}

const (
	aboutLogoW   = 34
	aboutLabelW  = 12 // "Platform" and its gap
	aboutBoxW    = 80 // the validated 76-84 columns
	aboutSubline = "Multi-agent coordination over Redis Streams"
)

// aboutItem is a line of the modal: its words, how it is placed, and the
// order in which it gives its room up on a short screen (0: never).
type aboutItem struct {
	line  Line
	align int // 0 centred, 1 the versions' column, 2 the action bar, 3 a rule
	drop  int
}

// aboutItems are the modal's lines inside the frame, top to bottom, for an
// interior iw cells wide.
func aboutItems(a *aboutModal, iw int) []aboutItem {
	var out []aboutItem
	add := func(l Line, align, drop int) { out = append(out, aboutItem{l, align, drop}) }
	blank := func(drop int) { add(nil, 0, drop) }
	blank(1)
	if iw >= aboutLogoW+2 {
		for _, row := range aboutLogo {
			add(Line{{Text: row, Role: RoleAccent, Bold: true}}, 0, 6)
		}
		add(Line{{Text: "m o n i t o r", Role: RoleAccent}}, 0, 6)
	} else {
		add(Line{{Text: "agent-bus monitor", Role: RoleAccent, Bold: true}}, 0, 0)
	}
	add(Line{{Text: aboutSubline, Role: RoleMuted}}, 0, 5)
	blank(2)
	add(nil, 3, 4)
	blank(2)
	if !a.loaded {
		add(Line{{Text: "reading the versions" + GlyphEllipsis, Role: RoleMuted}}, 0, 0)
	} else {
		for _, r := range a.versions.Rows {
			role := r.Role
			if r.Value == "?" {
				role = RoleMuted
			}
			l := Line{{Text: Fit(r.Label, aboutLabelW), Role: RoleMuted}, {Text: Preview(r.Value), Role: role}}
			if r.Note != "" {
				l = append(l, Seg{Text: "  " + r.Note, Role: r.NoteRole})
			}
			add(l, 1, 0)
		}
	}
	blank(1)
	add(Line{{Text: buildinfo.Source, Role: RoleAccent}}, 0, 0)
	blank(3)
	add(Line{{Text: buildinfo.License + " License " + GlyphNone + " " + GlyphCopyright + " " + buildinfo.Year + " " + buildinfo.Author, Role: RoleMuted}}, 0, 0) // the mockup's words; LICENSE's own are buildinfo.Copyright
	blank(1)
	add(nil, 3, 4)
	add(nil, 2, 0) // the action bar, drawn by drawAbout
	return out
}

// aboutLayout fits the items to a w x h screen: the box (centred, at most
// aboutBoxW across, as tall as its items), and the items kept, the ones
// that give their room up first dropped until they fit.
func aboutLayout(a *aboutModal, w, h int) (Rect, []aboutItem) {
	bw := min(aboutBoxW, max(0, w-2))
	items := aboutItems(a, bw-4)
	for level := 1; len(items)+2 > h-2 && level <= 6; level++ {
		var kept []aboutItem
		for _, it := range items {
			if it.drop != level {
				kept = append(kept, it)
			}
		}
		items = kept
	}
	bh := min(len(items)+2, max(0, h))
	return Rect{(w - bw) / 2, max(0, (h-bh)/2), bw, bh}, items
}

// drawAbout draws the open modal over g.
func (m *Model) drawAbout(g *grid) {
	box, items := aboutLayout(m.ui.about, m.width, m.height)
	if !dialogDrawn(box) {
		return
	}
	drawModalBox(g, box, Frame{Title: Line{{Text: "About", Role: RoleText}}, Focused: true, Hue: RoleAccent})
	iw := box.W - 4 // a padding cell each side
	x0 := box.X + 2
	colW := 0 // the versions' column: as wide as its widest row, centred as one block
	for _, it := range items {
		if it.align == 1 {
			colW = max(colW, it.line.Width())
		}
	}
	for i, it := range items {
		y := box.Y + 1 + i
		if y >= box.Y+box.H-1 {
			break
		}
		switch it.align {
		case 0:
			lw := min(it.line.Width(), iw)
			drawLine(g, x0+(iw-lw)/2, y, lw, it.line, false)
		case 1:
			off := max(0, (iw-colW)/2)
			drawLine(g, x0+off, y, iw-off, it.line, false)
		case 3:
			inset := 0
			if i < len(items)/2 { // the rule under the subtitle is inset, the footer's spans the box
				inset = iw / 8
			}
			drawLine(g, x0+inset, y, iw-2*inset, Line{{Text: strings.Repeat(glyphHorizontal, max(0, iw-2*inset)), Role: RoleLine}}, false)
		case 2:
			left := Line{{Text: "y", Role: RoleAccent, Bold: true}, {Text: "  Copy versions", Role: RoleMuted}}
			right := Line{{Text: "Esc", Role: RoleAccent, Bold: true}, {Text: "  Close", Role: RoleMuted}}
			drawLine(g, x0, y, iw, left, false)
			if rw := right.Width(); rw+left.Width()+2 <= iw {
				drawLine(g, x0+iw-rw, y, rw, right, false)
			}
		}
	}
	keepSurface(g, box)
}

// realAboutSources reads the binaries beside busmon and the files of this
// host, each bounded.
func realAboutSources(getenv func(string) string) aboutSources {
	return aboutSources{
		agentbus: func() string {
			return versionLine(agentbusBeside(), []string{"version"}, "agentbus version ", "agentbus ?")
		},
		holder: func(project string) string { return holderLine(project, getenv) },
		update: func() string { return updateState(updateCachePath(), buildinfo.Version) },
	}
}

// versionLine is the first line of `bin args` starting with prefix, within
// 2 s, else unknown.
func versionLine(bin string, args []string, prefix, unknown string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		return unknown
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, prefix) {
			return strings.TrimSpace(l)
		}
	}
	return unknown
}

// holderLine is the project's holder as Health says it: "3 terminals, build
// <key>" ("+N draining" when older builds still hold some), or ? when no
// holder answers within 2 s.
func holderLine(project string, getenv func(string) string) string {
	h, err := holder.NewHost(project, holder.BuildID(), getenv)
	if err != nil {
		return "?"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	info, err := h.Describe(ctx)
	if err != nil || len(info.Builds) == 0 {
		return "?"
	}
	line := fmt.Sprintf("%d terminals, build %s", info.Terms, info.Builds[0])
	if n := len(info.Draining); n > 0 {
		line += fmt.Sprintf(" (+%d draining)", n)
	}
	return line
}

// updateState is the update check's cached answer, never a network call: a
// newer release, up to date, or unknown.
func updateState(cachePath, version string) string {
	if version == "dev" {
		return "update not checked on a dev build"
	}
	var c updateCache
	b, err := os.ReadFile(cachePath)
	if cachePath == "" || err != nil || json.Unmarshal(b, &c) != nil || c.Tag == "" {
		return "update unknown (no check recorded)"
	}
	when := c.CheckedAt.Local().Format("Jan 2 15:04")
	if buildinfo.Newer(c.Tag, version) {
		return "update " + c.Tag + " available (checked " + when + ")"
	}
	return "up to date (" + c.Tag + ", checked " + when + ")"
}
