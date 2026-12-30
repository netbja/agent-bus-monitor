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
	var alerts []string // after the fixture's pause: master first, then the escalation
	for _, a := range m.alerts() {
		alerts = append(alerts, a.text())
	}
	if len(alerts) != 3 || !strings.Contains(alerts[1], "master is down") || !strings.Contains(alerts[2], "agentbus: no snapshot, escalating") {
		t.Fatalf("the alerts: %+v", alerts)
	}
	for _, c := range allCards(m) {
		if c.Row.Key == "master:down" || strings.HasPrefix(c.Row.Key, "esc:") {
			t.Errorf("a system alert is a card: %s", c.Row.Key)
		}
	}
	if plain := m.grid().plain(); strings.Contains(plain, "1796430070578") {
		t.Errorf("an id on screen:\n%s", plain)
	}
}

// (2) a task's card is its name, owner, plain words and its keys; no id
// or SHA on any card (busmon-kanban §4.1: the stale state is its ⚠).
func TestNowRowsInPlainWords(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 52) // 52 rows: the rows over the columns (redesign plan §4.1) take the rest
	for _, c := range allCards(m) {
		if text := cardShown(m, c.Row.Key, 60); hasIDOrSHA(text) {
			t.Errorf("card %s shows an id or a SHA:\n%s", c.Row.Key, text)
		}
	}
	acl := cardShown(m, "task:acl-sync-3", 60)
	for _, want := range []string{"acl-sync-3", "coder2", GlyphWarn} { // its two lines: the mark's ⚠ (board-v3-plan §3.2)
		if !strings.Contains(acl, want) {
			t.Errorf("acl-sync-3's card lacks %q:\n%s", want, acl)
		}
	}
	if !m.selectCardKey("task:acl-sync-3") {
		t.Fatal("no acl-sync-3 card")
	}
	m = keys(t, m)
	if pane := drawerFlat(m); !strings.Contains(pane, GlyphWarn+" no reply 3h since accept") || !strings.Contains(pane, "w nudge") { // the note and the key, in the pane
		t.Errorf("acl-sync-3's pane lacks the mark's note or w nudge:\n%s", pane)
	}
}

// (4) a review says who it waits on, and one held over 24 h stays in
// Review with its ⚠ (busmon-kanban §3.2).
func TestNowReviewRowWaitsOn(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 52)
	c, ok := m.boardCardOf("task:slow-review")
	if !ok || c.Col != boardReview || len(c.Marks) == 0 {
		t.Fatalf("slow-review: %+v", c)
	}
	m.selectCardKey("task:slow-review")
	if m = keys(t, m); !strings.Contains(drawerFlat(m), "waits reviewer-codex 5d") { // the card's words, whole in the pane (board-v3-plan §3.2)
		t.Errorf("slow-review's pane:\n%s", drawerFlat(m))
	}
}

// (5) what waits on another task is in the Queue drawer under the
// columns, "▸ Queue  4 waiting · 0 other open · 1 requested" (D§PR6,
// board-v3-plan §4, busmon-kanban §3.2 before it): its waiting and requested
// are the queued tasks; Q opens it, each queued task a row.
func TestNowWaitingGroups(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	plain := m.grid().plain()
	waiting, requested := len(queueRows(m.board, queueWaiting)), len(queueRows(m.board, queueRequested))
	line := fmt.Sprintf("Queue  %d waiting %s %d other open %s %d requested", waiting, GlyphNone, len(m.board.Other), GlyphNone, requested)
	if len(m.board.Queued) < 4 || waiting+requested != len(m.board.Queued) || !strings.Contains(plain, GlyphCardFocus+" "+line) || strings.Contains(plain, "wake on demand") {
		t.Fatalf("the Queue's line does not count the queued tasks:\n%s", plain)
	}
	m = keys(t, m, 'Q')
	for _, key := range []string{"plan:cleaning-6-wake", "plan:cleaning-7-autopark", "plan:cleaning-8-retire", "plan:code-intel-3"} {
		if !slices.ContainsFunc(m.lists.now.items, func(it ListItem) bool { return it.Key == key }) {
			t.Errorf("the open Queue lacks %s", key)
		}
	}
	if plain := m.grid().plain(); !strings.Contains(plain, GlyphCardFocus+" Queue") || !strings.Contains(plain, "wake on demand") { // open, its line stays first (D§PR6)
		t.Errorf("the open Queue:\n%s", plain)
	}
}

// The drawer (busmon-kanban PR2 replaces step 1b §4's three entries): the
// thread's last message under its header, never the older directive; the
// review; the keys with w nudge for a Needs attention row; no id; enter
// on a card with no item does nothing, i types a reply (the detail pane,
// board-redesign §3.2).
func TestNowDrawerLastMessage(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 55) // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
	m.selectCardKey("task:acl-sync-3")
	var lines []string
	for _, l := range drawerLines(m) {
		lines = append(lines, l.text())
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{"coder2 " + GlyphArrowR + " master", "approved by foureyes", "w nudge", "r reply here"} {
		if !strings.Contains(all, want) {
			t.Errorf("the drawer lacks %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "master "+GlyphArrowR+" coder2") || strings.Contains(all, "Next: PR 3 of the acl-sync spec") {
		t.Errorf("the older directive is in the drawer:\n%s", all)
	}
	if hasIDOrSHA(all) {
		t.Errorf("the drawer shows ids:\n%s", all)
	}
	if m = keys(t, m, kEnter); m.ui.now.selKey != "task:acl-sync-3" || !m.inWindow() {
		t.Fatalf("enter on a card with no item: selected %q, its window %v", m.ui.now.selKey, m.inWindow())
	}
	m = keys(t, m, kEsc)
	if m = keys(t, m, 'r'); m.ui.now.selKey != "task:acl-sync-3" || m.ui.line != lineNowReply {
		t.Fatalf("r on the card: selected %q line %v", m.ui.now.selKey, m.ui.line)
	}
	m = keys(t, m, kEsc)
	if m = keys(t, m, 'i'); m.ui.now.selKey != "task:acl-sync-3" || m.ui.line != lineMessage {
		t.Fatalf("i on the card stays the input line (board-redesign B): selected %q line %v", m.ui.now.selKey, m.ui.line)
	}
}

// The person's screenshot at 80, 120 and 160 columns: the Queue open.
func TestNowReadableGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		m := nowReadShell(t, size[0], size[1])
		m = keys(t, m, 'Q') // the Queue open (board-v3-plan §4), the focus back on the columns
		m.selectCardKey("task:acl-sync-3")
		m.refresh()
		checkGolden(t, fmt.Sprintf("now-readable-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// A challenge after the directive is the last message: the drawer shows
// it, its header coder2 → foureyes (busmon-kanban PR2: the newest entry,
// no longer the directive first).
func TestNowDrawerShowsTheNewestChallenge(t *testing.T) {
	pinLocal(t)
	snap := nowReadSnap(shellNow)
	snap.cmdHistory = append(snap.cmdHistory, bus.Event{ID: msID(shellNow.Add(-time.Minute)), Kind: "cmd", Type: bus.CmdChallenge,
		From: "coder2", Target: "foureyes", Ref: msID(shellNow.Add(-4 * time.Hour)), Message: "review acl-sync-3 at fe6b306d"})
	m := keys(t, step(t, fixtureShell(t, 160, 55), pollMsg{snap: snap, at: shellNow}), '1') // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
	m.selectCardKey("task:acl-sync-3")
	var lines []string
	for _, l := range drawerLines(m) {
		lines = append(lines, l.text())
	}
	all := strings.Join(lines, "\n")
	if !strings.Contains(all, "coder2 "+GlyphArrowR+" foureyes "+GlyphNone+" 1m") || !strings.Contains(all, "review acl-sync-3") || strings.Contains(all, "Next: PR 3") {
		t.Fatalf("the drawer:\n%s", all)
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
	headline := false
	for _, c := range allCards(m) {
		headline = headline || strings.HasPrefix(c.Row.Subject, "From origin/dev, after your current reviews")
	}
	if !headline || strings.Contains(plain, "re-verify each item on dev HEAD") {
		t.Errorf("the directive's card is not its headline:\n%s", plain)
	}
	if strings.Contains(plain, "dispatch failing") {
		t.Errorf("a failed row repeats dispatch failing:\n%s", plain)
	}
	checkGolden(t, "now-headline-160x45.txt", plain+"\n")
	checkGolden(t, "now-headline-160x45.ansi", m.View().Content+"\n")
}
