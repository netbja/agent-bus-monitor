package main

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// The status line on the rule above the chat's input (chat-ui-v2-plan §2,
// §6; the task's T§7): the agent's state, from the states the model has, and
// the chat's one animation, a spinner while the agent works.

// chatSpinFrame is the spinner's step (chat v2.1 §2: 140 ms, 1.12 s a turn). It is not stretched
// while the person types (Model.clockFrame): a tick redraws the top over the
// kept base, as a field edit does (plan §9 Q1, decided A).
const chatSpinFrame = 140 * time.Millisecond

// chatSpinTick arms a spinner frame (tea.Tick; a test reads its delay).
var chatSpinTick = tea.Tick

// chatSpinMsg is a spinner frame of the chain gen armed.
type chatSpinMsg struct{ gen int }

// chatSpin is the spinner's one tick chain, copied from motionState
// (motion.go): a generation and an armed flag. armed while a frame is
// outstanding; a frame of an older generation is dropped and re-arms
// nothing. It lives on the Model, not the chatView: a closed and reopened
// chat is a new view, and a frame of the old one must still be told apart.
type chatSpin struct {
	gen    int    // bumped when the chain stops: a frame in flight is then stale
	armed  bool   // a frame of gen is outstanding
	frame  int    // the frame drawn
	agent  string // the chain's agent, "" while it is stopped
	frames int    // frames taken, for tests
}

// chatSpinning: the chat is open on an agent that works, and the spinner may
// move: animations on (display.animations) and the blocks drawn. The palette is
// not asked: a frame changes a glyph, not a colour, so a 16-colour terminal
// (tmux) spins as a true-colour one does.
func (m *Model) chatSpinning() (string, bool) {
	c := m.ui.compose
	if c == nil || c.chat == nil {
		return "", false
	}
	st := m.snap.agents[c.chat.agent]
	if chatAgentWord(st) != "working" || !m.cfg.settings.Animations || drawCaps().Mode == finedraw.ModeASCII {
		return "", false
	}
	return c.chat.agent, true
}

// chatSpinCmd arms the next frame while the spinner moves and none is
// outstanding; it stops the chain (a new generation) when the chat closes,
// switches to another agent, or the agent stops working. nil at rest.
func (m *Model) chatSpinCmd() tea.Cmd {
	s := &m.spin
	agent, on := m.chatSpinning()
	if s.agent != "" && (!on || agent != s.agent) { // the chain's agent no longer spins: stop it
		s.gen++
		s.armed, s.agent, s.frame = false, "", 0
	}
	if !on || s.armed {
		return nil
	}
	s.agent, s.armed = agent, true
	gen := s.gen
	return chatSpinTick(chatSpinFrame, func(time.Time) tea.Msg { return chatSpinMsg{gen: gen} })
}

// chatSpinStep takes a frame: false for a stale one (dropped, nothing
// re-armed); true moves the spinner on. It touches nothing else: no thread
// rows, no Redis read, no refresh (T§7).
func (m *Model) chatSpinStep(msg chatSpinMsg) bool {
	s := &m.spin
	if msg.gen != s.gen || !s.armed {
		return false
	}
	s.armed = false
	s.frame = (s.frame + 1) % len(chatSpinFrames)
	s.frames++
	return true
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
// the model has: working (the spinner, and since when), a decision the
// person owes, an answered wait, blocked, idle, done, offline. Another
// declared word is drawn as it is, with no mark of its own.
func (m Model) chatAgentStatus(agent string) Line {
	st := m.snap.agents[agent]
	word := chatAgentWord(st)
	mark, role, text := GlyphIdle, RoleMuted, word
	switch word {
	case "working":
		mark, role = m.chatSpinGlyph(), RoleOK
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
		gap := " "
		if word == "working" && Width(mark) > 1 { // the wave, two spaces, the agent (chat v2.1 §2)
			gap = "  "
		}
		l = append(l, Seg{Text: mark + gap, Role: role})
	}
	return append(l, Seg{Text: agent, Role: role, Bold: true}, Seg{Text: " " + GlyphNone + " " + Preview(text) + " ", Role: RoleMuted})
}

// chatSpinGlyph is the spinner's cells: the wave's frame while it moves, *
// where the blocks are not drawn (ASCII, the static fallback), a static ●
// with display.animations off (plan §10).
func (m Model) chatSpinGlyph() string {
	if drawCaps().Mode == finedraw.ModeASCII {
		return "*"
	}
	if !m.cfg.settings.Animations {
		return GlyphWorking
	}
	return chatSpinFrames[m.spin.frame%len(chatSpinFrames)]
}
