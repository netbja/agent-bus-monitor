package main

import (
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// What this busmon sent, kept with what it was (chat-simple §3.3), beside the
// ids of its messages (busmonCache.Sent): the thread draws "You approved" and
// "You answered" and "You read" from here, never from an entry's text. Display only, never a
// proof: an agent of this host shares the uid and can write the file.

// sentAct is one of them: a merge yes (PR set) under its entry's id, an
// answer under its ask and question, or a report with needs "read" they read
// (Read set), which sent nothing.
type sentAct struct {
	ID    string `json:"id,omitempty"` // a merge yes's entry
	PR    int    `json:"pr,omitempty"`
	Head  string `json:"head,omitempty"`
	Ask   string `json:"ask,omitempty"`
	QID   string `json:"qid,omitempty"`
	Value string `json:"value,omitempty"`
	Read  string `json:"read,omitempty"`  // the report's id
	Agent string `json:"agent,omitempty"` // who wrote it
	At    int64  `json:"at,omitempty"`    // when they read it, in Unix milliseconds
}

// keepRead records that they read report id, when it asked them to.
func (m *Model) keepRead(id string) {
	if ev, ok := m.chatReportEvent(nil, id); ok && ev.Needs == bus.NeedsRead {
		m.keepAct(sentAct{Read: id, Agent: ev.Agent, At: time.Now().UnixMilli()})
	}
}

// dropRead takes keepRead's line away: the report is unread again.
func (m *Model) dropRead(id string) {
	c := m.cache_()
	c.Acts = slices.DeleteFunc(slices.Clone(c.Acts), func(a sentAct) bool { return a.Read != "" && a.Read == id })
	if ch := m.chatOf(); ch != nil {
		ch.dirty = true
	}
}

// keepAct records a, the newest chatSentKeep only.
func (m *Model) keepAct(a sentAct) {
	c := m.cache_()
	if !slices.Contains(c.Acts, a) {
		c.Acts = append(c.Acts, a)
	}
	if n := len(c.Acts); n > chatSentKeep {
		c.Acts = c.Acts[n-chatSentKeep:]
	}
	m.sig.readDirty = true
	if ch := m.chatOf(); ch != nil {
		ch.dirty = true
	}
}

// sentMerge is the merge yes this busmon sent as entry id.
func (c *busmonCache) sentMerge(id string) (sentAct, bool) {
	i := slices.IndexFunc(c.Acts, func(a sentAct) bool { return a.PR > 0 && id != "" && a.ID == id })
	if i < 0 {
		return sentAct{}, false
	}
	return c.Acts[i], true
}

// sentAnswer: this busmon sent value as the answer to question qid of ask.
func (c *busmonCache) sentAnswer(ask, qid, value string) bool {
	return slices.Contains(c.Acts, sentAct{Ask: ask, QID: qid, Value: value})
}
