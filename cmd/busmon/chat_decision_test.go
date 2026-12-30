package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// chat-v3-plan §2.2 (Decision), §2.3 (the card, answering), §4 and §8
// (6, 9, 10, 11, 20), step C4: an open ask's question is a card in the
// thread; Ctrl+R gives it the keyboard; Enter answers with the selected
// option through answerCmd, never with the composer's text.

// decisionChat is coder's chat with one open ask of two options, the first
// recommended, and draft typed in the composer.
func decisionChat(t *testing.T, fw *fakeWriter, draft string) Model {
	t.Helper()
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Sample of 60 or all 253?"))
	return typeText(t, m, draft)
}

// decidePress presses k and runs what it starts (the answer).
func decidePress(t *testing.T, m Model, k any) Model {
	t.Helper()
	m, cmd := pressCmd(t, m, k)
	return fireAnswer(t, m, []tea.Cmd{cmd})
}

func answersOf(fw *fakeWriter) []string {
	var out []string
	for _, s := range sentOf(fw) {
		if strings.HasPrefix(s, "answer") {
			out = append(out, s)
		}
	}
	return out
}

// The card is drawn whether or not Decision has the keyboard: its kind,
// its agent, k/n, the question, one row per option, the recommended one
// selected and marked.
func TestChatDecisionCardIsDrawn(t *testing.T) {
	now := time.Now()
	two := chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?", "Ship tonight?")
	m := answerChat(t, &fakeWriter{}, "coder", two)
	pane := strings.Join(paneText(m), "\n")
	for _, want := range []string{GlyphGate + " DECISION · coder", "1/2", "Sample of 60 or all 253?", GlyphPrompt + " 1. Sample of 60", "Recommended", "  2. All 253", GlyphDownArrow + "/Ctrl+R choose", "click answer", "Ctrl+T next", "Esc later"} {
		if !strings.Contains(pane, want) {
			t.Fatalf("the card lacks %q:\n%s", want, pane)
		}
	}
	if panel := pane[strings.Index(pane, "DECISION"):]; strings.Contains(panel, "Ship tonight?") {
		t.Fatalf("the ask's second question is in the panel before the first is answered:\n%s", pane)
	}
	// A question without options is a Question, violet, a free answer (Q2).
	free := chatAsk("a2", "coder", now.Add(-time.Minute), "What should the notes say?")
	free.Questions[0].Options = nil
	m = answerChat(t, &fakeWriter{}, "coder", free)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "? QUESTION · coder") || strings.Contains(pane, "DECISION") {
		t.Fatalf("a question without options is not a Question card:\n%s", pane)
	}
}

// (9, 6) Decision, Down, Enter: the option's label through answerCmd, no
// page pushed, the draft and its cursor unchanged.
func TestChatDecisionAnswersInTheChat(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "my draft")
	cur := m.ui.compose.area.cur
	m = keys(t, m, kCtrlR)
	if c := m.ui.compose; c.focus != chatDecision || chatMode(c) != ModeChatDecision {
		t.Fatalf("Ctrl+R on the question: state %v", c.focus)
	}
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphPrompt+" 1. Sample of 60") {
		t.Fatalf("Decision's selection is not on the recommended option:\n%s", pane)
	}
	m = keys(t, m, kDown)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphPrompt+" 2. All 253") {
		t.Fatalf("Down did not move the selection:\n%s", pane)
	}
	m = decidePress(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("sent %q, want the selected option", got)
	}
	c := m.ui.compose
	if m.rd.open() || c == nil || c.area.value() != "my draft" || c.area.cur != cur {
		t.Fatalf("page %v; the draft %q cursor %d, want %q at %d", m.rd.open(), c.area.value(), c.area.cur, "my draft", cur)
	}
	if c.focus != chatCompose {
		t.Fatalf("after the answer: state %v, want Compose", c.focus)
	}
}

// (10) Esc cancels without sending: no answer, back where it came from,
// the panel hidden, its first selection when asked for again.
func TestChatDecisionEscCancels(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "")
	m = keys(t, m, kCtrlR, kDown, kEsc)
	if len(answersOf(fw)) != 0 || m.ui.compose.focus != chatCompose {
		t.Fatalf("Esc sent %q, state %v", answersOf(fw), m.ui.compose.focus)
	}
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "1. Sample of 60") || !strings.Contains(pane, "Sample of 60 or all 253?") {
		t.Fatalf("Esc: want the panel gone and the question still in the thread:\n%s", pane)
	}
	m = keys(t, m, kCtrlR)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphPrompt+" 1. Sample of 60") {
		t.Fatalf("Decision again does not start on the recommended option:\n%s", pane)
	}
	// From History, Esc goes back to History.
	m = keys(t, m, kEsc)
	m = clickRow(t, m, firstKey(t, m.ui.compose.chat, "q:"), 1)
	m = keys(t, m, kEnter)
	if m.ui.compose.focus != chatDecision {
		t.Fatalf("Enter on the question in History: state %v", m.ui.compose.focus)
	}
	m = keys(t, m, kEsc)
	if m.ui.compose.focus != chatHistory || len(answersOf(fw)) != 0 {
		t.Fatalf("Esc from a Decision opened in History: state %v sent %q", m.ui.compose.focus, answersOf(fw))
	}
}

// A digit selects, never sends; one past the options says so.
func TestChatDecisionDigitSelects(t *testing.T) {
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, ""), kCtrlR, '2')
	if pane := strings.Join(paneText(m), "\n"); len(answersOf(fw)) != 0 || !strings.Contains(pane, GlyphPrompt+" 2. All 253") {
		t.Fatalf("2 sent %q or did not select:\n%s", answersOf(fw), pane)
	}
	m = keys(t, m, '7')
	if !strings.Contains(m.ui.flash, "no option 7") || len(answersOf(fw)) != 0 || m.ui.compose.focus != chatDecision {
		t.Fatalf("7: flash %q sent %q state %v", m.ui.flash, answersOf(fw), m.ui.compose.focus)
	}
	m = decidePress(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("Enter after 2 sent %q", got)
	}
}

// (11) In Compose a text is a message, whatever card is drawn, and Enter on
// an empty input names Ctrl+R; Decision opened and left changes neither.
func TestChatComposeTextIsAMessageBesideADecision(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "")
	m = enter(t, m, "")
	if len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "Ctrl+R") {
		t.Fatalf("Enter on an empty input: sent %q flash %q", sentOf(fw), m.ui.flash)
	}
	m = keys(t, m, kCtrlR, kDown, kEsc)
	m = enter(t, m, "2")
	if got := sentOf(fw); !slices.Equal(got, []string{"cmd coder 2"}) {
		t.Fatalf("sent %q, want the message", got)
	}
}

// o opens the free answer, its per-question draft, the chat suspended: its
// close returns to the same chat.
func TestChatDecisionFreeAnswer(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "kept")
	c := m.ui.compose
	m = keys(t, m, kCtrlR, 'o')
	a := m.ui.compose
	if a == nil || a.kind != composeAnswer || a.askID != "a1" || a.qid != "qa" || m.ui.chatAway == nil {
		t.Fatalf("o: window %+v, chat suspended %v", a, m.ui.chatAway != nil)
	}
	m = typeText(t, m, "neither")
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.area.value() != "kept" {
		t.Fatalf("Esc on the answer window: the same chat %v, draft %q", m.ui.compose == c, c.area.value())
	}
	if d := m.ui.askDrafts["a1|qa"]; d != "neither" {
		t.Fatalf("the free answer's draft: %q", d)
	}
	if len(answersOf(fw)) != 0 {
		t.Fatalf("sent %q", answersOf(fw))
	}
	// A question without options: Enter opens the free answer too.
	free := chatAsk("a2", "coder", time.Now().Add(-time.Minute), "What should the notes say?")
	free.Questions[0].Options = nil
	m = answerChat(t, &fakeWriter{}, "coder", free)
	m = keys(t, m, kCtrlR, kEnter)
	if a := m.ui.compose; a == nil || a.kind != composeAnswer || a.askID != "a2" {
		t.Fatalf("Enter on a Question card: %+v", a)
	}
}

// Every Decision key acts there, does nothing in Compose, and o is typed
// in Compose; a letter Decision does not bind goes back to Compose, typed.
func TestChatDecisionKeysByState(t *testing.T) {
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, ""), 'o', '2')
	if v := m.ui.compose.area.value(); v != "o2" || m.ui.compose.kind != composeMessage || len(answersOf(fw)) != 0 {
		t.Fatalf("o and 2 in Compose: %q, kind %v, sent %q", v, m.ui.compose.kind, answersOf(fw))
	}
	m = keys(t, decisionChat(t, fw, ""), kCtrlR, 'x')
	if c := m.ui.compose; c.focus != chatCompose || c.area.value() != "x" {
		t.Fatalf("x in Decision: state %v text %q", c.focus, c.area.value())
	}
	// Review's and History's tables do not hold Decision's o.
	for _, mode := range []Mode{ModeChatHistory, ModeChatReview, ModeCompose} {
		if act := lookup(mode, PanelAgents, TierWide, Key{Code: keyRune, Rune: 'o'}); act == ActChatOther {
			t.Errorf("o acts in mode %v", mode)
		}
	}
}

// A typed-proof question shows its card with one action: Enter opens its
// ask page (the promotion its dialog), the chat suspended; it is never
// answered from the chat.
func TestChatDecisionTypedProof(t *testing.T) {
	now := time.Now()
	install := chatAsk("ai", "coder", now.Add(-time.Minute), "install code-intel?")
	install.Questions[0].ID = "codeintel-" + strings.Repeat("a", 16)
	for _, c := range []struct {
		name, agent string
		ask         bus.Ask
	}{
		{"drain", bus.UpdaterSender, chatAsk("ad", bus.UpdaterSender, now.Add(-time.Minute), "drain the team?")},
		{"retro", bus.RetroSender, chatAsk("ar", bus.RetroSender, now.Add(-time.Minute), "apply the retro row?")},
		{"install", "coder", install},
	} {
		t.Run(c.name, func(t *testing.T) {
			fw := &fakeWriter{}
			m := answerChat(t, fw, c.agent, c.ask)
			m = keys(t, m, kCtrlR)
			if f := m.ui.compose.focus; f != chatDecision {
				t.Fatalf("Ctrl+R: state %v", f)
			}
			if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "Enter open its ask page") {
				t.Fatalf("the card does not name its one action:\n%s", pane)
			}
			m = keys(t, m, kDown, 'o')
			if len(sentOf(fw)) != 0 || m.ui.compose == nil || m.ui.compose.kind != composeMessage {
				t.Fatalf("Down, o on a typed-proof card: sent %q window %+v", sentOf(fw), m.ui.compose)
			}
			m = keys(t, m, kEnter)
			p := m.rd.top()
			if p == nil || p.kind != ovAsk || p.key != c.ask.ID || m.ui.chatAway == nil {
				t.Fatalf("Enter: page %+v, chat suspended %v", p, m.ui.chatAway != nil)
			}
			if len(sentOf(fw)) != 0 {
				t.Fatalf("sent %q", sentOf(fw))
			}
			// The page answers as today: its digit.
			m, cmd := pressCmd(t, m, '1')
			m = fireAnswer(t, m, []tea.Cmd{cmd})
			if got := sentOf(fw); len(got) != 1 {
				t.Fatalf("the page's digit sent %q", got)
			}
		})
	}
	t.Run("promotion", func(t *testing.T) {
		fw := &fakeWriter{}
		pr := chatAsk("ap", "master", now.Add(-time.Minute), "promote dev?")
		pr.Questions[0].ID = bus.PromoteQID(strings.Repeat("b", 40))
		m := answerChat(t, fw, "master", pr)
		m = inboxFocusOn(t, m, "ask:ap")
		m = keys(t, m, kCtrlR)
		if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "Enter open the promotion's dialog") {
			t.Fatalf("the promotion's card:\n%s", pane)
		}
		m = keys(t, m, kEnter)
		if len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "not master's open promotion") {
			t.Fatalf("sent %q flash %q", sentOf(fw), m.ui.flash)
		}
	})
}

// Master's thread: the focused ask card is the Decision card; Ctrl+R gives
// it the keyboard, Enter answers.
func TestChatDecisionInMastersThread(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	fw := innerWriter(m.cfg.w).(*fakeWriter)
	m.snap.pause = nil
	m = inboxFocusOn(t, m, "ask:1700000000500-0")
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphGate+" DECISION · coder") || !strings.Contains(pane, "Ship it?") {
		t.Fatalf("no Decision card in master's thread:\n%s", pane)
	}
	m = keys(t, m, kCtrlR, kDown)
	m = decidePress(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer 1700000000500-0 q1 no"}) {
		t.Fatalf("sent %q", got)
	}
}

// Answered elsewhere while Decision holds it: back to Compose, and the
// next Enter is a message, never an answer to another question.
func TestChatDecisionAnsweredElsewhere(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, ""), kCtrlR)
	done := chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?")
	done.Questions[0].Answer = &bus.AskAnswer{Choice: "All 253", By: "charlie"}
	m = withAsks(t, m, done, chatAsk("a2", "coder", now.Add(-time.Minute), "another?"))
	m.snap.pause = nil
	if f := m.ui.compose.focus; f != chatCompose {
		t.Fatalf("the question left; state %v", f)
	}
	m = enter(t, m, "1")
	if got := answersOf(fw); len(got) != 0 {
		t.Fatalf("answered %q", got)
	}
}

// A refused answer leaves the draft as it was and says why.
func TestChatDecisionRefusedKeepsTheDraft(t *testing.T) {
	fw := &fakeWriter{fail: errors.New("broker down")}
	m := keys(t, decisionChat(t, fw, "mine"), kCtrlR)
	m = decidePress(t, m, kEnter)
	if !strings.Contains(m.ui.flash, "answer not sent") || m.ui.compose.area.value() != "mine" {
		t.Fatalf("flash %q draft %q", m.ui.flash, m.ui.compose.area.value())
	}
}

// (20) A resize keeps Decision, its question and its selection.
func TestChatDecisionResizeKeepsState(t *testing.T) {
	m := keys(t, decisionChat(t, &fakeWriter{}, ""), kCtrlR, kDown)
	c := m.ui.compose
	q := c.chat.decide
	for _, sz := range [][2]int{{120, 35}, {150, 60}, {130, 45}, {140, 50}} {
		m = step(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.ui.compose != c || c.focus != chatDecision || c.chat.decide != q || c.chat.pick != 1 {
			t.Fatalf("%dx%d: state %v question %q pick %d", sz[0], sz[1], c.focus, c.chat.decide, c.chat.pick)
		}
		if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphPrompt+" 2. All 253") {
			t.Fatalf("%dx%d: the selection is not drawn:\n%s", sz[0], sz[1], pane)
		}
	}
}

// C4's goldens (§8): the card, then under Decision with the second option
// selected over the page, the question's line beside it, at five sizes, in Dark, Light and 16 colours; without
// colour the kind and the selection are still in the glyphs.
func TestChatDecisionGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {150, 45}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
			m = inboxFocusOn(t, m, "ask:1700000000500-0")
			m = step(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, st := range []struct {
				name string
				keys []any
			}{{"card", nil}, {"decision", []any{kCtrlR, kDown}}} {
				if st.name == "decision" && m.chatWide() { // answered in its card's window (TestBesideQuestionIsOneLine)
					continue
				}
				m = keys(t, m, st.keys...)
				for _, p := range []struct {
					name, theme string
					colors      int
				}{{"dark", "dark", 1 << 24}, {"light", "light", 1 << 24}, {"16", "dark", 256}} {
					pt, err := ResolveTheme(p.theme, "", "", false, p.colors)
					if err != nil {
						t.Fatal(err)
					}
					m.paint = newPainter(pt)
					base := fmt.Sprintf("chat-decision-%s-%dx%d-%s", st.name, size[0], size[1], p.name)
					if p.name == "dark" {
						checkGolden(t, base+".txt", m.grid().plain()+"\n")
					}
					checkGolden(t, base+".ansi", m.View().Content+"\n")
				}
				none, _ := ResolveTheme("dark", "", "", true, 1<<24)
				m.paint = newPainter(none)
				v := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, "")
				want := GlyphGate + " DECISION · coder"
				if m.chatWide() {
					want = GlyphArrowL + " open"
				}
				if st.name == "decision" {
					want = GlyphPrompt + " 2. no"
				}
				if !strings.Contains(v, want) {
					t.Errorf("%s, no colour: %q is gone:\n%s", st.name, want, v)
				}
			}
		})
	}
}

// While the project is paused, Enter on a Decision asks first (the pause
// popup): Cancel sends nothing and keeps the card; Send anyway and Resume
// now replay the answer through Decision (retryDecision), the card's own
// pick, never the composer's draft.
func TestChatDecisionPausedAnswer(t *testing.T) {
	for _, c := range []struct {
		name   string
		key    any
		answer []string
	}{
		{"esc", kEsc, nil},
		{"c", 'c', nil},
		{"s", 's', []string{"answer a1 qa All 253"}},
		{"r", 'r', []string{"answer a1 qa All 253"}},
	} {
		fw := &fakeWriter{}
		m := decisionChat(t, fw, "my draft")
		m.snap.pause = shellFixture(m.now).pause
		m = keys(t, m, kCtrlR, kDown)
		m, cmd := pressCmd(t, m, kEnter)
		if cmd != nil || m.ui.pausePopup == nil {
			t.Fatalf("%s: no pause popup before the answer", c.name)
		}
		m, cmd = pressCmd(t, m, c.key)
		for cmd != nil { // resume, then the answer it replays
			next, more := m.Update(cmd())
			m, cmd = next.(Model), more
		}
		if got := answersOf(fw); !slices.Equal(got, c.answer) || m.ui.pausePopup != nil {
			t.Errorf("%s: sent %q, want %q (popup open %v)", c.name, got, c.answer, m.ui.pausePopup != nil)
		}
		comp := m.ui.compose
		if comp == nil || comp.area.value() != "my draft" {
			t.Fatalf("%s: the draft is not kept", c.name)
		}
		want := chatCompose
		if c.answer == nil {
			want = chatDecision
		}
		if comp.focus != want {
			t.Errorf("%s: state %v, want %v", c.name, comp.focus, want)
		}
	}
}

// A digit on a question without options says so; it never names a range.
func TestChatDecisionDigitWithoutOptions(t *testing.T) {
	fw := &fakeWriter{}
	q := chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Anything to add?")
	q.Questions[0].Options = nil
	m := answerChat(t, fw, "coder", q)
	m = keys(t, m, kCtrlR, '1')
	if m.ui.flash != "no options: Enter or o for your own words" {
		t.Fatalf("flash %q", m.ui.flash)
	}
	if len(answersOf(fw)) != 0 {
		t.Fatalf("sent %q", answersOf(fw))
	}
}
