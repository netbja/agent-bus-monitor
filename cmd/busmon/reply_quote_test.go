package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// i on a waiting agent's page opens the window to that agent with the start
// of what it needs quoted (the person: the reply should recall the question),
// short and editable, the cursor after it; an existing draft is kept.
func TestAgentPageReplyQuotesWhatItNeeds(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	full := "Decision needed on the width rule.\n\n1. keep 80 columns\n2. go to 100\n3. let the person choose\n4. a fourth line never quoted"
	m.feed.feed = append(m.feed.feed, feedLine{ev: bus.Event{Kind: "report", Agent: "foureyes", ID: "9-0", Message: "Decision needed…", Full: full}, at: shellNow})
	m.pushAgent("foureyes") // waiting in the fixture, no open question
	m = keys(t, m, 'i')
	c := m.ui.compose
	if c == nil || c.recipient() != "foureyes" {
		t.Fatalf("i opened %+v", c)
	}
	body := c.area.value()
	want := "> Decision needed on the width rule.\n> 1. keep 80 columns\n> 2. go to 100\n\n"
	if body != want {
		t.Fatalf("quote %q, want %q", body, want)
	}
	if c.area.cur != len([]rune(body)) || c.focus != chatCompose {
		t.Fatalf("cursor %d state %v, want after the quote in the text", c.area.cur, c.focus)
	}
	// A draft to the agent is never overwritten by the quote.
	m = keys(t, m, kEsc) // the draft (the quote) is kept
	keepDraft(&m, composeDraft{to: "@foureyes", body: "my own words"})
	m.pushAgent("foureyes")
	if m = keys(t, m, 'i'); m.ui.compose.area.value() != "my own words" {
		t.Fatalf("the draft was replaced: %q", m.ui.compose.area.value())
	}
	// A draft to another agent is in its own slot (chat-v3-plan §2.1): the
	// quote opens to foureyes, master's draft as it was.
	m = keys(t, m, kEsc)
	m.ui.drafts = nil
	keepDraft(&m, composeDraft{to: "@master", body: "to master"})
	m.pushAgent("foureyes")
	if m = keys(t, m, 'i'); m.ui.compose.area.value() != want || m.ui.compose.recipient() != "foureyes" || m.draftOf("master").body != "to master" {
		t.Fatalf("another agent's draft: to %q, body %q, master's %+v", m.ui.compose.recipient(), m.ui.compose.area.value(), m.draftOf("master"))
	}
	// Even a blank draft to the same agent is the person's: no quote (reviewer-codex).
	m = keys(t, m, kEsc)
	m.ui.drafts = nil
	keepDraft(&m, composeDraft{to: "@foureyes"})
	m.pushAgent("foureyes")
	if m = keys(t, m, 'i'); m.ui.compose.area.value() != "" {
		t.Fatalf("a blank draft to the same agent got the quote: %q", m.ui.compose.area.value())
	}
}

// No quote where the page shows none: an agent that is not waiting.
func TestAgentPageReplyWithoutNeedQuotesNothing(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	m.feed.feed = append(m.feed.feed, feedLine{ev: bus.Event{Kind: "report", Agent: "coder", ID: "9-0", Message: "a report"}, at: shellNow})
	m.pushAgent("coder")
	if m = keys(t, m, 'i'); m.ui.compose == nil || m.ui.compose.area.value() != "" {
		t.Fatalf("a quote for an agent that needs nothing: %+v", m.ui.compose)
	}
	// Waiting with an open question set: its page shows the questions, not
	// its last report's reply line, so i quotes nothing (foureyes).
	m = keys(t, m, kEsc)
	keepDraft(&m, composeDraft{})
	if a := m.snap.agents["master"]; a == nil || a.state != "waiting" || a.openAsk == 0 {
		t.Fatalf("fixture: master should wait with an open ask: %+v", a)
	}
	m.feed.feed = append(m.feed.feed, feedLine{ev: bus.Event{Kind: "report", Agent: "master", ID: "9-1", Message: "see my ask"}, at: shellNow})
	m.pushAgent("master")
	if m = keys(t, m, 'i'); m.ui.compose == nil || m.ui.compose.area.value() != "" {
		t.Fatalf("a quote under an open ask: %q", m.ui.compose.area.value())
	}
}

// The quote is short: at most three lines, each cut, and a long line ends in …
func TestReplyQuoteIsShort(t *testing.T) {
	q := replyQuote(strings.Repeat("word ", 100))
	if lines := strings.Split(strings.TrimRight(q, "\n"), "\n"); len(lines) != 1 || len([]rune(lines[0])) > replyQuoteMax+2 || !strings.HasSuffix(lines[0], GlyphEllipsis) {
		t.Fatalf("quote %q", q)
	}
	if replyQuote("   \n\n ") != "" {
		t.Error("an empty report gave a quote")
	}
}
