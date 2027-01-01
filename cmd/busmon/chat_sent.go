package main

import "slices"

// What this busmon sent, kept with what it was (chat-simple §3.3), beside the
// ids of its messages (busmonCache.Sent): the thread draws "You approved" and
// "You answered" from here, never from an entry's text. Display only, never a
// proof: an agent of this host shares the uid and can write the file.

// sentAct is one of them: a merge yes (PR set) under its entry's id, or an
// answer under its ask and question.
type sentAct struct {
	ID    string `json:"id,omitempty"` // a merge yes's entry
	PR    int    `json:"pr,omitempty"`
	Head  string `json:"head,omitempty"`
	Ask   string `json:"ask,omitempty"`
	QID   string `json:"qid,omitempty"`
	Value string `json:"value,omitempty"`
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
