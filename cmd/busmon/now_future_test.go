package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// busmon-future §13 step 1: the alert line, master's line, the Flow line,
// m on Now, one row per task (§3, §4.1, §4.2 without the promotion row,
// §4.4, §5).

// §4.4: a task with a blocked request, an open gate and a merge-ready item
// is one row, in Needs you; without the merge item, one row in Needs
// attention. No row key appears twice.
func TestNowFutureOneRowPerTask(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.requests = []request{{Task: "ship-it", Owner: "coder", State: "blocked", Tracked: true, From: "master", Target: "coder",
		Created: now.Add(-3 * time.Hour), BlockedReason: "waits for CI"}}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-20 * time.Minute)): bus.FormatGateMeta("coder", "ship-it", "review ship-it")}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 7, Head: strings.Repeat("a", 40), Branch: "coder/ship-it", Title: "Ship it",
		Subjects: []string{"ship-it"}, Mergeable: true, ApprovedAt: now.Add(-time.Hour).UnixMilli()}}}
	unique := func(m nowModel) {
		t.Helper()
		seen := map[string]bool{}
		for _, r := range m.Rows {
			if seen[r.Key] {
				t.Errorf("row %s twice", r.Key)
			}
			seen[r.Key] = true
		}
	}
	m := nowOf(grouped(in))
	unique(m)
	if r := nowRowOf(t, m, "task:ship-it"); rowCount(m, "task:ship-it") != 1 || r.Section != nowNeedsYou {
		t.Fatalf("with the merge item: %d rows, section %v", rowCount(m, "task:ship-it"), r.Section)
	}
	in.merge = bus.MergeQueueRecord{}
	m = nowOf(grouped(in))
	unique(m)
	if r := nowRowOf(t, m, "task:ship-it"); rowCount(m, "task:ship-it") != 1 || r.Section != nowAttention {
		t.Fatalf("without the merge item: %d rows, section %v", rowCount(m, "task:ship-it"), r.Section)
	}
}

// §4.2: a merge-ready PR's row says its title and approvals in words; an
// ask's row quotes its question; a report sent --needs is a Needs you row
// of its own; the plan draft waiting for the typed yes is plan-draft:<v>.
func TestNowFutureNeedsYouRows(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.requests = []request{{Task: "sound-fix", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-time.Hour)}}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 9, Head: strings.Repeat("b", 40), Branch: "coder/sound-fix", Title: "Volume 0-100",
		Subjects: []string{"sound-fix"}, Mergeable: true, Approvers: []string{"foureyes", "reviewer-codex", "security"}, ApprovedAt: now.UnixMilli()}}}
	in.asks = []bus.Ask{
		{ID: "a1", From: "master", Title: "fence", State: "open", CreatedAt: now.UnixMilli(), Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{Question: "Hide the secrets later?"}}}},
		{ID: "a2", From: "architect", Title: "plan v0.37", State: "open", CreatedAt: now.UnixMilli(), Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "plan-draft", Question: "Load plan v0.37?"}}}},
	}
	in.draft = &bus.PlanDraft{Plan: "v0.37", Ask: "a2", QID: "plan-draft"}
	in.forYou = []attentionItem{{Rank: rankReport, Key: "report:1796000000000-0", Agent: "docs", Text: "Which order for the notes?\nmore", At: now, Needs: bus.NeedsAnswer}}
	m := nowOf(grouped(in))
	for key, want := range map[string]string{
		"task:sound-fix":         "Volume 0-100: ready to merge, 3 approvals",
		"ask:a1":                 `asks you: "Hide the secrets later?"`,
		"plan-draft:v0.37":       "plan v0.37 draft waits your typed yes",
		"report:1796000000000-0": "docs needs you: Which order for the notes?",
	} {
		r := nowRowOf(t, m, key)
		if r.Section != nowNeedsYou || r.Phrase != want {
			t.Errorf("%s: section %v phrase %q, want Needs you %q", key, r.Section, r.Phrase, want)
		}
	}
	if rowCount(m, "ask:a2") != 0 {
		t.Error("the draft's ask is a row of its own beside plan-draft")
	}
	if r := nowRowOf(t, m, "task:sound-fix"); len(r.Actions) == 0 || r.Actions[0] != "m merge" {
		t.Errorf("the merge row's actions: %q", r.Actions)
	}
}

// §5: the Flow counts on a fixture with each stage, and a reviewer at 4
// gates and one whose oldest gate is 61 minutes old: both marked, first.
func TestNowFutureFlowCounts(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.requests = []request{
		{Task: "building", Owner: "coder", State: "accepted", Tracked: true, From: "master", Target: "coder", Created: now.Add(-time.Hour)},
		{Task: "in-review", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-time.Hour)},
		{Task: "ready", Owner: "coder2", State: "review", Tracked: true, From: "master", Target: "coder2", Created: now.Add(-time.Hour)},
		{Task: "stuck", Owner: "coder2", State: "blocked", Tracked: true, From: "master", Target: "coder2", Created: now.Add(-time.Hour), BlockedReason: "CI"},
		{Task: "closed", Owner: "coder", State: "done", Tracked: true, From: "master", Target: "coder", Created: now.Add(-time.Hour)},
	}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 3, Head: strings.Repeat("c", 40), Branch: "coder2/ready", Subjects: []string{"ready"}, Mergeable: true}}}
	gates := map[string]string{}
	for i := range 4 {
		gates[msID(now.Add(-time.Duration(10+i)*time.Minute))] = bus.FormatGateMeta("coder", "in-review", "review")
	}
	in.agents["foureyes"].gates = gates
	in.agents["reviewer-codex"] = &agentState{state: "idle", lastSeen: now, gates: map[string]string{
		msID(now.Add(-61 * time.Minute)): bus.FormatGateMeta("coder", "in-review", "review")}}
	in.agents["security"] = &agentState{state: "idle", lastSeen: now, gates: map[string]string{
		msID(now.Add(-5 * time.Minute)): bus.FormatGateMeta("coder", "in-review", "review")}}
	f := nowOf(grouped(in)).Flow
	// review counts an open gate between agents, never the board's word
	// alone: "ready" is review on the board with no gate (the live board
	// held 7 such, merged or dead for days, and no gate open).
	if f.Build != 1 || f.Review != 1 || f.MergeReady != 1 || f.Blocked != 1 {
		t.Fatalf("flow %+v, want build 1 review 1 merge-ready 1 blocked 1", f)
	}
	var got []string
	for _, r := range f.Reviewers {
		got = append(got, fmt.Sprintf("%s %d %v", r.Name, r.Open, r.Warn))
	}
	if want := []string{"foureyes 4 true", "reviewer-codex 1 true", "security 1 false"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("reviewers %q, want %q", got, want)
	}
	line := flowLine(f, 160).text()
	for _, w := range []string{"build 1", "review 1", "merge-ready 1", "blocked 1", "foureyes 4 " + GlyphWarn + " 13m", "reviewer-codex 1 " + GlyphWarn + " 1h", "security 1"} {
		if !strings.Contains(line, w) {
			t.Errorf("the Flow line lacks %q: %q", w, line)
		}
	}
	if narrow := flowLine(f, 90).text(); strings.Contains(narrow, "reviews") || !strings.Contains(narrow, "merge-ready 1") {
		t.Errorf("below 100 columns the reviews part goes first: %q", narrow)
	}
	if tiny := flowLine(f, 40).text(); Width(tiny) > 40 || !strings.Contains(tiny, "m 1") {
		t.Errorf("at 40 columns the stage words shorten: %q", tiny)
	}
	// A gate the person opened, or one holding the person, is no reviewer's queue.
	in.agents["security"].gates = map[string]string{msID(now.Add(-5 * time.Minute)): bus.FormatGateMeta(nowSelf, "in-review", "review")}
	for _, r := range nowOf(grouped(in)).Flow.Reviewers {
		if r.Name == "security" {
			t.Errorf("a gate the person opened counts in security's queue")
		}
	}
}

// futureSnap is the fixture with every alert of §3's table.
func futureSnap(now time.Time) snapshot {
	s := nowSnap(now)
	ms := now.UnixMilli()
	s.pause = &bus.PauseRecord{By: "dana", At: now.Add(-time.Hour).UnixMilli()}
	delete(s.agents, s.pilot) // master is down
	s.guardianNow = now
	s.guardianHealth = map[string]guardian.Record{
		"holder-draining": {ID: "holder-draining", Status: guardian.Warn, Detail: "build v0.35: 4 terminal(s), draining for 6h", ObservedAt: ms, Since: now.Add(-6 * time.Hour).UnixMilli()},
		"team-stall":      {ID: "team-stall", Status: guardian.Warn, Reason: "waiting-person", Detail: "the team waits on your task", ObservedAt: ms, Since: now.Add(-20 * time.Minute).UnixMilli()},
		"clear-stall":     {ID: "clear-stall", Status: guardian.Warn, Reason: "pane-focused", Detail: "coder's pane is focused", ObservedAt: ms, Since: now.Add(-10 * time.Minute).UnixMilli()},
	}
	s.cmdHistory = append(s.cmdHistory, bus.Event{ID: msID(now.Add(-30 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Agent: "ghost",
		Message: "ghost: no snapshot, escalating"})
	return s
}

// §3: the alert line is the most urgent alert, then "+N alerts (F5)"; one
// fixture row per candidate, each the line once the ones above it are gone.
func TestNowFutureAlertPrecedence(t *testing.T) {
	pinLocal(t)
	snap := futureSnap(shellNow)
	steps := []struct {
		want string
		drop func(*snapshot)
	}{
		{"PAUSED", func(s *snapshot) { s.pause = nil }},
		{"master is down", func(s *snapshot) { s.agents[s.pilot] = nowIn(shellNow).agents["master"] }},
		{"build v0.35: 4 terminal(s), draining for 6h", func(s *snapshot) { delete(s.guardianHealth, "holder-draining") }},
		{"stall " + GlyphNone + " the team waits on your task", func(s *snapshot) { delete(s.guardianHealth, "team-stall") }},
		{"clear " + GlyphNone + " coder's pane is focused", func(s *snapshot) { delete(s.guardianHealth, "clear-stall") }},
		{"ghost: no snapshot, escalating", nil},
	}
	for i, st := range steps {
		m := fixtureShell(t, 160, 45)
		m = step(t, m, pollMsg{snap: snap, at: shellNow})
		lines := m.alerts()
		if len(lines) != len(steps)-i {
			t.Fatalf("step %d: %d alerts, want %d", i, len(lines), len(steps)-i)
		}
		text := m.alertLine(160).text()
		if !strings.Contains(text, st.want) {
			t.Errorf("step %d: %q, want %q first", i, text, st.want)
		}
		more := "+" + textfmt.Count(len(steps)-i-1, "alert") + " (F5)"
		if i < len(steps)-1 && !strings.Contains(text, more) {
			t.Errorf("step %d: %q lacks %q", i, text, more)
		}
		if i == len(steps)-1 && strings.Contains(text, "alerts (F5)") {
			t.Errorf("one alert says a count: %q", text)
		}
		if st.want == "build v0.35: 4 terminal(s), draining for 6h" && !strings.Contains(text, "/ drain "+GlyphNone+" F5") {
			t.Errorf("the holder alert does not say where the drain is: %q", text)
		}
		if i == 2 && !strings.Contains(m.grid().plain(), "draining for 6h") {
			t.Errorf("the alert line is not on screen:\n%s", m.grid().plain())
		}
		if st.drop != nil {
			st.drop(&snap)
		}
	}
	// Now's own red health line is gone: its rows are the banner's.
	m := step(t, fixtureShell(t, 160, 45), pollMsg{snap: futureSnap(shellNow), at: shellNow})
	m = keys(t, m, '1')
	if _, ok := m.boardCardOf("health"); ok {
		t.Fatal("the Board draws its own health card")
	}
}

// The holder's Detail is the dispatcher's: drawn through Preview (security N5).
func TestNowFutureAlertIsPreviewed(t *testing.T) {
	pinLocal(t)
	snap := nowSnap(shellNow)
	snap.pause = nil
	snap.guardianNow = shellNow
	snap.guardianHealth = map[string]guardian.Record{"holder-draining": {ID: "holder-draining", Status: guardian.Fail,
		Detail: "build v0.35\x1b[31m: 2 terminal(s)‮", ObservedAt: shellNow.UnixMilli(), Since: shellNow.Add(-time.Hour).UnixMilli()}}
	m := step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow})
	if text := m.alertLine(160).text(); strings.ContainsAny(text, "\x1b‮") || !strings.Contains(text, "build v0.35") {
		t.Fatalf("the alert line: %q", text)
	}
}

// §4.1: master's line from a reply to the person, a report --to the person
// and an ask; the dot while unread; c opens the chat on master and clears it.
func TestNowFutureMasterLine(t *testing.T) {
	pinLocal(t)
	at := func(ms int64) string {
		return fmt.Sprintf("%d-0", shellNow.Add(-time.Duration(ms)*time.Millisecond).UnixMilli())
	}
	cases := []struct {
		name string
		ev   bus.Event
		want string
	}{
		{"reply", bus.Event{Kind: "cmd", ID: at(5000), Type: bus.CmdReply, From: "master", Target: nowSelf, Message: "One PR left to merge.\nsecond line"}, "One PR left to merge."},
		{"report", bus.Event{Kind: "report", ID: at(4000), Agent: "master", RKind: "note", To: nowSelf, Message: "Quota back Tuesday."}, "Quota back Tuesday."},
		{"ask", bus.Event{Kind: "cmd", ID: at(3000), Type: bus.CmdAsk, From: "master", Target: nowSelf, Message: "Sample 60 or all 253?"}, "Sample 60 or all 253?"},
		// busmon-agy-p2-6: a markdown heading reads as its text, flattened or not
		{"heading", bus.Event{Kind: "cmd", ID: at(3000), Type: bus.CmdReply, From: "master", Target: nowSelf, Message: "## Fait - Eta 3 merged"}, `"Fait - Eta 3 merged"`},
		{"heading lines", bus.Event{Kind: "cmd", ID: at(3000), Type: bus.CmdReply, From: "master", Target: nowSelf, Message: "### Fait\n- second line"}, `"Fait"`},
		{"not a heading", bus.Event{Kind: "cmd", ID: at(3000), Type: bus.CmdReply, From: "master", Target: nowSelf, Message: "#1076 delivered"}, `"#1076 delivered"`},
	}
	for _, c := range cases {
		m := shellWith(t, 160, 45, shellConfig{w: &fakeWriter{}}, false)
		m = step(t, m, pollMsg{snap: nowSnap(shellNow), at: shellNow})
		m = step(t, m, tailMsg{events: []bus.Event{
			{Kind: "cmd", ID: at(9000), Type: bus.CmdReply, From: "coder", Target: nowSelf, Message: "not master's"}, c.ev}})
		line := m.masterLine(160).text()
		if !strings.Contains(line, "master") || !strings.Contains(line, c.want) || strings.Contains(line, "second line") || strings.Contains(line, "not master's") {
			t.Errorf("%s: %q, want master's %q", c.name, line, c.want)
		}
		if !strings.Contains(line, GlyphDotFull) {
			t.Errorf("%s: no unread dot: %q", c.name, line)
		}
		if !strings.Contains(keys(t, m, '2').grid().plain(), c.want) { // the Plan's: the Board has none (busmon-kanban §4.1)
			t.Errorf("%s: master's line is not on screen", c.name)
		}
		m = keys(t, m, '1')
		m = press(t, m, 'c')
		if m.ui.compose == nil || m.ui.compose.to.value() != "@master" {
			t.Errorf("%s: c opened no chat to master: %+v", c.name, m.ui.compose)
		}
		if line := m.masterLine(160).text(); strings.Contains(line, GlyphDotFull) {
			t.Errorf("%s: the dot stays after c: %q", c.name, line)
		}
	}
	// The questions: every open ask to the person.
	snap := nowSnap(shellNow)
	snap.asks = []bus.Ask{{ID: "q1", From: "master", State: "open", Questions: []bus.AskQuestionState{{}}}, {ID: "q2", From: "docs", State: "open", Questions: []bus.AskQuestionState{{}}}}
	m := step(t, shellWith(t, 160, 45, shellConfig{w: &fakeWriter{}}, false), pollMsg{snap: snap, at: shellNow})
	if line := m.masterLine(160).text(); !strings.Contains(line, "2 questions") {
		t.Errorf("questions: %q", line)
	}
	delete(snap.agents, snap.pilot)
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	if line := m.masterLine(160).text(); !strings.Contains(line, "master down") {
		t.Errorf("master down: %q", line)
	}
}

// §4.2: m on a Now merge row opens the typed-yes dialog; on another row it
// only flashes.
func TestNowFutureMergeKey(t *testing.T) {
	pinLocal(t)
	snap := nowSnap(shellNow)
	head := strings.Repeat("d", 40)
	snap.board["merge-me"] = bus.BoardEntry{Owner: "coder", State: "review", Updated: shellNow.Unix(),
		Request: &bus.RequestInfo{ID: msID(shellNow.Add(-time.Hour)), From: "master", Target: "coder", CreatedAt: shellNow.Add(-time.Hour).UnixMilli()}}
	snap.requests = boardRequests(snap.board)
	snap.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{ // an older PR of the task, not ready, listed first: m takes the ready one
		{Number: 3, Head: strings.Repeat("e", 40), Branch: "coder/merge-me-old", Title: "Merge me (old)", Subjects: []string{"merge-me"}, Reasons: []string{"CI red"}},
		{Number: 4, Head: head, Branch: "coder/merge-me", Title: "Merge me", Subjects: []string{"merge-me"}, Mergeable: true}}}
	snap.mergeQRead = true
	m := step(t, nowShell(t, 160, 45), pollMsg{snap: snap, at: shellNow})
	m.cfg.getenv = func(string) string { return "" } // the person's own shell: no agent runs this busmon
	m.cfg.ancestor = func(context.Context) (string, error) { return "", nil }
	m = keys(t, m, '1')
	m.selectCardKey("task:merge-me")
	m = press(t, m, 'm')
	if m.ui.merge == nil || m.ui.merge.it.Head != head {
		t.Fatalf("m on the merge row opened no merge dialog (flash %q)", m.ui.flash)
	}
	m = keys(t, m, kEsc)
	m.ui.merge = nil
	for _, r := range m.nowM.Rows {
		if r.Key != "task:merge-me" && !r.System {
			m.selectCardKey(r.Key)
			break
		}
	}
	m = press(t, m, 'm')
	if m.ui.merge != nil || !strings.Contains(m.ui.flash, "m:") {
		t.Fatalf("m on another row: dialog %v flash %q", m.ui.merge != nil, m.ui.flash)
	}
}

// The three sizes, the fixture with every alert and a merge row.
func TestNowFutureGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		snap := futureSnap(shellNow)
		snap.pause = nil
		snap.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 4, Head: strings.Repeat("d", 40), Branch: "coder/x", Title: "x", Mergeable: true}}}
		m := step(t, fixtureShell(t, size[0], size[1]), pollMsg{snap: snap, at: shellNow})
		m = keys(t, m, '1')
		checkGolden(t, fmt.Sprintf("now-future-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// busmon-agy-p2-6: Activity already lists master's words, so its tab draws no
// pinned master line; the Board neither (busmon-kanban §4.1: master's
// question is a For you card); the Plan keeps it.
func TestMasterLineNotOnActivity(t *testing.T) {
	pinLocal(t)
	id := fmt.Sprintf("%d-0", shellNow.Add(-5*time.Second).UnixMilli())
	m := shellWith(t, 160, 45, shellConfig{w: &fakeWriter{}}, false)
	m = step(t, m, pollMsg{snap: nowSnap(shellNow), at: shellNow})
	m = step(t, m, tailMsg{events: []bus.Event{{Kind: "cmd", ID: id, Type: bus.CmdReply, From: "master", Target: nowSelf, Message: "Seven PRs wait on you."}}})
	for i, tab := range lowerTabs {
		m = keys(t, m, rune('1'+i))
		screen := m.grid().plain()
		pinned := false
		for _, l := range m.lists.of(tab).fixed {
			pinned = pinned || strings.Contains(l.text(), "c chat")
		}
		if want := tab == PanelPlan; pinned != want {
			t.Errorf("%s: pinned master line %v, want %v", panelNames[tab], pinned, want)
		}
		if tab == PanelActivity && strings.Count(screen, "Seven PRs wait on you.") != 1 {
			t.Errorf("Activity shows master's words %d times, want once (its row):\n%s", strings.Count(screen, "Seven PRs wait on you."), screen)
		}
	}
}

// headingStripped drops one to six #, then a space; nothing else.
func TestHeadingStripped(t *testing.T) {
	for in, want := range map[string]string{
		"## Fait": "Fait", "# a": "a", "###### six": "six", "####### seven": "####### seven",
		"#1076 delivered": "#1076 delivered", "##": "##", "plain": "plain", "## ": "",
	} {
		if got := headingStripped(in); got != want {
			t.Errorf("headingStripped(%q) = %q, want %q", in, got, want)
		}
	}
}
