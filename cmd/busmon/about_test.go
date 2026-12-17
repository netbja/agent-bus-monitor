package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// busmon-about-modal (the person's validated design, 2026-12-15): About is a
// static modal centred over the active view, the view kept under it, dimmed;
// the versions from runtime data, y copies them, Esc or q closes; no
// animation, no replay. Update, Codex and holder facts move to Health (F5).

// aboutShell is the fixture shell with every source About reads faked.
func aboutShell(t *testing.T, w, h int) Model {
	t.Helper()
	m := fixtureShell(t, w, h)
	m.cfg.reader = &fakeRedisInfo{fakeReader: &fakeReader{calls: map[string]int{}}, info: bus.RedisInfo{Version: "8.12.2"}}
	m.cfg.settings.UpdateCheck = true
	m.cfg.about = aboutSources{
		agentbus: func() string { return "agentbus version v0.36.0-125-g921b37d50" },
		holder:   func(string) string { return "3 terminals, build 5a1b2c3d (+1 draining)" },
		update:   func() string { return "update v9.9.10 available (checked Dec 15 09:00)" },
		codex: func() string {
			return "codex 0.171.0 available (installed 0.170.0): npm install -g @openai/codex@latest"
		},
		runtime: func() (string, string) { return "go1.26.0", "linux/amd64" },
	}
	return m
}

// run feeds cmd's messages (batches walked) back into m; fade reports
// whether a fade frame was asked for.
func runAbout(t *testing.T, m Model, cmd tea.Cmd) (out Model, fade bool, clip string) {
	t.Helper()
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				walk(c)
			}
		case fadeMsg:
			fade = true
		case aboutVersionsMsg, buildHostMsg:
			next, more := m.Update(msg)
			m = next.(Model)
			walk(more)
		default:
			if s := fmt.Sprintf("%T", msg); strings.Contains(s, "setClipboard") {
				clip = fmt.Sprint(msg)
			}
		}
	}
	walk(cmd)
	return m, fade, clip
}

// openAboutIn presses A and feeds the versions read.
func openAboutIn(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressCmd(t, m, 'A')
	m, fade, _ := runAbout(t, m, cmd)
	if fade {
		t.Fatal("About asked for a fade frame: it is static")
	}
	return m
}

// box finds the modal's frame on the plain screen: its corners' place.
func aboutBox(t *testing.T, m Model) (x, y, w, h int) {
	t.Helper()
	rows := strings.Split(m.grid().plain(), "\n")
	for yy, r := range rows {
		if i := strings.Index(r, "About"); i > 0 && strings.Contains(r, "╭") {
			x = len([]rune(r[:strings.LastIndex(r[:i], "╭")]))
			y = yy
			end := strings.Index(r[i:], "╮")
			w = len([]rune(r[:i+end])) - x + 1
			for yy2 := yy + 1; yy2 < len(rows); yy2++ {
				if rr := []rune(rows[yy2]); x < len(rr) && rr[x] == '╰' {
					return x, y, w, yy2 - y + 1
				}
			}
		}
	}
	t.Fatalf("no About frame:\n%s", m.grid().plain())
	return
}

// A opens the modal over the view: no page pushed, the frame centred, every
// runtime value in it, the screen around it dimmed.
func TestAboutModalOverTheView(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {160, 45}, {190, 48}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := openAboutIn(t, aboutShell(t, size[0], size[1]))
			if m.ui.about == nil || m.rd.open() {
				t.Fatalf("modal %v, a page pushed %v", m.ui.about != nil, m.rd.open())
			}
			x, y, w, h := aboutBox(t, m)
			if lr := (size[0] - x - w) - x; lr < 0 || lr > 1 {
				t.Errorf("not centred across: x %d w %d on %d", x, w, size[0])
			}
			if tb := (size[1] - y - h) - y; tb < 0 || tb > 1 {
				t.Errorf("not centred down: y %d h %d on %d", y, h, size[1])
			}
			if size[0] >= 90 && (w < 76 || w > 84) || size[1] >= 30 && (h < 22 || h > 26) {
				t.Errorf("box %dx%d, want 76-84 x 22-26", w, h)
			}
			plain := m.grid().plain()
			for _, s := range []string{"busmon", buildinfo.Version, "agentbus", "v0.36.0-125-g921b37d50", "Protocol",
				fmt.Sprintf("v%d", bus.ProtocolVersion), "Go", "go1.26.0", "Platform", "linux/amd64", "Redis", "8.12.2",
				buildinfo.Source, "y  Copy versions", "Esc  Close"} {
				if !strings.Contains(plain, s) {
					t.Errorf("no %q in the modal", s)
				}
			}
			// Only the modal's own cells: the view around it (the Board's
			// detail pane at the right, board-redesign) shows through, dimmed.
			var rows []string
			for i, line := range strings.Split(plain, "\n") {
				if r := []rune(line); i >= y && i < y+h && len(r) >= x {
					rows = append(rows, string(r[x:min(len(r), x+w)]))
				}
			}
			box := strings.Join(rows, "\n")
			for _, s := range []string{"update v9.9.10", "terminals", "draining", "codex 0.171", "replay", "packet", "master " + GlyphArrowR} {
				if strings.Contains(box, s) {
					t.Errorf("%q still in About", s)
				}
			}
			g := m.grid()
			if c := g.at(0, size[1]-1); c.st.Fade != dimFade {
				t.Errorf("the screen behind is not dimmed: fade %d", c.st.Fade)
			}
			if c := g.at(x+2, y+2); c.st.Fade != 0 || !c.st.Surface {
				t.Errorf("the modal is not opaque: %+v", c.st)
			}
		})
	}
}

// A narrow, short terminal still gets a drawn box inside the screen with the
// versions, and a resize while it is open draws it again centred.
func TestAboutModalSmallAndResize(t *testing.T) {
	m := openAboutIn(t, aboutShell(t, 60, 20))
	x, y, w, h := aboutBox(t, m)
	if x < 0 || y < 0 || x+w > 60 || y+h > 20 {
		t.Fatalf("box %d,%d %dx%d off a 60x20 screen", x, y, w, h)
	}
	for _, s := range []string{"busmon", "Redis", "8.12.2", "Esc  Close"} {
		if !strings.Contains(m.grid().plain(), s) {
			t.Errorf("60x20: no %q", s)
		}
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 45})
	if m.ui.about == nil {
		t.Fatal("a resize closed About")
	}
	x, y, w, h = aboutBox(t, m)
	if lr := (160 - x - w) - x; lr < 0 || lr > 1 || (45-y-h)-y < 0 || (45-y-h)-y > 1 {
		t.Fatalf("after the resize: %d,%d %dx%d", x, y, w, h)
	}
}

// While it is open the keys and the mouse are About's: nothing reaches the
// view; y copies the versions; Esc and q close it, the view as it was.
func TestAboutModalKeys(t *testing.T) {
	base := aboutShell(t, 140, 40)
	base = keys(t, base, kTab, 'j', 'j')
	before := base.View().Content
	focus, sel := base.ui.focus, base.lists.of(base.ui.focus).sel
	for _, closer := range []any{kEsc, 'q'} {
		m := openAboutIn(t, base)
		m = keys(t, m, 'j', 'k', kTab, kEnter, '1', '2', 'r', 'A', '/', 'f')
		m = wheelAt(t, m, 5, 10, false)
		m = clickAt(t, m, 5, 10)
		if m.ui.about == nil || m.rd.open() || m.ui.focus != focus || m.lists.of(focus).sel != sel || m.ui.compose != nil || m.ui.line != lineNone {
			t.Fatalf("a key leaked: about %v, page %v, focus %v→%v, sel %q→%q", m.ui.about != nil, m.rd.open(), focus, m.ui.focus, sel, m.lists.of(focus).sel)
		}
		m, cmd := pressCmd(t, m, 'y')
		if cmd == nil || !strings.Contains(m.ui.flash, "versions copied") {
			t.Fatalf("y: cmd %v, flash %q", cmd != nil, m.ui.flash)
		}
		m = keys(t, m, closer)
		if m.ui.about != nil {
			t.Fatalf("%v did not close About", closer)
		}
		m.ui.flash = base.ui.flash
		if after := m.View().Content; after != before {
			t.Errorf("%v: the view is not as it was", closer)
		}
	}
}

// What y copies: the six versions, one a line, from the same values.
func TestAboutCopyText(t *testing.T) {
	m := openAboutIn(t, aboutShell(t, 120, 40))
	want := strings.Join([]string{"busmon " + buildinfo.Version, "agentbus v0.36.0-125-g921b37d50",
		fmt.Sprintf("protocol v%d", bus.ProtocolVersion), "go go1.26.0", "platform linux/amd64", "redis 8.12.2"}, "\n")
	if got := m.ui.about.versions.copyText(); got != want {
		t.Fatalf("copy %q, want %q", got, want)
	}
	// unknown values say ? and are copied as ?
	m = aboutShell(t, 120, 40)
	m.cfg.reader = &fakeRedisInfo{fakeReader: &fakeReader{calls: map[string]int{}}, err: os.ErrDeadlineExceeded}
	m.cfg.about.agentbus = func() string { return "agentbus ?" }
	m = openAboutIn(t, m)
	if got := m.ui.about.versions.copyText(); !strings.Contains(got, "agentbus ?") || !strings.Contains(got, "redis ?") {
		t.Fatalf("unknowns: %q", got)
	}
}

// agentbus beside busmon is marked when it is another build (a diagnostic
// the old page had); the same build or an unknown says nothing.
func TestAboutAgentbusMark(t *testing.T) {
	if r := agentbusRow("v2", "v1"); !strings.Contains(r.Note, GlyphNotEqual) || r.NoteRole != RoleAttention {
		t.Fatalf("differs: %+v", r)
	}
	for _, v := range []string{"v1", "agentbus ?"} {
		if r := agentbusRow(v, "v1"); r.Note != "" {
			t.Fatalf("%s: %+v", v, r)
		}
	}
}

// No animation is left: opening asks for no frame, a frame changes nothing,
// and r is no key of About.
func TestAboutIsStatic(t *testing.T) {
	m := openAboutIn(t, aboutShell(t, 120, 40))
	m.cfg.settings.Fade = true
	a := m.View().Content
	m = step(t, m, fadeMsg(m.now)) // the same time: only About could move
	if m.View().Content != a {
		t.Error("a fade frame moved something in About")
	}
	for _, b := range bindings(ModeOverlay) {
		if b.Hint == "replay" || strings.Contains(b.Help, "replay") {
			t.Errorf("a replay binding is left: %+v", b)
		}
	}
}

// Health (F5) keeps what About no longer shows: the update state, a newer
// Codex and the holder's terminals, read once when the page opens.
func TestHealthHostFacts(t *testing.T) {
	m := aboutShell(t, 140, 40)
	n := 0
	src := m.cfg.about
	m.cfg.about.holder = func(p string) string { n++; return src.holder(p) }
	m, cmd := pressCmd(t, m, tea.Key{Code: tea.KeyF5})
	m, _, _ = runAbout(t, m, cmd)
	plain := tokLinesText(m.rd.top().body) // the page's whole body: the section may be below the fold
	for _, s := range []string{"This build and host", "updates", "update v9.9.10 available", "codex", "0.171.0 available", "npm install -g @openai/codex@latest", "holder", "3 terminals, build 5a1b2c3d (+1 draining)"} {
		if !strings.Contains(plain, s) {
			t.Errorf("Health lacks %q", s)
		}
	}
	if n != 1 {
		t.Errorf("the holder read %d times, want once at the open", n)
	}
	for range 3 {
		m = step(t, m, tickMsg(shellNow))
	}
	if n != 1 {
		t.Errorf("the holder polled: %d reads", n)
	}
}

// The update state from the cache only; no holder answering reads ?.
func TestAboutSources(t *testing.T) {
	a := t.TempDir()
	if v := holderLine("demo", func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": a}[k] }); v != "?" {
		t.Fatalf("no holder: %q", v)
	}
	cache := filepath.Join(a, "latest.json")
	if s := updateState(cache, "v1.0.0"); !strings.Contains(s, "unknown") {
		t.Fatalf("no cache: %q", s)
	}
	os.WriteFile(cache, []byte(`{"checked_at":"2026-11-04T08:00:00Z","tag":"v1.1.0"}`), 0o600)
	if s := updateState(cache, "v1.0.0"); !strings.Contains(s, "v1.1.0 available") {
		t.Fatalf("newer: %q", s)
	}
	if s := updateState(cache, "v1.1.0"); !strings.HasPrefix(s, "up to date") {
		t.Fatalf("current: %q", s)
	}
	if s := updateState(cache, "dev"); !strings.Contains(s, "dev build") {
		t.Fatalf("dev: %q", s)
	}
	if r := updateRow("up to date (v1, checked Nov 3 18:37)"); r.Role != RoleOK || !strings.HasPrefix(r.Value, GlyphDone) {
		t.Fatalf("up to date: %+v", r)
	}
	if r := updateRow("update v2 available (checked Nov 3 18:37)"); r.Role != RoleAttention || !strings.HasPrefix(r.Value, GlyphUp) {
		t.Fatalf("newer: %+v", r)
	}
	if r := updateRow("update unknown (no check recorded)"); r.Role != RoleMuted {
		t.Fatalf("unknown: %+v", r)
	}
}

// The validated sizes and NO_COLOR, as goldens.
func TestAboutModalGoldens(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		w, h    int
		noColor bool
	}{{80, 24, false}, {120, 40, false}, {160, 45, false}, {190, 48, false}, {120, 40, true}} {
		name := fmt.Sprintf("about-modal-%dx%d.ansi", c.w, c.h)
		if c.noColor {
			name = fmt.Sprintf("about-modal-nocolor-%dx%d.ansi", c.w, c.h)
		}
		t.Run(name, func(t *testing.T) {
			withRendering(t, finedraw.ModeFine)
			if c.noColor {
				withPalette(t, "dark", true, 0)
			} else {
				withPalette(t, "dark", false, 1<<24)
			}
			m := aboutShell(t, c.w, c.h)
			m.paint = newPainter(th)
			m = openAboutIn(t, m)
			checkGolden(t, name, m.View().Content+"\n")
		})
	}
}

// foureyes r1: an open About holds off what opens by itself, as every modal
// does (overScreen, busyForModal): the decisions reminder does not open nor
// snooze under it, the idle view does not take the screen, and the tour and
// the header labels (which read the same two) wait; once About closes, the
// reminder opens and the view goes idle as before.
func TestAboutHoldsOffWhatOpensItself(t *testing.T) {
	// the reminder
	m := shellWith(t, 140, 40, shellConfig{settings: busmonSettings{Snooze: 15 * time.Minute}}, false)
	m.cfg.about = aboutShell(t, 140, 40).cfg.about
	m = openAboutIn(t, m)
	if m.ui.reminder != nil || m.ui.about == nil {
		t.Fatalf("setup: reminder %v, about %v", m.ui.reminder != nil, m.ui.about != nil)
	}
	m.cfg.settings.PopupAfter = time.Minute // the fixture's ask is long due: from now on the reminder is owed
	if !m.overScreen() || !m.busyForModal() {
		t.Fatalf("About open: overScreen %v, busyForModal %v", m.overScreen(), m.busyForModal())
	}
	snoozed := len(m.sig.cache.Snoozes)
	m = pollAt(t, m, time.Hour)
	if m.ui.reminder != nil || len(m.sig.cache.Snoozes) != snoozed {
		t.Fatalf("reminder under About: open %v, snoozes %d→%d", m.ui.reminder != nil, snoozed, len(m.sig.cache.Snoozes))
	}
	m = keys(t, m, kEsc)
	if m = pollAt(t, m, time.Hour+time.Second); m.ui.reminder == nil {
		t.Fatal("About closed: the due reminder did not open")
	}
	// the idle view
	m = idleShell(t, 140, 40, time.Minute)
	m.cfg.about = aboutShell(t, 140, 40).cfg.about
	m = openAboutIn(t, m)
	if m = pollAt(t, m, time.Hour); m.ui.idle || m.ui.about == nil {
		t.Fatalf("idle view under About: idle %v, about %v", m.ui.idle, m.ui.about != nil)
	}
	m = keys(t, m, kEsc)
	if m = pollAt(t, m, 3*time.Hour); !m.ui.idle {
		t.Fatal("About closed: the view never went idle")
	}
}
