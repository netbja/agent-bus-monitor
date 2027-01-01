package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The simpler chat's messages (busmon-chat-simple-design §3, §5): whole, told
// apart by where they stand, and none of an agent's drawn as busmon's own.

const notOurs = "charlie? not sent from this busmon"

func simpleAt(d time.Duration) string { return histID(shellNow.Add(d)) }

func simpleCmd(d time.Duration, from, to, text string) bus.Event {
	return bus.Event{ID: simpleAt(d), Kind: "cmd", Type: bus.CmdDirective, From: from, Target: to, Message: text}
}

func simpleReport(d time.Duration, agent, text string) bus.Event {
	return bus.Event{ID: simpleAt(d), Kind: "report", RKind: "report", Agent: agent, To: "charlie", Message: nowFirstLine(text), Full: text}
}

// simpleShell is chatShell with no question open.
func simpleShell(t *testing.T, w int, sent ...string) Model {
	t.Helper()
	m := chatShell(t, w, 45, &fakeWriter{}, t.TempDir(), sent...)
	m.snap.asks, m.ui.inbox = nil, nil
	return m
}

// simpleChat is master's chat over evs, w columns wide; sent are the ids this
// busmon sent.
func simpleChat(t *testing.T, w int, sent []string, evs ...bus.Event) Model {
	t.Helper()
	m := simpleShell(t, w, sent...)
	m = step(t, m, tailMsg{events: evs})
	m = openChat(t, m, "master")
	if len(evs) > 0 && len(m.ui.compose.chat.entries) == 0 {
		m = step(t, m, tailMsg{events: evs})
	}
	return m
}

func threadLines(m Model) []string {
	var out []string
	for _, l := range m.ui.compose.chat.rows {
		out = append(out, strings.TrimRight(l.text(), " "))
	}
	return out
}

func lineWith(t *testing.T, m Model, s string) string {
	t.Helper()
	ls := threadLines(m)
	if i := paneRow(ls, s); i >= 0 {
		return ls[i]
	}
	t.Fatalf("no %q in the thread:\n%s", s, strings.Join(ls, "\n"))
	return ""
}

func manyLines(n int) string {
	var ls []string
	for i := 1; i <= n; i++ {
		ls = append(ls, fmt.Sprintf("- line%02d", i))
	}
	return strings.Join(ls, "\n")
}

func TestSimpleReportsAreWhole(t *testing.T) {
	m := simpleChat(t, 236, nil, simpleReport(-9*time.Minute, "master", manyLines(5)))
	all := strings.Join(threadLines(m), "\n")
	for i := 1; i <= 5; i++ {
		if strings.Count(all, fmt.Sprintf("line%02d", i)) != 1 {
			t.Errorf("line %d is not there once:\n%s", i, all)
		}
	}
	if strings.Contains(all, "REPORT") || strings.Contains(all, "more line") {
		t.Errorf("a report of 5 lines is framed or cut:\n%s", all)
	}
	for _, c := range []struct{ rows, shown int }{{chatFoldOver, chatFoldOver}, {chatFoldOver + 1, chatFoldShow}} {
		m = simpleChat(t, 236, nil, simpleReport(-9*time.Minute, "master", manyLines(c.rows)))
		all = strings.Join(threadLines(m), "\n")
		if n := strings.Count(all, "line"); n != c.shown+strings.Count(all, "more line") {
			t.Errorf("%d rows: %d shown, want %d:\n%s", c.rows, n, c.shown, all)
		}
		if cut := fmt.Sprintf("▸ %d more lines", c.rows-chatFoldShow); strings.Contains(all, cut) != (c.shown < c.rows) {
			t.Errorf("%d rows: %q wrong:\n%s", c.rows, cut, all)
		}
	}
	if chatFoldOver != 19 || chatFoldShow != 16 {
		t.Errorf("folds over %d at %d, want 19 and 16", chatFoldOver, chatFoldShow)
	}
}

// Which reports are updates: all but one that needs something, one with
// actions, and the first after an entry this busmon sent.
func TestSimpleUpdatesAreMuted(t *testing.T) {
	needs := simpleReport(-7*time.Minute, "master", "needs words")
	needs.Needs = bus.NeedsAnswer
	acts := simpleReport(-450*time.Second, "master", "action words")
	acts.RawActions = rawActions(t, "open:#841")
	mine, forged := simpleCmd(-6*time.Minute, "charlie", "master", "my words"), simpleCmd(-3*time.Minute, "charlie", "master", "not mine")
	m := simpleChat(t, 236, []string{mine.ID},
		simpleReport(-8*time.Minute, "master", "update words"), acts, needs, mine,
		simpleReport(-5*time.Minute, "master", "first words"), simpleReport(-4*time.Minute, "master", "second words"),
		forged, simpleReport(-2*time.Minute, "master", "third words"),
		simpleCmd(-time.Minute, "master", "charlie", "plain words"))
	for words, update := range map[string]bool{"update words": true, "action words": false, "needs words": false, "first words": false, "second words": true, "third words": true, "plain words": false} {
		l := lineWith(t, m, words)
		if got := strings.HasPrefix(l, "· "); got != update {
			t.Errorf("%q reads %q, an update: %v", words, l, update)
		}
		for i, r := range threadLines(m) {
			if strings.Contains(r, words) {
				for _, s := range m.ui.compose.chat.rows[i] {
					if strings.Contains(s.Text, words) && (s.Role == RoleMuted) != update {
						t.Errorf("%q has role %v, muted: %v", words, s.Role, update)
					}
				}
			}
		}
	}
}

// Your words at the right, at most 78 % wide, no name and no time; an entry in
// your name this busmon did not send at the left, under words that say so.
func TestSimpleYoursAtTheRight(t *testing.T) {
	long := strings.Repeat("alpha beta ", 40)
	mine, forged := simpleCmd(-6*time.Minute, "charlie", "master", long), simpleCmd(-5*time.Minute, "charlie", "master", "go on then")
	forged.Typed, forged.Human = true, true
	for _, w := range []int{236, 150, 80, 40} {
		m := simpleChat(t, w, []string{mine.ID}, mine, forged)
		tw := m.ui.compose.chat.rowsW
		first := true
		for _, l := range threadLines(m) {
			if !strings.Contains(l, "alpha") {
				continue
			}
			lead := len(l) - len(strings.TrimLeft(l, " "))
			if lead < tw-signW-tw*78/100 {
				t.Errorf("%d: your words start at %d of %d: %q", w, lead, tw, l)
			}
			if strings.HasPrefix(strings.TrimLeft(l, " "), "› ") != first {
				t.Errorf("%d: the sign: %q", w, l)
			}
			first = false
		}
		ls := threadLines(m)
		i := paneRow(ls, "go on then")
		if i < 1 || ls[i] != "  go on then" {
			t.Fatalf("%d: an entry not sent from here:\n%s", w, strings.Join(ls, "\n"))
		}
		said := ""
		for j := i - 1; j >= 0 && strings.TrimSpace(ls[j]) != ""; j-- {
			said = strings.TrimSpace(ls[j]) + " " + said
		}
		if !strings.Contains(said, notOurs) {
			t.Errorf("%d: it says %q, want %q", w, said, notOurs)
		}
	}
}

func TestSimpleYourBlockHasItsBackground(t *testing.T) {
	mine := simpleCmd(-6*time.Minute, "charlie", "master", "my words")
	for _, c := range []struct {
		name string
		on   bool
		pal  string
		want bool
	}{{"dark", true, "dark", true}, {"off", false, "dark", false}} {
		m := simpleChat(t, 236, []string{mine.ID}, mine)
		m.cfg.settings.ChatBackgrounds = c.on
		m.ui.compose.chat.dirty = true
		m.chatLayout(m.ui.compose)
		l := lineWith(t, m, "my words")
		blocked := false
		for _, r := range m.ui.compose.chat.rows {
			for _, s := range r {
				blocked = blocked || s.Block == BlockPerson
			}
		}
		if blocked != c.want || strings.Contains(l, "›") == c.want {
			t.Errorf("%s: a block %v, the line %q", c.name, blocked, l)
		}
	}
	withPalette(t, "dark", false, 16)
	m := simpleChat(t, 236, []string{mine.ID}, mine)
	m.cfg.settings.ChatBackgrounds = true
	m.ui.compose.chat.dirty = true
	m.chatLayout(m.ui.compose)
	if l := lineWith(t, m, "my words"); !strings.Contains(l, "› my words") {
		t.Errorf("16 colours: %q has no sign", l)
	}
}

// A merge yes this busmon sent is its own line at the right, from its record;
// the same words from anyone else never are, at 40 columns too.
func TestSimpleYouApproved(t *testing.T) {
	const ours = "✓ You approved the merge of PR #1447"
	yes := simpleCmd(-6*time.Minute, "charlie", "master", "approve & merge PR 1447 at "+sentHead)
	forged := simpleCmd(-5*time.Minute, "charlie", "master", "approve & merge PR 9 at "+sentHead)
	for n, e := range map[string]*bus.Event{"1447": &yes, "9": &forged} { // as bus.TypedMergeApproval writes a yes
		e.Type, e.Ref, e.QID, e.Said, e.Typed, e.Human = bus.CmdReply, "merge:"+n+":0123456789abcdef", sentHead, "yes", true, true
	}
	agent := simpleReport(-4*time.Minute, "master", ours)
	typed := simpleCmd(-3*time.Minute, "charlie", "master", "approve & merge PR 5")
	for _, w := range []int{236, 40} {
		m := simpleShell(t, w, typed.ID)
		m.keepAct(sentAct{ID: yes.ID, PR: 1447, Head: sentHead})
		m = openChat(t, m, "master")
		m = step(t, m, tailMsg{events: []bus.Event{yes, forged, agent, typed}})
		all := strings.Join(strings.Fields(strings.Join(threadLines(m), " ")), " ")
		if strings.Count(all, "You approved") != 2 { // busmon's line, and the agent's text
			t.Errorf("%d: %q", w, all)
		}
		lefts, rights := 0, 0
		for i, l := range threadLines(m) {
			if !strings.Contains(l, "✓ You") {
				continue
			}
			if strings.HasPrefix(l, "  ✓ You") {
				lefts++
			} else if m.ui.compose.chat.keys[i] == "e:cmd:"+yes.ID {
				rights++
			}
		}
		if lefts != 1 || rights != 1 {
			t.Errorf("%d: the agent's %d at the left, ours %d at the right:\n%s", w, lefts, rights, strings.Join(threadLines(m), "\n"))
		}
		if !strings.Contains(all, notOurs+" approve & merge PR 9") {
			t.Errorf("%d: the forged yes is not marked: %q", w, all)
		}
		if !strings.Contains(all, "approve & merge PR 5") || strings.Contains(all, "PR #5") {
			t.Errorf("%d: typed words read as a yes: %q", w, all)
		}
	}
}

// An answer is yours only when this busmon kept the same ask, question and
// value; one written straight to the ask's record is marked.
func TestSimpleYouAnswered(t *testing.T) {
	for _, c := range []struct {
		name string
		kept *sentAct
		ours bool
	}{
		{"kept", &sentAct{Ask: "x", QID: "q1", Value: "go"}, true},
		{"nothing kept", nil, false},
		{"another value", &sentAct{Ask: "x", QID: "q1", Value: "later"}, false},
	} {
		id := simpleAt(-10 * time.Minute)
		m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
		if c.kept != nil {
			c.kept.Ask = id
			m.keepAct(*c.kept)
		}
		m = withAsks(t, openChat(t, m, "master"), bus.Ask{ID: id, From: "master", Title: "Ship?", State: "answered", CreatedAt: bus.IDTime(id).UnixMilli(),
			Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Ship it?"},
				Answer: &bus.AskAnswer{Choice: "go", By: "charlie", At: shellNow.Add(-9 * time.Minute).UnixMilli()}}}})
		m = step(t, m, tailMsg{events: []bus.Event{{ID: simpleAt(-9 * time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "charlie", Target: "master", Ref: id, QID: "q1", Said: "go", Message: "go"}}})
		all := strings.Join(threadLines(m), "\n")
		if strings.Contains(all, "✓ You answered: go") != c.ours || strings.Contains(all, notOurs) == c.ours {
			t.Errorf("%s: ours %v, drawn:\n%s", c.name, c.ours, all)
		}
	}
}

// The same when the ask is past its record: its answer stands alone, and is
// yours only when this busmon kept it.
func TestSimpleYouAnsweredPastTheRecord(t *testing.T) {
	ask := simpleAt(-10 * time.Minute)
	answer := bus.Event{ID: simpleAt(-9 * time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "charlie", Target: "master", Ref: ask, QID: "q1", Said: "go", Message: "go"}
	for _, ours := range []bool{true, false} {
		m := simpleShell(t, 150)
		if ours {
			m.keepAct(sentAct{Ask: ask, QID: "q1", Value: "go"})
		}
		m = step(t, openChat(t, m, "master"), tailMsg{events: []bus.Event{answer}})
		all := strings.Join(threadLines(m), "\n")
		if strings.Contains(all, "✓ You answered: go") != ours || strings.Contains(all, notOurs) == ours {
			t.Errorf("ours %v, drawn:\n%s", ours, all)
		}
	}
}

// The time stands in the middle after 15 minutes without a message, and at
// each day with its date.
func TestSimpleTimes(t *testing.T) {
	pinLocal(t)
	evs := []bus.Event{simpleCmd(-26*time.Hour, "docs", "charlie", "yesterday"), simpleCmd(-60*time.Minute, "docs", "charlie", "one"),
		simpleCmd(-46*time.Minute, "docs", "charlie", "near"), simpleCmd(-31*time.Minute, "docs", "charlie", "far")}
	clock := func(i int) string { return bus.IDTime(evs[i].ID).Local().Format("15:04") }
	day := func(i int) string { return bus.IDTime(evs[i].ID).Local().Format("Mon 01-02") }
	for _, c := range []struct {
		set  string
		want []string
	}{{"", []string{day(0) + " " + clock(0), day(1) + " " + clock(1), clock(3)}}, {"off", []string{day(0), day(1)}}} {
		m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
		m.cfg.settings.ChatTimestamps = c.set
		m = step(t, openChat(t, m, "docs"), tailMsg{events: evs})
		var got []string
		for _, l := range threadLines(m) {
			if s := strings.TrimSpace(l); len(l)-len(strings.TrimLeft(l, " ")) > 10 {
				got = append(got, s)
			}
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("timestamps %q: %q, want %q", c.set, got, c.want)
		}
	}
}

// The selected message has the bar and the header says who wrote it and when.
func TestSimpleSelectedMessage(t *testing.T) {
	mine, forged := simpleCmd(-6*time.Minute, "charlie", "master", "my words"), simpleCmd(-5*time.Minute, "charlie", "master", "not mine")
	theirs := simpleCmd(-4*time.Minute, "master", "charlie", "their words")
	for _, w := range []int{236, 80, 40} {
		m := simpleChat(t, w, []string{mine.ID}, mine, forged, theirs)
		if bars := barRows(m); len(bars) != 0 {
			t.Errorf("%d: a bar with the keyboard in the input: %q", w, bars)
		}
		m = keys(t, m, kTab)
		for _, c := range []struct {
			words, says string
			ev          bus.Event
		}{{"their words", "master · %s · sender not verified", theirs}, {"not mine", "charlie? · %s · not sent from this busmon", forged}, {"my words", "you · %s · sent from this busmon", mine}} {
			bars := strings.Join(barRows(m), "\n")
			if !strings.Contains(bars, c.words) {
				t.Errorf("%d: the bar is beside %q, want %q", w, bars, c.words)
			}
			row, want := strings.Trim(paneText(m)[1], "│ "), fmt.Sprintf(c.says, bus.IDTime(c.ev.ID).Local().Format("15:04"))
			head, closes := strings.CutSuffix(row, GlyphRemove) // the header keeps its ✕
			head = strings.TrimSpace(head)
			_, claim, _ := strings.Cut(want[strings.Index(want, " · ")+3:], " · ")
			if !closes || head != want && (w > 80 || !strings.HasSuffix(head, claim)) { // on 80 columns and less the name and the time are cut, never the claim
				t.Errorf("%d: the header on %q: %q, want %q and its ✕", w, c.words, row, want)
			}
			m = keys(t, m, kUp)
		}
	}
}

// barRows are the thread's rows beside the bar.
func barRows(m Model) []string {
	var out []string
	_, tr, _, _ := m.chatZones(m.ui.compose)
	rows := strings.Split(m.grid().plain(), "\n")
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		r := []rune(rows[y])
		if string(r[tr.X-1]) == GlyphChatBarOn {
			out = append(out, string(r[tr.X:]))
		}
	}
	return out
}

// With a message selected: Enter unfolds a long report, which reads it, and
// opens a short one's page; y copies; R replies; a letter is typed.
func TestSimpleMessageKeys(t *testing.T) {
	long, short := simpleReport(-6*time.Minute, "master", manyLines(30)), simpleReport(-5*time.Minute, "master", "short words")
	onShort := func() Model { return keys(t, simpleChat(t, 150, nil, long, short), kTab) }
	if p := keys(t, onShort(), kEnter); p.rd.top() == nil || p.rd.top().kind != ovMessage || p.rd.top().ev.ID != short.ID {
		t.Fatalf("Enter on a short report: %+v", p.rd.top())
	}
	if r := keys(t, onShort(), 'R'); r.ui.compose.focus != chatCompose || !strings.HasPrefix(r.ui.compose.area.value(), "re: short words") {
		t.Errorf("R: %q", r.ui.compose.area.value())
	}
	if y, cmd := pressCmd(t, onShort(), 'y'); cmd == nil || !strings.Contains(y.ui.flash, "copied") || y.ui.compose.focus != chatHistory {
		t.Errorf("y: %q, focus %v", y.ui.flash, y.ui.compose.focus)
	}
	if x := keys(t, onShort(), 'x'); x.ui.compose.focus != chatCompose || x.ui.compose.area.value() != "x" {
		t.Errorf("x: %q", x.ui.compose.area.value())
	}
	m := onShort()
	m = keys(t, m, kUp)
	if m.feed.unread.read[long.ID] {
		t.Fatal("a folded report is read by selecting it")
	}
	m = keys(t, m, kEnter)
	if all := strings.Join(threadLines(m), "\n"); !strings.Contains(all, "line30") || !m.feed.unread.read[long.ID] {
		t.Errorf("Enter on a long report: read %v\n%s", m.feed.unread.read[long.ID], all)
	}
	if m = keys(t, m, kEsc); m.ui.compose == nil || m.ui.compose.focus != chatCompose {
		t.Error("Esc does not go back to the input")
	}
}

// One line over the input says what the agent does, in its own words.
func TestSimpleStatusLine(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*agentState)
		want string
	}{
		{"working", func(a *agentState) { a.state, a.message = "working", "reading the review" }, "● ● ●  reading the review · 2m"},
		{"idle with words", func(a *agentState) { a.state, a.message = "idle", "all merged" }, "all merged"},
		{"no words", func(a *agentState) { a.state, a.message = "idle", "" }, "idle"},
		{"an open question", func(a *agentState) { a.state, a.message, a.openAsk = "waiting", "see my ask", 1 }, "see my ask"},
		{"stale", func(a *agentState) { a.state, a.message, a.obsAt = "working", "old words", shellNow.Add(-time.Hour) }, "offline"},
	} {
		m := simpleChat(t, 150, nil, simpleCmd(-time.Minute, "docs", "charlie", "hello"))
		a := &agentState{registered: true, stateAt: shellNow.Add(-2 * time.Minute), judgedAt: shellNow}
		c.set(a)
		m.snap.agents["master"] = a
		m.chatLayout(m.ui.compose)
		_, tr, ruleY, in := m.chatZones(m.ui.compose)
		rows := strings.Split(m.grid().plain(), "\n")
		got := strings.Trim(string([]rune(rows[tr.Y+tr.H])[tr.X:tr.X+tr.W]), " ")
		if got != c.want || ruleY < 0 || tr.Y+tr.H >= in.Y {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if all := strings.Join(paneText(m), "\n"); strings.Contains(all, "needs your decision") {
			t.Errorf("%s: needs your decision:\n%s", c.name, all)
		}
	}
}

// Another agent's report to the person is in master's chat under its name.
func TestSimpleOtherAgentsReportIsNamed(t *testing.T) {
	rep := simpleReport(-5*time.Minute, "docs", manyLines(5))
	rep.Needs = bus.NeedsAnswer
	m := simpleChat(t, 150, nil, rep)
	ls := threadLines(m)
	if i := paneRow(ls, "line01"); i < 0 || !strings.HasPrefix(strings.TrimSpace(ls[i]), "docs  ") || paneRow(ls, "line05") < 0 {
		t.Fatalf("docs' report:\n%s", strings.Join(ls, "\n"))
	}
}

// Words too long for the row are cut; since when stays whole at its end.
func TestSimpleStatusLineKeepsTheAge(t *testing.T) {
	m := simpleShell(t, 150)
	m.snap.agents["master"] = &agentState{registered: true, state: "working", message: strings.Repeat("reading ", 20), stateAt: shellNow.Add(-2 * time.Minute), judgedAt: shellNow}
	l := m.chatDoing("master", 40)
	if got := l.text(); l.Width() > 40 || !strings.HasPrefix(got, " ● ● ●  reading") || !strings.HasSuffix(got, " · 2m") {
		t.Errorf("%d cells: %q", l.Width(), got)
	}
}
