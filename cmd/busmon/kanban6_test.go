package main

import (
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

// drawerText is the open drawer's lines, as drawn.
func drawerText(m Model) []string {
	var out []string
	for _, l := range m.boardV.drawer {
		out = append(out, l.text())
	}
	return out
}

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
	return keys(t, m, kEnter)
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
		m := drawerShell(t, w, 45, func(s *snapshot) {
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
	m := drawerShell(t, 120, 45, func(s *snapshot) { s.cmdHistory = append(s.cmdHistory, threadReply(time.Minute, huge)) })
	d := drawerText(m)
	if len(d) > drawerMax+1 || drawerMax != 10 { // the blank line under it
		t.Fatalf("drawer %d lines, want at most %d:\n%s", len(d), drawerMax, strings.Join(d, "\n"))
	}
	if !strings.Contains(strings.Join(d, "\n"), "more lines: v reads it") {
		t.Fatalf("the cut is not said:\n%s", strings.Join(d, "\n"))
	}
	if !strings.Contains(d[len(d)-2], "enter close") {
		t.Fatalf("the keys line is not last: %q", d[len(d)-2])
	}
}

// The head says the card's age; a linked PR's line says its number, title,
// CI and approvals; the plan line its done and remaining.
func TestDrawerPRsAgeAndPlan(t *testing.T) {
	pinLocal(t)
	m := drawerShell(t, 160, 45, func(s *snapshot) {
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 1234, Title: "spec review fixes", Branch: "coder/spec-review",
			Head: specHead, Subjects: []string{"spec-review"}, CI: "green", Approvers: []string{"foureyes", "reviewer-codex"}}}}
		task := func(id, board, group string) plan.Task {
			return plan.Task{ID: id, Title: "t " + id, Owner: "coder", Board: board, Group: group}
		}
		s.planState = planState{loaded: true, file: plan.File{Plan: "v0.40", Groups: []plan.Group{{ID: "k", Title: "Kanban"}}},
			rows: []plan.Row{
				{Task: task("k1", "", "k"), State: plan.Done},
				{Task: task("k2", "spec-review", "k"), State: plan.InReview},
				{Task: task("k3", "", "k"), State: plan.Upcoming},
				{Task: task("o1", "", ""), State: plan.Done},
			}}
	})
	d := strings.Join(drawerText(m), "\n")
	for _, want := range []string{
		"age 3h",
		"PR #1234 spec review fixes " + GlyphNone + " CI green " + GlyphNone + " 2 approvals",
		"Kanban: 1 done " + GlyphNone + " 2 remaining " + GlyphNone + " next k3",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("no %q in the drawer:\n%s", want, d)
		}
	}
}

// A card For you holds says what it needs from the person, in full: an
// ask its open question, a waiting agent its words.
func TestDrawerSaysWhatTheCardNeeds(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	want := map[string]string{}
	for _, it := range m.forYou {
		switch {
		case it.AskID != "":
			for _, a := range m.snap.asks {
				if a.ID == it.AskID {
					want["ask:"+it.AskID] = a.Questions[0].Question
				}
			}
		case strings.HasPrefix(it.Key, "wait:"):
			want[it.Key] = it.Text
		}
	}
	if len(want) != 2 {
		t.Fatalf("fixture: want an ask and a wait in For you: %v", want)
	}
	for key, need := range want {
		if need == "" || !m.selectCardKey(key) {
			t.Fatalf("fixture: card %s, need %q", key, need)
		}
		n := keys(t, m, kEnter)
		if d := strings.Join(drawerText(n), "\n"); !strings.Contains(d, "needs you: "+need) {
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
				Head: specHead, Subjects: []string{"spec-review"}, CI: "green", Approvers: []string{"foureyes"}}}}
		})
		checkGolden(t, fmt.Sprintf("drawer-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}
