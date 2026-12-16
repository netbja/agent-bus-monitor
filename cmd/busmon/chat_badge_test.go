package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan K3a (refinements §7, §3.2): master's messages to the person
// while the chat is closed are the header's orange "master N new", counted
// from those newer than chat_seen in the local file: the newest of them the
// chat has shown. Opening the chat on master reads them.

// seenShell is the chat shell with chat_seen at seen and its cache file in
// a temporary directory.
func seenShell(t *testing.T, seen string) Model {
	t.Helper()
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	m.cfg.cachePath = t.TempDir() + "/agent-bus-monitor.json"
	m.cache_().ChatSeen = seen
	return m
}

// shellHeader is the header's rows as drawn.
func shellHeader(m Model) string {
	rows := strings.Split(screen(m), "\n")
	return strings.Join(rows[:m.layout.Header.H], "\n")
}

// at is an id d after base.
func idAt(base time.Time, d time.Duration) string { return histID(base.Add(d)) }

func TestChatBadgeCountsMastersNewMessagesToThePerson(t *testing.T) {
	now := time.Now()
	m := seenShell(t, idAt(now, -time.Hour))
	master := m.masterName()
	rep := idAt(now, 2*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: idAt(now, -2*time.Hour), Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "older than chat_seen"},
		{ID: idAt(now, time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "one"},
		{ID: rep, Kind: "report", Agent: master, To: "charlie", Message: "a report for you", Full: "a report for you"},
		{ID: idAt(now, 3*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: master, Target: "charlie", Ref: rep,
			Message: "Report " + rep + " for you (full text: agentbus reports " + rep + "): a report for you"}, // its notice: the same message
		{ID: idAt(now, 4*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: "coder", Message: "to an agent"},
		{ID: idAt(now, 5*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "another agent's"},
	}})
	if got := m.chatUnseen(); got != 2 {
		t.Fatalf("unseen %d, want 2 (the reply and the report, its notice once)", got)
	}
	if h := shellHeader(m); !strings.Contains(h, master+" 2 new") {
		t.Fatalf("no badge:\n%s", h)
	}
}

// Opening the chat on master reads them: the badge goes, chat_seen is the
// newest one and is written to the file; a message that comes while the
// chat is open is read too.
func TestChatOpenOnMasterClearsTheBadge(t *testing.T) {
	now := time.Now()
	m := seenShell(t, idAt(now, -time.Hour))
	master := m.masterName()
	newest := idAt(now, time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: newest, Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "news"}}})
	if m.chatUnseen() != 1 {
		t.Fatal("no unseen message to clear")
	}
	m, cmd := pressCmd(t, m, 'c')
	m = chatRun(t, m, cmd)
	m = runSaves(t, m, cmd)
	if c := m.ui.compose; c == nil || c.recipient() != master {
		t.Fatalf("c: %+v", c)
	}
	if m.cache_().ChatSeen != newest {
		t.Fatalf("chat_seen %q, want %q", m.cache_().ChatSeen, newest)
	}
	if c, err := loadBusmonCache(m.cfg.cachePath, "agent-bus-monitor"); err != nil || c.ChatSeen != newest {
		t.Fatalf("the file: %+v %v", c, err)
	}
	live := idAt(now, 2*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: live, Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "while open"}}})
	m = keys(t, m, kEsc)
	if m.ui.compose != nil || m.chatUnseen() != 0 || strings.Contains(shellHeader(m), " new") {
		t.Fatalf("after the chat: unseen %d\n%s", m.chatUnseen(), shellHeader(m))
	}
	if m.cache_().ChatSeen != live {
		t.Fatalf("chat_seen %q, want the message read in the chat %q", m.cache_().ChatSeen, live)
	}
}

// A chat with another agent reads nothing of master's.
func TestChatWithAnotherAgentKeepsTheBadge(t *testing.T) {
	now := time.Now()
	m := seenShell(t, idAt(now, -time.Hour))
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: idAt(now, time.Minute), Kind: "cmd", Type: bus.CmdReply, From: m.masterName(), Target: "charlie", Message: "news"},
		// coder's own message to the person, newer: its chat shows it, and
		// must not move chat_seen past master's (foureyes r1)
		{ID: idAt(now, 2*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "coder's"},
	}})
	m = keys(t, openChat(t, m, "coder"), kEsc)
	if m.chatUnseen() != 1 {
		t.Fatalf("unseen %d after a chat with coder", m.chatUnseen())
	}
}

// The invariant (board-plan K3a r2, reviewer-codex r1): with no chat_seen
// yet (a first run, a new file), what was sent before busmon started is
// history, never news, however the replay brings it: one tail message per
// event (--limit 0), one chunk (--limit N), in any order; what is sent from
// busmon's start on counts. chat_seen starts at that line, which depends on
// the start alone, not on what arrives first.
func TestChatSeenFirstLaunchHistoryIsNeverNew(t *testing.T) {
	start := time.Now()
	ev := func(d time.Duration, from, msg string) bus.Event {
		return bus.Event{ID: idAt(start, d), Kind: "cmd", Type: bus.CmdReply, From: from, Target: "charlie", Message: msg}
	}
	fresh := func() Model {
		m := seenShell(t, "")
		m.cfg.liveFrom = start
		return m
	}
	master := fresh().masterName()
	history := []bus.Event{
		ev(-3*time.Hour, "coder", "an older reply from coder"),
		ev(-2*time.Hour, master, "an older reply from master"),
		ev(-time.Hour, master, "master's newest before the start"),
	}
	reversed := []bus.Event{history[2], history[1], history[0]}
	for name, chunks := range map[string][][]bus.Event{
		"--limit 0, one event per tail":  {{history[0]}, {history[1]}, {history[2]}},
		"one event per tail, reversed":   {{reversed[0]}, {reversed[1]}, {reversed[2]}},
		"--limit N, one chunk":           {history},
		"two chunks, newest first":       {history[1:], history[:1]},
		"a backfill chunk then the tail": {history[:2], {history[2]}},
	} {
		m := fresh()
		for i, c := range chunks {
			var cmd tea.Cmd
			m, cmd = update(t, m, tailMsg{backfill: i == 0, events: c})
			m = runSaves(t, m, cmd)
			if got := m.chatUnseen(); got != 0 {
				t.Fatalf("%s: after chunk %d, %d new (history counted)", name, i, got)
			}
		}
		if c, err := loadBusmonCache(m.cfg.cachePath, "agent-bus-monitor"); err != nil || c.ChatSeen == "" {
			t.Fatalf("%s: chat_seen not saved: %+v %v", name, c, err)
		}
		m = step(t, m, tailMsg{events: []bus.Event{ev(time.Second, master, "after the start")}})
		if got := m.chatUnseen(); got != 1 {
			t.Fatalf("%s: a message after the start: %d new, want 1", name, got)
		}
	}
	// An empty history: no tail before master's first message, which counts.
	m := fresh()
	m.feed.feed = nil
	m, cmd := update(t, m, tailMsg{backfill: true})
	m = runSaves(t, m, cmd)
	m = step(t, m, tailMsg{events: []bus.Event{ev(time.Second, master, "first")}})
	if got := m.chatUnseen(); got != 1 {
		t.Fatalf("empty history: master's first message: %d new, want 1", got)
	}
	// The line itself: a millisecond before the start is history, the
	// start's millisecond is news (the tail's live rule).
	m = fresh()
	m = step(t, m, tailMsg{backfill: true, events: []bus.Event{{ID: strconv.FormatInt(start.UnixMilli()-1, 10) + "-3", Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "just before"}}})
	m = step(t, m, tailMsg{events: []bus.Event{{ID: strconv.FormatInt(start.UnixMilli(), 10) + "-0", Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "at the start"}}})
	if got := m.chatUnseen(); got != 1 {
		t.Fatalf("the start line: %d new, want 1 (the message at the start only)", got)
	}
	// A chat opened before any tail: the same line, so history stays history.
	m = keys(t, openMasterChatShell(t, fresh()), kEsc)
	m = step(t, m, tailMsg{backfill: true, events: history})
	if got := m.chatUnseen(); got != 0 {
		t.Fatalf("a chat opened before the replay: %d new", got)
	}
}

// A restart keeps chat_seen: what master sent while busmon was closed is
// news, what was read before is not, in any replay order.
func TestChatSeenRestartCountsWhatCameWhileClosed(t *testing.T) {
	start := time.Now()
	read := idAt(start, -2*time.Hour) // chat_seen from the previous run
	m := seenShell(t, read)
	m.cfg.liveFrom = start
	master := m.masterName()
	ev := func(d time.Duration, msg string) bus.Event {
		return bus.Event{ID: idAt(start, d), Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: msg}
	}
	for _, e := range []bus.Event{ev(-time.Hour, "while closed"), ev(-3*time.Hour, "read before"), ev(-2*time.Hour, "the one read")} {
		m = step(t, m, tailMsg{backfill: true, events: []bus.Event{e}})
	}
	if got := m.chatUnseen(); got != 1 || m.cache_().ChatSeen != read {
		t.Fatalf("after a restart: %d new, chat_seen %q; want 1 and %q kept", got, m.cache_().ChatSeen, read)
	}
}

// A click on the badge opens the chat on master.
func TestChatBadgeClickOpensTheChat(t *testing.T) {
	now := time.Now()
	m := seenShell(t, idAt(now, -time.Hour))
	master := m.masterName()
	m = step(t, m, tailMsg{events: []bus.Event{{ID: idAt(now, time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "news"}}})
	rows := strings.Split(screen(m), "\n")
	for y, row := range rows[:m.layout.Header.H] {
		if i := strings.Index(row, master+" 1 new"); i >= 0 {
			x := len([]rune(row[:i])) + 1
			m, cmd := update(t, m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = chatRun(t, m, cmd)
			if c := m.ui.compose; c == nil || c.recipient() != master || m.chatUnseen() != 0 {
				t.Fatalf("the click: %+v unseen %d", c, m.chatUnseen())
			}
			return
		}
	}
	t.Fatalf("no badge to click:\n%s", shellHeader(m))
}

// runSaves runs cmd, so the cache writes it holds reach the file.
func runSaves(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for _, msg := range runAll(t, cmd, 300*time.Millisecond) {
		if _, ok := msg.(cacheSavedMsg); ok {
			m = step(t, m, msg)
		}
	}
	return m
}

// openMasterChatShell opens the chat on master with c and runs its load.
func openMasterChatShell(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressCmd(t, m, 'c')
	m = runSaves(t, chatRun(t, m, cmd), cmd)
	if c := m.ui.compose; c == nil || c.recipient() != m.masterName() {
		t.Fatalf("c: %+v", c)
	}
	return m
}
