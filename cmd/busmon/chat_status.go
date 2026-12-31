package main

import (
	"strconv"
	"time"
)

// The status line under the chat's input (D§PR8; chat-ui-v2-plan §6; the
// task's T§7): the agent's state, from the states the model has. A
// working agent's mark is three LEDs (chat-pulse-leds, animation C "Pulse"):
// the eight frames of pulseFrames while it pulses, on the agents' fade frame
// chain (scheduleFade); still at full otherwise. The Agents panel keeps its
// single LED.

// pulseFrame is one frame of the chat pulse; pulseFrames its eight, a 1.28 s
// cycle, LED1/LED2/LED3 in percent (the person's directive 1797701836185-0).
const pulseFrame = 160 * time.Millisecond

var pulseFrames = [8][3]int{
	{15, 15, 15}, {40, 15, 15}, {70, 40, 15}, {100, 70, 40},
	{70, 100, 70}, {40, 70, 100}, {15, 40, 70}, {15, 15, 40},
}

// pulseAt is the frame shown at now, clock-driven like fadeLevel: every
// redraw agrees on it, whatever woke it.
func pulseAt(now time.Time) [3]int {
	n := now.UnixMilli() / pulseFrame.Milliseconds()
	return pulseFrames[(n%8+8)%8]
}

// chatPulsing: the chat shows a pulsing agent and the person's fades are on,
// the one case the chat's LEDs move.
func (m *Model) chatPulsing() bool {
	c := m.chatState()
	if c == nil || c.chat == nil || !m.cfg.settings.Fade {
		return false
	}
	st := m.snap.agents[c.chat.agent]
	return chatAgentWord(st) == "working" && pulsing(st, m.now)
}

// chatPulseLEDs are the three LEDs at levels, a space between them (D§PR8). NO_COLOR has no levels
// to show: a LED at 70 % or more is the LED glyph, a dimmer one GlyphSmallDot.
func chatPulseLEDs(levels [3]int) Line {
	l := make(Line, 0, 5)
	for i, lvl := range levels {
		if i > 0 {
			l = append(l, Seg{Text: " "})
		}
		g := GlyphWorking
		if th.Palette() == PaletteNone && lvl < 70 {
			g = GlyphSmallDot
		}
		l = append(l, Seg{Text: g, Role: RoleOK, Ink: th.pulseInk(lvl)})
	}
	return l
}

// chatAgentWord is the agent's state word for the status line: offline with
// no registration, or an observation that has gone stale; else its declared
// state.
func chatAgentWord(st *agentState) string {
	if st == nil || !st.registered || !st.obsAt.IsZero() && !obsFresh(st, st.clock()) {
		return "offline"
	}
	return st.state
}

// chatRuleLine is the text on the rule above the chat's input: the messages
// arrived below while scrolled up, the thread's error. An empty line without
// a thread (nil ch).
func (m Model) chatRuleLine(ch *chatView) Line {
	rule := Line{}
	if ch == nil {
		return rule
	}
	if ch.fresh > 0 {
		rule = append(rule, Seg{Text: " " + GlyphDownArrow + " " + strconv.Itoa(ch.fresh) + " new ", Role: RoleAccent, Bold: true})
	}
	if ch.err != "" {
		rule = append(rule, Seg{Text: " thread: " + Preview(ch.err) + " ", Role: RoleError})
	}
	return rule
}

// chatAgentStatus is "<mark> <agent> · <state>" (plan §6), only the states
// the model has: working (the three LEDs, and since when), a decision the
// person owes (an open ask), an answered wait, a declared wait's words, blocked,
// idle, done, offline. Another declared word is drawn as it is, with no mark of its own.
func (m Model) chatAgentStatus(agent string) Line {
	st := m.snap.agents[agent]
	word := chatAgentWord(st)
	mark, role, text := GlyphIdle, RoleMuted, word
	var leds Line
	switch word {
	case "working":
		mark, role = "", RoleOK
		levels := [3]int{100, 100, 100} // still: declared working, its pane not seen busy, or fades off
		if m.cfg.settings.Fade && pulsing(st, m.now) {
			levels = pulseAt(m.now) // as the agent's row: both facts, or it stays still
		}
		leds = chatPulseLEDs(levels)
		if !st.stateAt.IsZero() {
			text += " " + GlyphNone + " " + humanAge(st.clock().Sub(st.stateAt))
		}
	case "waiting":
		switch {
		case answered(st):
			mark, role, text = GlyphDone, RoleOK, "answered"
		case st.openAsk > 0:
			mark, role, text = GlyphGate, RoleAttention, "needs your decision"
		case cardLine(st.message) != "": // it asked nothing: its words
			text += ": " + cardLine(st.message)
		}
	case "blocked":
		mark, role = GlyphChallenge, RoleError
	case "done":
		mark, role = GlyphDone, RoleOK
	case "offline":
		role = RoleDim
	case "idle":
	default:
		mark = ""
	}
	l := Line{{Text: " "}}
	if len(leds) > 0 {
		l = append(append(l, leds...), Seg{Text: " "})
	}
	if mark != "" {
		l = append(l, Seg{Text: mark + " ", Role: role})
	}
	return append(l, Seg{Text: agent, Role: role, Bold: true}, Seg{Text: " " + GlyphNone + " " + Preview(text) + " ", Role: RoleMuted})
}
