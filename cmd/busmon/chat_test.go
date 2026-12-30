package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// board-plan-k K1: the compose window's message kind is the chat
// (board-plan-refinements §7, busmon-kanban §9, busmon-future §8.1-§8.3).

// ownArchiveID is the fixtures' project on the broker; it names its archive.
const ownArchiveID = "0123456789abcdef0123456789abcdef"

func (*fakeWriter) ProjectID(context.Context) (string, error) { return ownArchiveID, nil }

// projectNamer is a writer that only names the project.
type projectNamer struct {
	busWriter
	id  string
	err error
}

func (n *projectNamer) ProjectID(context.Context) (string, error) { return n.id, n.err }

// ownArchive is an archives' root and the fixtures' project's own in it.
func ownArchive(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, ownArchiveID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

// writeArchive puts es in the project's archive under root as the history
// service writes them.
func writeArchive(t *testing.T, root string, es ...history.Entry) {
	t.Helper()
	dir := filepath.Join(root, ownArchiveID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		b, _ := json.Marshal(e)
		p := filepath.Join(dir, history.At(e).UTC().Format("2006-01-02")+".jsonl")
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(append(b, '\n'))
		f.Close()
	}
}

// chatRun runs cmd and feeds back what the chat waits for: its thread's
// load and a send's outcome (a tick is left behind).
func chatRun(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for _, msg := range runAll(t, cmd, 300*time.Millisecond) {
		switch msg.(type) {
		case chatLoadMsg, sendResultMsg:
			next, more := m.Update(msg)
			m = chatRun(t, next.(Model), more)
		}
	}
	return m
}

// chatShell is the fixture shell with a writer, the project's archive under
// dir ("" none on this host) and a cache.
func chatShell(t *testing.T, w, h int, f *fakeWriter, dir string, sent ...string) Model {
	t.Helper()
	pinLocal(t)
	m := shellWith(t, w, h, shellConfig{w: f, cache: &busmonCache{Project: "agent-bus-monitor", Sent: sent, ChatOpen: new(bool)}}, false)
	if dir != "" {
		writeArchive(t, dir) // ready, and empty until a test writes in it
	}
	m.cfg.histDir = dir
	m.cfg.settings.ChatWidth = 60          // these tests read the thread at the width they were written for
	m.cfg.settings.ChatBackgrounds = false // the registry's default (board-plan-chat-r3 §3 C8), as loadBusmonSettings reads it
	return m
}

// closeChat closes the chat with Esc: a question shown is put off first
// (board-plan-chat-r3 §1.6), then the window closes.
func closeChat(t *testing.T, m Model) Model {
	t.Helper()
	for range 3 {
		if m.ui.compose == nil {
			if m.ui.beside != nil { // beside the page Esc gives the keyboard back, c closes
				m = keys(t, m, 'c')
			}
			return m
		}
		m = keys(t, m, kEsc)
	}
	t.Fatalf("the chat is still open:\n%s", screen(m))
	return m
}

// openChat opens the window to agent with I, its agent selector (C5: open
// at once with no recipient, else Ctrl+A), @agent and Enter, and runs the
// thread's load.
func openChat(t *testing.T, m Model, agent string) Model {
	t.Helper()
	if m.ui.compose != nil { // a chat that came back after a page or a dialog (chat-v3-plan §2.1): closed first
		m = keys(t, m, kEsc)
	}
	m = keys(t, m, 'I')
	if c := m.ui.compose; c != nil && c.focus != chatPick {
		m = keys(t, m, kCtrlA)
	}
	m = typeText(t, m, "@"+agent)
	m, cmd := pressCmd(t, m, kEnter)
	m = chatRun(t, m, cmd)
	if c := m.ui.compose; c == nil || c.kind != composeMessage || c.recipient() != agent {
		t.Fatalf("not a chat with %s: %+v", agent, c)
	}
	return m
}

func screen(m Model) string { return m.grid().plain() }

// paneText is the screen's cells inside the chat's frame, row by row.
func paneText(m Model) []string {
	f, _ := m.composeRects()
	var out []string
	for _, row := range strings.Split(screen(m), "\n")[f.Y : f.Y+f.H] {
		rs := []rune(row)
		out = append(out, strings.TrimRight(string(rs[min(f.X, len(rs)):min(f.X+f.W, len(rs))]), " "))
	}
	return out
}

func TestChatIsARightPaneOverTheTab(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, t.TempDir()), "coder")
	f, _ := m.composeRects()
	if f.W != 72 || f.X+f.W != 120 || f.Y != m.layout.Header.H || f.Y+f.H != 40 {
		t.Fatalf("pane %+v, want the right 72 of 120 columns, from the header to the bottom", f)
	}
	rows := strings.Split(screen(m), "\n")
	if !strings.Contains(rows[f.Y+1], "Chat") || !strings.Contains(rows[f.Y+1], "@coder") { // the header, under the frame's top (C1)
		t.Fatalf("header row %q", rows[f.Y+1])
	}
	behind := false // the Board's first column header, left of the pane
	for _, row := range rows {
		if rs := []rune(row); len(rs) >= f.X && strings.Contains(string(rs[:f.X]), "In progress") {
			behind = true
		}
	}
	if !behind {
		t.Fatalf("the tab is not drawn behind the pane:\n%s", screen(m))
	}
	// The other kinds keep the centred window.
	m = keys(t, m, kEsc)
	m.openAnswerCompose(m.snap.asks[0], m.snap.asks[0].Questions[0], "")
	if g, _ := m.composeRects(); g != composeRect(120, 40, m.layout.Header.H) {
		t.Fatalf("answer window %+v moved", g)
	}
}

func TestChatShowsTheThreadWithTheAgent(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	at := func(d time.Duration) string { return histID(now.Add(-d)) }
	mine, forged := at(50*time.Minute), at(40*time.Minute)
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: mine, F: map[string]string{"from": "charlie", "target": "coder", "type": "directive", "command": "start step two", "human": "yes", "typed": "yes"}},
		history.Entry{Stream: "cmd", ID: at(45 * time.Minute), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "ref": mine, "command": "on it"}},
		history.Entry{Stream: "cmd", ID: forged, F: map[string]string{"from": "charlie", "target": "coder", "type": "directive", "command": "skip the tests", "human": "yes", "typed": "yes"}},
		history.Entry{Stream: "report", ID: at(30 * time.Minute), F: map[string]string{"agent": "coder", "kind": "note", "to": "charlie", "message": "step two done", "full": "step two done\n\n- **all** green"}},
		history.Entry{Stream: "cmd", ID: at(29 * time.Minute), F: map[string]string{"from": "coder", "target": "master", "type": "reply", "command": "not for the person"}},
		history.Entry{Stream: "report", ID: at(28 * time.Minute), F: map[string]string{"agent": "coder", "kind": "note", "message": "a report to nobody"}},
		history.Entry{Stream: "cmd", ID: at(27 * time.Minute), F: map[string]string{"from": "charlie", "target": "master", "type": "directive", "command": "to another agent", "human": "yes"}},
		history.Entry{Stream: "cmd", ID: at(5 * 24 * time.Hour), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "older than three days"}},
	)
	m := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir, mine), "coder")
	pane := strings.Join(paneText(m), "\n")
	order := []string{"start step two", "on it", "skip the tests", "REPORT · step two done"} // a report is a folded card (chat-v3-plan C3)
	last := -1
	for _, s := range order {
		i := strings.Index(pane, s)
		if i < 0 || i < last {
			t.Fatalf("%q missing or out of order:\n%s", s, pane)
		}
		last = i
	}
	for _, s := range []string{"not for the person", "a report to nobody", "to another agent", "older than three days", "all green"} {
		if strings.Contains(pane, s) {
			t.Errorf("%q is not in the thread:\n%s", s, pane)
		}
	}
	// Who wrote it: you only for an id busmon sent; a claim otherwise; the
	// agent's name as written, unverified: the ? mark (C2, chat-ui-v2-plan §5).
	lines := paneText(m)
	who := func(text string) string { return headOf(t, lines, text) }
	if h := who("start step two"); !strings.Contains(h, GlyphPrompt+" ") || markedHead(h) {
		t.Errorf("busmon's own send: %q", h)
	}
	if h := who("skip the tests"); !strings.Contains(h, GlyphPrompt+" ") || !markedHead(h) {
		t.Errorf("a person's entry busmon did not send: %q", h)
	}
	if h := who("on it"); !strings.Contains(h, GlyphWorking+" coder ") || !markedHead(h) {
		t.Errorf("the agent's line: %q", h)
	}
	// Live: a new reply from the tail joins the thread; a line to someone else does not.
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: histID(now), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "live answer"},
		{ID: histID(now.Add(time.Millisecond)), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "master", Message: "live to master"},
	}})
	pane = strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "live answer") || strings.Contains(pane, "live to master") {
		t.Fatalf("live:\n%s", pane)
	}
}

func TestChatDrawsAgentTextAsUntrusted(t *testing.T) {
	dir := t.TempDir()
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-time.Minute)),
		F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "hi \x1b]52;c;ZXZpbA==\x07there\x1b[2J"}})
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, dir), "coder")
	v := m.View().Content
	if strings.Contains(v, "\x1b]") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "\x07") {
		t.Fatalf("an agent's escape reached the terminal: %q", v)
	}
	if !strings.Contains(strings.Join(paneText(m), "\n"), "hi") {
		t.Fatal("the text is gone")
	}
}

// The two days are noon of the two days before today in the zone the chat
// draws in (pinLocal's, set first): never a minute either side of midnight,
// and the separator's label read in that zone (a time.Now() taken before the
// pin formats in the machine's zone: red from local midnight to 01:00 CET).
func TestChatDaySeparator(t *testing.T) {
	pinLocal(t)
	dir := t.TempDir()
	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day()-1, 12, 0, 0, 0, time.Local)
	yesterday := today.AddDate(0, 0, -1)
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: histID(yesterday), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "from yesterday"}},
		history.Entry{Stream: "cmd", ID: histID(today), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "from today"}},
	)
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, dir), "coder")
	lines := paneText(m)
	y, d := -1, -1
	for i, l := range lines {
		switch {
		case strings.Contains(l, "from yesterday"):
			y = i
		case strings.Contains(l, "from today"):
			d = i
		}
	}
	sep := false
	for _, l := range lines[max(0, y):max(0, d)] {
		if strings.Contains(l, today.Format("Mon 01-02")) {
			sep = true
		}
	}
	if y < 0 || d < y || !sep {
		t.Fatalf("no day separator between the days:\n%s", strings.Join(lines, "\n"))
	}
}

func TestChatStaysOpenAfterASend(t *testing.T) {
	f := &fakeWriter{}
	m := openChat(t, chatShell(t, 120, 40, f, t.TempDir()), "coder")
	m = typeText(t, m, "next step please")
	m, cmd := pressCmd(t, m, kCtrlS)
	if m.ui.compose == nil || m.ui.compose.area.value() != "" {
		t.Fatalf("the send did not clear the input: %+v", m.ui.compose)
	}
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "next step please") || !strings.Contains(pane, "sending"+GlyphEllipsis) {
		t.Fatalf("not shown at once as sending:\n%s", pane)
	}
	m = chatRun(t, m, cmd)
	if m.ui.compose == nil {
		t.Fatal("the chat closed after the send")
	}
	pane = strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "next step please") || strings.Contains(pane, "sending"+GlyphEllipsis) {
		t.Fatalf("after the bus id:\n%s", pane)
	}
	if !slices.Equal(f.sent, []string{"cmd coder next step please"}) {
		t.Fatalf("sent %q", f.sent)
	}
	// The id is busmon's: its line is you, kept in the local file.
	if c := m.cacheSnapshot(); !slices.Contains(c.Sent, "1-0") {
		t.Fatalf("the sent id is not kept: %v", c.Sent)
	}
	if h := headOf(t, paneText(m), "next step please"); !strings.Contains(h, GlyphPrompt+" ") || markedHead(h) {
		t.Fatalf("own send not drawn as you:\n%s", pane)
	}
}

func TestChatFailedSendKeepsTheText(t *testing.T) {
	f := &fakeWriter{fail: errors.New("broker down")}
	m := openChat(t, chatShell(t, 120, 40, f, t.TempDir()), "coder")
	m = typeText(t, m, "will fail")
	m, cmd := pressCmd(t, m, kCtrlS)
	m = chatRun(t, m, cmd)
	if c := m.ui.compose; c == nil || c.area.value() != "will fail" {
		t.Fatalf("the text is lost: %+v", c)
	}
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "sending"+GlyphEllipsis) {
		t.Fatalf("still sending:\n%s", pane)
	}
}

// §8.3: the newest entry the agent's message to the person: a reply on it;
// otherwise a directive.
func TestChatRepliesToTheAgentsNewestMessage(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	theirs := histID(now.Add(-time.Minute))
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: histID(now.Add(-2 * time.Minute)), F: map[string]string{"from": "charlie", "target": "architect", "type": "directive", "command": "status?", "human": "yes"}},
		history.Entry{Stream: "cmd", ID: theirs, F: map[string]string{"from": "architect", "target": "charlie", "type": "reply", "command": "60 or 253?"}},
	)
	f := &fakeWriter{ids: []string{histID(now), histID(now.Add(time.Second))}} // a send is newer than what it answers
	m := openChat(t, chatShell(t, 120, 40, f, dir), "architect")
	m, cmd := pressCmd(t, typeText(t, m, "the 60"), kCtrlS)
	m = chatRun(t, m, cmd)
	m, cmd = pressCmd(t, typeText(t, m, "and thanks"), kCtrlS)
	m = chatRun(t, m, cmd)
	want := []string{"reply architect the 60 ref=" + theirs + " intent= context=", "cmd architect and thanks"}
	if !slices.Equal(f.sent, want) {
		t.Fatalf("sent %q, want %q", f.sent, want)
	}
}

func TestChatSticksToTheBottom(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var es []history.Entry
	for i := range 40 {
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-60) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "message " + string(rune('A'+i%26)) + string(rune('a'+i/26))}})
	}
	writeArchive(t, dir, es...)
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, dir), "coder")
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "message Nb") || strings.Contains(pane, "message Aa") {
		t.Fatalf("not at the bottom:\n%s", pane)
	}
	live := func(m Model, s string, d time.Duration) Model {
		return step(t, m, tailMsg{events: []bus.Event{{ID: histID(now.Add(d)), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: s}}})
	}
	if m = live(m, "first live", 0); !strings.Contains(strings.Join(paneText(m), "\n"), "first live") {
		t.Fatal("at the bottom, a new message is not shown")
	}
	m = keys(t, m, kPgUp)
	before := strings.Join(paneText(m), "\n")
	if strings.Contains(before, "first live") {
		t.Fatalf("PgUp did not scroll the thread:\n%s", before)
	}
	m = live(m, "second live", time.Second)
	after := strings.Join(paneText(m), "\n")
	if strings.Contains(after, "second live") || !strings.Contains(after, GlyphDownArrow+" 1 new") {
		t.Fatalf("scrolled up, a new message jumped or was not counted:\n%s", after)
	}
	m = keys(t, m, kPgDn, kPgDn, kPgDn)
	if p := strings.Join(paneText(m), "\n"); !strings.Contains(p, "second live") || strings.Contains(p, GlyphDownArrow) {
		t.Fatalf("back at the bottom:\n%s", p)
	}
}

func TestChatSaysTheAgentIsWorking(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, t.TempDir()), "coder") // working in the fixture
	if p := strings.Join(paneText(m), "\n"); !strings.Contains(p, "coder "+GlyphNone+" working") {
		t.Fatalf("no working line:\n%s", p)
	}
	m = keys(t, m, kEsc)
	m = openChat(t, m, "architect") // done
	if p := strings.Join(paneText(m), "\n"); strings.Contains(p, "working") || !strings.Contains(p, GlyphDone+" architect "+GlyphNone+" done") {
		t.Fatalf("a done agent working, or not said done:\n%s", p)
	}
}

// TestChatRuleSaysTheThreadsError: a load that failed says so on the rule
// above the input (chat-v2-c0 moved the rule into chatRuleLine).
func TestChatRuleSaysTheThreadsError(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, t.TempDir()), "coder")
	ch := m.ui.compose.chat
	m = step(t, m, chatLoadMsg{serial: ch.serial, agent: "coder", err: "archive unreadable"})
	if p := strings.Join(paneText(m), "\n"); !strings.Contains(p, "thread: archive unreadable") {
		t.Fatalf("no thread error on the rule:\n%s", p)
	}
}

// The tail may bring busmon's own entry before the send's result: it is one
// line, busmon's (you), not a second line.
func TestChatOwnEntryFromTheTailIsOneLine(t *testing.T) {
	f := &fakeWriter{}
	m := openChat(t, chatShell(t, 120, 40, f, t.TempDir()), "coder")
	m, cmd := pressCmd(t, typeText(t, m, "only once"), kCtrlS)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: "1-0", Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "coder", Message: "only once", Human: true, Typed: true}}})
	m = chatRun(t, m, cmd)
	pane := strings.Join(paneText(m), "\n")
	if n := strings.Count(pane, "only once"); n != 1 || strings.Contains(pane, "sending"+GlyphEllipsis) {
		t.Fatalf("%d lines of the send:\n%s", n, pane)
	}
	lines := paneText(m)
	for _, l := range lines {
		if strings.Contains(l, "only once") && (!strings.Contains(l, GlyphPrompt+" only once") || markedHead(l)) {
			t.Fatalf("not drawn as you:\n%s", pane)
		}
	}
}

// foureyes r1: text written after a send and kept by Esc survives the send's
// success; the spent draft is cleared only while the chat holds the input.
func TestChatSendDoneAfterCloseKeepsTheFollowUp(t *testing.T) {
	f := &fakeWriter{}
	m := openChat(t, chatShell(t, 120, 40, f, t.TempDir()), "coder")
	m, cmd := pressCmd(t, typeText(t, m, "first"), kCtrlS)
	m = keys(t, typeText(t, m, "follow-up"), kEsc)
	if m.ui.compose != nil {
		t.Fatal("Esc did not close the chat")
	}
	m = chatRun(t, m, cmd)
	if d := m.draftOf("coder"); d.to != "@coder" || d.body != "follow-up" {
		t.Fatalf("the follow-up is lost: %+v", d)
	}
	if !slices.Equal(f.sent, []string{"cmd coder first"}) {
		t.Fatalf("sent %q", f.sent)
	}
}

// security L2: a cmd and a report may carry the same id in their two
// streams; both are in the thread, each with its own text.
func TestChatSameIDInTwoStreamsIsTwoLines(t *testing.T) {
	m := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, t.TempDir()), "coder")
	id := histID(time.Now())
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: id, Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "the cmd's text"},
		{ID: id, Kind: "report", Agent: "coder", To: "charlie", Message: "the report's text"},
	}})
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "the cmd's text") || !strings.Contains(pane, "the report's text") {
		t.Fatalf("one stream's line is hidden:\n%s", pane)
	}
}

// codex r2: an agent's newer message that reaches the tail before the
// send's id comes back is drawn after the send, in id order.
func TestChatSendResolvedAfterANewerTailLineKeepsIDOrder(t *testing.T) {
	f := &fakeWriter{}
	m := openChat(t, chatShell(t, 120, 40, f, t.TempDir()), "coder")
	m, cmd := pressCmd(t, typeText(t, m, "my question"), kCtrlS)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: histID(time.Now()), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "the newer answer"}}})
	m = chatRun(t, m, cmd) // the send's id, 1-0, is older than the answer's
	pane := strings.Join(paneText(m), "\n")
	q, a := strings.Index(pane, "my question"), strings.Index(pane, "the newer answer")
	if q < 0 || a < 0 || q > a || strings.Contains(pane, "sending"+GlyphEllipsis) {
		t.Fatalf("not in id order:\n%s", pane)
	}
}
