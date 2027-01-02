package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// merge-box mb2 (§4, §5): what its acceptance tests cannot see from outside.

// boxOn is m's question on the green row, from the merge page, its row changed first.
func boxOn(t *testing.T, change func(*bus.MergeQueueRecord)) (Model, *mergeFake, func(time.Duration)) {
	t.Helper()
	wait := handClock(t)
	m, f := yesShell(t)
	change(&m.cfg.st.mergeQ)
	m = keys(t, onMergePage(t, yesPoll(t, m, shellNow), mrGreen), 'm')
	if m.ui.merge == nil {
		t.Fatalf("no window: flash %q", m.ui.flash)
	}
	wait(time.Second)
	return m, f, wait
}

func askWord(q *bus.MergeQueueRecord) { q.Items[0].Guardrail = []string{"roles.toml"} }

// boardBox is the question opened on the green row's card of the Board.
func boardBox(t *testing.T, change func(*bus.MergeQueueRecord)) (Model, *mergeFake, func(time.Duration)) {
	t.Helper()
	wait := handClock(t)
	m, f := yesShell(t)
	change(&m.cfg.st.mergeQ)
	m = keys(t, yesPoll(t, m, shellNow), '1')
	if !m.selectCardKey("merge:" + mrGreen) {
		t.Fatal("fixture: no card")
	}
	m = keys(t, m, 'm')
	if m.ui.merge == nil {
		t.Fatalf("no window: flash %q", m.ui.flash)
	}
	wait(time.Second)
	return m, f, wait
}

// second adds PR 310, ordinary and mergeable.
func second(q *bus.MergeQueueRecord) {
	it := q.Items[0]
	it.Number, it.Head, it.Branch, it.Title, it.Subjects = 310, strings.Repeat("d", 40), "feat/other", "the other one", []string{"other"}
	q.Items = append(slices.Clone(q.Items), it)
}

func lastRow(m Model) string {
	rows := strings.Split(strings.TrimRight(m.grid().plain(), "\n"), "\n")
	return strings.TrimSpace(rows[len(rows)-1])
}

func TestMergeSizeWords(t *testing.T) {
	for want, s := range map[string]*bus.MergeSize{
		"": nil,
		"60 files  +378 −260  and 456 test data files": {Files: 60, Added: 378, Deleted: 260, TestData: 456},
		"1 file  +2 −0":                       {Files: 1, Added: 2},
		"456 test data files":                 {TestData: 456},
		"1 test data file":                    {TestData: 1},
		"0 files  +0 −0":                      {},
		"1 file  +0 −0  and 1 test data file": {Files: 1, TestData: 1},
	} {
		if got := mergeSizeWords(s); got != want {
			t.Errorf("%+v says %q, want %q", s, got, want)
		}
	}
}

func TestMergeAddsNothingWithNoBase(t *testing.T) {
	m, _, _ := boxOn(t, func(q *bus.MergeQueueRecord) { q.Base, q.Items[0].AddsNothing = "", true })
	if g := m.grid().plain(); !strings.Contains(g, "!  It adds nothing: the base has all of it already.") || !strings.Contains(g, "Merge PR #309?") {
		t.Errorf("the window:\n%s", g)
	}
}

// Who approved takes the longest of its three forms that has the room; a name given
// twice is said once.
func TestMergeApprovedByFitsItsRow(t *testing.T) {
	m, _, _ := boxOn(t, func(q *bus.MergeQueueRecord) {
		q.Items[0].Approvers = []string{"foureyes", "reviewer-codex", "foureyes"}
	})
	for _, c := range []struct {
		w    int
		want string
	}{{120, "✓  approved by foureyes and reviewer-codex, 1h ago"}, {55, "✓  approved by foureyes and reviewer-codex "}, {45, "✓  approved by 2 reviewers"}} {
		m = step(t, m, tea.WindowSizeMsg{Width: c.w, Height: 40})
		if g := m.grid().plain(); strings.Count(g, c.want) != 1 || c.w < 120 && strings.Contains(g, "ago  ") {
			t.Errorf("%d columns, want %q:\n%s", c.w, c.want, g)
		}
	}
	if got := approvedBy(bus.MergeItem{Approvers: []string{"a", "b", "c"}}, shellNow); !slices.Equal(got, []string{"approved by a, b and c", "approved by 3 reviewers"}) {
		t.Errorf("three, their time not known: %q", got)
	}
}

// A base too long for the border is cut, so the question is still whole and a yes counts.
func TestMergeALongBaseIsCut(t *testing.T) {
	m, f, _ := boxOn(t, func(q *bus.MergeQueueRecord) { q.Base = "release/" + strings.Repeat("x", 90) })
	if g := m.grid().plain(); !strings.Contains(g, "Merge PR #309 into release/xxx") || !strings.Contains(g, "x…?") {
		t.Errorf("the border:\n%s", g)
	}
	wantYes(t, say(t, m), f)
}

// The Enter of the word is a press of its own: 49 ms after the last letter it is a
// paste's, 50 ms after it is the person's. One the terminal says is held is none.
func TestMergeTheWordsEnter(t *testing.T) {
	for gap, sent := range map[time.Duration]int{49 * time.Millisecond: 0, 50 * time.Millisecond: 1} {
		m, f, wait := boxOn(t, askWord)
		m = typeText(t, m, guardrailWord)
		wait(gap)
		m = sayKey(t, m, kEnter)
		if len(f.calls) != sent || (m.ui.merge == nil) != (sent == 1) {
			t.Errorf("Enter %v after the word: calls %v, open %v", gap, f.calls, m.ui.merge != nil)
		}
		if sent == 0 && lastRow(m) != mergeWordPasteNote {
			t.Errorf("it is not explained: %q", lastRow(m))
		}
	}
	m, f, wait := boxOn(t, askWord)
	m = typeText(t, m, guardrailWord)
	wait(time.Second)
	wantNoYes(t, sayKey(t, m, heldEntr), f, true, "")
	// An esc within its short wait is the no.
	next, tick := m.Update(tea.KeyPressMsg(kEnter))
	m, cmd := endTick(keys(t, next.(Model), kEsc), tick)
	wantNoYes(t, run(t, m, cmd), f, false, "")
}

// The keys of a habit after the word's yes are dropped for 700 ms, and no longer.
func TestMergeKeysAfterTheWordsYes(t *testing.T) {
	sent := func() (Model, *mergeFake, func(time.Duration)) {
		m, f, wait := boxOn(t, askWord)
		m = typeText(t, m, guardrailWord)
		wait(time.Second)
		m = sayKey(t, m, kEnter)
		if len(f.calls) != 1 || f.calls[0] != "guardrail charlie "+mrGreen {
			t.Fatalf("calls %v", f.calls)
		}
		m.ui.flash = "a line the next key clears"
		return m, f, wait
	}
	for _, k := range []tea.Key{kEnter, kY, {Code: 'e', Text: "e"}, {Code: 's', Text: "s"}} {
		m, _, wait := sent()
		wait(700 * time.Millisecond)
		if m = pressRun(t, m, k); m.ui.flash != "a line the next key clears" {
			t.Errorf("%v 700 ms after the yes reached the page", k)
		}
	}
	m, _, wait := sent()
	wait(701 * time.Millisecond)
	if m = pressRun(t, m, kY); m.ui.flash == "a line the next key clears" {
		t.Error("y 701 ms after the yes did not reach the page")
	}
}

// A warning that comes holds the yes 500 ms from when it is drawn; one that comes while a
// yes waits its 50 ms drops it. y, Enter and the click alike.
func TestMergeANewWarningHoldsTheYes(t *testing.T) {
	warn := func(t *testing.T, m Model) Model {
		m.cfg.st.mergeQ.Items[0].SameModel = true
		return yesPoll(t, m, shellNow.Add(time.Second))
	}
	acts := map[string]func(*testing.T, Model) Model{
		"y":     func(t *testing.T, m Model) Model { return sayKey(t, m, kY) },
		"enter": func(t *testing.T, m Model) Model { return sayKey(t, m, kEnter) },
		"click": func(t *testing.T, m Model) Model { x, y := onScreen(t, m, "[ Merge ]"); return clickRun(t, m, x+3, y) },
	}
	for name, act := range acts {
		m, f, wait := mergeBox(t)
		m = warn(t, m)
		wait(300 * time.Millisecond)
		_ = m.View() // drawn only now
		wait(499 * time.Millisecond)
		m = act(t, m)
		wantNoYes(t, m, f, true, "")
		if lastRow(m) != mergeChangedNote {
			t.Errorf("%s: the last row says %q", name, lastRow(m))
		}
		wait(time.Millisecond)
		if name != "click" {
			wait(50 * time.Millisecond) // a key of its own
		}
		wantYes(t, act(t, m), f)
	}
	for _, k := range yesKeys {
		m, f, _ := mergeBox(t)
		next, tick := m.Update(tea.KeyPressMsg(k))
		m, cmd := endTick(warn(t, next.(Model)), tick)
		wantNoYes(t, run(t, m, cmd), f, true, "")
	}
}

// With the word asked, n and m are letters, in the field and from another button, which
// they leave; F there reads the code. A key with Alt is the no.
func TestMergeLettersWithTheWordAsked(t *testing.T) {
	for _, r := range "nmy" {
		for _, other := range []bool{false, true} {
			m, f, wait := boxOn(t, askWord)
			if other {
				m = sayKey(t, m, kRight)
				wait(time.Second)
			}
			m = sayKey(t, m, tea.Key{Code: r, Text: string(r)})
			wantNoYes(t, m, f, true, "")
			if d := m.ui.merge; d.typed != string(r) || d.sel != btnMerge {
				t.Errorf("%c, another button %v: typed %q, button %d", r, other, d.typed, d.sel)
			}
		}
	}
	m, f, _ := boxOn(t, askWord)
	wantNoYes(t, typeRaw(t, m, "\x1bg"), f, false, "")
}

// The note is red, in the place of the keys, and goes with the next key.
func TestMergeTheNote(t *testing.T) {
	m, _, wait := boxOn(t, askWord)
	m = sayKey(t, m, kEnter)
	if lastRow(m) != mergeWordNote || m.grid().at(1, m.height-1).st.Role != RoleError {
		t.Errorf("the note: %q, role %v", lastRow(m), m.grid().at(1, m.height-1).st.Role)
	}
	wait(time.Second)
	if m = sayKey(t, m, tea.Key{Code: 'g', Text: "g"}); !strings.HasSuffix(lastRow(m), "Esc cancel") {
		t.Errorf("after the next key: %q", lastRow(m))
	}
}

// From a page the window is in the middle; on the Board it is under its card.
func TestMergeWhereItStands(t *testing.T) {
	m, _, _ := mergeBox(t)
	l := m.mergeLayoutOf()
	if b := l.box; l.card.H != 0 || b.X != (120-72)/2 || b.Y != (39-b.H)/2 {
		t.Errorf("from the page: %+v, card %+v", b, l.card)
	}
	m, _, _ = boardBox(t, func(*bus.MergeQueueRecord) {})
	if l = m.mergeLayoutOf(); l.card.H == 0 || l.box.Y != l.card.Y+l.card.H {
		t.Errorf("on the Board: %+v, card %+v", l.box, l.card)
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 20}) // no room under it
	if l = m.mergeLayoutOf(); l.box.Y != (19-l.box.H)/2 || !l.fits {
		t.Errorf("with no room under the card: %+v, card %+v", l.box, l.card)
	}
}

// Read the code: its esc comes back to the question, until another page was opened over
// it; a PR that left meanwhile is said, and asks nothing.
func TestMergeReadTheCodeComesBack(t *testing.T) {
	read := func() (Model, *mergeFake, func(time.Duration)) {
		m, f, wait := boardBox(t, func(*bus.MergeQueueRecord) {})
		m = sayKey(t, m, tea.Key{Code: 'F', Text: "F"})
		wait(time.Second)
		if p := m.rd.top(); m.ui.merge != nil || p == nil || p.kind != ovMerge || p.key != mrGreen {
			t.Fatalf("F: open %v, page %+v", m.ui.merge != nil, p)
		}
		return m, f, wait
	}
	m, f, _ := read()
	m = keys(t, m, kEsc)
	if m.ui.merge == nil || m.rd.open() || m.ui.merge.card != "merge:"+mrGreen {
		t.Fatalf("esc: %+v, %d pages", m.ui.merge, len(m.rd.pages))
	}
	m, _, _ = read()
	m = run(t, m, m.push(page{kind: ovHelp}))
	m = keys(t, m, kEsc, kEsc)
	wantNoYes(t, m, f, false, "")
	if m.rd.open() {
		t.Error("esc on the page did not leave it")
	}
	m, _, _ = read()
	m.cfg.st.mergeQ.Items = nil
	m = keys(t, yesPoll(t, m, shellNow.Add(time.Second)), kEsc)
	wantNoYes(t, m, f, false, "no longer in the merge queue")

	// A yes given on that page: its esc is its own again.
	m, f, wait := read()
	m = keys(t, m, 'm')
	wait(time.Second)
	m = say(t, m)
	wait(time.Second)
	wantYes(t, m, f)
	if m = keys(t, m, kEsc); m.ui.merge != nil || m.rd.open() {
		t.Errorf("esc after the yes: question %v, %d pages, flash %q", m.ui.merge != nil, len(m.rd.pages), m.ui.flash)
	}
}

// From the chat's card: the page comes back to the question, and the question to the
// chat.
func TestMergeReadTheCodeFromTheChat(t *testing.T) {
	m, f, wait := mergeCard(t, askWord)
	m = tap(t, m, kDown, kEnter)
	if m.ui.merge == nil {
		t.Fatalf("no window: %q", m.ui.flash)
	}
	wait(time.Second)
	m = sayKey(t, m, kRight)
	wait(time.Second)
	m = sayKey(t, m, tea.Key{Code: 'F', Text: "F"})
	if p := m.rd.top(); p == nil || p.kind != ovMerge || m.ui.compose != nil {
		t.Fatalf("F: page %+v, the chat over it %v", p, m.ui.compose != nil)
	}
	wait(time.Second)
	if m = keys(t, m, kEsc); m.ui.merge == nil {
		t.Fatalf("esc: no question, flash %q", m.ui.flash)
	}
	wait(time.Second)
	m = keys(t, m, kEsc)
	if m.chatState() == nil || m.ui.merge != nil || m.rd.open() || len(f.calls) != 0 {
		t.Errorf("esc on the question: chat %v, calls %v", m.chatState() != nil, f.calls)
	}
}

// After a yes the Board selects the next PR that waits, and the last row says what is
// left; a yes that could not be written says so, and the selection stays there.
func TestMergeTheNextOneAfterAYes(t *testing.T) {
	m, f, _ := boardBox(t, second)
	m = say(t, m)
	if want := "your yes for PR #309 is with master: 1 more waits, m opens the next"; len(f.calls) != 1 || m.ui.flash != want || m.lists.now.Selected() != "merge:"+strings.Repeat("d", 40) {
		t.Errorf("calls %v, flash %q, selected %q", f.calls, m.ui.flash, m.lists.now.Selected())
	}

	m, _, wait := boardBox(t, second) // the fake refuses 310
	m = keys(t, m, kEsc)
	m.selectCardKey("merge:" + strings.Repeat("d", 40))
	m = keys(t, m, 'm')
	wait(time.Second)
	m = say(t, m)
	if !strings.Contains(m.ui.flash, "merge yes not sent") || m.lists.now.Selected() != "merge:"+mrGreen {
		t.Errorf("not written: flash %q, selected %q", m.ui.flash, m.lists.now.Selected())
	}
	if !m.mergeCardWaits("merge:" + strings.Repeat("d", 40)) {
		t.Error("its card does not wait again")
	}

	m, _, _ = boxOn(t, second) // off the Board
	if m = say(t, m); m.ui.flash != "your yes for PR #309 is with master: 1 more waits" {
		t.Errorf("off the Board: %q", m.ui.flash)
	}
}

// A queue that is not current takes no yes, by any way, the word's too.
func TestMergeAQueueNotCurrentTakesNoYes(t *testing.T) {
	old := func(q *bus.MergeQueueRecord) {
		q.ItemsAt = shellNow.Add(-bus.MergeQueueFresh - time.Minute).UnixMilli()
		q.AttemptedAt = q.ItemsAt
	}
	for _, k := range yesKeys {
		m, f, _ := boxOn(t, old)
		wantNoYes(t, sayKey(t, m, k), f, false, "last read 11m ago")
	}
	m, f, _ := boxOn(t, old)
	x, y := onScreen(t, m, "[ Merge ]")
	wantNoYes(t, clickRun(t, m, x+3, y), f, false, "last read 11m ago")
	m, f, wait := boxOn(t, func(q *bus.MergeQueueRecord) { old(q); askWord(q) })
	m = typeText(t, m, guardrailWord)
	wait(time.Second)
	wantNoYes(t, sayKey(t, m, kEnter), f, false, "last read 11m ago")
}

// The word, once asked, is asked to the end, and what was typed is written with its proof
// though the row is an ordinary one again.
func TestMergeTheWordStaysAsked(t *testing.T) {
	m, f, wait := boxOn(t, askWord)
	m.cfg.st.mergeQ.Items[0].Guardrail = nil
	m = yesPoll(t, m, shellNow.Add(time.Second))
	wantNoYes(t, say(t, m), f, true, "")
	wait(time.Second)
	m = keys(t, m, kBackspce)
	m = typeText(t, m, guardrailWord)
	wait(time.Second)
	if m = sayKey(t, m, kEnter); len(f.calls) != 1 || f.calls[0] != "guardrail charlie "+mrGreen {
		t.Errorf("calls %v", f.calls)
	}
}

// A paste in one write, its keys far apart by the clock: a poll drawn between two, or a
// machine that stalls, is no time the person took. Only the mark says nothing waited.
func TestMergeAPasteOnASlowMachine(t *testing.T) {
	paste := func(m Model, wait func(time.Duration), ks ...tea.Key) (Model, []tea.Cmd) {
		var marks []tea.Cmd
		for _, k := range ks {
			next, cmd := m.Update(tea.KeyPressMsg(k))
			m, marks = next.(Model), append(marks, cmd)
			_ = m.View()
			wait(300 * time.Millisecond) // what stood between it and the key that waited
		}
		return m, marks
	}
	end := func(t *testing.T, m Model, marks []tea.Cmd) Model {
		for _, c := range marks {
			m = run(t, m, c)
		}
		return m
	}
	word := func() (ks []tea.Key) {
		for _, r := range guardrailWord {
			ks = append(ks, tea.Key{Code: r, Text: string(r)})
		}
		return ks
	}()
	m, f, wait := boxOn(t, askWord)
	m, marks := paste(m, wait, append(slices.Clone(word), kEnter)...)
	m = end(t, m, marks)
	wantNoYes(t, m, f, true, "")
	if lastRow(m) != mergeWordPasteNote {
		t.Errorf("it is not explained: %q", lastRow(m))
	}
	if m = sayKey(t, m, kEnter); len(f.calls) != 1 { // alone, once the marks are back
		t.Errorf("Enter alone after it: calls %v", f.calls)
	}

	for _, k := range yesKeys { // behind a letter, and with the m that opens it
		m, f, wait := mergeBox(t)
		m, marks := paste(m, wait, tea.Key{Code: 'x', Text: "x"}, k)
		wantNoYes(t, end(t, m, marks), f, true, "")

		wait = handClock(t)
		m, f = yesShell(t)
		m, marks = paste(onMergePage(t, m, mrGreen), wait, tea.Key{Code: 'm', Text: "m"}, k)
		wantNoYes(t, end(t, m, marks), f, true, "")
	}
	m, f, wait = mergeBox(t) // behind a marked paste
	next, mark := m.Update(tea.PasteMsg{Content: "x"})
	wait(300 * time.Millisecond)
	m, marks = paste(next.(Model), wait, kY)
	wantNoYes(t, end(t, m, append([]tea.Cmd{mark}, marks...)), f, true, "")
}
