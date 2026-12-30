package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// Redesign plan §4.1: the For you line over the Board's columns.

// youText is the For you line as the Board draws it.
func youText(m Model) string {
	in := m.layout.Lower
	return strings.Trim(strings.Split(m.grid().plain(), "\n")[in.Y+1+m.boardV.youY], "│ ")
}

// youShared is a project with three entries, oldest first: an ask on ta, in
// progress; an ask that names no task; a merge of tb's PR.
func youShared(t *testing.T) *shared {
	t.Helper()
	st := bnShared(t, "coder/accepted", "coder2/review", "coder3/accepted") // tc asks nothing
	st.asks = append(askOn("ta", msID(shellNow.Add(-30*time.Minute))), askOn("", msID(shellNow.Add(-20*time.Minute)))...)
	for i := range st.asks {
		st.asks[i].CreatedAt = shellNow.Add(time.Duration(-30+10*i) * time.Minute).UnixMilli()
	}
	st.asks[0].Title, st.asks[1].Title = "the ask on ta", "which width for the pane?"
	st.mergeQ.Items = []bus.MergeItem{{Number: 12, Head: "e" + strings.Repeat("0", 39), Subjects: []string{"tb"}, Branch: "coder2/tb", Title: "tb change",
		Mergeable: true, Approvers: []string{"foureyes"}, ApprovedAt: shellNow.Add(-10 * time.Minute).UnixMilli()}}
	return st
}

func youModel(t *testing.T, st *shared, w, h int) Model {
	t.Helper()
	m := chatShell(t, w, h, &fakeWriter{}, t.TempDir())
	return keys(t, step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow}), '1')
}

// The line's entries: a word and a title each, oldest first; its card's title,
// or the ask's when it has no card. The header, the line, the live counts and
// the projects page's reader say one number, a card's two asks counted twice.
func TestForYouLineSaysEachEntry(t *testing.T) {
	pinLocal(t)
	st := youShared(t)
	m := youModel(t, st, 200, 45)
	if got, want := youText(m), "For you 3  T  "+GlyphGate+" answer ta  "+GlyphGate+" answer which width for the pane?  "+GlyphGate+" merge tb"; got != want {
		t.Errorf("the line\n %q, want\n %q", got, want)
	}
	second := askOn("ta", msID(shellNow.Add(-5*time.Minute)))
	second[0].CreatedAt = shellNow.Add(-5 * time.Minute).UnixMilli()
	st.asks = append(st.asks, second...)
	m = youModel(t, st, 200, 45)
	q := m.inboxStrip(0)
	live, read := m.liveCounts(), workCountsOf(m.snap, m.cfg.self, m.now)
	if !strings.HasPrefix(youText(m), "For you 4  T") || q.decide+q.merge != 4 || live == nil || live.you != 4 || read.you != 4 {
		t.Errorf("two asks on one card: the line %q, the header %d, live %+v, the projects page %d; want 4 each", youText(m), q.decide+q.merge, live, read.you)
	}
}

// A plan task's entry reads its title in the plan, not its id alone; the task
// that is the person's own is a card in In progress, "yours".
func TestForYouLineReadsThePlansTitle(t *testing.T) {
	pinLocal(t)
	st := bnShared(t)
	st.plan = boardPlan(planRow("t1", plan.Person, plan.Waiting))
	m := youModel(t, st, 200, 45)
	title := st.plan.rows[0].Task.Title
	if got := youText(m); title == "" || !strings.HasPrefix(got, "For you 1  T  "+GlyphGate+" yours ") || !strings.HasSuffix(got, title) {
		t.Errorf("the line %q, want the task's title %q", got, title)
	}
	if col := boardColText(m, boardInProgress); !strings.Contains(col, "t1") || !strings.Contains(col, GlyphGate+" yours") {
		t.Errorf("the task's card:\n%s", col)
	}
}

// At every width: the line fits, no word of it is cut, an entry shows all of its
// title or an … of it, and the entries drawn and "+n more" make the count.
func TestForYouLineFits(t *testing.T) {
	pinLocal(t)
	st := youShared(t)
	for i := range 6 {
		a := askOn("", msID(shellNow.Add(time.Duration(i-9)*time.Minute)))
		a[0].Title = []string{"short", "a much longer question than the others, to be cut", "même en français, l'été"}[i%3]
		st.asks = append(st.asks, a...)
	}
	m := youModel(t, st, 200, 45)
	entry := regexp.MustCompile(GlyphGate + ` (answer|merge) \S`)
	more := regexp.MustCompile(`  \+(\d+) more$`)
	cut, all := false, false
	for w := 30; w <= 320; w++ {
		l, at := m.youLine(w)
		text := strings.TrimRight(plainOf(l), " ")
		if Width(text) > w {
			t.Fatalf("%d cells: %d drawn: %q", w, Width(text), text)
		}
		if !strings.HasPrefix(text, "  For you 9  T") {
			t.Fatalf("%d cells: the count or T is cut: %q", w, text)
		}
		n := len(entry.FindAllString(text, -1))
		if n != len(at) || n != strings.Count(text, GlyphGate) {
			t.Fatalf("%d cells: %d entries whole, %d ◆, %d places: %q", w, n, strings.Count(text, GlyphGate), len(at), text)
		}
		left := 0
		if s := more.FindStringSubmatch(text); s != nil {
			left, _ = strconv.Atoi(s[1])
		}
		if n+left != 9 {
			t.Fatalf("%d cells: %d entries and %d more, want 9: %q", w, n, left, text)
		}
		for i, s := range at { // each place is its entry's cells
			got := string([]rune(plainOf(l))[s.x : s.x+s.w])
			if !strings.HasPrefix(got, GlyphGate+" ") || strings.Count(got, GlyphGate) != 1 {
				t.Fatalf("%d cells: entry %d's cells are %q", w, i, got)
			}
		}
		cut, all = cut || strings.Contains(text, GlyphEllipsis), all || left == 0
	}
	if !cut || !all {
		t.Errorf("fixture: a title cut %v, every entry drawn %v", cut, all)
	}
}

// Unknown is never "nothing": each source not read is named, with no entry and
// beside the entries; "Nothing waits for you" only when all were.
func TestForYouLineSaysWhatIsNotKnown(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name string
		edit func(*snapshot)
		want string
	}{
		{"all read", func(*snapshot) {}, ""},
		{"never polled", func(s *snapshot) { s.polled = false }, "questions, merges"},
		{"the bus down", func(s *snapshot) { s.health.ok = false }, "questions, merges"},
		{"the asks failed", func(s *snapshot) { s.asksFailed = true }, "questions"},
		{"the merge queue never read", func(s *snapshot) { s.mergeQRead = false }, "merges"},
		{"the merge queue's read failed", func(s *snapshot) { s.mergeQErr = "timeout" }, "merges"},
		{"the merge queue says why it is empty", func(s *snapshot) { s.mergeQ.Reason = "gh: not logged in" }, "merges"},
		{"no item ever listed", func(s *snapshot) { s.mergeQ.ItemsAt = 0 }, "merges"},
	} {
		for _, entries := range []bool{false, true} {
			m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
			st := bnShared(t)
			if entries {
				st.asks = askOn("", "1700000000000-0")
				st.asks[0].Title = "go?"
			}
			s := takeSnapshot(st, shellNow)
			s.health.ok = true
			c.edit(&s)
			m = keys(t, step(t, m, pollMsg{snap: s, at: shellNow}), '1')
			want := "Nothing waits for you"
			switch {
			case entries && c.want == "":
				want = "For you 1  T  " + GlyphGate + " answer go?"
			case entries:
				want = "For you 1  T  ? " + c.want + "  " + GlyphGate + " answer go?"
			case c.want != "":
				want = "For you ? not known: " + c.want
			}
			if got := youText(m); got != want {
				t.Errorf("%s, entries %v: %q, want %q", c.name, entries, got, want)
			}
			if !entries {
				if m = keys(t, m, 'T'); c.want != "" && !strings.Contains(m.ui.flash, "not known: "+c.want) || c.want == "" && m.ui.flash != "nothing waits for you" {
					t.Errorf("%s: T says %q", c.name, m.ui.flash)
				}
			}
		}
	}
}

// T goes to each entry in turn, wrapping, from any tab, and sends nothing; an
// entry with no card opens the chat at it, or from 151 columns its question's
// window. When the entry it was at is gone, T
// goes to the one in its place, never over it.
func TestTWalksTheLine(t *testing.T) {
	for cols, kind := range map[int]string{150: "chat", 160: "window"} {
		t.Run(kind, func(t *testing.T) { tWalksTheLine(t, cols, kind) })
	}
}

func tWalksTheLine(t *testing.T, cols int, kind string) {
	pinLocal(t)
	st := youShared(t)
	w := &fakeWriter{}
	m := chatShell(t, cols, 45, w, t.TempDir())
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	at := func(m Model) string {
		if m.inWindow() {
			return "window ask:" + m.rd.top().ask.id
		}
		if c := m.ui.compose; c != nil && c.chat != nil {
			return "chat " + inboxFocus(c.chat, m.inboxOpen())
		}
		if m.ui.focus != PanelNow {
			return "off the Board"
		}
		return m.lists.now.Selected()
	}
	orphan := kind + " ask:" + st.asks[1].ID
	want := []string{"task:ta", orphan, "task:tb", "task:ta"}
	for _, tab := range []rune{'1', '2', '3'} {
		n := m
		n.ui.now.youAt = ""
		for i, key := range want {
			n = keys(t, closeChat(t, n), tab, 'T')
			if got := at(n); got != key {
				t.Fatalf("tab %c, T number %d: at %q, want %q", tab, i+1, got, key)
			}
		}
	}
	n := keys(t, m, '1', 'T') // on ta's ask, which is then answered
	st.asks = st.asks[1:]
	n = keys(t, step(t, n, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow}), 'T')
	if got := at(n); got != orphan {
		t.Errorf("the entry gone: T at %q, want the one in its place", got)
	}
	st.mergeQ.Items = nil
	n = keys(t, closeChat(t, step(t, n, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})), 'T')
	if got := at(n); got != orphan {
		t.Errorf("one entry left: T at %q, want it again", got)
	}
	if len(w.sent) != 0 {
		t.Errorf("T sent %v", w.sent)
	}
}

// A filter that hides the entry's card is cleared, and busmon says so; one that
// shows it stays. A card's page or the narrow tier's detail never keeps T off the columns.
func TestTShowsACardTheFilterHides(t *testing.T) {
	pinLocal(t)
	m := youModel(t, youShared(t), 160, 45)
	n := keys(t, typeText(t, keys(t, m, 'f'), "tb"), kEnter)
	if n.ui.now.filter != "tb" || strings.Contains(boardColText(n, boardInProgress), "ta") {
		t.Fatalf("fixture: filter %q:\n%s", n.ui.now.filter, screen(n))
	}
	n = keys(t, n, 'T')
	if n.lists.now.Selected() != "task:ta" || n.ui.now.filter != "" || !strings.Contains(n.ui.flash, "filter is cleared") {
		t.Errorf("T to a hidden card: selected %q, filter %q, flash %q", n.lists.now.Selected(), n.ui.now.filter, n.ui.flash)
	}
	n = keys(t, typeText(t, keys(t, m, 'f'), "ta"), kEnter, 'T')
	if n.lists.now.Selected() != "task:ta" || n.ui.now.filter != "ta" {
		t.Errorf("T to a card the filter shows: selected %q, filter %q", n.lists.now.Selected(), n.ui.now.filter)
	}
	n = keys(t, youModel(t, youShared(t), 60, 24), kEnter)
	if !n.ui.now.detail {
		t.Fatal("fixture: narrow, enter opened no detail")
	}
	n = keys(t, n, 'T')
	if n.lists.now.Selected() != "task:ta" || n.ui.now.detail || !strings.Contains(boardColText(n, boardInProgress), "ta") {
		t.Errorf("narrow: selected %q, detail %v", n.lists.now.Selected(), n.ui.now.detail)
	}
}

// A click on an entry goes to it, on the first and the last of its cells, as the
// line is drawn now: after a resize that moved or dropped entries too. Beside an
// entry, a click does nothing.
func TestClickOnAnEntry(t *testing.T) {
	pinLocal(t)
	m := youModel(t, youShared(t), 200, 45)
	fewer := false
	for _, size := range [][2]int{{200, 45}, {80, 30}, {60, 24}, {160, 18}, {236, 60}} {
		m = step(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		fewer = fewer || len(m.boardV.you) < 3
		x0, y := m.layout.Lower.X+1, m.layout.Lower.Y+1+m.boardV.youY
		for i, s := range m.boardV.you {
			for _, x := range []int{x0 + s.x, x0 + s.x + s.w - 1} {
				n, cmd := clickCmd(t, m, x, y)
				n = chatRun(t, n, cmd)
				if n.ui.now.youAt != s.key {
					t.Errorf("%v: a click at %d on entry %d went to %q, want %q", size, x, i, n.ui.now.youAt, s.key)
				}
				key, _, _ := strings.Cut(s.key, "\x00")
				window := n.inWindow() && "ask:"+n.rd.top().ask.id == key
				if card := strings.HasPrefix(key, "task:"); card != (n.lists.now.Selected() == key && n.ui.compose == nil && !n.inWindow()) || !card && window != (size[0] >= besideMin) || window && n.ui.compose != nil {
					t.Errorf("%v: entry %d, %s: selected %q, chat open %v, its window %v", size, i, key, n.lists.now.Selected(), n.ui.compose != nil, window)
				}
				n.closeReader()
			}
			for _, x := range []int{x0 + s.x - 1, x0 + s.x + s.w} {
				if n, cmd := clickCmd(t, m, x, y); !nothingOpened(n, cmd) || n.ui.now.youAt != "" {
					t.Errorf("%v: a click at %d, beside entry %d, acted", size, x, i)
				}
			}
		}
	}
	if !fewer {
		t.Error("fixture: every size draws every entry")
	}
}

// Master's sentence is the first of its report, read from its lines: a list under
// it is the chat's.
func TestMastersSentenceIsOneSentence(t *testing.T) {
	pinLocal(t)
	full := "The parser is done\n- one more thing\n- and another"
	m := chatShell(t, 160, 45, &fakeWriter{}, t.TempDir())
	m = step(t, m, tailMsg{events: []bus.Event{{ID: msID(shellNow.Add(-time.Minute)), Kind: "report", RKind: "report", Agent: "master", To: "charlie",
		Message: strings.ReplaceAll(full, "\n", " "), Full: full}}})
	m = keys(t, step(t, m, pollMsg{snap: takeSnapshot(youShared(t), shellNow), at: shellNow}), '1')
	rows := strings.Split(m.grid().plain(), "\n")
	if got := strings.Trim(rows[m.layout.Lower.Y+1], "│ "); got != "master: The parser is done" && got != "master "+GlyphUnread+": The parser is done" {
		t.Errorf("master's sentence: %q", got)
	}
}

// As the panel loses rows: master's sentence goes first, then the blanks, then
// the diagnosis; the line is on every one, and no card's title is without it.
func TestForYouLineIsTheLastRowToGo(t *testing.T) {
	pinLocal(t)
	st := youShared(t)
	st.board["td"] = bus.BoardEntry{Owner: "coder4", State: "blocked", Updated: shellNow.Add(-time.Hour).Unix(), Request: &bus.RequestInfo{ID: msID(shellNow.Add(-time.Hour)), From: "master", Target: "coder4", BlockedReason: "waits on the base"}}
	st.requests = boardRequests(st.board)
	m := chatShell(t, 160, 60, &fakeWriter{}, t.TempDir())
	m = step(t, m, tailMsg{events: []bus.Event{{ID: msID(shellNow.Add(-time.Minute)), Kind: "cmd", Type: bus.CmdReply, From: "master", Target: "charlie",
		Message: strings.Repeat("a long answer of master's that needs more than its two rows here; ", 9)}}})
	m = keys(t, step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow}), '1')
	state := func(m Model) string {
		in, rows := m.layout.Lower, strings.Split(m.grid().plain(), "\n")
		s := ""
		for i := range m.boardV.top {
			l := strings.Trim(rows[in.Y+1+i], "│ ")
			switch {
			case i == m.boardV.youY:
				if !strings.HasPrefix(l, "For you 3") {
					t.Fatalf("%d rows: the line %q", in.H, l)
				}
				s += "L"
			case l == "":
				s += "_"
			case strings.HasPrefix(l, "Waits on you"), strings.HasPrefix(l, "Blocked"):
				s += "D"
			default:
				s += "M"
			}
		}
		return s
	}
	var got []string
	for h := 60; h >= 8; h-- {
		m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: h})
		if m.layout.Lower.H < 3 {
			break
		}
		s := state(m)
		if room := m.layout.Lower.H - 2 - 2 - boardColHead - cardLines - 1; !strings.Contains(s, "D") && room >= 0 { // the line and the diagnosis, the headers, a card, the Queue's line
			t.Errorf("%d rows: %d to spare and no diagnosis", h, room)
		}
		if len(got) == 0 || got[len(got)-1] != s {
			got = append(got, s)
		}
		if text := m.grid().plain(); strings.Contains(text, GlyphCardBar+" ta") && !strings.Contains(text, "For you 3") {
			t.Fatalf("%d rows: a card without the line:\n%s", h, text)
		}
	}
	if want := []string{"MMD_L_", "D_L_", "DL", "L"}; !slices.Equal(got, want) {
		t.Errorf("the rows over the columns as the panel shrinks: %v, want %v", got, want)
	}
	if l := fmt.Sprint(youText(m)); !strings.HasPrefix(l, "For you 3") {
		t.Errorf("at the last: %q", l)
	}
}

// An entry with no card and no words of its own reads its row's subject: a plan
// draft, and the promotion to main.
func TestForYouLineNamesADraftAndAPromotion(t *testing.T) {
	pinLocal(t)
	m := chatShell(t, 200, 45, &fakeWriter{}, t.TempDir())
	s := takeSnapshot(bnShared(t), shellNow)
	s.asks = append(askOn("", msID(shellNow.Add(-30*time.Minute))), askOn("", msID(shellNow.Add(-20*time.Minute)))...)
	s.asks[0].From, s.asks[1].From = "architect", "master"
	s.planState.draft = draftView{has: true, rec: bus.PlanDraft{Plan: "v9", Ask: s.asks[0].ID, QID: "q1"}, ask: &s.asks[0]}
	s.promote = &bus.PromoteRecord{Sha: strings.Repeat("a", 40), Ask: s.asks[1].ID}
	m = keys(t, step(t, m, pollMsg{snap: s, at: shellNow}), '1')
	if got, want := youText(m), "For you 2  T  "+GlyphGate+" approve plan v9 draft  "+GlyphGate+" approve promotion to main"; got != want {
		t.Errorf("the line\n %q, want\n %q", got, want)
	}
}
