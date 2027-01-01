package main

import (
	"time"
)

// When a report is read in the chat (busmon-chat-simple-design §3.4): its last
// row was on screen for chatReadAfter and the person then pressed a key or
// clicked in the chat. Best effort: nobody can prove that a text was read.

// chatReadAfter is for a report that comes while they type: they look at the
// input, and the next letter must not read it.
const chatReadAfter = 2 * time.Second

// chatEndsSync keeps, by id, since when each unread report's last row has been on
// screen without a break: after each update, as the next frame draws it. A folded
// report shows no end, and one with needs is a card: only an act on it reads it.
func (m *Model) chatEndsSync() {
	was := m.ui.chatEnds
	m.ui.chatEnds = nil
	c := m.chatState()
	if c == nil || c.chat == nil || c.focus == chatPick || m.ui.idle || m.overChat() || m.layout.Tier == TierTooSmall ||
		m.ui.compose != nil && m.ui.compose != c { // the agents' list, a dialog or a free answer is over the thread
		return
	}
	ch := c.chat
	_, tr, _, _ := m.chatZones(c)
	over, _ := m.atRects() // the @ popup
	end := max(0, len(ch.keys)-ch.back)
	top := max(0, end-tr.H)
	for i := top; i < end; i++ {
		key := ch.keys[i]
		if i+1 < len(ch.keys) && ch.keys[i+1] == key || ch.kinds[i] == rowHot && !ch.whole[key] {
			continue
		}
		id, ok := chatReportOfKey(key)
		if y := tr.Y + i - top; !ok || y >= over.Y && y < over.Y+over.H {
			continue
		}
		if fl, ok := m.feed.lineOf(id); !ok || fl.mark != markUnread {
			continue
		}
		if ev, ok := m.chatReportEvent(ch, id); !ok || ev.Needs != "" {
			continue
		}
		if m.ui.chatEnds == nil {
			m.ui.chatEnds = map[string]time.Time{}
		}
		at, ok := was[id]
		if !ok {
			at = inputClock()
		}
		m.ui.chatEnds[id] = at
	}
}

// chatActReads is an act in the chat: the reports it reads, judged on the screen it
// was made on. They are marked (chatMarkRead) once the act is done, so that no row
// moves under a click.
func (m *Model) chatActReads() (ids []string) {
	if len(m.ui.chatEnds) == 0 {
		return nil
	}
	now := inputClock()
	for id, at := range m.ui.chatEnds {
		if now.Sub(at) >= chatReadAfter {
			ids = append(ids, id)
		}
	}
	return ids
}

// chatMarkRead marks the reports ids read, on the next frame too.
func (m *Model) chatMarkRead(ids []string) {
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		m.markLineRead(id)
	}
	m.refresh()
	m.layoutCompose()
	m.fieldEdited = false // the header's count is under the field (compose-input-latency §4 A)
}
