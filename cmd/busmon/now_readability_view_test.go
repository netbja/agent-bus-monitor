package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// now-tab-readability on screen: the person's screenshot, as a fixture. Master
// down and an escalation of agentbus's own; a request silent 3 h since its
// accept, with its thread; a review whose gate foureyes has held 5 days;
// three plan tasks after cleaning-5 and one after code-intel-2.
func nowReadSnap(now time.Time) snapshot {
	s := nowSnap(now)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	delete(s.agents, s.pilot) // master is down
	dir := msID(ago(4 * time.Hour))
	s.board["acl-sync-3"] = bus.BoardEntry{Owner: "coder2", State: "accepted", Updated: ago(3 * time.Hour).Unix(),
		Request: &bus.RequestInfo{ID: dir, Thread: dir, From: "master", Target: "coder2",
			CreatedAt: ago(4 * time.Hour).UnixMilli(), AcceptedAt: ago(3 * time.Hour).UnixMilli()}}
	head := "5dab9035" + strings.Repeat("1", 32)
	s.board["slow-review"] = bus.BoardEntry{Owner: "coder", State: "review", Updated: ago(5 * 24 * time.Hour).Unix(),
		Request: &bus.RequestInfo{ID: msID(ago(6 * 24 * time.Hour)), From: "master", Target: "coder",
			CreatedAt: ago(6 * 24 * time.Hour).UnixMilli(), AcceptedAt: ago(6 * 24 * time.Hour).UnixMilli(), Commit: head}}
	s.agents["reviewer-codex"] = &agentState{state: "idle", lastSeen: now, gates: map[string]string{
		msID(ago(5 * 24 * time.Hour)): bus.FormatGateMeta("coder", "slow-review", "review slow-review at "+head[:8])}}
	s.requests = boardRequests(s.board)
	s.cmdHistory = append(s.cmdHistory,
		bus.Event{ID: dir, Kind: "cmd", Type: "directive", From: "master", Target: "coder2", Message: "Next: PR 3 of the acl-sync spec §11, from origin/dev\nsecond line"},
		bus.Event{ID: msID(ago(3*time.Hour + time.Minute)), Kind: "cmd", Type: "reply", From: "coder2", Target: "master", Ref: dir, Message: "approved by foureyes at fe6b306d"},
		bus.Event{ID: msID(ago(34 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Agent: "agentbus",
			Message: "agentbus: no snapshot, escalating; 20 waiting, oldest 1796430070578-0"})
	row := func(id, title string, deps ...string) plan.Row {
		return plan.Row{Task: plan.Task{ID: id, Title: title, Owner: "coder"}, State: plan.Upcoming, WaitingOn: deps}
	}
	s.planState = boardPlan(
		row("cleaning-6-wake", "Cleaning up agents step 6: wake on demand, as far as the person's Q7 allows", "cleaning-5"),
		row("cleaning-7-autopark", "Cleaning up agents step 7: auto-park and the holder switch", "cleaning-5"),
		row("cleaning-8-retire", "Cleaning up agents step 8: retire by rule (optional)", "cleaning-5"),
		row("code-intel-3", "Code intelligence step 3: install and doctor", "code-intel-2"),
	)
	return s
}

func nowReadShell(t *testing.T, w, h int) Model {
	t.Helper()
	m := fixtureShell(t, w, h)
	m.cfg.settings.NoReplyAfter, m.cfg.settings.NoAcceptAfter = 2*time.Hour, 30*time.Minute
	return keys(t, step(t, m, pollMsg{snap: nowReadSnap(shellNow), at: shellNow}), '1')
}

// (1) master down and agentbus's escalation are not task rows: since
// busmon-future §3.4 they are the one alert line's, master first, the
// escalation counted; the sections count tasks only.
func TestNowHealthBanner(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	items := m.lists.now.items
	first := slices.IndexFunc(items, func(it ListItem) bool { return it.Selectable }) // a blank line first (step 1b §2)
	if first < 0 || !strings.HasPrefix(items[first].Key, nowSecKey) {
		t.Fatalf("the first row is no section heading: %+v", items)
	}
	var alerts []string // after the fixture's pause: master first, then the escalation
	for _, a := range m.alerts() {
		alerts = append(alerts, a.text())
	}
	if len(alerts) != 3 || !strings.Contains(alerts[1], "master is down") || !strings.Contains(alerts[2], "agentbus: no snapshot, escalating") {
		t.Fatalf("the alerts: %+v", alerts)
	}
	for _, it := range items {
		if it.Key == "master:down" || strings.HasPrefix(it.Key, "esc:") {
			t.Errorf("a system alert is still a row: %s", it.Key)
		}
	}
	if plain := m.grid().plain(); strings.Contains(plain, "1796430070578") {
		t.Errorf("an id on screen:\n%s", plain)
	}
}

// (2) a task's row is its name, owner, state, plain words and the next key;
// no id or SHA on any row. (6) no prio column when no task has one.
func TestNowRowsInPlainWords(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	var acl string
	for _, it := range m.lists.now.items {
		if it.Key == "task:acl-sync-3" {
			acl = it.Line.text()
		}
		if it.Selectable && !strings.HasPrefix(it.Key, nowSecKey) && hasIDOrSHA(it.Line.text()) {
			t.Errorf("row %s shows an id or a SHA: %q", it.Key, it.Line.text())
		}
	}
	for _, want := range []string{"acl-sync-3", "coder2", "stale", "silent 3h since accept"} { // the keys are the drawer's (step 1b §4)
		if !strings.Contains(acl, want) {
			t.Errorf("acl-sync-3's row %q lacks %q", acl, want)
		}
	}
	if head := m.lists.now.header.text(); !strings.Contains(head, "prio") { // busmon-charm-b is high
		t.Errorf("a task has a prio, the header %q has none", head)
	}
	snap := nowReadSnap(shellNow)
	e := snap.board["busmon-charm-b"]
	e.Request.Priority = ""
	snap.board["busmon-charm-b"] = e
	snap.requests = boardRequests(snap.board)
	n := keys(t, step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow}), '1')
	if head := n.lists.now.header.text(); strings.Contains(head, "prio") || strings.Contains(head, GlyphUp+GlyphDownArrow) {
		t.Errorf("no task has a prio, the header %q still has the column", head)
	}
}

// (4) a review says who it waits on, and one held over 24 h is under Needs
// attention.
func TestNowReviewRowWaitsOn(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	sec := ""
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, nowSecKey) {
			sec = strings.TrimPrefix(it.Key, nowSecKey)
		}
		if it.Key == "task:slow-review" {
			if sec != nowAttention.String() || !strings.Contains(it.Line.text(), "waits reviewer-codex 5d") {
				t.Errorf("slow-review under %q: %q", sec, it.Line.text())
			}
			return
		}
	}
	t.Fatal("no slow-review row")
}

// (5) Waiting, unfolded, groups its tasks by blocker: "3 after cleaning-5"
// folded, enter opens it; a blocker with one task shows the task itself.
// The state column is never cut.
func TestNowWaitingGroups(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 120, 45)
	m.lists.now.Select(nowSecKey + nowWaiting.String())
	m = keys(t, m, kEnter)
	plain := m.grid().plain()
	if !strings.Contains(plain, "3 after cleaning-5") || strings.Contains(plain, "wake on demand") {
		t.Fatalf("Waiting does not fold its group:\n%s", plain)
	}
	if !strings.Contains(plain, "code-intel-3 install and doctor") {
		t.Fatalf("a lone waiting task is not shown itself:\n%s", plain)
	}
	m.lists.now.Select(nowGroupKey + "cleaning-5")
	m = keys(t, m, kEnter)
	plain = m.grid().plain()
	for _, want := range []string{"cleaning-6-wake wake on demand", "cleaning-7-autopark auto-park", "cleaning-8-retire retire by rule"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the open group lacks %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "Cleaning up agents step") {
		t.Errorf("the repeated task name is still on the row:\n%s", plain)
	}
	for _, w := range []int{80, 120, 160} {
		n := nowReadShell(t, w, 40)
		for _, r := range n.nowM.Rows {
			if r.System || r.Section == nowDone || r.Section == nowWaiting || r.Section == nowOther || r.Hidden {
				continue
			}
			if !strings.Contains(n.grid().plain(), " "+r.State+" ") {
				t.Errorf("%d cols: the state %q of %s is cut", w, r.State, r.Key)
			}
		}
	}
}

// The drawer (busmon-future step 1b §4 replaces the three lines): the last
// directive, then the reply, each under its header; the keys with w nudge
// for a Needs attention row; no id; enter closes it, i types a reply.
func TestNowDrawerThreeLines(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	m.lists.now.Select("task:acl-sync-3")
	m = keys(t, m, kEnter)
	var lines []string
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, nowDrawerKey+"task:acl-sync-3:") {
			lines = append(lines, it.Line.text())
		}
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{"master " + GlyphArrowR + " coder2", "Next: PR 3 of the acl-sync spec", "coder2 " + GlyphArrowR + " master", "approved by foureyes", "w nudge", "enter close"} {
		if !strings.Contains(all, want) {
			t.Errorf("the drawer lacks %q:\n%s", want, all)
		}
	}
	if hasIDOrSHA(all) {
		t.Errorf("the drawer shows ids:\n%s", all)
	}
	if m = keys(t, m, kEnter); m.ui.now.drawer != "" || m.rd.open() {
		t.Fatalf("enter on the open row: drawer %q page %v", m.ui.now.drawer, m.rd.open())
	}
	m.lists.now.Select("task:acl-sync-3")
	if m = keys(t, m, kEnter, 'i'); m.ui.now.drawer != "task:acl-sync-3" || m.ui.line != lineNowReply {
		t.Fatalf("enter, i on the row: drawer %q line %v", m.ui.now.drawer, m.ui.line)
	}
}

// The person's screenshot at 80, 120 and 160 columns: Waiting unfolded.
func TestNowReadableGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		m := nowReadShell(t, size[0], size[1])
		m.lists.now.Select(nowSecKey + nowWaiting.String())
		m = keys(t, m, kEnter)
		m.lists.now.Select("task:acl-sync-3")
		m.refresh()
		checkGolden(t, fmt.Sprintf("now-readable-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// The drawer's first line is the last directive even when a challenge
// came after it (the smoke: the review's challenge took its place).
func TestNowDrawerDirectiveBeforeChallenge(t *testing.T) {
	pinLocal(t)
	snap := nowReadSnap(shellNow)
	snap.cmdHistory = append(snap.cmdHistory, bus.Event{ID: msID(shellNow.Add(-time.Minute)), Kind: "cmd", Type: bus.CmdChallenge,
		From: "coder2", Target: "foureyes", Ref: msID(shellNow.Add(-4 * time.Hour)), Message: "review acl-sync-3 at fe6b306d"})
	m := keys(t, step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow}), '1')
	m.lists.now.Select("task:acl-sync-3")
	m = keys(t, m, kEnter)
	var lines []string
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, nowDrawerKey+"task:acl-sync-3:") {
			lines = append(lines, it.Line.text())
		}
	}
	all := strings.Join(lines, "\n") // the directive's entry first, the challenge after it (step 1b §4's headers)
	d, c := strings.Index(all, "Next: PR 3"), strings.Index(all, "review acl-sync-3")
	if !strings.Contains(lines[0], "master "+GlyphArrowR+" coder2") || d < 0 || c < 0 || d > c || !strings.Contains(all, "coder2 "+GlyphArrowR+" foureyes") {
		t.Fatalf("the drawer:\n%s", strings.Join(lines, "\n"))
	}
}

// busmon-agy-p1 item 4 (the person, option A): an untracked directive's row
// reads its headline, the whole text in the drawer; a row whose state says
// failed no longer repeats "dispatch failing" in its detail.
func TestNowHeadlineGoldens(t *testing.T) {
	pinLocal(t)
	snap := nowReadSnap(shellNow)
	snap.cmdHistory = append(snap.cmdHistory,
		bus.Event{ID: msID(shellNow.Add(-5 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Agent: "qa",
			Message: "qa: wake not acknowledged in 5m, escalating"},
		bus.Event{ID: msID(shellNow.Add(-10 * time.Minute)), Kind: "cmd", Type: "directive", From: "charlie", Target: "qa",
			Message: "From origin/dev, after your current reviews: re-verify each item on dev HEAD, drop or note what is already fixed, one small PR per item"})
	m := keys(t, step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow}), '1')
	m.cfg.settings.NoReplyAfter, m.cfg.settings.NoAcceptAfter = 2*time.Hour, 30*time.Minute
	m.refresh()
	plain := m.grid().plain()
	if !strings.Contains(plain, "From origin/dev, after your current reviews") || strings.Contains(plain, "re-verify each item on dev HEAD") {
		t.Errorf("the directive's row is not its headline:\n%s", plain)
	}
	if strings.Contains(plain, "dispatch failing") {
		t.Errorf("a failed row repeats dispatch failing:\n%s", plain)
	}
	checkGolden(t, "now-headline-160x45.txt", plain+"\n")
	checkGolden(t, "now-headline-160x45.ansi", m.View().Content+"\n")
}
