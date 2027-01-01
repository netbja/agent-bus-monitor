package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

var sentHead = strings.Repeat("a1", 20)

// What this busmon sent is kept with what it was (chat-simple §3.3): a merge
// yes with its PR and head, an answer with its ask, question and value. A
// restart reads it back from the file.
func TestSentActsAreKeptWithWhatTheyWere(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	m = step(t, m, mergeYesMsg{n: 1447, head: sentHead, ref: "merge:1447:ab", id: "5-0", marked: true})
	m = step(t, m, mergeYesMsg{n: 1448, head: sentHead, ref: "merge:1448:ab", id: "6-0"}) // sent, its record for the screens not written: still sent
	ask := bus.Ask{ID: "7-0", From: "master"}
	m = step(t, m, answerMsg{ask: ask, qid: "q1", choice: "go", id: "7-0", key: "7-0|q1"})
	m = step(t, m, answerMsg{ask: ask, qid: "q2", text: "in my words", key: "7-0|q2"})
	m = step(t, m, answerMsg{ask: ask, qid: "q3", choice: "go", id: "8-0", key: "7-0|q3"}) // it landed on the ask's replacement

	path := filepath.Join(t.TempDir(), "p.json")
	c := m.cacheSnapshot()
	if err := c.save(path); err != nil {
		t.Fatal(err)
	}
	back, err := loadBusmonCache(path, c.Project)
	if err != nil {
		t.Fatal(err)
	}
	for id, n := range map[string]int{"5-0": 1447, "6-0": 1448} {
		if a, ok := back.sentMerge(id); !ok || a.PR != n || a.Head != sentHead {
			t.Errorf("merge yes %s kept as %+v, %v", id, a, ok)
		}
	}
	for _, x := range []struct {
		ask, qid, value string
		want            bool
	}{
		{"7-0", "q1", "go", true}, {"7-0", "q2", "in my words", true}, {"8-0", "q3", "go", true},
		{"7-0", "q1", "later", false}, // another value than the one sent
		{"7-0", "q2", "go", false},    // another question's value
		{"9-0", "q1", "go", false},    // another ask
	} {
		if got := back.sentAnswer(x.ask, x.qid, x.value); got != x.want {
			t.Errorf("answer %+v is ours: %v", x, got)
		}
	}
	if _, ok := back.sentMerge("7-0"); ok {
		t.Error("an answer reads as a merge yes")
	}
}

// What was not sent is not kept: a refused yes, a refused answer.
func TestRefusedSendsAreNotKept(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	no := errors.New("no bus")
	m = step(t, m, mergeYesMsg{n: 5, head: sentHead, id: "5-0", err: no})
	m = step(t, m, mergeYesMsg{n: 5, head: sentHead}) // no id: nothing to know it by
	m = step(t, m, answerMsg{ask: bus.Ask{ID: "7-0"}, qid: "q1", choice: "go", key: "7-0|q1", err: no})
	if n := len(m.cache_().Acts); n != 0 {
		t.Fatalf("%d acts kept of refused sends: %+v", n, m.cache_().Acts)
	}
}

// The newest chatSentKeep acts are kept, the oldest go.
func TestSentActsAreCapped(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	for i := 1; i <= chatSentKeep+1; i++ {
		m.keepAct(sentAct{ID: fmt.Sprintf("%d-0", i), PR: i, Head: sentHead})
	}
	c := m.cache_()
	_, first := c.sentMerge("1-0")
	_, last := c.sentMerge(fmt.Sprintf("%d-0", chatSentKeep+1))
	if len(c.Acts) != chatSentKeep || first || !last {
		t.Fatalf("%d acts, the oldest %v, the newest %v", len(c.Acts), first, last)
	}
}
