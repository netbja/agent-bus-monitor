package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// chat-ui-v2-plan §4 (T§5): the person's answers to one ask fold into one
// block, correlated by the answer's ref (the ask id) and qid, never by text.

// formAsk is coder's ask id, created at, with a question per header; the
// first n are answered (as the ask's record holds them).
func formAsk(id string, at time.Time, n int, headers ...string) bus.Ask {
	a := bus.Ask{ID: id, From: "coder", Title: "Chat configuration", State: "open", CreatedAt: at.UnixMilli()}
	for i, h := range headers {
		q := bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "q" + string(rune('a'+i)), Header: h, Question: h + "?"}}
		if i < n {
			q.Answer = &bus.AskAnswer{Text: "said " + h, By: "charlie"}
		}
		a.Questions = append(a.Questions, q)
	}
	if n == len(headers) {
		a.State = "answered"
	}
	return a
}

// answerEntry is the person's answer to qid of ask, as the ask script
// writes it (bus/asks.go askAnswer): a reply with ref, qid and said.
func answerEntry(at time.Time, ask, qid, said string) history.Entry {
	return history.Entry{Stream: "cmd", ID: histID(at), F: map[string]string{"from": "charlie", "target": "coder", "type": "reply",
		"ref": ask, "qid": qid, "said": said, "human": "yes", "typed": "yes", "command": "Answer to \"" + qid + "\": " + said}}
}

var formHeaders = []string{"Columns", "Asks", "Prompts", "Shortcut", "Width"}

// formChat opens the chat with coder over an archive holding es, with asks
// in the snapshot.
func formChat(t *testing.T, asks []bus.Ask, es ...history.Entry) Model {
	t.Helper()
	dir := t.TempDir()
	writeArchive(t, dir, es...)
	return withAsks(t, openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir), "coder"), asks...)
}

// fiveAnswers are the person's five answers to ask a1, a minute apart from at.
func fiveAnswers(at time.Time, ask string, n int) []history.Entry {
	var es []history.Entry
	for i := range n {
		es = append(es, answerEntry(at.Add(time.Duration(i)*time.Minute), ask, "q"+string(rune('a'+i)), "said "+formHeaders[i]))
	}
	return es
}

func TestChatQuestionnaireAllAnsweredIsOneFoldedBlock(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 5, formHeaders...)}, fiveAnswers(now, "a1", 5)...)
	pane := strings.Join(paneText(m), "\n")
	want := "▶ Chat configuration · 5/5 answered · " + now.In(time.Local).Format("15:04") // the first answer's time, in the zone the fixture pinned
	if strings.Count(pane, want) != 1 {
		t.Fatalf("want one folded block %q:\n%s", want, pane)
	}
	if strings.Contains(pane, "Answer to") || strings.Contains(pane, "said Columns") {
		t.Fatalf("an answer drawn outside its folded block:\n%s", pane)
	}
	m = formToggle(t, m, "a1") // selected in History, Enter: the block opens (chat-v3-plan C3)
	pane = strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "▼ Chat configuration") || !strings.Contains(pane, "5/5 answered") {
		t.Fatalf("the open block's head:\n%s", pane)
	}
	for _, h := range formHeaders {
		if row := paneRow(paneText(m), "said "+h); row < 0 || !strings.Contains(paneText(m)[row], "✓ "+h) {
			t.Fatalf("no ✓ %s row with its answer:\n%s", h, pane)
		}
	}
	if strings.Contains(pane, "Answer to") {
		t.Fatalf("an answer drawn as its own message:\n%s", pane)
	}
	if m = formToggle(t, m, "a1"); !strings.Contains(strings.Join(paneText(m), "\n"), want) {
		t.Fatalf("Enter again does not fold it:\n%s", strings.Join(paneText(m), "\n"))
	}
}

func TestChatQuestionnairePartlyAnsweredIsOpen(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 3, formHeaders...)}, fiveAnswers(now, "a1", 3)...)
	lines := paneText(m)
	pane := strings.Join(lines, "\n")
	if !strings.Contains(pane, "▼ Chat configuration") || !strings.Contains(pane, "3/5 answered") {
		t.Fatalf("a partly answered ask is not an open 3/5 block:\n%s", pane)
	}
	for i, h := range formHeaders {
		mark := "✓ "
		if i >= 3 {
			mark = "· "
		}
		if row := paneRow(lines, mark+h); row < 0 {
			t.Fatalf("no %q row:\n%s", mark+h, pane)
		}
	}
}

func TestChatQuestionnaireKeepsOtherRepliesApart(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	closed := history.Entry{Stream: "cmd", ID: histID(now.Add(10 * time.Minute)), F: map[string]string{"from": "charlie", "target": "coder", "type": "reply",
		"ref": "a1", "command": "a reply on the ask, not an answer"}} // ref, no qid: its own line
	es := append(fiveAnswers(now, "a1", 2), closed)
	es = append(es, answerEntry(now.Add(20*time.Minute), "a2", "qa", "said other"))
	other := formAsk("a2", now.Add(15*time.Minute), 1, "Other")
	other.Title = "Second form"
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 2, formHeaders...), other}, es...)
	pane := strings.Join(paneText(m), "\n")
	for _, s := range []string{"▼ Chat configuration", "2/5 answered", "a reply on the ask, not an answer", "▶ Second form · 1/1 answered"} {
		if strings.Count(pane, s) != 1 {
			t.Fatalf("want %q once:\n%s", s, pane)
		}
	}
	if i, j := strings.Index(pane, "2/5 answered"), strings.Index(pane, "a reply on the ask"); i > j {
		t.Fatalf("the block is not at its first answer's time, before the later reply:\n%s", pane)
	}
}

func TestChatQuestionnaireFoldSurvivesAPoll(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	asks := []bus.Ask{formAsk("a1", now.Add(-time.Minute), 5, formHeaders...)}
	m := formToggle(t, formChat(t, asks, fiveAnswers(now, "a1", 5)...), "a1")
	m = withAsks(t, m, asks...)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "▼ Chat configuration") {
		t.Fatalf("a poll folded the block the person opened:\n%s", pane)
	}
}

func TestChatQuestionnairePastItsRecord(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, nil, fiveAnswers(now, "a1", 2)...) // the ask's record is gone (past its 7 days)
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "· 2 answered · ") || strings.Contains(pane, "2/") {
		t.Fatalf("without the ask's record the block says n answered, no m:\n%s", pane)
	}
	m = formToggle(t, m, "a1")
	if row := paneRow(paneText(m), "said Asks"); row < 0 || !strings.Contains(paneText(m)[row], "✓ ") {
		t.Fatalf("the open block without a record:\n%s", strings.Join(paneText(m), "\n"))
	}
}

// Ctrl+R acts on the pending question, never on the answers' block.
func TestChatQuestionnaireCtrlRLeavesTheBlock(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 3, formHeaders...)}, fiveAnswers(now, "a1", 3)...)
	m = keys(t, m, kCtrlR)
	if ch := m.ui.compose.chat; ch.decide != "a1\x00qd" || m.ui.compose.focus != chatDecision {
		t.Fatalf("Ctrl+R did not give the pending question's card the keyboard: %q", ch.decide)
	}
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "▼ Chat configuration") {
		t.Fatalf("Ctrl+R on the question folded the block:\n%s", pane)
	}
}

// Enter in History toggles the block selected, never another: scrolled up
// to the older one, it opens and the newer stays as it was.
func TestChatQuestionnaireToggleIsTheBlockSelected(t *testing.T) {
	now := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	es := fiveAnswers(now, "a1", 5)
	for i := range 40 { // the agent's messages between the two asks: a page and more
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(10+i) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "message " + string(rune('A'+i%26)) + "\n\n- one\n- two"}})
	}
	es = append(es, fiveAnswers(now.Add(2*time.Hour), "a2", 5)...)
	second := formAsk("a2", now.Add(2*time.Hour-time.Minute), 5, formHeaders...)
	second.Title = "Second form"
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 5, formHeaders...), second}, es...)
	ch := m.ui.compose.chat
	_, tr, _, _ := m.chatZones(m.ui.compose)
	for range 30 { // up until the older block is in the view
		if i := slices.Index(ch.keys, chatFormKey+"a1"); i >= len(ch.keys)-ch.back-tr.H {
			break
		}
		m = keys(t, m, kPgUp)
		ch = m.ui.compose.chat
	}
	m = formToggle(t, m, "a1")
	if ch = m.ui.compose.chat; !ch.forms["a1"] || ch.forms["a2"] {
		t.Fatalf("a1 selected: %v, want a1 opened and a2 left", ch.forms)
	}
	m = keys(t, m, kEnd)
	m = formToggle(t, m, "a2")
	if ch = m.ui.compose.chat; !ch.forms["a2"] || !ch.forms["a1"] {
		t.Fatalf("a2 selected: %v, want a2 opened, a1 as it was", ch.forms)
	}
}

// A long title is cut, never the count: open and folded, at the narrowest
// chat of T§13's sizes.
func TestChatQuestionnaireLongTitleKeepsItsCount(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	a := formAsk("a1", now.Add(-time.Minute), 5, formHeaders...)
	a.Title = strings.Repeat("a very long questionnaire title ", 8)
	dir := t.TempDir()
	writeArchive(t, dir, fiveAnswers(now, "a1", 5)...)
	m := withAsks(t, openChat(t, chatShell(t, 120, 35, &fakeWriter{}, dir), "coder"), a)
	for _, want := range []string{" · 5/5 answered · ", "5/5 answered"} {
		if row := paneRow(paneText(m), "5/5 answered"); row < 0 || !strings.Contains(paneText(m)[row], want) || !strings.Contains(paneText(m)[row], GlyphEllipsis) {
			t.Fatalf("want %q on a cut title's row:\n%s", want, strings.Join(paneText(m), "\n"))
		}
		m = formToggle(t, m, "a1") // then the open head
	}
}

// With nothing pending, the send key on an empty input does what it did
// before: nothing is sent, "nothing to send".
func TestChatEmptySendWithoutABlockIsUnchanged(t *testing.T) {
	fw := &fakeWriter{}
	m := openChat(t, chatShell(t, 140, 45, fw, t.TempDir()), "coder")
	m, cmd := pressCmd(t, m, kCtrlS)
	m = chatRun(t, m, cmd)
	if len(fw.sent) != 0 || m.ui.compose == nil || m.ui.compose.chat.forms != nil || m.ui.flash != "nothing to send" {
		t.Fatalf("an empty send: sent %v, flash %q", fw.sent, m.ui.flash)
	}
}

// T§13's sizes: a folded answered ask, an open partly answered one with its
// pending question, and a reply between them.
func TestChatQuestionnaireGolden(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			at := func(m int) string { return histID(shellNow.Add(time.Duration(m) * time.Minute)) }
			answer := func(m int, ask, qid, said string) bus.Event {
				return bus.Event{ID: at(m), Kind: "cmd", Type: bus.CmdReply, From: "charlie", Target: "coder", Ref: ask, QID: qid, Said: said, Message: "Answer: " + said}
			}
			done := formAsk("a1", shellNow.Add(time.Minute), 5, formHeaders...)
			part := formAsk("a2", shellNow.Add(10*time.Minute), 2, "Base", "Reviewers", "Goldens")
			part.Title = "Slice C3"
			m := chatShell(t, size[0], size[1], &fakeWriter{}, t.TempDir(), at(2), at(3), at(4), at(5), at(6), at(11), at(12))
			m.cfg.settings.PersonName = "Charlie"
			s := shellFixture(shellNow)
			s.asks = []bus.Ask{done, part}
			for _, a := range s.agents { // judged at the poll, as takeSnapshot stamps it: the status line's age reads the fixture's clock, never today's
				a.judgedAt = shellNow
			}
			m = step(t, openChat(t, m, "coder"), pollMsg{snap: s, at: shellNow})
			m = step(t, m, tailMsg{events: []bus.Event{
				answer(2, "a1", "qa", "Three columns"), answer(3, "a1", "qb", "Master thread"), answer(4, "a1", "qc", "Not kept"),
				answer(5, "a1", "qd", "Ctrl+T"), answer(6, "a1", "qe", "Keep 60%"),
				{ID: at(8), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "Noted, five answers."},
				answer(11, "a2", "qa", "origin/dev"), answer(12, "a2", "qb", "foureyes and reviewer-codex"),
			}})
			m.paint = newPainter(th)
			base := fmt.Sprintf("chat-questionnaire-%dx%d-dark", size[0], size[1])
			checkGolden(t, base+".txt", m.grid().plain()+"\n")
			checkGolden(t, base+".ansi", m.View().Content+"\n")
		})
	}
}

// An answer busmon did not send carries the ? mark on its block head;
// answers it sent carry none (T§4).
func TestChatQuestionnaireMark(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	asks := []bus.Ask{formAsk("a1", now.Add(-time.Minute), 5, formHeaders...)}
	es := fiveAnswers(now, "a1", 5)
	for _, sent := range []bool{false, true} {
		dir := t.TempDir()
		writeArchive(t, dir, es...)
		var ids []string
		if sent {
			for _, e := range es {
				ids = append(ids, e.ID)
			}
		}
		m := withAsks(t, openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir, ids...), "coder"), asks...)
		lines := paneText(m)
		row := paneRow(lines, "5/5 answered")
		if row < 0 || markedHead(lines[row]) == sent {
			t.Fatalf("sent %v: the block's head %q", sent, lines[max(row, 0)])
		}
	}
}
