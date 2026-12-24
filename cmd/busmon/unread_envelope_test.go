package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// unread-envelope (chat-unread-access §2, §3.A; the person's choice A,
// 2026-12-20): an unread line carries an envelope, and a plain master
// message the open chat shows is read everywhere (one counter). Where the
// envelope and u go is unread_chat_test.go's (dev-review §C).

// U+2709 must be one cell by every measure busmon uses, or the whole
// Activity time column shifts (§2's condition).
func TestUnreadGlyphIsTheEnvelopeOneCell(t *testing.T) {
	if GlyphUnread != "\u2709" {
		t.Fatalf("GlyphUnread %q, want U+2709", GlyphUnread)
	}
	if u, gr, w := widths(GlyphUnread); u != 1 || gr != 1 || w != 1 {
		t.Fatalf("U+2709: uniseg %d, grapheme %d, wcwidth %d", u, gr, w)
	}
	if !slices.Contains(UIGlyphs, GlyphUnread) {
		t.Fatal("GlyphUnread is not in the closed glyph set")
	}
	if GlyphUnread == GlyphWorking {
		t.Fatal("the unread mark is an agent's working LED again")
	}
	for _, c := range []struct {
		m    mark
		want string
	}{{markUnread, GlyphUnread + " "}, {markSuperseded, GlyphDotEmpty + " "}, {markNone, "  "}} {
		if got := markCell(c.m); got.Text != c.want || Width(got.Text) != 2 {
			t.Errorf("mark %d: %q (width %d), want %q", c.m, got.Text, Width(got.Text), c.want)
		}
	}
}

// The person's decision (the open question of §4): a plain master message
// the open chat on master shows is read everywhere, so Activity's count goes
// down with the chat's. A report not unfolded, and a report's notice, stay
// unread (dev-review §C 4); another agent's message is not master's.
func TestChatShownMasterMessageIsReadInActivity(t *testing.T) {
	now := time.Now()
	m := seenShell(t, idAt(now, -time.Hour))
	master := m.masterName()
	// plain2 is master's last line, which c already read before this change
	// (openMasterChat); plain1, before the report, is this change's.
	plain1, rep, notice := idAt(now, time.Minute), idAt(now, 2*time.Minute), idAt(now, 3*time.Minute)
	plain2, other := idAt(now, 4*time.Minute), idAt(now, 5*time.Minute)
	// loose: a notice's words whose report is not at hand (a reply, so no
	// ref ties it to one): unread.go reads it as a notice, so the chat does too.
	loose, gone := idAt(now, 3*time.Minute+30*time.Second), idAt(now, -3*time.Hour)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: plain1, Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "one"},
		{ID: rep, Kind: "report", Agent: master, To: "charlie", Message: "a report for you", Full: "a report for you"},
		{ID: notice, Kind: "cmd", Type: bus.CmdDirective, From: master, Target: "charlie", Ref: rep,
			Message: "Report " + rep + " for you (full text: agentbus reports " + rep + "): a report for you"},
		{ID: loose, Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie",
			Message: "Report " + gone + " for you (full text: agentbus reports " + gone + "): an old report"},
		{ID: plain2, Kind: "cmd", Type: bus.CmdDirective, From: master, Target: "charlie", Message: "two"},
		{ID: other, Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "coder's"},
	}})
	mine := map[string]bool{plain1: true, rep: true, notice: true, loose: true, plain2: true, other: true}
	for id := range m.feed.unread.forPerson { // the shell's own lines: read before, so the count is this test's
		if !mine[id] {
			m.feed.unread.read[id] = true
		}
	}
	m.refresh()
	m.cache_().Read = nil
	before := activityUnread(m.feed.feed)
	// plain1 is superseded by master's newer lines (unread.go): drawn, not
	// counted; plain2, the report row, the loose notice and coder's line count.
	if !m.feed.unread.forPerson[plain1] || !m.feed.unread.forPerson[plain2] || !m.feed.unread.forPerson[loose] || before != 4 {
		t.Fatalf("fixture: %d unread, forPerson %v", before, m.feed.unread.forPerson)
	}
	m = openMasterChatShell(t, m)
	var read []string
	for id := range m.feed.unread.read {
		if mine[id] {
			read = append(read, id)
		}
	}
	slices.Sort(read)
	if want := []string{plain1, plain2}; !slices.Equal(read, want) {
		t.Fatalf("read %v, want exactly the two plain messages %v", read, want)
	}
	if !slices.Equal(m.cache_().Read, []string{plain1, plain2}) {
		t.Fatalf("cache read %v", m.cache_().Read)
	}
	if got := activityUnread(m.feed.feed); got != 3 {
		t.Fatalf("Activity unread %d, want 3 (the report row, the loose notice and coder's line)", got)
	}
	if !strings.Contains(shellHeader(m), GlyphUnread) {
		t.Fatalf("the report and coder's line still count:\n%s", shellHeader(m))
	}
	// A plain message that comes while the chat is open is read too.
	live := idAt(now, 6*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: live, Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "while open"}}})
	if !m.feed.unread.read[live] || activityUnread(m.feed.feed) != 3 {
		t.Fatalf("a plain message shown in the open chat: read %v, Activity unread %d, want 3", m.feed.unread.read[live], activityUnread(m.feed.feed))
	}
	if m.feed.unread.read[rep] || m.feed.unread.read[notice] || m.feed.unread.read[loose] || m.feed.unread.read[other] {
		t.Fatalf("a report, its notice or coder's line was read: %v", m.feed.unread.read)
	}
}

// The chat with another agent reads none of master's lines, nor its own
// agent's (the decision is master's plain messages).
func TestChatWithAnotherAgentReadsNothingInActivity(t *testing.T) {
	now := time.Now()
	m := seenShell(t, idAt(now, -time.Hour))
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: idAt(now, time.Minute), Kind: "cmd", Type: bus.CmdReply, From: m.masterName(), Target: "charlie", Message: "news"},
		{ID: idAt(now, 2*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "coder's"},
	}})
	before := activityUnread(m.feed.feed)
	m = openChat(t, m, "coder")
	if len(m.feed.unread.read) != 0 || activityUnread(m.feed.feed) != before {
		t.Fatalf("read %v, unread %d want %d", m.feed.unread.read, activityUnread(m.feed.feed), before)
	}
}
