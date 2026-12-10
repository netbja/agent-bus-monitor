package main

import (
	"fmt"
	"slices"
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
		if got := strings.TrimSpace(l.text()); !strings.HasPrefix(got, GlyphWarn+" 27 terminals still on old build v0.35.0 "+GlyphNone+" 3d "+GlyphNone+" / drain "+GlyphNone+" F5") || strings.Contains(got, "an older holder") {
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
			case strings.Contains(sg.Text, "/ drain"), strings.Contains(sg.Text, "alert"):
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

// §2: a blank line before each section heading; never selected by j, k,
// PgDn, Home, End; all dropped first when the list does not fit.
func TestCalmBlankLines(t *testing.T) {
	pinLocal(t)
	m := calmShell(t, 160, 45, nil)
	items := m.lists.now.items
	blanks := 0
	for i, it := range items {
		if strings.HasPrefix(it.Key, nowSecKey) && (i == 0 || items[i-1].Line.text() != "" || items[i-1].Selectable) {
			t.Errorf("no blank line before %q", it.Key)
		}
		if it.Line.text() == "" && it.Selectable {
			t.Errorf("a selectable blank line at %d", i)
		}
		if it.Line.text() == "" {
			blanks++
		}
	}
	if blanks == 0 {
		t.Fatal("no blank line at 160x45")
	}
	for _, k := range []any{'j', 'j', 'k', kPgDn, kHome, kEnd, 'k', kPgUp} {
		m = keys(t, m, k)
		if sel := m.lists.now.Selected(); sel == "" {
			t.Fatalf("after %v nothing selectable is selected", k)
		}
	}
	short := calmShell(t, 80, 24, nil)
	for _, it := range short.lists.now.items {
		if it.Line.text() == "" && len(short.lists.now.items) > short.lists.now.rows() {
			t.Fatalf("a blank line kept while the list does not fit (%d items, %d rows)", len(short.lists.now.items), short.lists.now.rows())
		}
	}
}

// §3: headings bold; the count right-aligned in the age column, dim; Needs
// you in the attention role, the others in ink; folded Waiting dim.
func TestCalmHeadings(t *testing.T) {
	pinLocal(t)
	m := calmShell(t, 160, 45, nil)
	for _, it := range m.lists.now.items {
		s, ok := nowHeading(it.Key)
		if !ok {
			continue
		}
		head := it.Line[0]
		want := RoleText
		switch {
		case s == nowNeedsYou:
			want = RoleAttention
		case m.ui.now.folded(s):
			want = RoleDim
		}
		if !head.Bold || head.Role != want {
			t.Errorf("%v heading: %v bold %v, want %v bold", s, head.Role, head.Bold, want)
		}
		last := it.Line[len(it.Line)-1]
		if last.Role != RoleDim || it.Line.Width() < m.lists.now.rect.W-4-nowAgeW {
			t.Errorf("%v: the count is not right-aligned dim: %q", s, it.Line.text())
		}
	}
}

// §4: one line per task, the drawer only on enter: each entry a dim header
// (from → to · age, the person "you") and at most 2 lines of text, at most 3
// entries, then the row's keys, then a blank; enter again closes it.
func TestCalmDrawer(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 160, 45)
	if m.ui.now.drawer != "" {
		t.Fatal("a drawer opened by itself")
	}
	m.lists.now.Select("task:acl-sync-3")
	if m.ui.now.drawer != "" {
		t.Fatal("selecting opened the drawer")
	}
	m = keys(t, m, kEnter)
	var lines []Line
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, nowDrawerKey+"task:acl-sync-3:") {
			lines = append(lines, it.Line)
		}
	}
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
	keysLine, blank := lines[len(lines)-2].text(), lines[len(lines)-1].text()
	if !strings.Contains(keysLine, "enter close") || strings.TrimSpace(blank) != "" {
		t.Errorf("keys line %q, then %q", keysLine, blank)
	}
	if m = keys(t, m, kEnter); m.ui.now.drawer != "" || m.rd.open() {
		t.Fatalf("enter on the open row: drawer %q page %v", m.ui.now.drawer, m.rd.open())
	}
	m.lists.now.Select("task:acl-sync-3")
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

// §5: two or more Needs attention rows of one owner and one cause fold
// under one group line; one row stays a row; enter unfolds; keys unique.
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
	group := nowGroupKey + attentionGroup("security", "blocked")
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
			t.Errorf("a grouped row is drawn folded: %q", it.Key)
		}
	}
	if groupItem == nil || !strings.Contains(groupItem.Line.text(), "security "+GlyphNone+" 4 items") {
		t.Fatalf("no group line %q", group)
	}
	if !seen["task:quota-fix"] {
		t.Error("a single attention row was grouped")
	}
	m.lists.now.Select(group)
	m = keys(t, m, kEnter)
	n := 0
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, "task:sec-") {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("enter unfolded %d rows", n)
	}
	m.lists.now.Select(group)
	m = press(t, m, 'w')
	if c := m.ui.compose; c == nil || c.to.value() != "@security" || !strings.HasPrefix(c.area.value(), "nudge: ") {
		t.Fatalf("w on the group line: %+v", c)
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
		if restates := phraseRestates(c.state, c.phrase); restates != (c.want == "") {
			t.Errorf("phraseRestates(%q, %q) = %v", c.state, c.phrase, restates)
		}
	}
}

// §6: the columns are task, state, detail, owner, age (then stage, prio).
func TestCalmColumns(t *testing.T) {
	h := strings.Fields(nowHeader(nowColsFor(156, 160, nowWidths{subject: 20, state: 8, phrase: 30})).text())
	if len(h) < 5 || h[0] != "task" || h[1] != "state" || h[2] != "detail" || h[3] != "owner" || h[len(h)-1] != "age" {
		t.Fatalf("header %q", h)
	}
}

// §7: orange only for what waits on the person, no blue state word,
// failed and blocked in ink, waiting states dim; the frame is violet.
func TestCalmColours(t *testing.T) {
	pinLocal(t)
	m := calmShell(t, 160, 45, nil)
	state := func(key string) Role {
		r, _ := m.nowRowByKey(key)
		for _, it := range m.lists.now.items {
			if it.Key == key {
				for _, sg := range it.Line {
					if strings.TrimSpace(sg.Text) == r.State {
						return sg.Role
					}
				}
			}
		}
		t.Fatalf("no state cell on %s", key)
		return 0
	}
	for key, want := range map[string]Role{"task:quota-fix": RoleText, "task:busmon-charm-b": RoleText, "task:spec-review": RoleDim} {
		if got := state(key); got != want {
			t.Errorf("%s state %v, want %v", key, got, want)
		}
	}
	for _, it := range m.lists.now.items {
		r, ok := m.nowRowByKey(it.Key)
		if !ok {
			continue
		}
		for _, sg := range it.Line {
			if sg.Role == RoleAccent && strings.TrimSpace(sg.Text) == r.State {
				t.Errorf("%s: a blue state word", it.Key)
			}
			if sg.Role == RoleAttention && r.Section != nowNeedsYou {
				t.Errorf("%s: orange outside Needs you: %q", it.Key, sg.Text)
			}
		}
	}
	if panelHue[PanelNow] != RoleDone {
		t.Errorf("the Now frame is %v, want violet (RoleDone, Work's)", panelHue[PanelNow])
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
	// c is the chat on every tab (busmon-future-2, Q2: Plan folds on space):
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

// §4: an entry's text is at most two lines, the rest behind v.
func TestCalmDrawerTwoLines(t *testing.T) {
	pinLocal(t)
	snap := nowReadSnap(shellNow)
	for i, e := range snap.cmdHistory {
		if e.Type == "directive" && e.Target == "coder2" {
			snap.cmdHistory[i].Message = strings.Repeat("a long directive line that wraps ", 30)
		}
	}
	m := keys(t, step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow}), '1')
	m.lists.now.Select("task:acl-sync-3")
	m = keys(t, m, kEnter)
	text := 0
	for _, it := range m.lists.now.items {
		if strings.HasPrefix(it.Key, nowDrawerKey+"task:acl-sync-3:") && strings.Contains(it.Line.text(), "a long directive") {
			text++
		}
	}
	if text != 2 {
		t.Fatalf("the long entry shows %d lines, want 2", text)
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
	m.lists.now.Select("task:busmon-charm-b")
	m = press(t, m, 'c')
	if c := m.ui.compose; c == nil || c.to.value() != "@coder" {
		t.Fatalf("c on coder's row: %+v", c)
	}
	if !strings.Contains(m.masterLine(160).text(), GlyphDotFull) {
		t.Error("c to coder read master's line")
	}
	m = fresh()
	other := ""
	for _, r := range m.nowM.Rows {
		if !r.System && !nowWithAgent(r) && slices.ContainsFunc(m.lists.now.items, func(it ListItem) bool { return it.Key == r.Key }) {
			other = r.Key
			break
		}
	}
	if other == "" {
		t.Fatal("the fixture has no row without an agent to write to")
	}
	m.lists.now.Select(other)
	m = press(t, m, 'c')
	if c := m.ui.compose; c == nil || c.to.value() != "@master" {
		t.Fatalf("c on %s (no agent): %+v", other, c)
	}
	if strings.Contains(m.masterLine(160).text(), GlyphDotFull) {
		t.Error("c to master left master's line unread")
	}
}

// §7 (reviewer-codex): a state word is orange in Needs you, dim when it
// waits on someone else, ink otherwise, in every section: a Done row's word
// and Other open's "next" are ink, never the frame's violet nor blue.
func TestCalmStateRole(t *testing.T) {
	for _, c := range []struct {
		sec   nowSection
		state string
		want  Role
	}{
		{nowNeedsYou, "merge", RoleAttention}, {nowNeedsYou, "review", RoleAttention},
		{nowAttention, "blocked", RoleText}, {nowAttention, "failed", RoleText},
		{nowInProgress, "accepted", RoleText}, {nowInProgress, "review 1/2", RoleDim},
		{nowWaiting, "queued", RoleDim}, {nowWaiting, "waits", RoleDim},
		{nowOther, "next", RoleText}, {nowOther, "waiting", RoleDim},
		{nowDone, "done", RoleText},
	} {
		if got := nowStateRole(nowRow{Section: c.sec, State: c.state}); got != c.want {
			t.Errorf("%v %q: %v, want %v", c.sec, c.state, got, c.want)
		}
	}
}
