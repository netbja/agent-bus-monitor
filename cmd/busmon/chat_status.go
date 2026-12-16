package main

import (
	"strconv"
)

// The status line on the rule above the chat's input (chat-ui-v2-plan §2).

// chatStatusLine is the text on the rule above the chat's input: the
// messages arrived below while scrolled up, the agent at work, the thread's
// error. An empty line without a thread (nil ch).
func (m Model) chatStatusLine(ch *chatView) Line {
	rule := Line{}
	if ch == nil {
		return rule
	}
	if ch.fresh > 0 {
		rule = append(rule, Seg{Text: " " + GlyphDownArrow + " " + strconv.Itoa(ch.fresh) + " new ", Role: RoleAccent, Bold: true})
	}
	if st := m.snap.agents[ch.agent]; st != nil && st.state == "working" {
		rule = append(rule, Seg{Text: " " + ch.agent + " is working" + GlyphEllipsis + " ", Role: RoleMuted})
	}
	if ch.err != "" {
		rule = append(rule, Seg{Text: " thread: " + Preview(ch.err) + " ", Role: RoleError})
	}
	return rule
}
