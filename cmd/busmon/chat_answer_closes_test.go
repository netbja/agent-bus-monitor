package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// chat-answer-closes: the chat answers with a typed reply whose ref is the
// agent's newest message, not always its question. Before, only a directive
// answered a --needs answer report, so a question answered in the chat came
// back once the later message was read (the person's 1798221389634-0, ref
// 1798220626700-0, for 1798220425767-0).

// chatReplyAt is the chat's send: the person's typed reply to master on ref.
func chatReplyAt(ms int64, ref string) bus.Event {
	e := typedBy(ms, "charlie", "master")
	e.Type, e.Ref = bus.CmdReply, ref
	return e
}

// toCharlie is agent's --needs report to charlie at ms and its notice at ms+1.
func toCharlie(ms int64, agent, needs, msg string) []bus.Event {
	n := noticeEv(ms+1, ms, agent, "charlie")
	n.Needs = needs
	return []bus.Event{needsRep(ms, agent, needs, msg), n}
}

// readAll marks every line read, as the person opening each does.
func readAll(m Model) Model {
	for _, fl := range m.feed.feed {
		for _, id := range lineIDs(fl) {
			m.feed.unread.read[id] = true
		}
	}
	m.refresh()
	return m
}

func reportKeys(m Model) []string {
	var out []string
	for _, it := range m.forYou {
		if it.Rank == rankReport {
			out = append(out, it.Key)
		}
	}
	slices.Sort(out)
	return out
}

func TestChatReplyAnswersTheNeedsAnswerReport(t *testing.T) {
	later := toCharlie(12, "master", bus.NeedsRead, "x is done")
	q2 := toCharlie(14, "master", bus.NeedsAnswer, "which spec?")
	said := bus.Event{Kind: "cmd", ID: rid(12), Type: bus.CmdReply, From: "master", Target: "charlie", Message: "one more thing"}
	for name, c := range map[string]struct {
		evs  []bus.Event
		want []string
	}{
		"on the report":                  {[]bus.Event{chatReplyAt(20, rid(10))}, nil},
		"on the report's notice":         {[]bus.Event{chatReplyAt(20, rid(11))}, nil},
		"on a later report":              {append(slices.Clone(later), chatReplyAt(20, rid(12))), nil},
		"on a later report's notice":     {append(slices.Clone(later), chatReplyAt(20, rid(13))), nil},
		"on a later message of master's": {[]bus.Event{said, chatReplyAt(20, rid(12))}, nil},
		// Two questions: the one it names, else the newest; the other stays.
		"on the first of two questions":       {append(slices.Clone(q2), chatReplyAt(20, rid(10))), []string{"report:" + rid(14)}},
		"on a line after two questions":       {append(append(slices.Clone(q2), toCharlie(16, "master", bus.NeedsRead, "x is done")...), chatReplyAt(20, rid(16))), []string{"report:" + rid(10)}},
		"with another agent's question newer": {append(append(toCharlie(14, "coder", bus.NeedsAnswer, "which base?"), toCharlie(16, "master", bus.NeedsRead, "x is done")...), chatReplyAt(20, rid(16))), []string{"report:" + rid(14)}},
		// The next replies answer what master said since: never the question left.
		"then chatting on": {append(append(slices.Clone(q2), chatReplyAt(20, rid(14))),
			bus.Event{Kind: "cmd", ID: rid(22), Type: bus.CmdReply, From: "master", Target: "charlie", Message: "thanks"}, chatReplyAt(24, rid(22))), []string{"report:" + rid(10)}},
	} {
		m := readAll(followedShell(t, c.evs...))
		for range 30 { // the same one every time, whatever a map's order
			m.refresh()
			if got := reportKeys(m); !slices.Equal(got, c.want) {
				t.Errorf("%s: listed %v, want %v", name, got, c.want)
				break
			}
		}
		m = pollFold(t, m, 3*time.Hour) // past the snooze
		if reminded := m.ui.reminder != nil; reminded != (c.want != nil) {
			t.Errorf("%s: reminder %v", name, reminded)
		}
	}
}

// What a reply does not answer keeps the question: unknown is never answered.
func TestChatReplyThatAnswersNothing(t *testing.T) {
	ask := bus.Event{Kind: "cmd", ID: rid(12), Type: bus.CmdAsk, From: "master", Target: "charlie", Message: "Language"}
	askAnswer := chatReplyAt(20, rid(12))
	askAnswer.QID = "q1"
	untyped := chatReplyAt(20, rid(10))
	untyped.Typed = false
	agentWrote := chatReplyAt(20, rid(10))
	agentWrote.Human, agentWrote.Typed = false, false
	other := chatReplyAt(20, rid(10))
	other.From = "dave"
	toCoder := chatReplyAt(20, rid(10))
	toCoder.Target = "coder"
	qidOnReport := chatReplyAt(20, rid(10))
	qidOnReport.QID = "q1"
	for name, evs := range map[string][]bus.Event{
		"an ask's answer":                  {ask, askAnswer},
		"an ask's answer without its qid":  {ask, chatReplyAt(20, rid(12))},
		"an answer to a question id":       {qidOnReport},
		"on an entry not in the feed":      {chatReplyAt(20, rid(12))},
		"no ref":                           {chatReplyAt(20, "")},
		"on a line before the question":    {{Kind: "cmd", ID: rid(5), Type: bus.CmdReply, From: "master", Target: "charlie", Message: "hello"}, chatReplyAt(20, rid(5))},
		"on another agent's message":       append(toCharlie(12, "coder", bus.NeedsRead, "x is done"), chatReplyAt(20, rid(12))),
		"on master's message to an agent":  {{Kind: "cmd", ID: rid(12), Type: bus.CmdDirective, From: "master", Target: "coder", Message: "go"}, chatReplyAt(20, rid(12))},
		"on the person's own entry":        {{Kind: "cmd", ID: rid(12), Type: bus.CmdDirective, From: "charlie", Target: "coder", Message: "go"}, chatReplyAt(20, rid(12))},
		"not typed":                        {untyped},
		"not the person's":                 {agentWrote},
		"by someone not the person":        {other},
		"to another agent, on this report": {toCoder},
	} {
		if m := readAll(followedShell(t, evs...)); !hasReportItem(m) {
			t.Errorf("%s: closed the question", name)
		}
	}
}

// A report to read never takes an open question's place in For you.
func TestLaterReadReportKeepsTheOpenQuestion(t *testing.T) {
	both := []string{"report:" + rid(10), "report:" + rid(14)}
	m := followedShell(t, append(toCharlie(12, "master", bus.NeedsRead, "x is done"), toCharlie(14, "master", bus.NeedsRead, "y is done")...)...)
	if got := reportKeys(m); !slices.Equal(got, both) { // the newer report to read replaces the older one, as before
		t.Fatalf("listed %v, want %v", got, both)
	}
	if got := reportKeys(readAll(m)); !slices.Equal(got, both[:1]) {
		t.Fatalf("read: listed %v, want the question alone", got)
	}
	// Folded into a merge item, the item still says it needs an answer.
	items, _ := itemsOf(targetSnap(), needsRep(0, "master", bus.NeedsAnswer, "Merge #694 first?"), needsNotice(1, 0, bus.NeedsAnswer),
		needsRep(2, "master", bus.NeedsRead, "#694 is green"), needsNotice(3, 2, bus.NeedsRead))
	if len(items) != 2 || items[0].Key != "merge:pr:694" || items[0].Needs != bus.NeedsAnswer {
		t.Fatalf("folded: %+v", items)
	}
	// As before: a question replaces an older report to read.
	s := targetSnap()
	s.mergeQ.Items, s.mergeQRead = nil, false
	items, _ = itemsOf(s, needsRep(0, "master", bus.NeedsRead, "x is done"), needsNotice(1, 0, bus.NeedsRead),
		needsRep(2, "master", bus.NeedsAnswer, "which spec?"), needsNotice(3, 2, bus.NeedsAnswer))
	if len(items) != 1 || items[0].Key != "report:"+rid(2) {
		t.Fatalf("a question after a report to read: %+v", items)
	}
}

// The whole gesture: a question, a later report, the answer typed in the
// chat; what the chat sent comes back by the tail and the question is gone.
func TestAnswerTypedInTheChatClosesTheQuestion(t *testing.T) {
	now := time.Now()
	id := func(d time.Duration) string { return fmt.Sprintf("%d-0", now.Add(d).UnixMilli()) }
	question, report, sent := id(-3*time.Minute), id(-2*time.Minute), id(0)
	f := &fakeWriter{ids: []string{sent}}
	m := openChat(t, chatShell(t, 140, 40, f, t.TempDir()), "architect")
	person := m.snap.person
	m = step(t, m, tailMsg{events: []bus.Event{
		{Kind: "report", ID: question, Agent: "architect", To: person, Needs: bus.NeedsAnswer, Message: "which spec first?"},
		{Kind: "report", ID: report, Agent: "architect", To: person, Needs: bus.NeedsRead, Message: "x is done"},
	}})
	listed := func() bool {
		return slices.ContainsFunc(m.forYou, func(it attentionItem) bool { return it.Key == "report:"+question })
	}
	if !listed() {
		t.Fatalf("the question is not listed: %+v", m.forYou)
	}
	m, cmd := pressCmd(t, typeText(t, m, "the first one"), kCtrlS)
	m = chatRun(t, m, cmd)
	if want := "reply architect the first one ref=" + report + " intent= context="; len(f.sent) != 1 || strings.TrimSpace(f.sent[0]) != strings.TrimSpace(want) {
		t.Fatalf("sent %q, want %q", f.sent, want)
	}
	m = readAll(step(t, m, tailMsg{events: []bus.Event{{Kind: "cmd", ID: sent, Type: bus.CmdReply, From: m.cfg.self, Target: "architect",
		Ref: report, Message: "the first one", Human: true, Typed: true}}}))
	if listed() {
		t.Fatalf("answered in the chat, still listed: %+v", m.forYou)
	}
}
