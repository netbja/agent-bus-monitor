package main

import "strconv"

// The status line on the rule above the chat's input (chat-ui-v2-plan §2,
// §6; the task's T§7): the agent's state, from the states the model has. A
// working agent's mark is the agents' LED (chat-led-spinner-2): the glyph an
// agent's row draws, fading on the agents' own fade frame while it pulses. The
// chat has no animation of its own.

// chatAgentWord is the agent's state word for the status line: offline with
// no registration, or an observation that has gone stale; else its declared
// state.
func chatAgentWord(st *agentState) string {
	if st == nil || !st.registered || !st.obsAt.IsZero() && !obsFresh(st, st.clock()) {
		return "offline"
	}
	return st.state
}

// chatStatusLine is the text on the rule above the chat's input: the
// messages arrived below while scrolled up, the agent's state, the thread's
// error. An empty line without a thread (nil ch).
func (m Model) chatStatusLine(ch *chatView) Line {
	rule := Line{}
	if ch == nil {
		return rule
	}
	if ch.fresh > 0 {
		rule = append(rule, Seg{Text: " " + GlyphDownArrow + " " + strconv.Itoa(ch.fresh) + " new ", Role: RoleAccent, Bold: true})
	}
	rule = append(rule, m.chatAgentStatus(ch.agent)...)
	if ch.err != "" {
		rule = append(rule, Seg{Text: " thread: " + Preview(ch.err) + " ", Role: RoleError})
	}
	return rule
}

// chatAgentStatus is "<mark> <agent> · <state>" (plan §6), only the states
// the model has: working (the agents' LED, and since when), a decision the
// person owes, an answered wait, blocked, idle, done, offline. Another
// declared word is drawn as it is, with no mark of its own.
func (m Model) chatAgentStatus(agent string) Line {
	st := m.snap.agents[agent]
	word := chatAgentWord(st)
	mark, role, text, fade := GlyphIdle, RoleMuted, word, 0
	switch word {
	case "working":
		mark, role = GlyphWorking, RoleOK // the agents' LED: stateLook's working glyph and colour
		if pulsing(st, m.now) {
			fade = fadeLevel(m.now) // as the agent's row: both facts, or it stays still
		}
		if !st.stateAt.IsZero() {
			text += " " + GlyphNone + " " + humanAge(st.clock().Sub(st.stateAt))
		}
	case "waiting":
		if answered(st) {
			mark, role, text = GlyphDone, RoleOK, "answered"
		} else {
			mark, role, text = GlyphGate, RoleAttention, "needs your decision"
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
	if mark != "" {
		l = append(l, Seg{Text: mark + " ", Role: role, Fade: fade})
	}
	return append(l, Seg{Text: agent, Role: role, Bold: true}, Seg{Text: " " + GlyphNone + " " + Preview(text) + " ", Role: RoleMuted})
}
