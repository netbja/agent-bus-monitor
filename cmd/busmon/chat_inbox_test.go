package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// board-redesign §4.1, §5, §8 step 3: the chat as the inbox. Every item a
// Board card asks of the person is a card in master's thread; the send key
// on an empty input runs the card's action, the page Now's v opens on the
// row the record came from.

// inboxCase is one row of §4.1's table: a snapshot holding the record, and
// the kind its card is keyed by (attnItem.Kind).
type inboxCase struct {
	name, kind string
	build      func(t *testing.T, s *snapshot, m *Model)
	evs        []bus.Event // tailed before the poll: a report
}

func inboxCases() []inboxCase {
	ago := func(d time.Duration) time.Time { return shellNow.Add(-d) }
	head := func(c string) string { return c + strings.Repeat("0", 39) }
	return []inboxCase{
		{"an open ask", "ask", func(t *testing.T, s *snapshot, m *Model) {
			s.asks = append(s.asks, bus.Ask{ID: "1700000000500-0", From: "coder", Title: "go?", State: "open", CreatedAt: ago(time.Minute).UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Ship it?", Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}})
		}, nil},
		{"a request to the person still requested", "request", func(t *testing.T, s *snapshot, m *Model) {
			at := ago(time.Hour)
			s.board["tp"] = bus.BoardEntry{Owner: "charlie", State: "requested", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "charlie", CreatedAt: at.UnixMilli()}}
			s.requests = boardRequests(s.board)
		}, nil},
		{"the plan draft", "draft", func(t *testing.T, s *snapshot, m *Model) {
			a := bus.Ask{ID: "1700000000600-0", From: "architect", Title: "plan v9", State: "open", CreatedAt: ago(time.Minute).UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "plan-draft", Question: "Load plan v9?"}}}}
			s.asks = append(s.asks, a)
			s.planState.loaded = true
			s.planState.draft = draftView{has: true, rec: bus.PlanDraft{Plan: "v9", Ask: a.ID, QID: "plan-draft"}, ask: &a}
		}, nil},
		{"the promotion", "promote", func(t *testing.T, s *snapshot, m *Model) {
			s.asks = append(s.asks, pkAskOf(pkAsk, "master", bus.PromoteQID(pkSha), "Promote dev 4aa07cdd to main ?", shellNow))
			s.promote = pkRecord()
		}, nil},
		{"the delivery base offer", "base", func(t *testing.T, s *snapshot, m *Model) {
			s.baseOffer = &baseoffer.Offer{Project: "agent-bus-monitor", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 3}}}
		}, nil},
		{"a merge the person's m may do", "merge", func(t *testing.T, s *snapshot, m *Model) {
			s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 1190, Head: head("e"), Branch: "coder/x", Title: "x change", Subjects: []string{"nowhere"},
				Mergeable: true, Approvers: []string{"foureyes", "reviewer-codex"}, ApprovedAt: ago(time.Minute).UnixMilli()}}}
			s.mergeQ.ItemsAt = shellNow.UnixMilli()
			s.mergeQRead = true
		}, nil},
		{"a gate holding the person", "foryou", func(t *testing.T, s *snapshot, m *Model) {
			s.personGates = map[string]string{msID(ago(10 * time.Minute)): bus.FormatGateMeta("coder", "", "look at this")}
		}, nil},
		{"a thread the person owes", "thread", func(t *testing.T, s *snapshot, m *Model) {
			s.cmdHistory = append(s.cmdHistory, cmdAt(msID(ago(time.Hour)), bus.CmdDirective, "master", "charlie", "", "please sign the release"))
		}, nil},
		{"a report --needs", "report", nil, []bus.Event{{Kind: "report", ID: msID(ago(40 * time.Second)), Agent: "docs", RKind: "note",
			Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}},
		{"a wait on the person", "foryou", func(t *testing.T, s *snapshot, m *Model) {
			s.agents["coder"] = &agentState{state: "waiting", message: "which base?", stateAt: ago(time.Minute), lastSeen: ago(time.Minute), registered: true}
		}, nil},
		{"a plan decision (the person's task waiting, no ask)", "plan", func(t *testing.T, s *snapshot, m *Model) {
			s.planState = planState{loaded: true, rows: []plan.Row{planRow("t1", plan.Person, plan.Waiting)}}
		}, nil},
		{"the ACL lines to confirm", "acl", func(t *testing.T, s *snapshot, m *Model) {
			s.acl = aclViewOf(t, aclJSONDrift)
			m.cfg.acl = aclWatchOf(&aclFake{}, "")
		}, nil},
	}
}

// inboxShell is master's chat open over a clean snapshot c builds on.
func inboxShell(t *testing.T, c inboxCase) Model {
	t.Helper()
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	m.cfg.getenv = func(string) string { return "" } // the person's shell, not an agent's: the dialogs open
	m.cfg.ancestor = func(context.Context) (string, error) { return "", nil }
	if len(c.evs) > 0 {
		m = step(t, m, tailMsg{events: c.evs})
	}
	s := takeSnapshot(bnShared(t), shellNow)
	if c.build != nil {
		c.build(t, &s, &m)
	}
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	return openChat(t, m, "master")
}

// inboxCardOf is the open card of kind, word the one its record gives (""
// any), and whether there is exactly one.
func inboxCardOf(m *Model, kind, label string) (inboxCard, bool) {
	var got []inboxCard
	for _, c := range m.inboxOpen() {
		if strings.HasPrefix(c.key, kind+":") && (label == "" || c.kind == label) {
			got = append(got, c)
		}
	}
	if len(got) != 1 {
		return inboxCard{}, false
	}
	return got[0], true
}

// inboxFocusOn presses Ctrl+T until key is the focused card.
func inboxFocusOn(t *testing.T, m Model, key string) Model {
	t.Helper()
	for range 20 {
		if inboxFocus(m.ui.compose.chat, m.inboxOpen()) == key {
			return m
		}
		m = keys(t, m, kCtrlT)
	}
	t.Fatalf("Ctrl+T never focused %s: %+v", key, m.inboxOpen())
	return m
}

// pageSig is what a page or a dialog opened leaves: the page on top, the
// dialogs, the tab, the Plan's draft, the flash.
func pageSig(m Model) string {
	var b strings.Builder
	if p := m.rd.top(); p != nil {
		b.WriteString("page " + strconv.Itoa(int(p.kind)) + " " + p.key + " " + p.ev.ID + ";")
	}
	if m.ui.promote != nil {
		b.WriteString("promote;")
	}
	if m.ui.base != nil {
		b.WriteString("base;")
	}
	if m.ui.acl != nil {
		b.WriteString("acl;")
	}
	if m.ui.planDraft {
		b.WriteString("plan draft;")
	}
	b.WriteString("focus " + strconv.Itoa(int(m.ui.focus)) + ";flash " + m.ui.flash)
	return b.String()
}

// §4.1's test: for every kind of the table, the send key on an empty input
// on the focused card runs the page nowPage opens on its row (an ask's
// options unfold in the chat); a kind recordPlace places For you that the
// table lacks fails it.
func TestChatInboxEveryKindRunsItsPage(t *testing.T) {
	covered := map[string]bool{"chat": true} // master's reply on an exchange: a message of the thread already, no card
	for _, c := range inboxCases() {
		covered[c.kind] = true
		t.Run(c.name, func(t *testing.T) {
			label := ""
			switch c.name {
			case "a gate holding the person":
				label = "gate"
			case "a wait on the person":
				label = "wait"
			}
			m := inboxShell(t, c)
			card, ok := inboxCardOf(&m, c.kind, label)
			if !ok {
				t.Fatalf("not one open %s card: %+v", c.kind, m.inboxOpen())
			}
			if !strings.Contains(strings.Join(paneText(m), "\n"), GlyphGate+" "+card.kind) {
				t.Fatalf("the %s card is not drawn in master's thread:\n%s", card.kind, strings.Join(paneText(m), "\n"))
			}
			m = inboxFocusOn(t, m, card.key)
			if card.askID != "" { // its options unfold in the chat, as chatAnswer unfolds a question
				m = keys(t, m, kCtrlS)
				q, _ := m.askQuestion(card.askID)
				if m.ui.compose == nil || m.ui.compose.chat.unfold != q.key() {
					t.Fatalf("the ask's options did not unfold: %+v", m.ui.compose)
				}
				if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "1. yes") || !strings.Contains(pane, "2. no") {
					t.Fatalf("the options are not drawn under the card:\n%s", pane)
				}
				m = keys(t, m, '2', kCtrlS) // a digit answers, as the ask panel's
				if got := m.ui.chatAnswers[card.askID+"|q1"].body; got != "2" {
					t.Fatalf("the digit did not answer: %+v", m.ui.chatAnswers)
				}
				return
			}
			want := inboxShell(t, c)
			wcard, _ := inboxCardOf(&want, c.kind, label)
			want.saveMessageCompose()
			want.ui.compose = nil
			if cmd := want.nowPage(wcard.row); cmd != nil {
				want = step(t, want, cmd())
			}
			m = keys(t, m, kCtrlS)
			if m.ui.compose != nil {
				t.Fatalf("the chat is still open over the page")
			}
			if got, w := pageSig(m), pageSig(want); got != w {
				t.Fatalf("the card ran %q, nowPage on its row %q", got, w)
			}
			if strings.HasPrefix(pageSig(m), "focus") && m.ui.planDraft == false && m.ui.flash != "" {
				t.Fatalf("nothing opened, only a flash: %q", m.ui.flash)
			}
		})
	}
	for _, k := range inboxForYouKinds(t) {
		if !covered[k] {
			t.Errorf("recordPlace places kind %q For you: §4.1's table (inboxCases) has no row for it", k)
		}
	}
}

// inboxForYouKinds are the record kinds recordPlace places For you, found by
// running it over every string its source and planPlace's name, in both
// sections, mergeable or not, at every plan state.
func inboxForYouKinds(t *testing.T) []string {
	t.Helper()
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "board_model.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	words := map[string]bool{"": true}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && (fn.Name.Name == "recordPlace" || fn.Name.Name == "planPlace") {
			ast.Inspect(fn, func(n ast.Node) bool {
				if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
					s, _ := strconv.Unquote(l.Value)
					words[s] = true
				}
				return true
			})
		}
	}
	words[nowUnclosed] = true
	states := []plan.State{plan.Done, plan.Waiting, plan.Blocked, plan.Answered, plan.InProgress, plan.InReview, plan.Upcoming, plan.Unknown}
	var out []string
	for kind := range words {
		hit := false
		for word := range words {
			for _, sec := range []nowSection{nowNeedsYou, nowOther} {
				for _, mergeable := range []bool{false, true} {
					for _, st := range states {
						for _, ask := range []bool{false, true} {
							if p, _, _ := recordPlace(nowRecord{Kind: kind, Word: word, Section: sec, mergeable: mergeable, plan: st}, ask); p == placeForYou {
								hit = true
							}
						}
					}
				}
			}
		}
		if hit {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	if len(out) < 10 {
		t.Fatalf("the search found %d kinds placed For you: %q", len(out), out)
	}
	return out
}

// The pending band lists the open cards above the input, oldest first; Ctrl+T
// focuses the next one, ▸ on it, wrapping (§4.1, Q4).
func TestChatInboxBandAndCtrlT(t *testing.T) {
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		cs[0].build(t, s, m) // coder's ask, a minute ago
		cs[5].build(t, s, m) // the merge, a minute ago too
		s.asks[len(s.asks)-1].CreatedAt = shellNow.Add(-2 * time.Minute).UnixMilli()
	}})
	pane := paneText(m)
	band := paneRow(pane, "2 waiting: ")
	if band < 0 || !strings.Contains(pane[band], "2 waiting: ask coder · merge x change") {
		t.Fatalf("the band, want the ask then the merge:\n%s", strings.Join(pane, "\n"))
	}
	_, _, ruleY, in := m.chatZones(m.ui.compose)
	f, _ := m.composeRects()
	if y := f.Y + band; y >= in.Y || y > ruleY+1 && y < in.Y-1 {
		t.Fatalf("the band at row %d, the input at %d, the rule at %d", y, in.Y, ruleY)
	}
	focused := func(m Model) string {
		for _, l := range paneText(m) {
			if strings.Contains(l, "▸ "+GlyphGate) {
				return l
			}
		}
		return ""
	}
	if l := focused(m); !strings.Contains(l, "ask · coder · go?") {
		t.Fatalf("the oldest card is not the focused one: %q", l)
	}
	if m = keys(t, m, kCtrlT); !strings.Contains(focused(m), "merge") {
		t.Fatalf("Ctrl+T: %q, want the merge's card", focused(m))
	}
	if m = keys(t, m, kCtrlT); !strings.Contains(focused(m), "ask · coder") {
		t.Fatalf("Ctrl+T again: %q, want back to the ask's", focused(m))
	}
}

// A card scrolled out of view is reached by Ctrl+T: the thread scrolls to it.
func TestChatInboxCtrlTScrollsToTheCard(t *testing.T) {
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		cs[5].build(t, s, m) // the merge, a minute ago
		cs[0].build(t, s, m) // coder's ask, a minute ago too
	}})
	var evs []bus.Event
	for i := range 40 { // master's messages after the cards: they are far above the bottom
		evs = append(evs, bus.Event{Kind: "cmd", ID: msID(shellNow.Add(time.Duration(i-50) * time.Second)), Type: bus.CmdReply,
			From: "master", Target: "charlie", Message: "line " + strconv.Itoa(i)})
	}
	m = step(t, m, tailMsg{events: evs})
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "▸ "+GlyphGate) || !strings.Contains(pane, "line 39") {
		t.Fatalf("the fixture's card is in view, or the messages are not:\n%s", pane)
	}
	m = keys(t, m, kCtrlT)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "▸ "+GlyphGate+" merge") {
		t.Fatalf("Ctrl+T did not scroll to the focused card:\n%s", pane)
	}
}

// A cleared card stays in the thread, one line with its outcome, per source
// of §5: the ask's from the hash, the merge, the wait and a dialog from
// when busmon saw them go.
func TestChatInboxClearedLines(t *testing.T) {
	cs := inboxCases()
	byName := func(n string) inboxCase {
		for _, c := range cs {
			if c.name == n {
				return c
			}
		}
		t.Fatalf("no case %q", n)
		return inboxCase{}
	}
	open := inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		for _, n := range []string{"an open ask", "a merge the person's m may do", "a wait on the person", "the delivery base offer"} {
			byName(n).build(t, s, m)
		}
	}}
	m := inboxShell(t, open)
	if n := len(m.inboxOpen()); n != 4 {
		t.Fatalf("%d open cards, want 4: %+v", n, m.inboxOpen())
	}
	later := shellNow.Add(3 * time.Minute)
	s := takeSnapshot(bnShared(t), later)
	byName("an open ask").build(t, &s, &m)
	s.asks[len(s.asks)-1].State = "answered"
	s.asks[len(s.asks)-1].Questions[0].Answer = &bus.AskAnswer{Choice: "no", By: "charlie", At: shellNow.Add(2 * time.Minute).UnixMilli()}
	m = step(t, m, pollMsg{snap: s, at: later})
	pane := strings.Join(paneText(m), "\n")
	at := func(t time.Time) string { return t.In(time.Local).Format("15:04") }
	for _, want := range []string{
		GlyphDone + ` ask · coder · go? · answered "no" by you ` + at(shellNow.Add(2*time.Minute)),
		GlyphDone + " merge · coder · x change · left the queue " + at(later),
		GlyphDone + " wait · coder · resumed " + at(later),
		GlyphDone + " base · delivery base · resolved " + at(later),
	} {
		if !strings.Contains(pane, want) {
			t.Errorf("no cleared line %q:\n%s", want, pane)
		}
	}
	if strings.Contains(pane, "waiting: ") {
		t.Errorf("the band is drawn with no open card:\n%s", pane)
	}
}

// An answered ask whose cmd entry the stream trimmed (none in the thread's
// archive either) is drawn whole from the hash: its title, its agent, the
// answer (§5).
func TestChatInboxTrimmedAskFromTheHash(t *testing.T) {
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	s := takeSnapshot(bnShared(t), shellNow)
	s.asks = []bus.Ask{{ID: "1700000000700-0", From: "architect", Title: "Columns for the Board", State: "answered", CreatedAt: shellNow.Add(-5 * time.Hour).UnixMilli(),
		Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Three or four?"}, Answer: &bus.AskAnswer{Choice: "Three", By: "charlie", At: shellNow.Add(-4 * time.Hour).UnixMilli()}}}}}
	m = openChat(t, step(t, m, pollMsg{snap: s, at: shellNow}), "master")
	want := GlyphDone + ` ask · architect · Columns for the Board · answered "Three" by you ` + shellNow.Add(-4*time.Hour).In(time.Local).Format("15:04")
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, want) {
		t.Fatalf("want %q:\n%s", want, pane)
	}
}

// A6 of refinements §3.3, on the chat: a prompt's card holds no screen text,
// the agent and its time only; the hostile excerpt For you drew is nowhere
// in master's thread.
func TestChatInboxPromptCardHoldsNoScreenText(t *testing.T) {
	pinLocal(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	token := "ghp_" + strings.Repeat("A1b2", 9)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "older output", "\x1b[2J\x1b]52;c;c2VjcmV0\x07copied", "left\u202eright", "GH_TOKEN="+token)
	st := waitShared()
	st.requests = nil // no task: the prompt is an unlinked item, in the chat only (§3.1)
	m, _ := waitCard(t, st, h)
	if _, ok := inboxCardOf(&m, "foryou", "wait"); !ok {
		t.Fatalf("no prompt card: %+v", m.inboxOpen())
	}
	m = openChat(t, m, "master")
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "wait · coder") || !strings.Contains(pane, "coder waits on its terminal") {
		t.Fatalf("the prompt's card is not drawn:\n%s", pane)
	}
	for _, bad := range []string{"older output", "copied", "right", "[redacted]", "ghp_", "\x1b", "\u202e"} {
		if strings.Contains(pane, bad) {
			t.Errorf("master's thread holds %q:\n%s", bad, pane)
		}
	}
}

// Now's v on a merge card with no task opens the merge's page: the queue keys
// its item by the PR (attention.MergeKey), the row by the head; nowPage
// joined them by key only and said "no page for this row" (§4.1's merge row).
func TestBoardMergeCardPageByItsHead(t *testing.T) {
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	s := takeSnapshot(bnShared(t), shellNow)
	inboxCases()[5].build(t, &s, &m)
	m = keys(t, step(t, m, pollMsg{snap: s, at: shellNow}), '1')
	key := "merge:" + s.mergeQ.Items[0].Head
	m.selectCardKey(key)
	if m.lists.now.Selected() != key {
		t.Fatalf("no merge card on the Board: %q", m.lists.now.Selected())
	}
	m = keys(t, m, 'v')
	if top := m.rd.top(); top == nil || top.kind != ovMerge || top.key != s.mergeQ.Items[0].Head {
		t.Fatalf("v opened %+v, flash %q; want the merge's page", top, m.ui.flash)
	}
}

// Master's own ask, answered in its thread, is drawn once: the person's
// answers' block (chat-ui-v2-plan §4), no cleared card line beside it.
func TestChatInboxAnsweredAskOfTheThreadOnce(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	a := formAsk("a1", now.Add(-time.Minute), 2, "Columns", "Asks")
	a.From = "master"
	dir := t.TempDir()
	es := fiveAnswers(now, "a1", 2)
	for i := range es {
		es[i].F["target"] = "master"
	}
	writeArchive(t, dir, es...)
	m := withAsks(t, openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir), "master"), a)
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, "Chat configuration · 2/2 answered") {
		t.Fatalf("no answers' block:\n%s", pane)
	}
	for _, l := range strings.Split(pane, "\n") { // a1's own card; the fixture's other ask, gone from the hash, clears beside it
		if strings.Contains(l, GlyphDone+" ask") && strings.Contains(l, "Chat configuration") {
			t.Fatalf("the ask drawn twice, a cleared card beside its block:\n%s", pane)
		}
	}
}

// A closed ask drawn from the hash says what became of it: one answer
// quoted, several counted, none "closed" (§5).
func TestChatInboxHashOutcomes(t *testing.T) {
	q := func(id string, ans *bus.AskAnswer) bus.AskQuestionState {
		return bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: id, Question: id + "?"}, Answer: ans}
	}
	answered := shellNow.Add(-4 * time.Hour)
	const at = "\x00at" // the answer's time, read once chatShell pinned the zone
	for _, c := range []struct {
		name  string
		state string
		qs    []bus.AskQuestionState
		want  string
	}{
		{"one of two answered", "expired", []bus.AskQuestionState{q("q1", &bus.AskAnswer{Choice: "Three", By: "charlie", At: answered.UnixMilli()}), q("q2", nil)},
			"Columns for the Board · answered 1/2 by you " + at},
		{"none answered", "closed", []bus.AskQuestionState{q("q1", nil)}, "Columns for the Board · closed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
			s := takeSnapshot(bnShared(t), shellNow)
			s.asks = []bus.Ask{{ID: "1700000000700-0", From: "architect", Title: "Columns for the Board", State: c.state, CreatedAt: shellNow.Add(-5 * time.Hour).UnixMilli(), Questions: c.qs}}
			m = openChat(t, step(t, m, pollMsg{snap: s, at: shellNow}), "master")
			want := GlyphDone + " ask · architect · " + strings.ReplaceAll(c.want, at, answered.In(time.Local).Format("15:04"))
			for _, l := range paneText(m) {
				if strings.Contains(l, want) {
					if rest := strings.TrimSpace(strings.Trim(l[strings.Index(l, want)+len(want):], "│ ")); rest != "" {
						t.Fatalf("line %q goes on after %q", l, want)
					}
					return
				}
			}
			t.Fatalf("want %q:\n%s", want, strings.Join(paneText(m), "\n"))
		})
	}
}

// doneLines are the pane's cleared lines.
func doneLines(m Model) []string {
	var out []string
	for _, l := range paneText(m) {
		if strings.Contains(l, GlyphDone+" ") {
			out = append(out, l)
		}
	}
	return out
}

// The plan draft's card, seen open, then its ask answered: one cleared line,
// the hash's, not the seen card's beside it.
func TestChatInboxDraftClearedOnce(t *testing.T) {
	var draft inboxCase
	for _, c := range inboxCases() {
		if c.kind == "draft" {
			draft = c
		}
	}
	m := inboxShell(t, draft)
	if _, ok := inboxCardOf(&m, "draft", ""); !ok {
		t.Fatalf("no draft card: %+v", m.inboxOpen())
	}
	later := shellNow.Add(3 * time.Minute)
	s := takeSnapshot(bnShared(t), later)
	draft.build(t, &s, &m)
	a := &s.asks[len(s.asks)-1]
	a.State, a.Questions[0].Answer = "answered", &bus.AskAnswer{Choice: "yes", By: "charlie", At: shellNow.Add(2 * time.Minute).UnixMilli()}
	s.planState.draft = draftView{}
	m = step(t, m, pollMsg{snap: s, at: later})
	var got []string // the fixture's own cards clear beside it: only the draft's lines count
	for _, l := range doneLines(m) {
		if strings.Contains(l, "plan v9") || strings.Contains(l, GlyphDone+" draft") {
			got = append(got, l)
		}
	}
	if len(got) != 1 || !strings.Contains(got[0], "plan v9") {
		t.Fatalf("want the draft's one cleared line, got %q:\n%s", got, strings.Join(paneText(m), "\n"))
	}
}

// master's own ask, seen open as a card, then answered in the thread's
// form: the answers' block only, its card not cleared beside it.
func TestChatInboxAnsweredAskSeenOpenOnce(t *testing.T) {
	now := time.Now().Add(-time.Hour).Truncate(time.Minute)
	dir := t.TempDir()
	es := fiveAnswers(now, "a1", 2)
	for i := range es {
		es[i].F["target"] = "master"
	}
	writeArchive(t, dir, es...)
	open := formAsk("a1", now.Add(-time.Minute), 1, "Columns", "Asks")
	open.From = "master"
	m := withAsks(t, openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir), "master"), open)
	if _, ok := inboxCardOf(&m, "ask", ""); !ok {
		t.Fatalf("a1 not seen open: %+v", m.inboxOpen())
	}
	done := formAsk("a1", now.Add(-time.Minute), 2, "Columns", "Asks")
	done.From = "master"
	m = withAsks(t, m, done)
	for _, l := range doneLines(m) {
		if strings.Contains(l, "Chat configuration") {
			t.Fatalf("the ask drawn twice, a cleared card beside its block:\n%s", strings.Join(paneText(m), "\n"))
		}
	}
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "Chat configuration · 2/2 answered") {
		t.Fatalf("no answers' block:\n%s", pane)
	}
}

// A card that comes while master's thread is open is drawn at the next poll:
// the thread's rows are redrawn when the inbox changes, nothing else.
func TestChatInboxCardArrivesWhileOpen(t *testing.T) {
	var wait inboxCase
	for _, c := range inboxCases() {
		if c.name == "a wait on the person" {
			wait = c
		}
	}
	m := inboxShell(t, inboxCase{})
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "wait · coder") {
		t.Fatalf("the clean fixture already has the card:\n%s", pane)
	}
	s := takeSnapshot(bnShared(t), shellNow)
	wait.build(t, &s, &m)
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "wait · coder") {
		t.Fatalf("the card is not drawn while the thread is open:\n%s", pane)
	}
}

// The first poll counts an agent's open ask: the agent is created in the
// same poll, and its ask must be on it then. Counted only at the next poll,
// a waiting agent's ask reads as a wait for one tick, and master's thread
// keeps a "✓ wait · resumed" that never was (the live check, 2026-12-17).
func TestPollFirstTickCountsAnOpenAsk(t *testing.T) {
	f := &fakeReader{calls: map[string]int{}, snaps: map[string]bus.AgentSnapshot{
		"coder": {State: "waiting", Message: "1 question(s): go?", TS: shellNow.UnixMilli()}},
		asks: []bus.Ask{{ID: "1700000000500-0", From: "coder", Title: "go?", State: "open", CreatedAt: shellNow.UnixMilli(),
			Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Ship it?"}}}}}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	pollOnce(context.Background(), f, st, 0)
	a := st.agents["coder"]
	if a == nil || a.openAsk != 1 || a.askID != "1700000000500-0" {
		t.Fatalf("after the first poll coder is %+v, want its open ask counted", a)
	}
}

// An agent that asks publishes "waiting" with the ask: the tail brings the
// status before the poll reads the ask, so a wait card shows, then the ask's
// card takes its place. The wait was not resumed: no cleared line for it.
func TestChatInboxWaitBecomingAnAskLeavesNoLine(t *testing.T) {
	cases := map[string]inboxCase{}
	for _, c := range inboxCases() {
		cases[c.name] = c
	}
	m := inboxShell(t, cases["a wait on the person"])
	if _, ok := inboxCardOf(&m, "foryou", "wait"); !ok {
		t.Fatalf("no wait card: %+v", m.inboxOpen())
	}
	later := shellNow.Add(time.Second)
	s := takeSnapshot(bnShared(t), later)
	cases["a wait on the person"].build(t, &s, &m)
	cases["an open ask"].build(t, &s, &m)
	s.agents["coder"].openAsk, s.agents["coder"].askID = 1, s.asks[len(s.asks)-1].ID
	m = step(t, m, pollMsg{snap: s, at: later})
	if _, ok := inboxCardOf(&m, "ask", ""); !ok {
		t.Fatalf("no ask card: %+v", m.inboxOpen())
	}
	for _, l := range doneLines(m) {
		if strings.Contains(l, "wait · coder") {
			t.Fatalf("a wait that became an ask is drawn resumed:\n%s", strings.Join(paneText(m), "\n"))
		}
	}
}

// Before the first poll lands, busmon knows only what the tail brought: an
// agent's last status, not its ask or the answer to it. A card seen then
// and gone at the first poll was never open: no cleared line (the live
// check: coder's "waiting", answered long before, drawn "resumed" at start).
func TestChatInboxNothingClearedBeforeTheFirstPoll(t *testing.T) {
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	st := bnShared(t)
	st.lastPollAt = time.Time{} // the tail only
	st.agents["coder"] = &agentState{state: "waiting", message: "1 question(s): go?", stateAt: shellNow.Add(-time.Hour), lastSeen: shellNow.Add(-time.Hour), registered: true}
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if _, ok := inboxCardOf(&m, "foryou", "wait"); !ok {
		t.Fatalf("the tail's wait is not a card: %+v", m.inboxOpen())
	}
	st.lastPollAt = shellNow // the poll: the answer read
	st.agents["coder"].answeredAt = shellNow.Add(-30 * time.Minute)
	m = openChat(t, step(t, m, pollMsg{snap: takeSnapshot(st, shellNow.Add(time.Second)), at: shellNow.Add(time.Second)}), "master")
	for _, l := range doneLines(m) {
		if strings.Contains(l, "wait · coder") {
			t.Fatalf("a wait seen before the first poll is drawn resumed:\n%s", strings.Join(paneText(m), "\n"))
		}
	}
}

// A card whose row changes under the same key (a gate's subject) is redrawn
// at the next poll: the thread's signature holds every field a card draws
// (reviewer-codex on board-redesign-3). A card's agent and kind are in its
// key for the kinds that have one, so only its subject and words change.
func TestChatInboxCardRedrawnWhenItsRowChanges(t *testing.T) {
	gate := func(from, subject string) inboxCase {
		return inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
			s.personGates = map[string]string{msID(shellNow.Add(-10 * time.Minute)): bus.FormatGateMeta(from, "", subject)}
		}}
	}
	for _, c := range []struct{ name, from, subject, want string }{
		{"its subject", "coder", "look at that instead", "gate · charlie · look at that instead"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := inboxShell(t, gate("coder", "look at this"))
			if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "gate · charlie · look at this") {
				t.Fatalf("no gate card:\n%s", pane)
			}
			s := takeSnapshot(bnShared(t), shellNow.Add(time.Second))
			gate(c.from, c.subject).build(t, &s, &m)
			m = step(t, m, pollMsg{snap: s, at: shellNow.Add(time.Second)})
			if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, c.want) {
				t.Fatalf("want %q, the card is not redrawn:\n%s", c.want, pane)
			}
		})
	}
}

// inboxAway is inboxShell with the chat closed and the Board focused: a
// request to the person on a Board task (an hour ago, the oldest card),
// coder's ask (two minutes ago) and the merge (one), then forty messages of
// master's after them, so that the oldest card is far above the thread's
// bottom.
func inboxAway(t *testing.T) Model {
	t.Helper()
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		cs[0].build(t, s, m)
		cs[1].build(t, s, m)
		cs[5].build(t, s, m)
		s.asks[len(s.asks)-1].CreatedAt = shellNow.Add(-2 * time.Minute).UnixMilli()
	}})
	if _, ok := m.boardCardOf("task:tp"); !ok {
		t.Fatalf("fixture: the request is no Board card")
	}
	var evs []bus.Event
	for i := range 40 {
		evs = append(evs, bus.Event{Kind: "cmd", ID: msID(shellNow.Add(time.Duration(i-50) * time.Second)), Type: bus.CmdReply,
			From: "master", Target: "charlie", Message: "line " + strconv.Itoa(i)})
	}
	m = step(t, m, tailMsg{events: evs})
	m = keys(t, m, kCtrlT) // the person's focus on the merge's card: T goes back to the oldest
	m = keys(t, m, kEsc)
	if m.ui.compose != nil {
		t.Fatalf("fixture: the chat is still open")
	}
	m = keys(t, m, '1')
	return m
}

// focusedCard is the chat's focused card's line, "" none in view.
func focusedCard(m Model) string {
	if m.ui.compose == nil {
		return ""
	}
	for _, l := range paneText(m) {
		if strings.Contains(l, "▸ "+GlyphGate) {
			return l
		}
	}
	return ""
}

// board-redesign §6, §8 step 4: T and /triage open the chat on master at
// the oldest open card, scrolled to it, from the Board and from a page.
func TestTriageOpensTheInboxAtTheOldestCard(t *testing.T) {
	for name, run := range map[string]func(Model) Model{
		"T":               func(m Model) Model { return keys(t, m, 'T') },
		"/triage":         func(m Model) Model { return palette(t, m, "/triage", kEnter) },
		"/triage on page": func(m Model) Model { return palette(t, keys(t, m, '?'), "/triage", kEnter) },
	} {
		m := run(inboxAway(t))
		if m.rd.open() {
			t.Fatalf("%s: a page is open: %v", name, m.rd.top().kind)
		}
		if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "master" {
			t.Fatalf("%s: not the chat on master: %+v", name, c)
		}
		if l := focusedCard(m); !strings.Contains(l, GlyphGate+" request · master") {
			t.Fatalf("%s: focused card in view %q, want the oldest, the request:\n%s", name, l, strings.Join(paneText(m), "\n"))
		}
	}
}

// No open card: T says so and opens nothing.
func TestTriageNothingWaits(t *testing.T) {
	m := inboxShell(t, inboxCase{})
	m = keys(t, m, kEsc, '1', 'T')
	if m.ui.compose != nil || m.ui.flash != "nothing waits for you" {
		t.Fatalf("compose %v flash %q", m.ui.compose != nil, m.ui.flash)
	}
}

// Master not registered on the bus (no status yet): the header still counts
// the open cards, and T still opens master's thread with them, focused on
// the oldest; never a blank window (board-redesign-4 r1, reviewer-codex).
func TestTriageOpensTheInboxWithNoMasterEntry(t *testing.T) {
	cs := inboxCases()
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	s := takeSnapshot(bnShared(t), shellNow)
	cs[1].build(t, &s, &m)
	delete(s.agents, "master")
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	if q := m.inboxStrip(0); q.decide+q.merge != 1 {
		t.Fatalf("fixture: %d open cards, want 1: %+v", q.decide+q.merge, m.inboxOpen())
	}
	m = keys(t, m, 'T')
	if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "master" {
		t.Fatalf("T with no master entry: not master's thread: %+v", c)
	}
	if l := focusedCard(m); l == "" {
		t.Fatalf("T with no master entry: no card focused:\n%s", strings.Join(paneText(m), "\n"))
	}
}
