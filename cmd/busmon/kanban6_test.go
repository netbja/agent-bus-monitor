package main

import (
	"cmp"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// busmon-kanban PR2 (kanban-6): enter's drawer says enough that v is not
// needed: the card's age, what it needs from the person, the last message in
// full, its linked PRs, its plan's done and remaining; at most drawerMax lines.

// drawerText is the open drawer's lines, as drawn: the inspector box's
// inside, its sides and its blank rows under the last word left out
// (board-v3-plan §3.3).
func drawerText(m Model) []string {
	var out []string
	for _, l := range inspectorInside(m.boardV.pane) {
		out = append(out, l.text())
	}
	return out
}

// todoOf is the inspector's What to do, its lines joined: the card's keys
// (board-plan-chat-r3 §1.2, which moved the keys line on top from the box's
// last line, board-v3-plan §3.3).
func todoOf(d []string) string {
	var out []string
	in := false
	for _, l := range d {
		switch t := strings.TrimSpace(l); {
		case t == "What to do":
			in = true
		case in && t == "":
			return strings.Join(out, " ")
		case in:
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

// inspectorInside is the inspector's box's lines inside its sides, from
// the task down to the last non-blank line; pane as it is when no box.
func inspectorInside(pane []Line) []Line {
	if len(pane) < 3 || !strings.HasPrefix(pane[1].text(), glyphTopLeft) {
		return pane
	}
	var out []Line
	for _, l := range pane[2:] {
		if strings.HasPrefix(l.text(), glyphBottomLeft) {
			break
		}
		if len(l) >= 2 {
			l = l[1 : len(l)-1] // its two sides
		}
		for len(l) > 0 && strings.TrimSpace(l[len(l)-1].Text) == "" { // the padding to the right side
			l = l[:len(l)-1]
		}
		out = append(out, l)
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1].text()) == "" {
		out = out[:len(out)-1]
	}
	return out
}

// drawerFlat is the drawer's words as one line: a wrapped line's words
// joined again (the detail pane is 40 to 48 cells, board-redesign §3.2).
func drawerFlat(m Model) string {
	var out []string
	for _, l := range drawerText(m) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}

// paneMost is the most lines the pane's drawer takes, its blank last line
// left out: the pane's rows, drawerMax at least (board-redesign §3.2).
func paneMost(m Model) int { return max(drawerMax, m.boardV.boardH-1) }

// specHead is spec-review's head in nowSnap.
var specHead = "4a1c9e0b" + strings.Repeat("0", 32)

// drawerShell is the Board with spec-review's drawer open, edit applied to
// the snapshot first.
func drawerShell(t *testing.T, w, h int, edit func(*snapshot)) Model {
	t.Helper()
	m, _ := boardShell(t, w, h, edit)
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("no spec-review card")
	}
	return keys(t, m) // a build: the detail pane shows the selected card (board-redesign §3.2)
}

// linkItems puts the fixture's first ask and foureyes's wait on Board tasks
// of their own: an item with no task is a card in master's chat, not on the
// Board (board-redesign §3.1), and the detail pane is a Board card's.
func linkItems(s *snapshot) {
	at := shellNow.Add(-time.Hour)
	entry := func(owner string) bus.BoardEntry {
		return bus.BoardEntry{Owner: owner, State: "accepted", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master",
			Target: owner, CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
	}
	s.board["fx-width"] = entry("foureyes")
	s.asks = append([]bus.Ask(nil), s.asks...)
	s.asks[0].Task = "lot-1"
	s.board["lot-1"] = entry(cmp.Or(s.asks[0].From, "master"))
}

// cardOfItem is the Board card that holds the item keyed key (an ask's
// "ask:<id>", a prompt's "prompt:<agent>:<ms>"), "" none.
func cardOfItem(m Model, key string) string {
	for _, c := range m.board.You {
		for _, it := range c.Attn {
			if it.Key == key || "ask:"+it.Key == key {
				return c.Row.Key
			}
		}
	}
	return ""
}

// threadReply is an entry of spec-review's thread (nowSnap's), from coder
// to master, d ago.
func threadReply(d time.Duration, text string) bus.Event {
	return bus.Event{Kind: "cmd", ID: msID(shellNow.Add(-d)), Type: "report", From: "coder", Target: "master",
		Ref: msID(shellNow.Add(-3 * time.Hour)), Message: text}
}

func TestDrawerShowsTheFullLastMessage(t *testing.T) {
	pinLocal(t)
	long := strings.Repeat("the reviewers asked for a test of the folded group, it is added and the mutant fails it; ", 3) + "LASTWORDS here."
	for _, w := range []int{80, 120, 160} {
		m := drawerShell(t, w, 66, func(s *snapshot) { // 66 rows: What blocks and What to do on top (board-plan-chat-r3 §1.2), the progress steps (D§PR5) and the rows over the columns (redesign plan §4.1) take the rest
			s.cmdHistory = append(s.cmdHistory, threadReply(time.Hour, "an older entry"), threadReply(5*time.Minute, long))
		})
		d := strings.Join(drawerText(m), "\n")
		if !strings.Contains(d, "LASTWORDS here.") || strings.Contains(d, GlyphEllipsis) {
			t.Errorf("%d: the last message is cut:\n%s", w, d)
		}
		if strings.Contains(d, "an older entry") {
			t.Errorf("%d: an older entry in the drawer, the last message is the one shown:\n%s", w, d)
		}
		if !strings.Contains(d, "coder "+GlyphArrowR+" master "+GlyphNone+" 5m") {
			t.Errorf("%d: the last message's header (who, to whom, its age):\n%s", w, d)
		}
	}
}

// A message longer than the drawer: at most drawerMax lines, the rest said,
// v reads it.
func TestDrawerAtMostTenLines(t *testing.T) {
	pinLocal(t)
	huge := strings.Repeat("a long report line that goes on; ", 200)
	m := drawerShell(t, 120, 62, func(s *snapshot) { s.cmdHistory = append(s.cmdHistory, threadReply(time.Minute, huge)) }) // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) and the rows over the columns (redesign plan §4.1) take the rest
	d := drawerText(m)
	if len(d) > paneMost(m)+1 || drawerMax != 10 { // the blank line under it
		t.Fatalf("drawer %d lines, want at most %d:\n%s", len(d), drawerMax, strings.Join(d, "\n"))
	}
	if !strings.Contains(strings.Join(d, "\n"), "more lines: v reads it") {
		t.Fatalf("the cut is not said:\n%s", strings.Join(d, "\n"))
	}
	if !strings.Contains(todoOf(d), "v page") { // the keys in What to do, on top (board-plan-chat-r3 §1.2)
		t.Fatalf("What to do lacks the keys: %q", todoOf(d))
	}
}

// The head says the card's age; a linked PR's line says its number, title,
// CI and approvals; the plan line its done and remaining.
func TestDrawerPRsAgeAndPlan(t *testing.T) {
	pinLocal(t)
	m := drawerShell(t, 160, 62, func(s *snapshot) { // 62 rows: the progress steps (board-plan-chat-r3 D§PR5) and the rows over the columns (redesign plan §4.1) take the rest
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 1234, Title: "spec review fixes", Branch: "coder/spec-review",
			Head: specHead, Subjects: []string{"spec-review"}, CI: "green", Conflict: "conflict", Approvers: []string{"foureyes", "reviewer-codex"}}}}
		task := func(id, board, group string) plan.Task {
			return plan.Task{ID: id, Title: "t " + id, Owner: "coder", Board: board, Group: group}
		}
		s.planState = planState{loaded: true, file: plan.File{Plan: "v0.40", Groups: []plan.Group{{ID: "k", Title: "Kanban"}}},
			rows: []plan.Row{
				{Task: task("k1", "", "k"), State: plan.Done},
				{Task: task("k2", "spec-review", "k"), State: plan.InReview, PR: 1234}, // the merge item's: said once
				{Task: task("k3", "", "k"), State: plan.Upcoming},
				{Task: task("o1", "", ""), State: plan.Done},
			}}
	})
	d := drawerFlat(m) // a PR's line wraps in the pane
	// The inspector's Age field (board-v3-plan §3.3), was the rule's "age 3h".
	if age, ok := inspectorField(m, "Age"); !ok || age != "3h" {
		t.Errorf("Age: %q (shown %v), want 3h", age, ok)
	}
	for _, want := range []string{
		"PR #1234 spec review fixes " + GlyphNone + " CI green " + GlyphNone + " conflict " + GlyphNone + " 2 approvals",
		"Kanban: 1 done " + GlyphNone + " 2 remaining " + GlyphNone + " next k3",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("no %q in the drawer:\n%s", want, d)
		}
	}
	if n := strings.Count(d, "PR #1234"); n != 1 {
		t.Errorf("PR #1234 said %d times, want once (the merge item and the plan task are one PR):\n%s", n, d)
	}
}

// A plan task's PR with no merge item (merged, or not yet queued) is still
// a linked PR.
func TestDrawerPlanTaskPR(t *testing.T) {
	pinLocal(t)
	m := drawerShell(t, 160, 62, func(s *snapshot) { // 62 rows: the progress steps (board-plan-chat-r3 D§PR5) and the rows over the columns (redesign plan §4.1) take the rest
		s.planState = planState{loaded: true, file: plan.File{Plan: "v0.40"},
			rows: []plan.Row{{Task: plan.Task{ID: "k2", Title: "t k2", Owner: "coder", Board: "spec-review"}, State: plan.InReview, PR: 77}}}
	})
	if d := strings.Join(drawerText(m), "\n"); !strings.Contains(d, "PR #77") || !strings.Contains(d, "v0.40: 0 done "+GlyphNone+" 1 remaining") {
		t.Fatalf("no plan task PR or plan line:\n%s", d)
	}
}

// Lines enough to leave no room: the message gives way whole (no header
// alone), the drawer still at most drawerMax.
func TestDrawerNoRoomForTheMessage(t *testing.T) {
	pinLocal(t)
	m := drawerShell(t, 160, 45, func(s *snapshot) {
		s.cmdHistory = append(s.cmdHistory, threadReply(time.Minute, "UNSEEN message"))
		for i := range 40 { // more lines than the pane: the last ones said, v reads them
			s.mergeQ.Items = append(s.mergeQ.Items, bus.MergeItem{Number: 100 + i, Branch: "coder/spec-review", Head: fmt.Sprintf("%040d", i),
				Subjects: []string{"spec-review"}})
		}
	})
	d := drawerText(m)
	all := strings.Join(d, "\n")
	if len(d) > paneMost(m)+1 || strings.Contains(all, "UNSEEN") || strings.Contains(all, "coder "+GlyphArrowR+" master") ||
		!strings.Contains(all, "more lines: v reads them") || !strings.Contains(todoOf(d), "v page") { // the keys in What to do, on top (board-plan-chat-r3 §1.2)
		t.Fatalf("drawer %d lines:\n%s", len(d), all)
	}
}

// A card For you holds says what it needs from the person, in full: an
// ask its open question, a waiting agent its words.
func TestDrawerSaysWhatTheCardNeeds(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, linkItems)
	want := map[string]string{}
	for _, it := range m.forYou {
		switch {
		case it.AskID != "":
			for _, a := range m.snap.asks {
				if a.ID == it.AskID {
					want["ask:"+it.AskID] = a.Questions[0].Question
				}
			}
		case strings.HasPrefix(it.Key, "prompt:foureyes:"):
			want[it.Key] = it.Text
		}
	}
	if len(want) != 2 {
		t.Fatalf("fixture: want an ask and a wait in For you: %v", want)
	}
	for key, need := range want {
		if need == "" || !m.selectCardKey(cardOfItem(m, key)) {
			t.Fatalf("fixture: card %s, need %q", key, need)
		}
		n := keys(t, m) // the pane shows the selected card (board-redesign §3.2)
		if d := drawerFlat(n); !strings.Contains(d, "needs you: "+need) {
			t.Errorf("%s: no %q in the drawer:\n%s", key, "needs you: "+need, d)
		}
	}
}

func TestDrawerGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		m := drawerShell(t, size[0], size[1], func(s *snapshot) {
			s.cmdHistory = append(s.cmdHistory, threadReply(5*time.Minute,
				"spec-review r2 fixed: the folded group has its test, and the filter case starts off the first card. Both reviewers re-challenged at the new head."))
			s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 1234, Title: "spec review fixes", Branch: "coder/spec-review",
				Head: specHead, Subjects: []string{"spec-review"}, CI: "green", Approvers: []string{"foureyes"}, Classified: true}}}
		})
		checkGolden(t, fmt.Sprintf("drawer-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// A waiting agent's card has no thread: its last message is the agent's
// newest report, the one its For you item holds, in full.
func TestDrawerWaitShowsTheAgentsReport(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 50, linkItems) // 50 rows: What blocks and What to do on top (board-plan-chat-r3 §1.2) took 45's room
	var key string
	for _, it := range m.forYou {
		if strings.HasPrefix(it.Key, "prompt:foureyes:") {
			key = it.Key
		}
	}
	if key == "" {
		t.Fatal("fixture: no wait card for foureyes")
	}
	text := strings.Repeat("the width rule cuts the review column at 80 columns; ", 3) + "REPORTEND."
	id := fmt.Sprintf("%d-7", shellNow.Add(-2*time.Minute).UnixMilli()) // a report's Message is its headline, Full its text
	m = step(t, m, tailMsg{events: []bus.Event{{Kind: "report", ID: id, Agent: "foureyes", Target: "master",
		Message: "the width rule", Full: text}}})
	if !m.selectCardKey(cardOfItem(m, key)) {
		t.Fatalf("not selected: %s", key)
	}
	m = keys(t, m) // the pane shows the selected card (board-redesign §3.2)
	d := strings.Join(drawerText(m), "\n")
	if !strings.Contains(d, "REPORTEND.") || !strings.Contains(d, "foureyes "+GlyphArrowR+" master "+GlyphNone+" 2m") {
		t.Fatalf("the agent's report is not the drawer's last message:\n%s", d)
	}
}

// An ask's need is its first open question and how many more: an answered
// question is no longer asked.
func TestDrawerAskQuestions(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name     string
		answered bool
		want     string
	}{
		{"both open", false, "needs you: Merge lot 1 now? (1 more questions)"},
		{"first answered", true, "needs you: Tag a release?"},
	} {
		m, _ := boardShell(t, 160, 45, func(s *snapshot) {
			linkItems(s)
			if c.answered {
				a := s.asks[0]
				a.Questions = append([]bus.AskQuestionState(nil), a.Questions...)
				a.Questions[0].Answer = &bus.AskAnswer{}
				s.asks = []bus.Ask{a}
			}
		})
		key := "ask:" + m.snap.asks[0].ID
		if !m.selectCardKey(cardOfItem(m, key)) {
			t.Fatalf("%s: no card %s", c.name, key)
		}
		m = keys(t, m) // the pane shows the selected card (board-redesign §3.2)
		d := drawerFlat(m)
		if !strings.Contains(d, c.want) || (c.answered && strings.Contains(d, "more questions")) {
			t.Errorf("%s: no %q in the drawer:\n%s", c.name, c.want, d)
		}
	}
}

// With no thread and several lines its For you item holds (a merge item
// named by more than one report), the last message is the newest of them,
// whatever their order in the feed.
func TestDrawerLastIsTheNewestHeldLine(t *testing.T) {
	m, _ := boardShell(t, 160, 45, nil)
	at := func(d time.Duration, n int) string { return fmt.Sprintf("%d-%d", shellNow.Add(-d).UnixMilli(), n) }
	old, mid, newest := at(9*time.Minute, 1), at(5*time.Minute, 1), at(2*time.Minute, 1)
	m.forYou = []attentionItem{{Key: "merge:pr:77", Rank: rankMerge, Held: []string{old, newest, mid}}}
	m.feed.feed = []feedLine{
		{ev: bus.Event{Kind: "report", ID: old, Agent: "coder", Message: "old"}},
		{ev: bus.Event{Kind: "report", ID: newest, Agent: "coder", Message: "newest"}},
		{ev: bus.Event{Kind: "report", ID: mid, Agent: "qa", Message: "mid"}},
		{ev: bus.Event{Kind: "report", ID: at(time.Minute, 1), Agent: "qa", Message: "not held"}},
	}
	if e, ok := m.drawerLast(nowRow{Key: "merge:pr:77", planIdx: -1}); !ok || e.Message != "newest" {
		t.Fatalf("last %q %v, want the newest held line", e.Message, ok)
	}
}

// foureyes r1 D2: a "needs you" long enough to wrap past three lines is cut
// at three, so the drawer stays at most drawerMax lines with a merge item, a
// plan task and a message beside it (and the tail's cap keeps a bound).
func TestDrawerLongNeedsKeepsTheCap(t *testing.T) {
	pinLocal(t)
	long := strings.Repeat("a question that goes on and on about the width rule ", 12) + "QEND?"
	m, _ := boardShell(t, 80, 45, func(s *snapshot) {
		a := s.asks[0]
		a.Task = "spec-review"
		a.Questions = []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q", Header: "q", Question: long,
			Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}
		s.asks = []bus.Ask{a}
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 9, Title: "t", Branch: "coder/x", Head: specHead,
			Subjects: []string{"spec-review"}, CI: "green"}}}
		s.planState = planState{loaded: true, file: plan.File{Plan: "v0.40"},
			rows: []plan.Row{{Task: plan.Task{ID: "k2", Title: "t k2", Owner: "coder", Board: "spec-review"}, State: plan.InReview}}}
		s.cmdHistory = append(s.cmdHistory, threadReply(time.Minute, strings.Repeat("a reply line ", 40)))
	})
	if r, ok := m.nowRowByKey("task:spec-review"); !ok || nowAsk(r) == "" || !m.selectCardKey("task:spec-review") {
		t.Fatal("fixture: the ask is not spec-review's card's")
	}
	m = keys(t, m) // the pane shows the selected card (board-redesign §3.2)
	d := drawerText(m)
	all := strings.Join(d, "\n")
	needs := 0
	for _, l := range d {
		if strings.Contains(l, "needs you") || strings.Contains(l, "a question that goes on") {
			needs++
		}
	}
	if len(d) > paneMost(m)+1 || needs == 0 || needs > 3 || strings.Contains(all, "QEND?") || !strings.Contains(all, "PR #9") ||
		!strings.Contains(all, "v0.40: 0 done") || !strings.Contains(todoOf(d), "v page") { // the keys in What to do, on top (board-plan-chat-r3 §1.2)
		t.Fatalf("drawer %d lines, needs %d lines:\n%s", len(d), needs, all)
	}
}

// foureyes r1 D3, D4: "next" is the next upcoming task: not a task in
// progress before it, never the card's own.
func TestDrawerPlanNextIsUpcoming(t *testing.T) {
	pinLocal(t)
	m := drawerShell(t, 160, 62, func(s *snapshot) { // 62 rows: the progress steps (board-plan-chat-r3 D§PR5) and the rows over the columns (redesign plan §4.1) take the rest
		task := func(id, board string) plan.Task {
			return plan.Task{ID: id, Title: "t " + id, Owner: "coder", Board: board, Group: "k"}
		}
		s.planState = planState{loaded: true, file: plan.File{Plan: "v0.40", Groups: []plan.Group{{ID: "k"}}}, // no title: its id
			rows: []plan.Row{
				{Task: task("k1", ""), State: plan.InProgress},
				{Task: task("k2", "spec-review"), State: plan.Upcoming},
				{Task: task("k3", ""), State: plan.Upcoming},
			}}
	})
	if d := strings.Join(drawerText(m), "\n"); !strings.Contains(d, "k: 0 done "+GlyphNone+" 3 remaining "+GlyphNone+" next k3") {
		t.Fatalf("the plan line:\n%s", d)
	}
}

// foureyes r1 nits: an unread line is no need (D1); a message with no
// target has no arrow (D5); a merge item with no PR number says its branch
// (D6); "body not retained" is not said beside a message shown (D7).
func TestDrawerNits(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	for _, it := range m.forYou {
		if it.Rank == rankUnread {
			if s := m.drawerNeeds(nowRow{Key: it.Key, planIdx: -1}); s != "" {
				t.Errorf("an unread line is a need: %q", s)
			}
		}
	}
	m = drawerShell(t, 160, 45, func(s *snapshot) {
		e := threadReply(time.Minute, "NOTARGET")
		e.Target = ""
		s.cmdHistory = append(s.cmdHistory, e)
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Branch: "coder/spec-review", Head: specHead, Subjects: []string{"spec-review"}}}}
		be := s.board["spec-review"]
		req := *be.Request
		be.Request = &req
		s.board["spec-review"] = be
	})
	r, _ := m.nowRowByKey("task:spec-review")
	if r.request != nil {
		r.request.Tracked, r.request.Availability = true, "missing"
	}
	var lines []string
	for _, l := range m.nowDrawer(r, 160, 0) {
		lines = append(lines, l.text())
	}
	d := strings.Join(lines, "\n")
	if !strings.Contains(d, "NOTARGET") || strings.Contains(d, GlyphArrowR) || !strings.Contains(d, "branch coder/spec-review") ||
		strings.Contains(d, "PR #0") || strings.Contains(d, "body not retained") {
		t.Fatalf("the drawer:\n%s", d)
	}
}
