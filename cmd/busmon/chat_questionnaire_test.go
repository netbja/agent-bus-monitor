package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// board-plan-chat-r3 §3 C2: the person's answers are drawn under their
// questions, correlated by the answer's ref (the ask id) and qid, never by text.

// formAsk is coder's ask id, created at, with a question per header; the
// first n are answered (as the ask's record holds them).
func formAsk(id string, at time.Time, n int, headers ...string) bus.Ask {
	a := bus.Ask{ID: id, From: "coder", Title: "Chat configuration", State: "open", CreatedAt: at.UnixMilli()}
	for i, h := range headers {
		q := bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "q" + string(rune('a'+i)), Header: h, Question: h + "?"}}
		if i < n {
			q.Answer = &bus.AskAnswer{Text: "said " + h, By: "charlie", At: at.Add(time.Duration(i+1) * time.Minute).UnixMilli()}
		}
		a.Questions = append(a.Questions, q)
	}
	if n == len(headers) {
		a.State = "answered"
	}
	return a
}

// answerEntry is the person's answer to qid of ask, as the ask script
// writes it (bus.Answer): a reply with ref, qid and said.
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

// Every answer is drawn once, under its question; the
// head says when the last came (board-plan-chat-r3 §3 C2).
func TestChatQuestionnaireAnswersUnderTheirQuestions(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 5, formHeaders...)}, fiveAnswers(now, "a1", 5)...)
	lines := paneText(m)
	pane := strings.Join(lines, "\n")
	if row := paneRow(lines, "Chat configuration"); row < 0 || !strings.Contains(lines[row], "answered "+now.Add(4*time.Minute).In(time.Local).Format("15:04")) {
		t.Fatalf("the ask's head lacks its state:\n%s", pane)
	}
	for i, h := range formHeaders {
		q := paneRow(lines, fmt.Sprintf("%d. %s?", i+1, h))
		want := "↳ charlie? not sent from this busmon: said " + h
		if q < 0 || !strings.Contains(lines[q+1], want) || strings.Count(pane, "said "+h) != 1 {
			t.Fatalf("want %q once, right under question %d:\n%s", want, i+1, pane)
		}
	}
	if strings.Contains(pane, "Answer to") {
		t.Fatalf("an answer drawn as its own message:\n%s", pane)
	}
}

func TestChatQuestionnairePartlyAnswered(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 3, formHeaders...)}, fiveAnswers(now, "a1", 3)...)
	lines := paneText(m)
	pane := strings.Join(lines, "\n")
	if row := paneRow(lines, "Chat configuration"); row < 0 || !strings.Contains(lines[row], "3/5 answered") {
		t.Fatalf("a partly answered ask does not say 3/5:\n%s", pane)
	}
	if n := strings.Count(pane, "↳ charlie?"); n != 3 {
		t.Fatalf("%d answers drawn, want 3:\n%s", n, pane)
	}
	for i, h := range formHeaders {
		if paneRow(lines, fmt.Sprintf("%d. %s?", i+1, h)) < 0 {
			t.Fatalf("question %s is not drawn:\n%s", h, pane)
		}
	}
}

func TestChatQuestionnaireKeepsOtherRepliesApart(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	closed := history.Entry{Stream: "cmd", ID: histID(now.Add(10 * time.Minute)), F: map[string]string{"from": "charlie", "target": "coder", "type": "reply",
		"ref": "a1", "command": "a reply on the ask, not an answer"}} // ref, no qid: its own line
	es := append(fiveAnswers(now, "a1", 2), closed)
	es = append(es, answerEntry(now.Add(20*time.Minute), "a2", "qa", "said other"))
	m := formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 2, formHeaders...), formAsk("a2", now.Add(15*time.Minute), 1, "Other")}, es...)
	pane := strings.Join(paneText(m), "\n")
	for _, s := range []string{"2/5 answered", "a reply on the ask, not an answer", "said Other"} {
		if strings.Count(pane, s) != 1 {
			t.Fatalf("want %q once:\n%s", s, pane)
		}
	}
	if i, j := strings.Index(pane, "2/5 answered"), strings.Index(pane, "a reply on the ask"); i > j {
		t.Fatalf("the ask is not drawn at its own time, before the later reply:\n%s", pane)
	}
}

// Past its 7 days the ask's record is gone: the answers alone, each once.
func TestChatQuestionnairePastItsRecord(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	m := formChat(t, nil, fiveAnswers(now, "a1", 2)...)
	lines := paneText(m)
	for _, h := range formHeaders[:2] {
		row := paneRow(lines, "said "+h)
		if row < 0 || !strings.Contains(lines[row], "↳ charlie? not sent from this busmon: ") || strings.Count(strings.Join(lines, "\n"), "said "+h) != 1 {
			t.Fatalf("answer %s without its record:\n%s", h, strings.Join(lines, "\n"))
		}
	}
}

// The card asks the question still open, never an answered one; Enter on the ask's
// rows goes to it.
func TestChatQuestionnaireCardIsThePendingQuestion(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	for name, act := range map[string]func(Model) Model{
		"ctrl+r": func(m Model) Model { return tap(t, m, kCtrlR) },
		"enter on its rows": func(m Model) Model {
			m = tap(t, m, kTab)
			for range 20 {
				if strings.HasPrefix(m.ui.compose.chat.sel, "q:") {
					return tap(t, m, kEnter)
				}
				m = tap(t, m, kUp)
			}
			t.Fatalf("its rows are never selected: %q", m.ui.compose.chat.keys)
			return m
		},
		"a click on its rows": func(m Model) Model {
			return clickRow(t, m, firstKey(t, m.ui.compose.chat, "q:"), 2) // under a blank and the time
		},
	} {
		m := act(formChat(t, []bus.Ask{formAsk("a1", now.Add(-time.Minute), 3, formHeaders...)}, fiveAnswers(now, "a1", 3)...))
		if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "question 4 of 5") || m.ui.compose.focus != chatDecision {
			t.Errorf("%s: state %v, the card:\n%s", name, m.ui.compose.focus, p)
		}
	}
}

// A long title wraps beside its state: neither is cut, at the narrowest
// chat of T§13's sizes.
func TestChatQuestionnaireLongTitleKeepsItsState(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	a := formAsk("a1", now.Add(-time.Minute), 3, formHeaders...)
	a.Title = strings.Repeat("a very long questionnaire title ", 6) + "END"
	dir := t.TempDir()
	writeArchive(t, dir, fiveAnswers(now, "a1", 3)...)
	m := withAsks(t, openChat(t, chatShell(t, 120, 35, &fakeWriter{}, dir), "coder"), a)
	m = keys(t, m, kEsc) // the card folded: the thread has the room
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "3/5 answered") || !strings.Contains(pane, "END") {
		t.Fatalf("the title or its state is cut:\n%s", pane)
	}
}

// With nothing pending, the send key on an empty input does what it did
// before: nothing is sent, "nothing to send".
func TestChatEmptySendWithoutABlockIsUnchanged(t *testing.T) {
	fw := &fakeWriter{}
	m := openChat(t, chatShell(t, 140, 45, fw, t.TempDir()), "coder")
	m, cmd := pressCmd(t, m, kCtrlS)
	m = chatRun(t, m, cmd)
	if len(fw.sent) != 0 || m.ui.compose == nil || m.ui.flash != "nothing to send" {
		t.Fatalf("an empty send: sent %v, flash %q", fw.sent, m.ui.flash)
	}
}

// T§13's sizes: an answered ask, a partly answered one with its pending
// question on the card, and a reply between them.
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

// An answer busmon did not send says so on its row; one it sent, by its kept
// ask, question and value, does not: the ids of its other sends change nothing.
func TestChatQuestionnaireMark(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	asks := []bus.Ask{formAsk("a1", now.Add(-time.Minute), 5, formHeaders...)}
	es := fiveAnswers(now, "a1", 5)
	for _, sent := range []bool{false, true} {
		dir := t.TempDir()
		writeArchive(t, dir, es...)
		m := chatShell(t, 140, 45, &fakeWriter{}, dir, es[0].ID)
		if sent {
			m.keepAct(sentAct{Ask: "a1", QID: "qa", Value: "said Columns"})
		}
		lines := paneText(withAsks(t, openChat(t, m, "coder"), asks...))
		row := paneRow(lines, "said Columns")
		if row < 0 || strings.Contains(lines[row], notOurs) == sent || strings.Contains(lines[row], "✓ You answered: ") != sent {
			t.Fatalf("sent %v: the answer's row %q", sent, lines[max(row, 0)])
		}
	}
}
