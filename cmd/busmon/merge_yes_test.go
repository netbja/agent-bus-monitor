package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// dev-review §F.2 and §F.3, with a set clock: the card after the person's yes.

// yesShell is a shell over a shared record of mrRecord's queue, its Board
// drawn from takeSnapshot, and its writer.
func yesShell(t *testing.T) (Model, *mergeFake) {
	t.Helper()
	m, f := mkShell(t, nil, "", nil)
	st := newPollShared("charlie")
	st.lastPollAt = shellNow
	st.mergeQ, st.mergeQRead, st.mergeYes.max = mrRecord(shellNow), true, 30*time.Minute
	m.cfg.st = st
	return yesPoll(t, m, shellNow), f
}

// yesPoll is a poll landing at now.
func yesPoll(t *testing.T, m Model, now time.Time) Model {
	t.Helper()
	return step(t, m, pollMsg{snap: takeSnapshot(m.cfg.st, now), at: now})
}

// yesCard is head's card: its column and its words.
func yesCard(m Model, head string) (boardCol, string) {
	for col, items := range m.board.Cols {
		for _, it := range items {
			for _, c := range it.Cards {
				if slices.ContainsFunc(c.Row.Records, func(r nowRecord) bool { return r.Kind == "merge" && r.ID == head }) {
					return boardCol(col), strings.Join(cardText(c), " | ")
				}
			}
		}
	}
	return -1, ""
}

func wantYesCard(t *testing.T, m Model, where string, col boardCol, words string, forYou int) {
	t.Helper()
	got, text := yesCard(m, mrGreen)
	if got != col || !strings.Contains(text, words) || m.board.forYouCount() != forYou {
		t.Errorf("%s: in %v (%q), %d for you; want %v (%q), %d", where, got, text, m.board.forYouCount(), col, words, forYou)
	}
	listed := slices.ContainsFunc(m.forYou, func(it attentionItem) bool { return it.Head == mrGreen })
	if with := strings.Contains(words, nowMerging); listed == with { // a row not mergeable is listed, amber, as before
		t.Errorf("%s: in the popup's list: %v", where, listed)
	}
}

// sendYes presses m then y on the merge page; the write is the command
// returned, not run yet.
func sendYes(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	wait := handClock(t)
	m = keys(t, onMergePage(t, m, mrGreen), 'm')
	wait(time.Second)
	m, cmd := pressYes(t, m, kY)
	wait(time.Second) // past the keys dropped after a y
	return m, cmd
}

// The busmon that sent the yes moves the card as it sends, keeps it moved
// through a poll and the live tail, refuses a second yes, and forgets its own
// after the same 10 minutes: here no record says anything.
func TestTheSenderRemembersItsYesTenMinutes(t *testing.T) {
	m, f := yesShell(t)
	wantYesCard(t, m, "before", boardMerge, "ready", 1)
	m, cmd := sendYes(t, m)
	if m.ui.merge != nil {
		t.Error("the dialog is still open")
	}
	wantYesCard(t, m, "as it sends", boardMerge, "merging · yes 0s ago", 0)
	if r, ok := m.nowRowByKey("merge:" + mrGreen); !ok || slices.Contains(r.Actions, "m merge") || nowMergeAsks(r) {
		t.Errorf("the card still offers m: %+v", r.Actions)
	}
	if cs := m.inboxCards(&chatView{}, nil); !slices.ContainsFunc(cs, func(c inboxCard) bool { return c.key == "merge:"+mrGreen && c.outcome == "a yes is recorded" }) {
		t.Errorf("master's chat does not say the yes was given: %+v", cs)
	}
	m = keys(t, m, 'm')
	if m.ui.merge != nil || !strings.Contains(m.ui.flash, "your yes is with master since 0s") {
		t.Errorf("m again: dialog %v, flash %q", m.ui.merge != nil, m.ui.flash)
	}
	m = run(t, m, cmd)
	if len(f.calls) != 1 || !strings.Contains(m.ui.flash, "went to master") {
		t.Fatalf("calls %v, flash %q", f.calls, m.ui.flash)
	}
	late := shellNow.Add(mergeYesWait - time.Second)
	m = yesPoll(t, m, late)
	wantYesCard(t, m, "a poll at 9m59s", boardMerge, "merging · yes 9m ago", 0)
	m = step(t, m, tailMsg{})
	wantYesCard(t, m, "the live tail at 9m59s", boardMerge, "merging · yes 9m ago", 0)
	m = yesPoll(t, m, shellNow.Add(mergeYesWait))
	wantYesCard(t, m, "10 minutes", boardMerge, "ready", 1)
	if m = keys(t, m, 'm'); m.ui.merge == nil {
		t.Errorf("m after 10 minutes opens nothing: %q", m.ui.flash)
	}
}

// A refused yes is not with master: the card is back at once, and stays.
func TestARefusedYesIsForgotten(t *testing.T) {
	m, _ := yesShell(t)
	m.cfg.st.mergeQ.Items[0].Number = 310 // the fake refuses any but 309
	m = yesPoll(t, m, shellNow)
	m, cmd := sendYes(t, m)
	wantYesCard(t, m, "as it sends", boardMerge, "merging", 0)
	m = run(t, m, cmd)
	wantYesCard(t, m, "refused", boardMerge, "ready", 1)
	m = yesPoll(t, m, shellNow.Add(time.Second))
	wantYesCard(t, m, "refused, the next poll", boardMerge, "ready", 1)
	if !strings.Contains(m.ui.flash, "merge yes not sent") {
		t.Errorf("flash %q", m.ui.flash)
	}
}

// The queue says the PR is no longer mergeable: it waits for the person again though the yes
// is fresh; once that yes ended, an ordinary row in Merge with its reason.
func TestAYesOnAPRNoLongerMergeable(t *testing.T) {
	m, _ := yesShell(t)
	m, _ = sendYes(t, m)
	it := &m.cfg.st.mergeQ.Items[0]
	it.Ready, it.Mergeable, it.Reasons = false, false, []string{"CI red: unit"}
	m = yesPoll(t, m, shellNow.Add(time.Minute))
	wantYesCard(t, m, "its CI is red", boardMerge, "not merged yet · your yes holds until ", 1)
	m = yesPoll(t, m, shellNow.Add(mergeYesWait))
	wantYesCard(t, m, "its yes forgotten", boardMerge, "CI red: unit", 0)
}

// Only the merge leaves For you: a line for the person that names its PR would
// fold into its row, so with the merge gone it is a row of its own, and N
// leaves it unread until it is opened (reviewer-codex r1).
func TestALineNamingAPRWithMasterStays(t *testing.T) {
	const text = "PR 309: read the rollback notes"
	report := func(needs string) []bus.Event {
		r := repEv(0, "master", text)
		r.Needs = needs
		return []bus.Event{r, noticeEv(1, 0, "master", "charlie")}
	}
	for _, c := range []struct {
		name string
		evs  []bus.Event
		line string
	}{
		{"--needs read", report(bus.NeedsRead), rid(0)},
		{"--needs answer", report(bus.NeedsAnswer), rid(0)},
		{"a message", []bus.Event{{Kind: "cmd", ID: rid(7), From: "master", Target: "charlie", Type: bus.CmdDirective, Message: text}}, rid(7)},
	} {
		m, _ := yesShell(t)
		for _, e := range c.evs {
			m.feed.add(e, "charlie")
		}
		holds := func(where string, merge bool) {
			t.Helper()
			rows, held := 0, false
			for _, it := range m.forYou {
				if it.Head == mrGreen {
					rows++
				}
				held = held || slices.Contains(it.Held, c.line)
			}
			if (rows == 1) != merge || !held || slices.Contains(m.markAllSet(""), c.line) {
				t.Errorf("%s, %s: the merge listed %d times, the line held %v, N marks %v", c.name, where, rows, held, m.markAllSet(""))
			}
		}
		m.refresh()
		holds("before the yes", true)
		m, _ = sendYes(t, m)
		holds("with master", false)

		m, _ = yesShell(t)
		m, _ = sendYes(t, m)
		m = step(t, m, tailMsg{events: c.evs})
		holds("sent after the yes", false)
	}
}

// Another busmon's yes read while the dialog is open: y sends no second.
func TestYSendsNoSecondYes(t *testing.T) {
	m, f := yesShell(t)
	wait := handClock(t)
	m = keys(t, onMergePage(t, m, mrGreen), 'm')
	wait(time.Second)
	m.cfg.st.mergeYes.asked = map[string]bus.MergeAsk{bus.MergeSaidField(309, mrGreen): {Person: "charlie", At: shellNow.Add(-12 * time.Second)}}
	m = say(t, yesPoll(t, m, shellNow))
	if m.ui.merge != nil || len(f.calls) != 0 || !strings.Contains(m.ui.flash, "your yes is with master since 12s") {
		t.Errorf("dialog %v, calls %v, flash %q", m.ui.merge != nil, f.calls, m.ui.flash)
	}
}

// From the Board: y closes the dialog on that same update, so m right after
// it, the write not back yet, is refused. The card with master keeps its page
// (v, reviewer-codex r2), and the page the messages about its PR.
func TestTheCardWithMasterOnTheBoard(t *testing.T) {
	m, f := yesShell(t)
	r := repEv(0, "master", "PR 309: read the rollback notes")
	r.Needs = bus.NeedsRead
	m.feed.add(r, "charlie")
	m.feed.add(noticeEv(1, 0, "master", "charlie"), "charlie")
	key := "merge:" + mrGreen
	m = keys(t, m, '1')
	m.selectCardKey(key)
	wait := handClock(t)
	m = keys(t, m, 'm')
	wait(time.Second)
	if m.ui.merge == nil {
		t.Fatalf("setup: no dialog from the Board, flash %q", m.ui.flash)
	}
	m, _ = pressYes(t, m, kY)
	m = keys(t, m, 'm')
	if m.ui.merge != nil || strings.Contains(m.grid().plain(), "[ Merge ]") || !strings.Contains(m.ui.flash, "your yes is with master since 0s") || len(f.calls) != 0 {
		t.Fatalf("y then m: dialog %v, flash %q", m.ui.merge != nil, m.ui.flash)
	}
	m.selectCardKey(key)
	if row, ok := m.nowRowByKey(key); !ok || !m.nowHasPage(row) {
		t.Error("the card does not offer its page")
	}
	m = keys(t, m, 'v')
	if top := m.rd.top(); top == nil || top.kind != ovMerge || top.key != mrGreen {
		t.Fatalf("v opened %+v, flash %q", top, m.ui.flash)
	}
	hasMessages := func(where string) {
		t.Helper()
		if g := m.grid().plain(); !strings.Contains(g, "Context") || !strings.Contains(g, "read the rollback notes") {
			t.Errorf("%s: the page without the messages about its PR:\n%s", where, g)
		}
	}
	hasMessages("v")
	m = keys(t, m, kEsc)
	m = withReminder(m, mrGreen) // the popup, open since before the yes
	m = run(t, m, m.reminderAct())
	hasMessages("the popup's enter")
}

// A merge joined to its request's row moves that card, whatever the request's
// own state; with a second PR on the row, m is about the one not said yes to.
func TestAYesOnARequestsCard(t *testing.T) {
	m, _ := yesShell(t)
	st := m.cfg.st
	st.board = map[string]bus.BoardEntry{"request-priority": {Owner: "coder", State: "accepted", Updated: shellNow.Unix(),
		Request: &bus.RequestInfo{ID: msID(shellNow), From: "master", Target: "coder", CreatedAt: shellNow.UnixMilli(), AcceptedAt: shellNow.UnixMilli()}}}
	st.requests = boardRequests(st.board)
	st.mergeYes.asked = map[string]bus.MergeAsk{bus.MergeSaidField(309, mrGreen): {Person: "charlie", At: shellNow.Add(-time.Minute)}}
	m = yesPoll(t, m, shellNow)
	wantYesCard(t, m, "an accepted request", boardMerge, "merging · yes 1m ago", 0)

	second := st.mergeQ.Items[0]
	second.Number, second.Head = 311, strings.Repeat("a", 40)
	st.mergeQ.Items = append(slices.Clone(st.mergeQ.Items), second)
	m = yesPoll(t, m, shellNow)
	m.boardSelect(boardMerge, "task:request-priority")
	m.refresh()
	m.nowMerge()
	if m.ui.merge == nil || m.ui.merge.it.Number != 311 {
		t.Errorf("m on the row: %+v, flash %q", m.ui.merge, m.ui.flash)
	}
}

// What a yes says, by its age, merge.approval_max and the queue.
func TestWhatAYesSays(t *testing.T) {
	now := time.Date(2026, 12, 25, 14, 2, 0, 0, time.Local)
	ago := func(d time.Duration) bus.MergeAsk { return bus.MergeAsk{Person: "charlie", At: now.Add(-d)} }
	const m, h = time.Minute, time.Hour
	for _, c := range []struct {
		name       string
		asked, own time.Duration // 0 none
		mergeable  bool
		max        time.Duration
		want       mergeYesState
		words      string
	}{
		{"none", 0, 0, true, 30 * m, yesNone, ""},
		{"just given", 12 * time.Second, 0, true, 30 * m, yesWith, "yes 12s ago"},
		{"a clock behind", -time.Second, 0, true, 30 * m, yesWith, "yes 0s ago"},
		{"10 minutes", 10 * m, 0, true, 30 * m, yesBack, "not merged yet · your yes holds until 14:22"},
		{"not mergeable", m, 0, false, 30 * m, yesBack, "not merged yet · your yes holds until 14:31"},
		{"at its end", 30 * m, 0, true, 30 * m, yesEnded, "your yes has ended · m to give it again"},
		{"at its end, not mergeable", 30 * m, 0, false, 30 * m, yesNone, ""},
		{"the person's 1h", 31 * m, 0, true, h, yesBack, "not merged yet · your yes holds until 14:31"},
		{"the person's 5m: no longer with master", 6 * m, 0, true, 5 * m, yesEnded, "your yes has ended · m to give it again"},
		{"the sender's, not mergeable", 0, m, false, 30 * m, yesBack, "not merged yet · your yes holds until 14:31"},
		{"the sender's, 10 minutes", 0, 10 * m, true, 30 * m, yesNone, ""},
		{"a second yes over an old record", 40 * m, m, true, 30 * m, yesWith, "yes 1m ago"},
		{"another's newer record", m, 9 * m, true, 30 * m, yesWith, "yes 1m ago"},
	} {
		f := bus.MergeSaidField(7, mrGreen)
		y := mergeYeses{max: c.max}
		if c.asked != 0 {
			y.asked = map[string]bus.MergeAsk{f: ago(c.asked)}
		}
		if c.own != 0 {
			y.own = map[string]bus.MergeAsk{f: ago(c.own)}
		}
		if st, words := y.of(bus.MergeItem{Number: 7, Head: mrGreen, Mergeable: c.mergeable}, now); st != c.want || words != c.words {
			t.Errorf("%s: %v %q, want %v %q", c.name, st, words, c.want, c.words)
		}
		if st, _ := y.of(bus.MergeItem{Number: 7, Head: mrAmber, Mergeable: true}, now); st != yesNone {
			t.Errorf("%s: another head: %v", c.name, st)
		}
	}
}

// mqAskedReader is a queue with its yeses recorded, and the ACL's checks.
type mqAskedReader struct {
	mqSaidReader
	asked  map[string]bus.MergeAsk
	now    time.Time
	err    error
	acl    error
	checks int
}

func (r *mqAskedReader) MergeAsked(context.Context) (map[string]bus.MergeAsk, time.Time, error) {
	return r.asked, r.now, r.err
}
func (r *mqAskedReader) MergeACLEnforced(context.Context) error { r.checks++; return r.acl }

// The read believes a record only on a broker with its users on, asks about
// them once in 5 minutes and only for a row listed, and keeps what it read
// when a read fails. A yes is put on this machine's clock.
func TestReadMergeYeses(t *testing.T) {
	ctx, f := context.Background(), bus.MergeSaidField(309, mrGreen)
	broker := time.Now().Add(-time.Hour) // the broker's clock is an hour behind
	r := &mqAskedReader{mqSaidReader: mqSaidReader{fakeReader: &fakeReader{}, rec: mrRecord(shellNow)}, now: broker,
		asked: map[string]bus.MergeAsk{bus.MergeSaidField(1, mrGreen): {Person: "charlie", At: broker}}}
	st := &shared{}
	readMergeQueue(ctx, r, st)
	if r.checks != 0 || len(st.mergeYes.asked) != 0 || st.mergeYes.max != 30*time.Minute {
		t.Fatalf("a yes to no listed row: %d checks, %+v", r.checks, st.mergeYes)
	}
	r.asked = map[string]bus.MergeAsk{f: {Person: "charlie", At: broker.Add(-time.Minute)}}
	readMergeQueue(ctx, r, st)
	readMergeQueue(ctx, r, st)
	if age := time.Since(st.mergeYes.asked[f].At).Round(2 * time.Second); r.checks != 1 || age != time.Minute {
		t.Fatalf("%d checks, a yes %s old, want 1 and 1m", r.checks, age)
	}
	blocked := bus.MergeSaidField(903, mrAmber) // a row that is not mergeable says its yes too
	r.asked[blocked] = r.asked[f]
	readMergeQueue(ctx, r, st)
	if _, ok := st.mergeYes.asked[blocked]; !ok {
		t.Error("the yes to a blocked row is not read")
	}
	r.asked = map[string]bus.MergeAsk{f: r.asked[f]}
	readMergeQueue(ctx, r, st)
	r.err = errors.New("down")
	readMergeQueue(ctx, r, st)
	if len(st.mergeYes.asked) != 1 {
		t.Error("a failed read dropped the yes")
	}
	r.err, r.acl = nil, bus.ErrMergeACLOff
	st.mergeTrust.at = time.Now().Add(-mergeTrustEvery)
	readMergeQueue(ctx, r, st)
	readMergeQueue(ctx, r, st)
	if r.checks != 2 || len(st.mergeYes.asked) != 0 {
		t.Errorf("the ACL off since: %d checks, %v", r.checks, st.mergeYes.asked)
	}
}

// While a yes is with master the queue is marked due every 30 s, with nothing
// open; not before, and not once its row left.
func TestMergeDueWhileAYesIsWithMaster(t *testing.T) {
	m, _ := yesShell(t)
	f := &saidFake{fakeWriter: &fakeWriter{}}
	m.cfg.w = f
	due := func(at time.Duration) int {
		m.now = shellNow.Add(at)
		if cmd := m.mergeDue(); cmd != nil {
			cmd()
		}
		return f.due
	}
	if due(0) != 0 {
		t.Fatal("marked due with no yes")
	}
	m.snap.mergeYes.asked = map[string]bus.MergeAsk{bus.MergeSaidField(309, mrGreen): {Person: "charlie", At: shellNow}}
	if a, b, c := due(time.Second), due(30*time.Second), due(31*time.Second); a != 1 || b != 1 || c != 2 {
		t.Errorf("due marks %d %d %d, want 1 1 2", a, b, c)
	}
	m.snap.mergeQ.Items = nil
	if n := due(2 * time.Minute); n != 2 {
		t.Errorf("marked due once the row left: %d", n)
	}
}

// markedFake is a broker whose record of the yes is asked.
type markedFake struct {
	mergeFake
	mqAskedReader
}

// The flash says when the record is not the one just written.
func TestTheFlashSaysNotMarked(t *testing.T) {
	f, sent := bus.MergeSaidField(309, mrGreen), bus.IDTime("5-0")
	for name, c := range map[string]struct {
		asked  map[string]bus.MergeAsk
		err    error
		marked bool
	}{
		"written":        {map[string]bus.MergeAsk{f: {Person: "charlie", At: sent}}, nil, true},
		"none":           {nil, nil, false},
		"an earlier yes": {map[string]bus.MergeAsk{f: {Person: "charlie", At: sent.Add(-time.Millisecond)}}, nil, false},
		"another's":      {map[string]bus.MergeAsk{f: {Person: "dana", At: sent}}, nil, false},
		"not read":       {nil, errors.New("WRONGTYPE"), false},
	} {
		m, _ := yesShell(t)
		m.cfg.w = &markedFake{mergeFake: mergeFake{fakeWriter: &fakeWriter{}}, mqAskedReader: mqAskedReader{asked: c.asked, err: c.err}}
		m, cmd := sendYes(t, m)
		m = run(t, m, cmd)
		if !strings.Contains(m.ui.flash, "went to master") || strings.Contains(m.ui.flash, "not marked") == c.marked {
			t.Errorf("%s: %q", name, m.ui.flash)
		}
		wantYesCard(t, m, name, boardMerge, "merging", 0)
	}
}
