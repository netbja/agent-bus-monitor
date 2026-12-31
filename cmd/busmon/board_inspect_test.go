package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// board-plan-chat-r3 §1.1 "Stale", §1.2 (the inspector's What blocks and
// What to do), §3 C11 and C12 (y/n/x on a retro card, §6 Q4 A).

// selectSubject selects the card whose subject holds name; its key.
func selectSubject(t *testing.T, m *Model, name string) string {
	t.Helper()
	for _, col := range m.board.Cols {
		for _, it := range col {
			for _, c := range it.Cards {
				if strings.Contains(c.Row.Subject, name) && m.selectCardKey(c.Row.Key) {
					return c.Row.Key
				}
			}
		}
	}
	t.Fatalf("no card %s:\n%s", name, m.grid().plain())
	return ""
}

// selKeyShellW is selKeyShell writing to w.
func selKeyShellW(t *testing.T, w *fakeWriter, edit func(*snapshot)) (Model, func(Model, func(*snapshot)) Model) {
	t.Helper()
	pinLocal(t)
	snap := nowSnap(shellNow)
	snap.pause = nil
	edit(&snap)
	snap.requests = boardRequests(snap.board)
	m := keys(t, step(t, shellWith(t, 236, 60, shellConfig{w: w}, false), pollMsg{snap: snap, at: shellNow}), '1')
	return m, nil
}

// blockedCard is an untracked board entry of owner in state, updated ago.
func blockedCard(s *snapshot, task, owner, state string, ago time.Duration) {
	s.board[task] = bus.BoardEntry{Owner: owner, State: state, Updated: shellNow.Add(-ago).Unix()}
}

// staleCardLines are name's card's two lines as drawn: the cells from its
// bar to the next card's.
func staleCardLines(t *testing.T, m Model, name string) string {
	t.Helper()
	ls := strings.Split(m.grid().plain(), "\n")
	cut := func(l []rune, x int) string {
		end := len(l)
		for i := x + 1; i < len(l); i++ {
			if string(l[i]) == GlyphCardBar {
				end = i
				break
			}
		}
		return string(l[x:end])
	}
	for i, l := range ls {
		r := []rune(l)
		if x := strings.Index(l, GlyphCardBar+" "+name); x >= 0 && i+1 < len(ls) {
			x = len([]rune(l[:x]))
			return cut(r, x) + "\n" + cut([]rune(ls[i+1]), x)
		}
	}
	t.Fatalf("no card %s:\n%s", name, m.grid().plain())
	return ""
}

// A card blocked more than 48 h shows ⧗ by its age, in the error role; one
// blocked 47 h does not; a working card that old does not either.
func TestBoardStaleMarkAt48Hours(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		delete(s.board, "quota-fix") // three blocked cards would fold into a group
		blockedCard(s, "old-block", "coder", "blocked", 49*time.Hour)
		blockedCard(s, "new-block", "coder2", "blocked", 47*time.Hour)
		blockedCard(s, "old-work", "coder", "working", 60*time.Hour)
	})
	if l := staleCardLines(t, m, "old-block"); !strings.Contains(l, GlyphStale) {
		t.Errorf("a card blocked 49 h has no %s: %q", GlyphStale, l)
	}
	if l := staleCardLines(t, m, "new-block"); strings.Contains(l, GlyphStale) {
		t.Errorf("a card blocked 47 h shows %s: %q", GlyphStale, l)
	}
	if l := staleCardLines(t, m, "old-work"); strings.Contains(l, GlyphStale) {
		t.Errorf("a working card shows %s: %q", GlyphStale, l)
	}
	c, ok := m.boardCardOf(selectSubject(t, &m, "old-block"))
	if !ok {
		t.Fatal("no card task:old-block")
	}
	head := m.cardOf(c, 60)[0].line
	var mark *Seg
	for i := range head {
		if strings.Contains(head[i].Text, GlyphStale) {
			mark = &head[i]
		}
	}
	if mark == nil || mark.Role != RoleError || !strings.Contains(mark.Text, "2d") {
		t.Errorf("the stale age is not ⧗ and the age in the error role: %+v", head)
	}
}

// Without UTF-8 the stale mark is ASCII, in the same place.
func TestBoardStaleMarkASCII(t *testing.T) {
	withRendering(t, finedraw.ModeASCII)
	m, _ := selKeyShell(t, func(s *snapshot) { blockedCard(s, "old-block", "coder", "blocked", 49*time.Hour) })
	l := staleCardLines(t, m, "old-block")
	if strings.Contains(l, GlyphStale) || !strings.Contains(l, staleASCII+" 2d") {
		t.Errorf("ASCII: want %q before the age, no %s: %q", staleASCII, GlyphStale, l)
	}
}

// inspectBlock is the inspector's lines under heading, up to a blank line.
func inspectBlock(t *testing.T, m Model, heading string) []string {
	t.Helper()
	var out []string
	in := false
	for _, l := range m.boardPane(60, 40) {
		s := strings.TrimSpace(strings.Trim(strings.TrimSpace(lineText(l)), "│"))
		switch {
		case s == heading:
			in = true
		case in && s == "":
			return out
		case in:
			out = append(out, s)
		}
	}
	if !in {
		t.Fatalf("no %q in the inspector:\n%s", heading, strings.Join(lineTexts(m.boardPane(60, 40)), "\n"))
	}
	return out
}

// footerKeys are the keys of the footer's pairs, as drawn.
func footerKeys(m Model) string {
	return " " + lineText(footerHintsOn(m.mode(), m.ui.focus, m.layout.Tier, m.width, m.pageOffers, m.pageHint)) + " "
}

// todoKeys are the keys of What to do's "k word · k word" items.
func todoKeys(lines []string) []string {
	var out []string
	for _, l := range lines {
		for _, item := range strings.Split(l, GlyphNone) {
			if f := strings.Fields(item); len(f) > 0 {
				out = append(out, f[0])
			}
		}
	}
	return out
}

// What blocks names the state and the reason of a blocked request.
func TestBoardInspectorWhatBlocks(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.board["explain-me"] = bus.BoardEntry{Owner: "coder", State: "blocked", Updated: shellNow.Add(-time.Hour).Unix(),
			Request: &bus.RequestInfo{ID: msID(shellNow.Add(-2 * time.Hour)), From: "master", Target: "coder", CreatedAt: shellNow.Add(-2 * time.Hour).UnixMilli(), BlockedReason: "waits on the base"}}
	})
	if !m.selectCardKey("task:explain-me") {
		t.Fatal("task:explain-me not on the Board")
	}
	b := strings.Join(inspectBlock(t, m, "What blocks"), "\n")
	if !strings.Contains(b, "blocked") || !strings.Contains(b, "waits on the base") {
		t.Errorf("What blocks lacks the state or the reason: %q", b)
	}
}

// Only a blocked card has What blocks (dev-review §A.1 rule 4): a For you
// card starts with What to do, its stage and item in the words under its fields.
func TestBoardInspectorForYouHasNoWhatBlocks(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	})
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("task:spec-review not on the Board")
	}
	all := strings.Join(lineTexts(m.boardPane(60, 40)), "\n")
	if strings.Contains(all, "What blocks") || !strings.Contains(all, "review "+GlyphNone+" foureyes") {
		t.Errorf("want no What blocks, and its stage:\n%s", all)
	}
	if todo := strings.Join(inspectBlock(t, m, "What to do"), "\n"); !strings.Contains(todo, "! answer") {
		t.Errorf("What to do lacks the answer: %q", todo)
	}
}

// What to do lists only keys the footer offers for the same card, on every
// kind of card, and offers the card's own keys.
func TestBoardWhatToDoIsTheFootersOffers(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.board["explain-me"] = bus.BoardEntry{Owner: "coder", State: "blocked", Updated: shellNow.Add(-time.Hour).Unix(),
			Request: &bus.RequestInfo{ID: msID(shellNow.Add(-2 * time.Hour)), From: "master", Target: "coder", CreatedAt: shellNow.Add(-2 * time.Hour).UnixMilli(), BlockedReason: "waits on the base"}}
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
		retroCard(s)
		blockedCard(s, "plain-card", "coder2", "working", time.Hour)
	})
	for key, want := range map[string]string{
		"task:explain-me":  "w",
		"task:spec-review": "!",
		"task:retro-demo":  "y/n/x",
		"task:plain-card":  "",
	} {
		selectSubject(t, &m, strings.TrimPrefix(key, "task:"))
		todo := todoKeys(inspectBlock(t, m, "What to do"))
		foot := footerKeys(m)
		for _, k := range todo {
			if !strings.Contains(foot, " "+k+" ") {
				t.Errorf("%s: What to do offers %q, the footer does not: %q", key, k, foot)
			}
		}
		if want != "" && !slices.Contains(todo, want) {
			t.Errorf("%s: What to do lacks %q: %q", key, want, todo)
		}
	}
}

// retroFixture is an open retro ask on task retro-demo: yes, no, later.
func retroFixture(s *snapshot) string {
	id := msID(shellNow.Add(-2 * time.Minute))
	s.asks = append(s.asks, bus.Ask{ID: id, From: bus.RetroSender, Title: "retro 1 of 1: retro-demo", Task: "retro-demo", State: "open",
		Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "p1", Header: "Retro #1", Question: "Add this rule?",
			Options: []bus.AskOption{{Label: "yes", Description: "apply it"}, {Label: "no", Description: "reject it"}, {Label: "later", Description: "not now"}}}}}})
	return id
}

// retroCard is retroFixture's ask on a card: its task is on the Board.
func retroCard(s *snapshot) {
	retroFixture(s)
	reviewCard(s, "retro-demo", time.Hour)
}

// On a retro card y, n and x open its answer page with yes, no and later
// selected; nothing is sent until the person answers there.
func TestBoardRetroCardYNX(t *testing.T) {
	for k, want := range map[rune]int{'y': 0, 'n': 1, 'x': 2} {
		w := &fakeWriter{}
		m, _ := selKeyShellW(t, w, func(s *snapshot) { retroCard(s) })
		selectSubject(t, &m, "retro-demo")
		m = keys(t, m, k)
		p := m.rd.top()
		if p == nil || p.kind != ovAsk || p.ask.opt != want {
			t.Errorf("%c: page %+v, want the ask with option %d selected", k, p, want)
		}
		if len(w.sent) != 0 {
			t.Errorf("%c sent before anything was typed: %v", k, w.sent)
		}
	}
}

// A retro prompt in a terminal: What to do reads "y/n/x in the terminal · t
// go there", and y sends nothing, copies nothing.
func TestBoardTerminalRetroPrompt(t *testing.T) {
	w := &fakeWriter{}
	m, _ := selKeyShellW(t, w, func(s *snapshot) {
		reviewCard(s, "retro-term", time.Hour) // held by coder3 alone: the wait item joins it
		e := s.board["retro-term"]
		e.Owner, e.State, e.Request.Target = "coder3", "accepted", "coder3"
		s.board["retro-term"] = e
		s.agents["coder3"] = atPrompt(&agentState{state: "waiting", message: "retro prompt: y/n/x", stateAt: shellNow.Add(-time.Minute)}, shellNow.Add(-time.Minute), shellNow)
	})
	selectSubject(t, &m, "retro-term")
	todo := strings.Join(inspectBlock(t, m, "What to do"), "\n")
	if !strings.Contains(todo, "y/n/x in the terminal "+GlyphNone+" t go there") {
		t.Errorf("What to do: %q", todo)
	}
	m = keys(t, m, 'y')
	if len(w.sent) != 0 || strings.Contains(m.ui.flash, "copied") {
		t.Errorf("y on a terminal retro prompt sent %v or copied (%q)", w.sent, m.ui.flash)
	}
}

// Every other card keeps y copy and n does nothing there.
func TestBoardYStillCopiesElsewhere(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) { blockedCard(s, "plain-card", "coder2", "working", time.Hour) })
	if !m.selectCardKey("task:plain-card") {
		t.Fatal("task:plain-card not on the Board")
	}
	if m = keys(t, m, 'y'); !strings.Contains(m.ui.flash, "copied") {
		t.Errorf("y on a plain card: %q, want it copied", m.ui.flash)
	}
	if m = keys(t, m, 'n'); m.rd.top() != nil {
		t.Errorf("n on a plain card opened a page")
	}
}
