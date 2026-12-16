package main

import (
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
	m = step(t, m, tailMsg{events: []bus.Event{{ID: idAt(now, time.Minute), Kind: "cmd", Type: bus.CmdReply, From: m.masterName(), Target: "charlie", Message: "news"}}})
	m = keys(t, openChat(t, m, "coder"), kEsc)
	if m.chatUnseen() != 1 {
		t.Fatalf("unseen %d after a chat with coder", m.chatUnseen())
	}
}

// With no chat_seen yet (a first run, a new file), what the first tail
// brings is history: chat_seen starts at its newest and nothing is counted;
// a later message is.
func TestChatSeenStartsAtTheFirstTail(t *testing.T) {
	now := time.Now()
	m := seenShell(t, "")
	master := m.masterName()
	m = keys(t, openMasterChatShell(t, m), kEsc) // a chat opened before any tail sets nothing
	if m.cache_().ChatSeen != "" {
		t.Fatalf("chat_seen %q before the first tail", m.cache_().ChatSeen)
	}
	old := idAt(now, -time.Minute)
	m, cmd := update(t, m, tailMsg{backfill: true, events: []bus.Event{{ID: old, Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "history"}}})
	m = runSaves(t, m, cmd)
	if m.chatUnseen() != 0 || m.cache_().ChatSeen != old {
		t.Fatalf("first tail: unseen %d chat_seen %q", m.chatUnseen(), m.cache_().ChatSeen)
	}
	if c, err := loadBusmonCache(m.cfg.cachePath, "agent-bus-monitor"); err != nil || c.ChatSeen != old {
		t.Fatalf("the file: %+v %v", c, err)
	}
	m = step(t, m, tailMsg{events: []bus.Event{{ID: idAt(now, time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: "charlie", Message: "new"}}})
	if m.chatUnseen() != 1 {
		t.Fatalf("a message after the first tail: unseen %d", m.chatUnseen())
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

// An empty first tail (a project with no history yet) starts chat_seen
// before anything: master's first message counts.
func TestChatSeenEmptyFirstTailCountsTheFirstMessage(t *testing.T) {
	m := seenShell(t, "")
	m.feed.feed = nil // the precondition: a project whose streams hold nothing yet
	m, cmd := update(t, m, tailMsg{backfill: true})
	m = runSaves(t, m, cmd)
	if m.cache_().ChatSeen == "" {
		t.Fatal("an empty first tail left chat_seen unset")
	}
	m = step(t, m, tailMsg{events: []bus.Event{{ID: idAt(time.Now(), 0), Kind: "cmd", Type: bus.CmdReply, From: m.masterName(), Target: "charlie", Message: "first"}}})
	if m.chatUnseen() != 1 {
		t.Fatalf("master's first message: unseen %d", m.chatUnseen())
	}
}
