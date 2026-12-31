package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// busmon-kanban §7.2, step 2b: the gauges' provider icons and an agent's
// flags cell carry a label too, on the machinery of the header's icons.

// providerSpan is the header span of provider's gauge icon.
func providerSpan(t *testing.T, m Model, provider string) headerSpan {
	t.Helper()
	_, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
	for _, s := range spans {
		if s.hit == hitProvider && s.key == provider {
			return s
		}
	}
	t.Fatalf("no icon span for %s: %+v", provider, spans)
	return headerSpan{}
}

// flagCell is agent's flags cell on screen: its first cell and width.
func flagCell(t *testing.T, m Model, agent string) (int, int, int) {
	t.Helper()
	x, y, w, ok := m.flagCellOf(agent)
	if !ok {
		t.Fatalf("no flags cell for %s", agent)
	}
	return x, y, w
}

func plainRow(m Model, y int) string { return strings.Split(m.grid().plain(), "\n")[y] }

func TestGaugeIconLabel(t *testing.T) {
	pinLocal(t)
	m := iconShell(t, 160, 45, iconsNerd)
	s := providerSpan(t, m, "anthropic")
	if s.w != Width(nerdByProvider["anthropic"])+1 {
		t.Fatalf("the span is the icon pair, %d cells: %+v", Width(nerdByProvider["anthropic"])+1, s)
	}
	y := m.layout.Header.Y + s.row
	m = moveTo(t, m, s.x, y)
	want := "claude " + GlyphDash + " usage quota of its accounts (busiest window 62% used)"
	if !strings.Contains(plainRow(m, y+1), want) {
		t.Fatalf("no label %q under the icon:\n%s", want, m.grid().plain())
	}
	// The held provider says its hold.
	g := providerSpan(t, m, "xai")
	m = moveTo(t, m, g.x, m.layout.Header.Y+g.row)
	if want := "grok " + GlyphDash + " usage quota of its accounts (held until 15:44)"; !strings.Contains(m.grid().plain(), want) {
		t.Fatalf("no label %q:\n%s", want, m.grid().plain())
	}
	// The gauge itself, right of the icon, is no target.
	m = moveTo(t, m, s.x+s.w+2, y)
	if m.ui.hover.hit != hitNone {
		t.Fatalf("a label on the gauge's bar: %+v", m.ui.hover)
	}
}

func TestGaugeIconLabelWords(t *testing.T) {
	now := shellNow
	d := headerData{now: now, holds: map[string]int64{}}
	for name, c := range map[string]struct {
		b    bus.BudgetSnapshot
		want string
	}{
		"unknown":   {bus.BudgetSnapshot{Unknown: true}, "not measured yet"},
		"no window": {bus.BudgetSnapshot{}, "not measured yet"},
		"unlimited": {bus.BudgetSnapshot{Unlimited: true}, "unlimited"},
		"busiest": {bus.BudgetSnapshot{Windows: []bus.BudgetWindow{
			{Name: "agent text", UsedPct: 12, ResetsAt: now.Add(time.Hour).Unix()},
			{Name: "7d", UsedPct: 80.4, ResetsAt: now.Add(48 * time.Hour).Unix()}}}, "busiest window 80% used"},
	} {
		d.budgets = map[string]bus.BudgetSnapshot{"openai": c.b}
		got := providerLabelText("openai", d)
		if got != "codex "+GlyphDash+" usage quota of its accounts ("+c.want+")" {
			t.Errorf("%s: %q", name, got)
		}
		if strings.Contains(got, "agent text") {
			t.Errorf("%s: a window's name in the label: %q", name, got)
		}
	}
}

// No icon, no span: off mode, and the medium tier, where gauges carry none.
func TestGaugeIconSpanOnlyWithItsIcon(t *testing.T) {
	for _, c := range []struct {
		mode string
		w, h int
	}{{iconsOff, 160, 45}, {iconsNerd, 100, 40}} {
		m := iconShell(t, c.w, c.h, c.mode)
		_, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
		for _, s := range spans {
			if s.hit == hitProvider {
				t.Errorf("%s %d: a provider span with no icon: %+v", c.mode, c.w, s)
			}
		}
	}
}

func TestFlagCellLabel(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	x, y, w := flagCell(t, m, "qa")
	if got := string([]rune(plainRow(m, y))[x : x+w]); !strings.HasPrefix(got, "held") {
		t.Fatalf("the cell at %d+%d reads %q", x, w, got)
	}
	m = moveTo(t, m, x+1, y)
	want := "flags " + GlyphDash + " held: its provider's quota is held, no wake " + GlyphNone + " code-intel " + GlyphCross + ": its code index is not working"
	if !strings.Contains(plainRow(m, y+1), want) {
		t.Fatalf("no label %q under the cell:\n%s", want, m.grid().plain())
	}
	// The message beside it is no target.
	m = moveTo(t, m, x+w+3, y)
	if m.ui.hover.hit != hitNone {
		t.Fatalf("a label on the message: %+v", m.ui.hover)
	}
}

// Fixed words only: a fallback profile, a presence reason or a wake state
// the bus holds never reach the label.
func TestFlagLabelNeverAgentText(t *testing.T) {
	a := &agentState{state: "idle", registered: true, fallback: &bus.FallbackRecord{Profile: "agent text one"},
		wake: &bus.WakeRecord{State: "agent text two"}, judgedAt: shellNow}
	fs := agentFlags(a, false)
	if len(fs) != 2 {
		t.Fatalf("flags %+v", fs)
	}
	got := flagsLabel(fs, false)
	if strings.Contains(got, "agent text") || !strings.Contains(got, "fallback: ") || !strings.Contains(got, "wake: ") {
		t.Fatalf("label %q", got)
	}
}

// Every flag agentFlags can give has its fixed words.
func TestEveryFlagHasHelp(t *testing.T) {
	now := shellNow
	a := &agentState{state: "working", registered: true, judgedAt: now, held: true, forYou: true, swapping: true, reloading: true,
		retiring: false, repairing: true, handoff: true, fallback: &bus.FallbackRecord{Profile: "p"}, gated: 2, armed: true, stale: 3,
		obsBusy: false, obsState: "idle", obsAt: now, obsSince: now.Add(-time.Hour), idleHintAfter: time.Minute,
		clientUpdate: &bus.ClientUpdate{Client: "c"}, popDoneAt: now.Add(-time.Minute),
		wake: &bus.WakeRecord{Escalated: "true", State: "deferred"}, pid: 4, model: &bus.ModelVerdict{PID: 4, Verdict: "drift"},
		helper: &bus.HelperRecord{State: bus.HelperOff, At: now.UnixMilli()}}
	a.host.draft, a.host.skip = true, "x"
	a.wip.max, a.wip.inFlight = 2, []request{{Task: "t"}}
	fs := agentFlags(a, true)
	if len(fs) < 18 {
		t.Fatalf("fixture gives %d flags: %+v", len(fs), fs)
	}
	for _, st := range []string{"pending", "unobserved", "prompting", "prompted"} {
		fs = append(fs, agentFlags(&agentState{judgedAt: now, wake: &bus.WakeRecord{Escalated: st, State: st}}, false)...)
	}
	fs = append(fs, agentFlags(&agentState{state: "idle", judgedAt: now, obsBusy: true, obsAt: now}, false)...)
	for _, f := range fs {
		if f.Help == "" || !strings.Contains(f.Help, ": ") {
			t.Errorf("flag %q: help %q", f.Word, f.Help)
		}
	}
}

// §7.2 the cost holds in the Agents panel: motions in one cell render once.
func TestFlagHoverRendersOnChange(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	x, y, w := flagCell(t, m, "docs")
	m.View()
	base := m.cache.renders
	for i := 0; i < 500; i++ {
		m = moveTo(t, m, x+i%w, y)
		m.View()
	}
	if got := m.cache.renders - base; got != 1 {
		t.Fatalf("500 motions in one cell rendered %d times, want 1", got)
	}
	x2, y2, _ := flagCell(t, m, "coder")
	m = moveTo(t, m, x2, y2)
	m.View()
	if got := m.cache.renders - base; got != 2 {
		t.Fatalf("a second cell: %d renders, want 2", got)
	}
}

// A click on the cell shows the label, and selects the row as before.
func TestFlagCellClick(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	x, y, _ := flagCell(t, m, "docs")
	m = clickAt(t, m, x, y)
	if m.lists.agents.sel != "docs" {
		t.Fatalf("the click no longer selects the row: %q", m.lists.agents.sel)
	}
	if !strings.Contains(m.grid().plain(), "flags "+GlyphDash+" armed: ") {
		t.Fatalf("click: no label\n%s", m.grid().plain())
	}
}

// A window over the screen owns the mouse here too; the reader covers its
// own rect.
func TestFlagHoverNotUnderAWindow(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	x, y, _ := flagCell(t, m, "docs")
	m.ui.merge = &mergeDialog{}
	if n := moveTo(t, m, x, y); n.ui.hover.hit != hitNone {
		t.Fatalf("a label under the merge window: %+v", n.ui.hover)
	}
	g := providerSpan(t, m, "anthropic")
	if n := moveTo(t, m, g.x, m.layout.Header.Y+g.row); n.ui.hover.hit != hitNone {
		t.Fatalf("a gauge label under the merge window: %+v", n.ui.hover)
	}
}

// The label of the bottom agent goes above its cell when no line is under it.
func TestFlagLabelOnScreen(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	x, y, _ := flagCell(t, m, "docs")
	m = moveTo(t, m, x, y)
	m.ui.hover.y = m.height - 1
	g := newGrid(m.width, m.height)
	m.drawHover(g, m.headerData())
	if !strings.Contains(strings.Split(g.plain(), "\n")[m.height-2], "armed: ") {
		t.Fatalf("the label is not above the last line:\n%s", g.plain())
	}
}

func TestHoverGaugesGoldens(t *testing.T) {
	pinLocal(t)
	gauge := func(t *testing.T, m Model) (int, int) {
		s := providerSpan(t, m, "anthropic")
		return s.x, m.layout.Header.Y + s.row
	}
	flag := func(t *testing.T, m Model) (int, int) {
		x, y, _ := flagCell(t, m, "foureyes") // the top row: in view at every size
		return x, y
	}
	type golden struct {
		name string
		w, h int
		to   func(t *testing.T, m Model) (int, int)
	}
	var cases []golden
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		// a gauge carries its icon in the wide header only, and at 120 the
		// person's name, shorter without [human], takes the icons' room
		// (busmon-icons §4: the pairs go first)
		if size[0] >= 160 {
			cases = append(cases, golden{fmt.Sprintf("gauge-hover-%dx%d.ansi", size[0], size[1]), size[0], size[1], gauge})
		}
		cases = append(cases, golden{fmt.Sprintf("flag-hover-%dx%d.ansi", size[0], size[1]), size[0], size[1], flag})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withRendering(t, finedraw.ModeFine)
			withPalette(t, "dark", false, 1<<24)
			m := iconShell(t, c.w, c.h, iconsNerd)
			m.paint = newPainter(th)
			x, y := c.to(t, m)
			m = step(t, m, tea.MouseMotionMsg{X: x, Y: y})
			if m.ui.hover.hit == hitNone {
				t.Fatalf("no label at %d,%d", x, y)
			}
			checkGolden(t, c.name, m.View().Content+"\n")
		})
	}
}

func TestHelpListsGaugeAndFlagLabels(t *testing.T) {
	var all []string
	for _, l := range helpText() {
		all = append(all, l.text())
	}
	if help := strings.Join(all, "\n"); !strings.Contains(help, "gauge's provider icon") || !strings.Contains(help, "flags cell") {
		t.Fatal("F1 does not say the gauges and the flags carry a label")
	}
}

// Narrow, the reader covers the Agents tab: no flags label under it.
func TestFlagHoverNotUnderTheReader(t *testing.T) {
	m := iconShell(t, 70, 30, iconsNerd)
	m.ui.agentsMore = true             // X: the flags
	m = keys(t, m, tea.Key{Code: '4'}) // the Agents tab
	x, y, _ := flagCell(t, m, "docs")
	m = clickAt(t, m, x, y) // selects docs
	m = clickAt(t, m, x, y) // opens it
	if !m.rd.open() || !m.readerRect().contains(x, y) {
		t.Fatalf("fixture: the reader does not cover the cell (open %v)", m.rd.open())
	}
	if n := moveTo(t, m, x, y); n.ui.hover.hit != hitNone {
		t.Fatalf("a label under the reader: %+v", n.ui.hover)
	}
}

// A scrolled Agents list: the cell is on its agent's row.
func TestFlagCellScrolled(t *testing.T) {
	m := iconShell(t, 160, 24, iconsNerd)
	lst := &m.lists.agents
	last := lst.items[len(lst.items)-1].Key
	x, y, _ := flagCell(t, m, lst.items[1].Key) // not the selected row: a click there opens it
	m = clickAt(t, m, x, y)
	for range lst.items {
		m = keys(t, m, tea.Key{Code: 'j'})
	}
	m.grid() // the list's viewport follows the selection when drawn
	if m.lists.agents.top == 0 {
		t.Fatalf("fixture: the list did not scroll (%d rows)", m.lists.agents.rows())
	}
	x, y, _ = flagCell(t, m, last)
	if row := plainRow(m, y); !strings.Contains(row, last) {
		t.Fatalf("the cell of %s is on row %d: %q", last, y, row)
	}
	m = moveTo(t, m, x, y)
	if m.ui.hover.hit != hitFlags || m.ui.hover.key != last {
		t.Fatalf("hover %+v, want %s's cell", m.ui.hover, last)
	}
}

// A cell with no flag but the bg badge is a target too: the badge's words.
func TestFlagCellBadgeOnly(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	s := m.snap
	d := s.agents["docs"]
	d.armed, d.stale, d.bgFailed = false, 0, true // "bg?" and no flag
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	fc, ok := m.agentCell("docs")
	if !ok || len(fc.flags) != 0 || !fc.badge {
		t.Fatalf("fixture: cell %+v", fc)
	}
	x, y, w := flagCell(t, m, "docs")
	m = moveTo(t, m, x+w-2, y)
	if want := "flags " + GlyphDash + " bg: background work it runs"; !strings.Contains(plainRow(m, y+1), want) {
		t.Fatalf("no label %q:\n%s", want, m.grid().plain())
	}
}

// Under a window, motions over a target change nothing: no render either.
func TestHoverUnderAWindowRendersNothing(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	x, y, w := flagCell(t, m, "docs")
	g := providerSpan(t, m, "anthropic")
	m.ui.merge = &mergeDialog{}
	m = step(t, m, pollMsg{snap: m.snap, at: shellNow})
	m.View()
	base := m.cache.renders
	for i := 0; i < 100; i++ {
		m = moveTo(t, m, x+i%w, y)
		m.View()
		m = moveTo(t, m, g.x, m.layout.Header.Y+g.row)
		m.View()
	}
	if got := m.cache.renders - base; got != 0 {
		t.Fatalf("motions under the merge window rendered %d times", got)
	}
}

// The label says the flags the cell draws, not those left to the agent's page.
func TestFlagLabelOnlyDrawnFlags(t *testing.T) {
	a := &agentState{state: "idle", registered: true, judgedAt: shellNow, armed: true, stale: 2, gated: 1}
	_, fc := agentRowCell(iconsOff, "x", a, true, TierWide, 160, shellNow, true)
	if len(agentFlags(a, true)) < 3 || len(fc.flags) != 2 {
		t.Fatalf("fixture: %d flags, %d drawn", len(agentFlags(a, true)), len(fc.flags))
	}
	if got := flagsLabel(fc.flags, false); strings.Contains(got, "stale:") || strings.Contains(got, "armed:") {
		t.Fatalf("a flag not drawn in the label: %q", got)
	}
}

// A click on a gauge's icon shows its label (terminals and tmux without
// motion reports, §7.2).
func TestGaugeIconClick(t *testing.T) {
	m := iconShell(t, 160, 45, iconsNerd)
	s := providerSpan(t, m, "anthropic")
	y := m.layout.Header.Y + s.row
	m = clickAt(t, m, s.x, y)
	if m.ui.hover.hit != hitProvider || m.ui.hover.key != "anthropic" {
		t.Fatalf("click: hover %+v", m.ui.hover)
	}
	if !strings.Contains(plainRow(m, y+1), "claude "+GlyphDash+" usage quota of its accounts") {
		t.Fatalf("click: no label under the icon\n%s", m.grid().plain())
	}
}
