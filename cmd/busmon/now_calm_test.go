package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

// busmon-future step 1b, the person's directive after using step 1 live:
// a quiet alert line, room to breathe, headings, one line per task, same-
// cause groups in Needs attention, the columns task · state · detail ·
// owner · age, his colour rule, master's line cut at 80, a violet frame.

func calmShell(t *testing.T, w, h int, edit func(*snapshot)) Model {
	t.Helper()
	snap := nowSnap(shellNow)
	if edit != nil {
		edit(&snap)
	}
	m := step(t, shellWith(t, w, h, shellConfig{w: &fakeWriter{}}, false), pollMsg{snap: snap, at: shellNow})
	return keys(t, m, '1')
}

// §1: only the glyph carries the colour, amber for warn and red for fail;
// the words in ink, not bold; "· / drain · F5" and "+N alerts (F5)" dim.
func TestCalmAlertLine(t *testing.T) {
	pinLocal(t)
	for _, st := range []guardian.Status{guardian.Warn, guardian.Fail} {
		m := calmShell(t, 160, 45, func(s *snapshot) {
			s.pause = nil
			s.guardianNow = shellNow
			s.guardianHealth = map[string]guardian.Record{
				"holder-draining": {ID: "holder-draining", Status: st, Detail: "27 terminals still on old build v0.35.0\nan older holder still holds agents: build v0.35.0-2-g1: 27 terminal(s), draining for 3d",
					ObservedAt: shellNow.UnixMilli(), Since: shellNow.Add(-72 * time.Hour).UnixMilli()},
				"team-stall": {ID: "team-stall", Status: guardian.Warn, Reason: "waiting-person", Detail: "the team waits", ObservedAt: shellNow.UnixMilli(), Since: shellNow.UnixMilli()},
			}
		})
		l := m.alertLine(160)
		if got := strings.TrimSpace(l.text()); !strings.HasPrefix(got, GlyphWarn+" 27 terminals still on old build v0.35.0 "+GlyphNone+" 3d "+GlyphNone+" /drain "+GlyphNone+" F5") || strings.Contains(got, "an older holder") {
			t.Fatalf("%s: %q", st, got)
		}
		want := RoleAttention
		if st == guardian.Fail {
			want = RoleError
		}
		for _, sg := range l {
			switch {
			case strings.Contains(sg.Text, GlyphWarn):
				if sg.Role != want {
					t.Errorf("%s: the glyph is %v, want %v", st, sg.Role, want)
				}
			case strings.Contains(sg.Text, "27 terminals"):
				if sg.Role != RoleText || sg.Bold {
					t.Errorf("%s: the words are %v bold %v, want plain ink", st, sg.Role, sg.Bold)
				}
			case strings.Contains(sg.Text, "/drain"), strings.Contains(sg.Text, "alert"):
				if sg.Role != RoleDim {
					t.Errorf("%s: %q is %v, want dim", st, sg.Text, sg.Role)
				}
			}
		}
		if !strings.Contains(l.text(), "+1 alert (F5)") {
			t.Errorf("%s: no count: %q", st, l.text())
		}
	}
}

// §4: one line per task, the drawer's lines in the detail pane on the
// selected card (board-redesign §3.2): each entry a dim header (from → to ·
// age, the person "you") and at most 2 lines of text, at most 3 entries; the
// row's keys in the inspector's What to do (board-plan-chat-r3 §1.2); enter
// on a card with no item does nothing.
func TestCalmDrawer(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 55) // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
	m.selectCardKey("task:acl-sync-3")
	lines := drawerLines(m)
	if len(lines) < 4 {
		t.Fatalf("the drawer: %d lines", len(lines))
	}
	headers := 0
	for _, l := range lines {
		if strings.Contains(l.text(), GlyphArrowR) && strings.Contains(l.text(), GlyphNone) && strings.Contains(l.text(), "master") {
			headers++
			if l[len(l)-1].Role != RoleDim {
				t.Errorf("an entry header not dim: %q", l.text())
			}
		}
	}
	if headers == 0 || headers > 3 {
		t.Errorf("%d entry headers", headers)
	}
	// The keys in What to do (board-plan-chat-r3 §1.2), wrapped at their separators in the box: every key shown.
	var texts []string
	for _, l := range lines {
		texts = append(texts, l.text())
	}
	if keysLines := todoOf(texts); !strings.Contains(keysLines, "c reply") ||
		!strings.Contains(keysLines, "v page") || strings.Contains(keysLines, "enter") || strings.Contains(keysLines, GlyphEllipsis) {
		t.Errorf("keys lines %q, want them whole", keysLines)
	}
	if m = keys(t, m, kEnter); m.ui.now.selKey != "task:acl-sync-3" || !m.inWindow() {
		t.Fatalf("enter on a card with no item: selected %q, its window %v", m.ui.now.selKey, m.inWindow())
	}
	m = keys(t, m, kEsc)
	m.selectCardKey("task:acl-sync-3")
	if m = keys(t, m, 'v'); m.rd.top() == nil || m.rd.top().kind != ovRequest {
		t.Fatalf("v: page %+v", m.rd.top())
	}
}

// §4: an entry's header names the person "you".
func TestCalmDrawerYou(t *testing.T) {
	if got := drawerFrom(nowSelf, nowSelf); got != "you" {
		t.Fatalf("%q", got)
	}
	if got := drawerFrom("coder", nowSelf); got != "coder" {
		t.Fatalf("%q", got)
	}
}

// board-plan-chat-r3 §1.1: three or more cards of one column and one cause
// word fold under one group line, owner-free: security's four and
// quota-fix, "▸ blocked  5"; enter unfolds; keys unique; w nudges a
// member's owner, never a group of two owners.
func TestCalmAttentionGroups(t *testing.T) {
	pinLocal(t)
	m := calmShell(t, 160, 45, func(s *snapshot) {
		for i := range 4 {
			task := fmt.Sprintf("sec-%d", i)
			s.board[task] = bus.BoardEntry{Owner: "security", State: "blocked", Updated: shellNow.Add(-time.Duration(i+1) * time.Hour).Unix(),
				Request: &bus.RequestInfo{ID: msID(shellNow.Add(-5 * time.Hour)), From: "master", Target: "security", CreatedAt: shellNow.Add(-5 * time.Hour).UnixMilli(),
					BlockedReason: fmt.Sprintf("dispatch failing %d", i)}}
		}
		s.requests = boardRequests(s.board)
	})
	group := nowGroupKey + boardGroupID(boardBlocked, "blocked")
	if !m.selectCardKey(group) || m.ui.now.col != boardBlocked {
		t.Fatalf("no group card %q in Blocked (column %v): %+v", group, m.ui.now.col, m.board.Cols[boardBlocked])
	}
	var groupItem *ListItem
	seen := map[string]bool{}
	for i, it := range m.lists.now.items {
		if it.Key != "" && seen[it.Key] {
			t.Errorf("key %q twice", it.Key)
		}
		seen[it.Key] = true
		if it.Key == group {
			groupItem = &m.lists.now.items[i]
		}
		if strings.HasPrefix(it.Key, "task:sec-") {
			t.Errorf("a grouped card is drawn folded: %q", it.Key)
		}
	}
	if groupItem == nil || !strings.Contains(groupItem.Line.text(), GlyphCardFocus+" blocked  5") {
		t.Fatalf("no group card %q: %+v", group, groupItem)
	}
	if seen["task:quota-fix"] {
		t.Error("qa's quota-fix, blocked too, is drawn beside the group: the key is owner-free")
	}
	m.selectCardKey(group)
	m = keys(t, m, kEnter)
	n := 0
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, "task:sec-") || it.Key == "task:quota-fix" {
			n++
		}
	}
	if n != 5 {
		t.Fatalf("enter unfolded %d cards", n)
	}
	m.selectCardKey("task:sec-0")
	n2 := press(t, m, 'w')
	if c := n2.ui.compose; c == nil || c.to.value() != "@security" || !strings.HasPrefix(c.area.value(), "nudge: ") {
		t.Fatalf("w on a member card: %+v", c)
	}
	m.selectCardKey(group)
	if c := press(t, m, 'w').ui.compose; c != nil && strings.HasPrefix(c.area.value(), "nudge: ") {
		t.Fatalf("w on a group of two owners nudged %q", c.to.value())
	}
}

// w on a group of one owner's cards nudges that owner (the other path of
// nowNudge's owner rule).
func TestCalmOneOwnerGroupNudges(t *testing.T) {
	pinLocal(t)
	m := calmShell(t, 160, 45, func(s *snapshot) {
		delete(s.board, "quota-fix")
		for i := range 3 {
			task := fmt.Sprintf("sec-%d", i)
			s.board[task] = bus.BoardEntry{Owner: "security", State: "blocked", Updated: shellNow.Add(-time.Duration(i+1) * time.Hour).Unix(),
				Request: &bus.RequestInfo{ID: msID(shellNow.Add(-5 * time.Hour)), From: "master", Target: "security", CreatedAt: shellNow.Add(-5 * time.Hour).UnixMilli(),
					BlockedReason: fmt.Sprintf("dispatch failing %d", i)}}
		}
		s.requests = boardRequests(s.board)
	})
	group := nowGroupKey + boardGroupID(boardBlocked, "blocked")
	if !m.selectCardKey(group) {
		t.Fatalf("no group %q: %+v", group, m.board.Cols[boardBlocked])
	}
	m = press(t, m, 'w')
	if c := m.ui.compose; c == nil || c.to.value() != "@security" || !strings.HasPrefix(c.area.value(), "nudge: ") {
		t.Fatalf("w on security's group: %+v", c)
	}
}

// §6: the detail is empty when the phrase only restates the state, trimmed
// when it starts by restating it.
func TestPhraseRestates(t *testing.T) {
	for _, c := range []struct{ state, phrase, want string }{
		{"review", "in review", ""},
		{"review 1/2", "in review", ""},
		{"accepted", "working", ""},
		{"accepted", "working, accepted 3m ago", "accepted 3m ago"},
		{"blocked", "blocked", ""},
		{"blocked", "blocked: waits for CI", "waits for CI"},
		{"ask", "asks you", ""},
		{"ask", `asks you: "Ship it?"`, `"Ship it?"`},
		{"wait", "waits on you", ""},
		{"merge", "ready to merge", "ready"},
		{"merge", "x: ready to merge, 3 approvals", "x: ready to merge, 3 approvals"},
		{"queued", "queued for coder", "for coder"},
		// busmon-agy-p1 item 4: the state already says failed
		{"failed", "dispatch failing: no snapshot", "no snapshot"},
		{"failed", "dispatch failing", ""},
	} {
		if got := nowDetail(c.state, c.phrase); got != c.want {
			t.Errorf("nowDetail(%q, %q) = %q, want %q", c.state, c.phrase, got, c.want)
		}
	}
}

// §7's violet frame is now Agents' blue (the person, 2026-12-16).
func TestCalmColours(t *testing.T) {
	if panelHue[PanelNow] != RoleAccent {
		t.Errorf("the Board frame is %v, want Agents' blue (RoleAccent)", panelHue[PanelNow])
	}
}

// §8: master's words cut at 80 cells on a word boundary, "2 questions ·
// c chat" right-aligned.
func TestCalmMasterLine(t *testing.T) {
	pinLocal(t)
	long := strings.Repeat("alphabets ", 20) // 10 cells a word: 80 cells end inside one
	m := calmShell(t, 160, 45, func(s *snapshot) {
		s.asks = []bus.Ask{{ID: "q1", State: "open", Questions: []bus.AskQuestionState{{}}}, {ID: "q2", State: "open", Questions: []bus.AskQuestionState{{}}}}
	})
	m = step(t, m, tailMsg{events: []bus.Event{{Kind: "cmd", ID: fmt.Sprintf("%d-0", shellNow.Add(-time.Minute).UnixMilli()), Type: bus.CmdReply, From: "master", Target: nowSelf, Message: long}}})
	l := m.masterLine(150)
	text := l.text()
	open, close := strings.Index(text, `"`), strings.LastIndex(text, `"`)
	quoted := text[open+1 : close]
	if Width(quoted) > 80 || !strings.HasSuffix(quoted, GlyphEllipsis) {
		t.Fatalf("quote %q (%d cells)", quoted, Width(quoted))
	}
	for _, w := range strings.Fields(strings.TrimSuffix(quoted, GlyphEllipsis)) {
		if w != "alphabets" {
			t.Fatalf("cut mid-word: %q in %q", w, quoted)
		}
	}
	if !strings.HasSuffix(strings.TrimRight(text, " "), "2 questions "+GlyphNone+" c chat") || Width(text) != 150 || strings.HasSuffix(text, " ") {
		t.Fatalf("right part %q", text)
	}
	// c is the chat on every tab (busmon-future-2, Q2):
	// the line says so on Plan too, and on the screen (reviewer-codex).
	m = keys(t, m, '2')
	if m.layout.Active != PanelPlan {
		t.Fatalf("on %v, not Plan", m.layout.Active)
	}
	if text := m.masterLine(150).text(); !strings.HasSuffix(strings.TrimRight(text, " "), "2 questions "+GlyphNone+" c chat") {
		t.Fatalf("Plan's master line %q", text)
	}
	if !strings.Contains(m.grid().plain(), "2 questions "+GlyphNone+" c chat") {
		t.Fatalf("Plan's screen lacks c chat:\n%s", m.grid().plain())
	}
}

// busmon-kanban PR2 (step 1b §4 cut each entry to two lines): an entry
// older than the last message is not in the drawer at all.
func TestCalmDrawerOnlyTheLastMessage(t *testing.T) {
	pinLocal(t)
	snap := nowReadSnap(shellNow)
	for i, e := range snap.cmdHistory {
		if e.Type == "directive" && e.Target == "coder2" {
			snap.cmdHistory[i].Message = strings.Repeat("a long directive line that wraps ", 30)
		}
	}
	m := keys(t, step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow}), '1')
	m.selectCardKey("task:acl-sync-3")
	text := 0
	for _, l := range drawerLines(m) {
		if strings.Contains(l.text(), "a long directive") {
			text++
		}
	}
	if text != 0 {
		t.Fatalf("the older directive shows %d lines, want none", text)
	}
}

// c on a Now row (step 1b, spec §8.5, the drawer's "c reply"): an agent's
// row opens the chat to that agent and leaves master's line unread; a row
// with no agent to write to opens it to master, master's line read.
func TestCalmCOnARow(t *testing.T) {
	pinLocal(t)
	fresh := func() Model {
		m := calmShell(t, 160, 45, nil)
		return step(t, m, tailMsg{events: []bus.Event{{Kind: "cmd", ID: fmt.Sprintf("%d-0", shellNow.Add(-time.Minute).UnixMilli()), Type: bus.CmdReply,
			From: "master", Target: nowSelf, Message: "one PR left"}}})
	}
	m := fresh()
	if r, _ := m.nowRowByKey("task:busmon-charm-b"); r.Owner != "coder" || !nowWithAgent(r) {
		t.Fatalf("the fixture's row: owner %q actions %q", r.Owner, r.Actions)
	}
	m.selectCardKey("task:busmon-charm-b")
	m = press(t, m, 'c')
	if c := m.ui.compose; c == nil || c.to.value() != "@coder" {
		t.Fatalf("c on coder's row: %+v", c)
	}
	if !strings.Contains(m.masterLine(160).text(), GlyphUnread) {
		t.Error("c to coder read master's line")
	}
	m = fresh()
	m.lists.now.ClearSelection() // no card, so no agent to write to: every Board card of the fixture has one (board-redesign §3.1)
	other := "no card"
	m = press(t, m, 'c')
	if c := m.ui.compose; c == nil || c.to.value() != "@master" {
		t.Fatalf("c on %s (no agent): %+v", other, c)
	}
	if strings.Contains(m.masterLine(160).text(), GlyphUnread) {
		t.Error("c to master left master's line unread")
	}
}
