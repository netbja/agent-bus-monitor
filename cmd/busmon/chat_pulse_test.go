package main

import (
	tea "charm.land/bubbletea/v2"
	"strings"
	"testing"
	"time"
)

// chat-pulse-leds (the person's directive 1797701836185-0, animation C
// "Pulse"): a working agent's mark in the chat is three LEDs, U+25CF, 3 cells
// wide, eight frames of 160 ms (a 1.28 s cycle) while it pulses. The Agents
// panel keeps its single LED.

// wantPulse is the directive's frame table, LED1/LED2/LED3 in percent.
var wantPulse = [8][3]int{
	{15, 15, 15}, {40, 15, 15}, {70, 40, 15}, {100, 70, 40},
	{70, 100, 70}, {40, 70, 100}, {15, 40, 70}, {15, 15, 40},
}

// pulsingCoder: declared working and its pane seen busy, fresh (the fixture's
// coder is paused: its row would say so).
func pulsingCoder(a *agentState) {
	a.state, a.obsBusy, a.obsAt, a.paused = "working", true, shellNow, false
}

// cycleStart is the first pulse cycle's start after shellNow: frame 1 begins
// there, frame k at k-1 times 160 ms later.
func cycleStart() time.Time {
	const cycle = 1280
	return time.UnixMilli((shellNow.UnixMilli()/cycle + 1) * cycle).UTC()
}

// chatLEDs are the status line's LED segments at m.now, in order.
func chatLEDs(m Model, agent string) []Seg {
	var out []Seg
	for _, s := range m.chatAgentStatus(agent) {
		if s.Text == GlyphWorking || s.Text == GlyphSmallDot {
			out = append(out, s)
		}
	}
	return out
}

// pulseChat is the chat open on a pulsing coder, the dark palette, fades on.
func pulseChat(t *testing.T, palette string, noColor bool, colors int) Model {
	t.Helper()
	withPalette(t, palette, noColor, colors)
	m := animChatShell(t)
	m.cfg.settings.Fade = true
	m = openChat(t, m, "coder")
	return withAgent(t, m, "coder", pulsingCoder)
}

// Every frame of the table, at its start and its end, and the cycle's
// return to frame 1 after 1.28 s: each LED in its level's colour.
func TestChatPulseFrameTable(t *testing.T) {
	m := pulseChat(t, "dark", false, 1<<24)
	base := cycleStart()
	for k := 0; k <= 8; k++ {
		for _, off := range []time.Duration{0, 159 * time.Millisecond} {
			m.now = base.Add(time.Duration(k)*160*time.Millisecond + off)
			want := wantPulse[k%8]
			leds := chatLEDs(m, "coder")
			if len(leds) != 3 {
				t.Fatalf("frame %d +%v: %d LEDs in %q, want 3", k+1, off, len(leds), lineText(m.chatAgentStatus("coder")))
			}
			for i, s := range leds {
				if s.Text != GlyphWorking || s.Ink != th.pulseInk(want[i]) || s.Role != RoleOK || s.Fade != 0 {
					t.Fatalf("frame %d +%v LED%d: %+v, want %s in the %d%% colour", k%8+1, off, i+1, s, GlyphWorking, want[i])
				}
			}
		}
	}
}

// The screen draws them: the three LEDs over the input, each in its
// frame's ink, one frame later the next frame's.
func TestChatPulseIsDrawn(t *testing.T) {
	m := pulseChat(t, "dark", false, 1<<24)
	base := cycleStart()
	for _, k := range []int{3, 4} { // frames 4 and 5: every LED changes
		m = step(t, m, fadeMsg(base.Add(time.Duration(k)*160*time.Millisecond+10*time.Millisecond)))
		lines := paneText(m)
		i := paneRow(lines, strings.Repeat(GlyphWorking+" ", 3)+" ")
		if i < 0 {
			t.Fatalf("no status line:\n%s", strings.Join(lines, "\n"))
		}
		x := strings.Index(lines[i], strings.Repeat(GlyphWorking+" ", 3)+" ")
		if x < 0 {
			t.Fatalf("no three LEDs on %q", lines[i])
		}
		col := len([]rune(lines[i][:x]))
		for j := range 3 {
			c := paneCell(m, i, col+2*j)
			if c.text != GlyphWorking || c.st.Ink != th.pulseInk(wantPulse[k][j]) {
				t.Fatalf("frame %d LED%d drawn %q ink %v, want %v", k+1, j+1, c.text, c.st.Ink, th.pulseInk(wantPulse[k][j]))
			}
		}
	}
}

// Fixed width: the LEDs take 5 cells, a space between them (D§PR8), and the agent's name the same column at
// every frame, pulsing or still (working, its pane not seen busy).
func TestChatPulseFixedWidth(t *testing.T) {
	m := pulseChat(t, "dark", false, 1<<24)
	base := cycleStart()
	nameAt := func(m Model) (int, int) {
		s := lineText(m.chatAgentStatus("coder"))
		return len([]rune(s[:strings.Index(s, "coder")])), len([]rune(s))
	}
	m.now = base
	col0, w0 := nameAt(m)
	if col0 != 1+5+1 {
		t.Fatalf("name at column %d in %q, want 7 (a space, 3 LEDs a space apart, a space)", col0, lineText(m.chatAgentStatus("coder")))
	}
	for d := time.Duration(0); d < 1280*time.Millisecond; d += 20 * time.Millisecond {
		m.now = base.Add(d)
		if col, w := nameAt(m); col != col0 || w != w0 {
			t.Fatalf("+%v: name at %d width %d, want %d and %d", d, col, w, col0, w0)
		}
	}
	still := withAgent(t, m, "coder", func(a *agentState) { a.state, a.obsBusy, a.paused = "working", false, false })
	if col, w := nameAt(still); col != col0 || w != w0 {
		t.Fatalf("still: name at %d width %d, want %d and %d", col, w, col0, w0)
	}
}

// Working with no fresh busy observation: three LEDs, still, all at full.
func TestChatPulseStillWhenNotSeenBusy(t *testing.T) {
	m := pulseChat(t, "dark", false, 1<<24)
	m = withAgent(t, m, "coder", func(a *agentState) { a.state, a.obsBusy, a.paused = "working", false, false })
	for d := time.Duration(0); d < 1280*time.Millisecond; d += 160 * time.Millisecond {
		m.now = cycleStart().Add(d)
		leds := chatLEDs(m, "coder")
		if len(leds) != 3 {
			t.Fatalf("%d LEDs, want 3", len(leds))
		}
		for i, s := range leds {
			if s.Ink != th.pulseInk(100) {
				t.Fatalf("+%v LED%d ink %v, want the 100%% colour", d, i+1, s.Ink)
			}
		}
	}
}

// The agent stops: its idle mark at once, no LED, and the frame chain ends
// with the next frame (16 colours: the Agents rows take no frame there).
func TestChatPulseStopsWhenTheAgentStops(t *testing.T) {
	m := pulseChat(t, "dark", false, 256)
	if !m.sig.fading {
		t.Fatalf("no frame armed with the chat on a pulsing agent")
	}
	m = withAgent(t, m, "coder", func(a *agentState) { a.state, a.obsBusy, a.paused = "idle", false, false })
	if leds := chatLEDs(m, "coder"); len(leds) != 0 {
		t.Fatalf("%d LEDs on an idle agent: %q", len(leds), lineText(m.chatAgentStatus("coder")))
	}
	if s := lineText(m.chatAgentStatus("coder")); !strings.Contains(s, GlyphIdle+" coder") {
		t.Fatalf("status %q, want the idle mark", s)
	}
	m = step(t, m, fadeMsg(shellNow.Add(100*time.Millisecond)))
	if m.sig.fading {
		t.Fatalf("a frame re-armed after the agent stopped")
	}
}

// Only while the chat shows: a pulsing agent with the chat closed arms no
// frame on 16 colours; opening the chat on it does.
func TestChatPulseOnlyWhileTheChatShows(t *testing.T) {
	withPalette(t, "dark", false, 256)
	m := animChatShell(t)
	m.cfg.settings.Fade = true
	m = withAgent(t, m, "coder", pulsingCoder)
	if m.sig.fading {
		t.Fatalf("a frame armed with no chat open")
	}
	m = openChat(t, m, "coder")
	m = withAgent(t, m, "coder", pulsingCoder)
	if !m.sig.fading {
		t.Fatalf("no frame armed with the chat open on the pulsing agent")
	}
}

// One chain: polls while a frame is armed arm none; a frame arms exactly one.
func TestChatPulseNoDuplicateChain(t *testing.T) {
	m := pulseChat(t, "dark", false, 256)
	got := armedTicks(t)
	m = withAgent(t, m, "coder", pulsingCoder)
	m = withAgent(t, m, "coder", pulsingCoder)
	if len(*got) != 0 {
		t.Fatalf("polls armed %d frames over the armed one", len(*got))
	}
	m = step(t, m, fadeMsg(shellNow.Add(100*time.Millisecond)))
	if len(*got) != 1 {
		t.Fatalf("a frame armed %d frames, want 1", len(*got))
	}
}

// The person's fade setting off: the LEDs stay still at full, no frame armed.
func TestChatPulseFadeOff(t *testing.T) {
	withPalette(t, "dark", false, 256)
	m := animChatShell(t)
	m.cfg.settings.Fade = false
	m = openChat(t, m, "coder")
	m = withAgent(t, m, "coder", pulsingCoder)
	if m.sig.fading {
		t.Fatalf("a frame armed with fades off")
	}
	m.now = cycleStart()
	leds := chatLEDs(m, "coder")
	if len(leds) != 3 {
		t.Fatalf("%d LEDs, want 3", len(leds))
	}
	for i, s := range leds {
		if s.Ink != th.pulseInk(100) {
			t.Fatalf("LED%d ink %v, want the 100%% colour", i+1, s.Ink)
		}
	}
}

// The Agents panel keeps its single LED: the row's glyph cell is one
// GlyphWorking in RoleOK on the agents' fade, no ink of the pulse's.
func TestChatPulseLeavesTheAgentsLED(t *testing.T) {
	m := pulseChat(t, "dark", false, 1<<24)
	l, _ := agentRowCell("", "coder", m.snap.agents["coder"], false, TierWide, 120, m.now, true)
	s := l[0]
	if strings.TrimRight(s.Text, " ") != GlyphWorking || s.Role != RoleOK || s.Fade != fadeLevel(m.now) || s.Ink != colorDefault {
		t.Fatalf("row LED %+v, want one %s in RoleOK at fade %d", s, GlyphWorking, fadeLevel(m.now))
	}
	if strings.Count(lineText(l), GlyphWorking) != 1 {
		t.Fatalf("row %q, want one LED", lineText(l))
	}
}

// The levels' colours per palette: the directive's dark values; light, the
// same steps from the light OK green towards white; 16 colours, lime, green
// and gray (two of four levels share gray: there is no fourth green).
func TestChatPulsePalettes(t *testing.T) {
	for _, c := range []struct {
		palette string
		colors  int
		want    map[int]string
	}{
		{"dark", 1 << 24, map[int]string{100: "#7EE2A8", 70: "#4EAD7B", 40: "#307553", 15: "#204534"}},
		{"light", 1 << 24, map[int]string{100: "#1A7F37", 70: "#5FA573", 40: "#A3CCAF", 15: "#DDECE1"}},
		{"dark", 256, map[int]string{100: "lime", 70: "green", 40: "gray", 15: "gray"}},
		{"light", 256, map[int]string{100: "lime", 70: "green", 40: "gray", 15: "gray"}},
	} {
		withPalette(t, c.palette, false, c.colors)
		for lvl, name := range c.want {
			if got := th.pulseInk(lvl); got != getColor(strings.ToLower(name)) {
				t.Errorf("%s/%d: %d%% is %v, want %s", c.palette, c.colors, lvl, got, name)
			}
		}
	}
}

// Contrast on true colour: full reads as a mark (3:1) on the palette's
// background, and each lower level stands closer to the background.
func TestChatPulseContrast(t *testing.T) {
	for _, c := range []struct {
		palette string
		bg      Color
	}{{"dark", getColor("#000000")}, {"light", lightBG}} {
		withPalette(t, c.palette, false, 1<<24)
		if r := contrast(th.pulseInk(100), c.bg); r < 3 {
			t.Errorf("%s: full LED %.2f:1 on its background, want 3:1", c.palette, r)
		}
		prev := contrast(th.pulseInk(100), c.bg)
		for _, lvl := range []int{70, 40, 15} {
			r := contrast(th.pulseInk(lvl), c.bg)
			if r >= prev {
				t.Errorf("%s: %d%% at %.2f:1, not below the level above (%.2f:1)", c.palette, lvl, r, prev)
			}
			prev = r
		}
	}
}

// NO_COLOR has no levels to show: a LED at 70% or more is U+25CF, a dimmer
// one GlyphSmallDot, still 3 cells.
func TestChatPulseNoColor(t *testing.T) {
	m := pulseChat(t, "dark", true, 1<<24)
	base := cycleStart()
	for k, want := range []string{"◦◦◦", "◦◦◦", "●◦◦", "●●◦", "●●●", "◦●●", "◦◦●", "◦◦◦"} {
		m.now = base.Add(time.Duration(k) * 160 * time.Millisecond)
		var got string
		for _, s := range chatLEDs(m, "coder") {
			got += s.Text
		}
		if got != want {
			t.Fatalf("frame %d: %q, want %q", k+1, got, want)
		}
	}
}

// pinKeyClock pins the clock a key's time is read from, at *at.
func pinKeyClock(t *testing.T, at *time.Time) {
	t.Helper()
	old := keyClock
	t.Cleanup(func() { keyClock = old })
	keyClock = func() time.Time { return *at }
}

// The frame delay, master's choice B on compose-input-latency R3
// (1797702293695-0): with no key in the last second the next frame arms at
// the next pulse frame's start, 160 ms apart; a key in the last second, R3's
// one second; a second after the last key, full speed again.
func TestChatPulseFrameDelay(t *testing.T) {
	base := cycleStart()
	clock := base.Add(-2 * time.Second) // the keys that open the chat, two seconds before
	pinKeyClock(t, &clock)
	m := pulseChat(t, "dark", false, 256)
	got := armedTicks(t)
	arm := func(at time.Time) time.Duration {
		t.Helper()
		clock = at
		*got = (*got)[:0]
		m = step(t, m, fadeMsg(at))
		if len(*got) != 1 {
			t.Fatalf("at +%v: %d frames armed, want 1", at.Sub(base), len(*got))
		}
		return (*got)[0]
	}
	// idle: no key yet; the next frame's start, from its start and from mid-frame
	if d := arm(base); d != 160*time.Millisecond {
		t.Fatalf("idle, at a frame's start: %v, want 160ms", d)
	}
	if d := arm(base.Add(100 * time.Millisecond)); d != 60*time.Millisecond {
		t.Fatalf("idle, mid-frame: %v, want 60ms", d)
	}
	// typing: a key in the chat's input, then a frame within the second
	clock = base.Add(200 * time.Millisecond)
	m = typeText(t, m, "a")
	if d := arm(base.Add(700 * time.Millisecond)); d != time.Second {
		t.Fatalf("typing: %v, want R3's 1s", d)
	}
	// resume: a second after the last key, the pulse's own delay again
	if d := arm(base.Add(1200 * time.Millisecond)); d != 80*time.Millisecond {
		t.Fatalf("a second after the last key: %v, want 80ms to the next frame", d)
	}
}

// A paste counts as a key: R3's second follows it too.
func TestChatPulseFrameDelayAfterPaste(t *testing.T) {
	clock := cycleStart().Add(-2 * time.Second)
	pinKeyClock(t, &clock)
	m := pulseChat(t, "dark", false, 256)
	clock = cycleStart()
	m = step(t, m, tea.PasteMsg{Content: "x"})
	got := armedTicks(t)
	clock = clock.Add(500 * time.Millisecond)
	m = step(t, m, fadeMsg(clock))
	if len(*got) != 1 || (*got)[0] != time.Second {
		t.Fatalf("armed %v after a paste, want one frame at 1s", *got)
	}
}
