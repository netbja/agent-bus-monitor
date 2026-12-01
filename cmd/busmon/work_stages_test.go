package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// work-view-polish §1, step 2: a working agent with no accepted request
// shows its request in review; an idle one whose work is in review stays
// free (work in review is not in hand), and an accepted request wins.
func TestWorkTeamTakesTheRequestInReview(t *testing.T) {
	in := workFixture(shellNow)
	in.agents["coder2"] = &agentState{state: "working", lastSeen: shellNow}
	in.agents["docs"] = &agentState{state: "idle", lastSeen: shellNow}
	in.requests = append(in.requests,
		request{Task: "rev-a", Tracked: true, State: "review", From: "master", Target: "coder2", Updated: shellNow.Add(-time.Hour)},
		request{Task: "rev-b", Tracked: true, State: "review", From: "master", Target: "docs"},
		request{Task: "rev-c", Tracked: true, State: "review", From: "master", Target: "coder"}, // coder's accepted compose-at-file wins
	)
	w := workOf(in)
	got := map[string]string{}
	for _, r := range w.Team {
		if r.Task != nil {
			got[r.Agent] = r.Task.Task
		}
	}
	if got["coder2"] != "rev-a" || got["coder"] != "compose-at-file" {
		t.Fatalf("team tasks %v", got)
	}
	if _, at := got["docs"]; at || !strings.Contains(strings.Join(w.Idle, ","), "docs") {
		t.Fatalf("docs, idle with work in review: team %v idle %v", got, w.Idle)
	}
}

// The stages: accepted is build, review is review, an approved head (the
// merge queue's items, blocked ones or undelivered approvals, by branch or
// subject) is merge; the current bright, the others dim, then the age dim.
func TestStageLine(t *testing.T) {
	now := shellNow
	r := request{Task: "t1", Branch: "coder/t1", State: "accepted", Updated: now.Add(-3 * time.Hour)}
	stage := func(l Line) string {
		for _, s := range l {
			if s.Bold && s.Role == RoleText {
				return s.Text
			}
		}
		return ""
	}
	for name, c := range map[string]struct {
		state string
		rec   bus.MergeQueueRecord
		want  string
	}{
		"accepted":             {"accepted", bus.MergeQueueRecord{}, "build"},
		"review":               {"review", bus.MergeQueueRecord{}, "review"},
		"in the queue":         {"review", bus.MergeQueueRecord{Items: []bus.MergeItem{{Branch: "coder/t1"}}}, "merge"},
		"by subject":           {"review", bus.MergeQueueRecord{Items: []bus.MergeItem{{Branch: "x", Subjects: []string{"pr-t1"}}}}, "merge"},
		"blocked in queue":     {"review", bus.MergeQueueRecord{Blocked: []bus.MergeItem{{Branch: "coder/t1"}}}, "merge"},
		"approved undelivered": {"review", bus.MergeQueueRecord{Undelivered: []bus.MergeUndelivered{{Subject: "t1"}}}, "merge"},
		"another's head":       {"review", bus.MergeQueueRecord{Items: []bus.MergeItem{{Branch: "coder/t10", Subjects: []string{"t10"}}}}, "review"},
	} {
		r.State = c.state
		l, ok := stageLine(r, c.rec, now)
		if !ok || stage(l) != c.want {
			t.Errorf("%s: %q (%v), want %s bright", name, l.text(), ok, c.want)
			continue
		}
		if txt := l.text(); !strings.Contains(txt, "build "+GlyphStage+" review "+GlyphStage+" merge") || !strings.HasSuffix(txt, " 3h") {
			t.Errorf("%s: %q", name, txt)
		}
		for _, s := range l {
			if strings.TrimSpace(s.Text) != "" && s.Text != c.want && s.Role != RoleDim {
				t.Errorf("%s: %q is %v, want dim", name, s.Text, s.Role)
			}
		}
	}
	for _, st := range []string{"requested", "blocked", "done"} {
		r.State = st
		if _, ok := stageLine(r, bus.MergeQueueRecord{}, now); ok {
			t.Errorf("%s: a stage line", st)
		}
	}
	r.State, r.Updated = "accepted", time.Time{}
	r.Accepted = now.Add(-2 * time.Minute)
	if l, _ := stageLine(r, bus.MergeQueueRecord{}, now); !strings.HasSuffix(l.text(), " 2m") {
		t.Errorf("no update time: the accept's age: %q", l.text())
	}
}

// On the In progress card: the stages under the badge line, unless the
// request has a progress bar, which keeps its place.
func TestKanbanCardShowsStages(t *testing.T) {
	r := request{Task: "t1", Tracked: true, State: "accepted", Target: "coder", Accepted: shellNow.Add(-time.Hour), Updated: shellNow.Add(-time.Hour)}
	w := workModel{Team: []teamRow{{Agent: "coder", Word: "working", Task: &r}}}
	card := workKanban(w, workDraw{now: shellNow}).cols[1].cards[0]
	if len(card.lines) != 3 || !strings.Contains(card.lines[2].text(), "build "+GlyphStage) {
		t.Fatalf("card %q", linesText(card.lines))
	}
	var done []request // coder's pace: enough finished requests for a bar
	for i := 0; i < 10; i++ {
		done = append(done, request{Task: "d", Tracked: true, State: "done", Target: "coder", Accepted: shellNow.Add(-5 * time.Hour), Responded: shellNow.Add(-3 * time.Hour)})
	}
	card = workKanban(w, workDraw{now: shellNow, requests: done}).cols[1].cards[0]
	if len(card.lines) != 3 || strings.Contains(card.lines[2].text(), GlyphStage) {
		t.Fatalf("with a bar: %q", linesText(card.lines))
	}
}
