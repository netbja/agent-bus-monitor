package busmon

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// Where these tests say For you: since uxB1 the card is in Merge throughout, and
// has its amber bar and its entry on the For you line while it waits.
//
// F2 (spec 2026-12-22 dev review, §F.2): once the person said yes, the card is
// in Merge and asks nothing of them, in every busmon, until the PR leaves the
// queue or its yes led nowhere.

// mergeQuestion is m's dialog, whatever answers it: a typed word, or y and the
// buttons (mergeY). Since mb2 the question is on its border; the chat's card, which
// has the same one, has no border.
var mergeQuestion = regexp.MustCompile(`Merge PR \d+ \([0-9a-f]+\)\?|╭─ +Merge PR #\d+( into \S+)?\?`)

// asksWord is how m's dialog asks for the word of a guardrail change.
func asksWord(t *testing.T) string {
	if inForce(t, "mb2") {
		return "Type the word guardrail to merge."
	}
	return "Type guardrail"
}

// opensMerge presses m on an ordinary PR's card selected and waits for its
// dialog, which asks for y or a click once mergeY is in force, a typed yes
// before.
func opensMerge(t *testing.T, s *Screen, where string) {
	t.Helper()
	s.Press("m")
	s.Until(5*time.Second, where+": m opens the merge dialog", func() bool { return mergeQuestion.MatchString(s.Text()) })
	text := s.Text()
	word := strings.Contains(text, "Type yes")
	buttons := strings.Contains(text, "[ Merge ]") && strings.Contains(text, "[ Cancel ]")
	if y := inForce(t, "mergeY"); word == y || buttons != y {
		t.Fatalf("%s: the dialog asks for a typed yes: %v, has its buttons: %v; mergeY in force: %v\n%s", where, word, buttons, y, text)
	}
}

// saysYes answers the dialog open with the person's yes, waits until it closes,
// and presses then, if any, right after.
func saysYes(t *testing.T, s *Screen, then string) {
	t.Helper()
	closed := func() bool { return !mergeQuestion.MatchString(s.Text()) }
	if !inForce(t, "mergeY") {
		// The word and its Enter in one write, as a fast hand sends them; a key
		// that follows at once goes with the Enter.
		if then == "" {
			s.Type("yes" + KeyEnter)
		} else {
			s.Type("yes")
			s.Type(KeyEnter + then)
		}
		s.Until(5*time.Second, "the dialog closes after the yes", closed)
		return
	}
	// Keys that come within 50 ms of each other are a paste, and a loaded busmon
	// can draw the dialog after m's settle has ended.
	time.Sleep(200 * time.Millisecond)
	s.Press("y")
	s.Until(5*time.Second, "the dialog closes after the yes", closed)
	if then != "" {
		s.Type(then)
	}
}

// ciRed is it once its check "unit" failed, as the queue's own judge writes it.
func ciRed(it bus.MergeItem) bus.MergeItem {
	it.CI, it.CIRed = mergequeue.CIRed, []string{"unit"}
	v := mergequeue.Readiness(it, "dev")
	it.Ready, it.Mergeable, it.Reasons, it.Note = v.Ready, v.Mergeable, v.Reasons, v.Note
	return it
}

// mergeCard is a PR's card: its column, and its second line. A flash can name
// the PR too: a card has its bar, or its frame.
func mergeCard(t *testing.T, s *Screen, name string) (col, line string) {
	cols := Columns(t, s)
	for _, p := range s.FindAll(name) {
		x, y := p[0], p[1]
		if _, bar := barAt(s, x, y); !bar && !framedAt(s, x, y) {
			continue
		}
		if c := cols[ColumnOf(cols, x)]; c.Name != "" && y > c.Y {
			return c.Name, noFrame(colText(s, c, y+1))
		}
	}
	return "", ""
}

// forYouN is the header's count of what waits for the person, another project's
// ("other: 2 for you") left out.
func forYouN(s *Screen) int {
	m := regexp.MustCompile(`(?:◆|\s{2}) ?(\d+) for you`).FindStringSubmatch(s.Line(0) + s.Line(1))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// waitCard waits until name is in col (none: "") with want in its second line,
// and the header counts n. "For you" says that it waits for the person: since
// uxB1 it is in Merge then too, with an amber bar and an entry on the line,
// which it has not once it waits no more; and the line's count is the header's.
func waitCard(t *testing.T, s *Screen, where, name, col, want string, n int) {
	t.Helper()
	asks := col == "For you"
	if asks {
		col = youCol(t, "Merge")
	}
	var gotCol, line, bar string
	var entry bool
	var l youLine
	if !s.WaitFor(12*time.Second, func(string) bool {
		gotCol, line = mergeCard(t, s, name)
		if gotCol != col || !strings.Contains(line, want) || forYouN(s) != n {
			return false
		}
		if !inForce(t, "uxB1") {
			return true
		}
		bar, entry = youMarks(t, s, name)
		l, _ = readYou(s)
		return l.N == n && entry == asks && (bar == "" || (bar == "amber") == asks)
	}) {
		t.Fatalf("%s: %s is in %q (%q; bar %q, on the line %v) and %d wait for the person (the line says %d), want %q (%q; waiting %v) and %d\n%s",
			where, name, gotCol, line, bar, entry, forYouN(s), l.N, col, want, asks, n, s.Text())
	}
}

// inspects waits until the inspector of the card selected holds want.
func inspects(t *testing.T, s *Screen, where, want string) {
	t.Helper()
	if !s.WaitFor(5*time.Second, func(string) bool {
		return strings.Contains(strings.Join(strings.Fields(strings.Join(inspectorText(s), " ")), " "), want)
	}) {
		t.Errorf("%s: the inspector does not say %q\n%s", where, want, strings.Join(inspectorText(s), "\n"))
	}
}

// refusesM presses m on the card selected: words, and no dialog.
func refusesM(t *testing.T, s *Screen, where string) {
	t.Helper()
	s.Press("m")
	if !s.WaitFor(3*time.Second, func(text string) bool { return strings.Contains(text, "your yes is with master since ") }) {
		t.Errorf("%s: m does not say who has the yes\n%s", where, s.Text())
	}
	if mergeQuestion.MatchString(s.Text()) {
		t.Errorf("%s: m asks for a second yes\n%s", where, s.Text())
		s.Press(KeyEsc)
	}
}

// takesM presses m on the card selected: the dialog opens; Esc closes it.
func takesM(t *testing.T, s *Screen, where string) {
	t.Helper()
	opensMerge(t, s, where)
	s.Press(KeyEsc)
	s.Until(3*time.Second, where+": esc closes the dialog", func() bool { return !mergeQuestion.MatchString(s.Text()) })
}

// TestDrF2TheYesMovesTheCard: in the busmon that sent it, in another and in
// one started later; m sends no second one; the merge done, the card goes.
func TestDrF2TheYesMovesTheCard(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	guarded := mergeItem(103, "Change a guardrail", "someone/guard", true)
	guarded.Guardrail = []string{"tests/acceptance/x_test.go"}
	other := mergeItem(102, "Another one", "someone/other", true)
	w.MergeQueue(mergeItem(101, "A first one", "someone/first", true), other, guarded)
	a, b := w.Launch(refCols, refRows), w.Launch(refCols, refRows)
	for _, s := range []*Screen{a, b} {
		waitCard(t, s, "before", "PR 101", "For you", "", 3)
	}

	ClickCard(t, a, "PR 101")
	opensMerge(t, a, "the sender")
	// saysYes waits for the first dialog to go: only then is one on screen a
	// second.
	saysYes(t, a, "m")
	a.Settle(150*time.Millisecond, 3*time.Second)
	// Since mb2 the selection has gone to the next PR that waits, and m asks about
	// that one.
	if next := inForce(t, "mb2") && boxed("10[23]").MatchString(a.Text()); next {
		a.Press(KeyEsc)
		boxGone(t, a, "esc on the next one's question")
	} else if mergeQuestion.MatchString(a.Text()) {
		t.Errorf("m right after the yes asks for a second one\n%s", a.Text())
		a.Press(KeyEsc)
	}
	waitCard(t, a, "the sender", "PR 101", "Merge", "merging · yes ", 2)
	waitCard(t, b, "another busmon", "PR 101", "Merge", "merging · yes ", 2)
	c := w.Launch(refCols, refRows)
	waitCard(t, c, "a busmon started later", "PR 101", "Merge", "merging · yes ", 2)
	for name, s := range map[string]*Screen{"the sender": a, "another busmon": b, "a busmon started later": c} {
		ClickCard(t, s, "PR 101")
		refusesM(t, s, name)
	}
	if e, p := w.Yeses(101); e != 1 || p != 1 {
		t.Errorf("%d entries to master and %d proofs, want one yes", e, p)
	}

	ClickCard(t, a, "PR 103")
	a.Press("m")
	a.WaitText(5*time.Second, asksWord(t))
	if inForce(t, "mb2") { // the word and its Enter in one write are a paste
		a.Type("guardrail")
		time.Sleep(200 * time.Millisecond)
		a.Type(KeyEnter)
	} else {
		a.Type("guardrail" + KeyEnter)
	}
	for name, s := range map[string]*Screen{"the sender": a, "another busmon": b} {
		waitCard(t, s, name+", a guardrail yes", "PR 103", "Merge", "merging · yes ", 1)
	}

	w.MergeQueue(other)
	for name, s := range map[string]*Screen{"the sender": a, "another busmon": b, "a busmon started later": c} {
		waitCard(t, s, name+", merged", "PR 101", "", "", 1)
		waitCard(t, s, name+", merged", "PR 103", "", "", 1)
		waitCard(t, s, name+", not merged", "PR 102", "For you", "", 1)
	}
}

// TestDrF2TheQueueIsRead: while a card waits for master's merge the queue is
// marked due again and again, and only then. The ACL is asked about only once
// there is a record, and not at each refresh (security's N5).
func TestDrF2TheQueueIsRead(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	b := w.As(bus.ACLBusmon)
	reset := func() {
		if err := w.R.ACLLogReset(bgCtx()).Err(); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	if err := b.MergeACLEnforced(bgCtx()); err != nil {
		t.Fatalf("setup: the broker's users are not enforced: %v", err)
	}
	oneCheck := w.RefusedLogins()
	if oneCheck == 0 {
		t.Fatal("setup: a check of the ACL is refused no login")
	}
	reset()
	due := bus.MergeQueueDueKey(w.Project)
	marked := func(d time.Duration) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if w.R.Exists(bgCtx(), due).Val() != 0 {
				return true
			}
		}
		return false
	}
	it, other := mergeItem(101, "A first one", "someone/first", true), mergeItem(102, "Another one", "someone/other", true)
	w.MergeQueue(it, other)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "before", "PR 101", "For you", "", 2)
	if marked(10 * time.Second) {
		t.Error("the queue is marked due with no yes given")
	}
	if n := w.RefusedLogins(); n != 0 {
		t.Errorf("%d refused logins with no yes given", n)
	}

	w.Asked(it, 0)
	waitCard(t, s, "the yes", "PR 101", "Merge", "merging · yes ", 1)
	for i := 1; i <= 2; i++ {
		if !marked(40 * time.Second) {
			t.Fatalf("the queue is not marked due (mark %d)", i)
		}
		w.R.Del(bgCtx(), due)
	}
	w.MergeQueue(other)
	waitCard(t, s, "merged", "PR 101", "", "", 1)
	w.R.Del(bgCtx(), due) // one may have been on its way
	time.Sleep(time.Second)
	w.R.Del(bgCtx(), due)
	if marked(35 * time.Second) {
		t.Error("the queue is still marked due once the PR left it")
	}
	if n := w.RefusedLogins(); n != oneCheck {
		t.Errorf("%d refused logins, want one check's %d", n, oneCheck)
	}
}

// TestDrF2ItComesBack: the PR that did not merge asks for the person again,
// and the card says how long the yes given holds.
func TestDrF2ItComesBack(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	red := ciRed(mergeItem(101, "A red one", "someone/red", true))
	late, over, soon := mergeItem(102, "A late one", "someone/late", true), mergeItem(103, "One over", "someone/over", true), mergeItem(104, "A soon late one", "someone/soon", true)
	redOver := ciRed(mergeItem(105, "A red one over", "someone/redover", true))
	w.MergeQueue(red, late, over, soon, redOver)
	at := w.Now()
	until := func(age, max time.Duration) string {
		return "not merged yet · your yes holds until " + time.UnixMilli(at).Add(max-age).Local().Format("15:04")
	}
	w.Asked(red, time.Minute)
	w.Asked(late, 11*time.Minute)
	w.Asked(over, 31*time.Minute)
	w.Asked(soon, 9*time.Minute+35*time.Second)
	w.Asked(redOver, 31*time.Minute)
	s := w.Launch(refCols, refRows)
	const ended = "your yes has ended · m to give it again"
	waitCard(t, s, "9m35s after the yes", "PR 104", "Merge", "merging · yes 9m ago", 3)
	waitCard(t, s, "its CI is red", "PR 101", "For you", "not merged yet", 3)
	waitCard(t, s, "11 min after the yes", "PR 102", "For you", "not merged yet", 3)
	waitCard(t, s, "31 min after the yes", "PR 103", "For you", "your yes has ended", 3)
	waitCard(t, s, "31 min after the yes, its CI red", "PR 105", "Merge", "", 3)
	for _, c := range []struct {
		name, want string
		m          bool
	}{{"PR 101", until(time.Minute, 30*time.Minute), false}, {"PR 102", until(11*time.Minute, 30*time.Minute), true}, {"PR 103", ended, true}} {
		ClickCard(t, s, c.name)
		inspects(t, s, c.name, c.want)
		if c.m {
			takesM(t, s, c.name)
		}
	}
	s.Until(40*time.Second, "10 min after the yes, the card is back", func() bool {
		col, line := mergeCard(t, s, "PR 104")
		return waitsForYou(t, s, "PR 104", col, "Merge") && strings.Contains(line, "not merged yet") && forYouN(s) == 4
	})

	w.Set("merge.approval_max", `"1h"`)
	longer := w.Launch(refCols, refRows)
	waitCard(t, longer, "a yes that holds for 1 h", "PR 103", "For you", "not merged yet", 5) // PR 105's holds again too
	ClickCard(t, longer, "PR 103")
	inspects(t, longer, "a yes that holds for 1 h", until(31*time.Minute, time.Hour))
}

// The busmon that sent the yes hears the queue too: the PR no longer mergeable
// is back in For you there, whatever it remembers.
func TestDrF2TheSendersYesGivesWay(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	it := mergeItem(101, "A first one", "someone/first", true)
	w.MergeQueue(it)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "before", "PR 101", "For you", "", 1)
	ClickCard(t, s, "PR 101")
	opensMerge(t, s, "the sender")
	saysYes(t, s, "")
	waitCard(t, s, "the yes", "PR 101", "Merge", "merging · yes ", 0)
	w.MergeQueue(ciRed(it))
	waitCard(t, s, "its CI is red since", "PR 101", "For you", "not merged yet", 1)
}

// TestDrF2ARecordItDoesNotTrust: one from the future, of another head or that
// cannot be read moves nothing; on a broker without users, no record does.
func TestDrF2ARecordItDoesNotTrust(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	now := strconv.FormatInt(w.Now(), 10)
	good := mergeItem(100, "The one that moves", "someone/good", true)
	items := []bus.MergeItem{good}
	w.Asked(good, time.Second)
	bad := []struct{ what, value string }{
		{"an hour ahead", person + "|" + strconv.FormatInt(w.Now()+time.Hour.Milliseconds(), 10)},
		{"no time", person + "|"},
		{"no number", person + "|soon"},
		{"no person and no bar", now},
		{"before the epoch", person + "|-" + now},
		{"more than an int64", person + "|" + now + "0000000000"},
		{"empty", ""},
	}
	name := func(i int) string { return "PR " + strconv.Itoa(101+i) }
	for i, b := range bad {
		it := mergeItem(101+i, "Title "+b.what, "someone/b"+strconv.Itoa(i), true)
		items = append(items, it)
		w.AskedRaw(it.Number, it.Head, b.value)
	}
	moved := mergeItem(101+len(bad), "Another head", "someone/moved", true)
	items = append(items, moved)
	w.AskedRaw(moved.Number, strings.Repeat("e", 40), person+"|"+now)
	bad = append(bad, struct{ what, value string }{"another head", ""})
	w.MergeQueue(items...)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "a good record", "PR 100", "Merge", "merging · yes ", len(bad))
	for i, b := range bad {
		if col, line := mergeCard(t, s, name(i)); !waitsForYou(t, s, name(i), col, "Merge") || strings.Contains(line, "yes") {
			t.Errorf("%s: %s is in %q: %q", b.what, name(i), col, line)
		}
	}
	ClickCard(t, s, name(0))
	takesM(t, s, bad[0].what)
}

// TestDrF2WithoutTheBrokersUsers: anyone could have written the record.
func TestDrF2WithoutTheBrokersUsers(t *testing.T) {
	w := NewWorld(t, forPR(t, "drF2"))
	w.Set("waiting.popup_after", `"0"`)
	it := mergeItem(101, "A first one", "someone/first", true)
	w.MergeQueue(it)
	w.Asked(it, time.Second)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "at the start", "PR 101", "For you", "", 1)
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if col, line := mergeCard(t, s, "PR 101"); !waitsForYou(t, s, "PR 101", col, "Merge") || strings.Contains(line, "yes") {
			t.Fatalf("a record anyone could write moved the card to %q: %q", col, line)
		}
	}
	ClickCard(t, s, "PR 101")
	takesM(t, s, "no broker users")
}

// TestDrF2ARecordThatCannotBeWritten: the yes went. The busmon that sent it
// remembers it by itself, for that head alone; it says that no other can know.
func TestDrF2ARecordThatCannotBeWritten(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	if err := w.R.Set(bgCtx(), w.askedKey(), "not a hash", 0).Err(); err != nil {
		t.Fatal(err)
	}
	it, other := mergeItem(101, "A first one", "someone/first", true), mergeItem(102, "Another one", "someone/other", true)
	w.MergeQueue(it)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "before", "PR 101", "For you", "", 1)
	ClickCard(t, s, "PR 101")
	opensMerge(t, s, "the sender")
	saysYes(t, s, "")
	if !s.WaitFor(5*time.Second, func(text string) bool {
		return strings.Contains(text, "went to master") && strings.Contains(text, "not marked")
	}) {
		t.Errorf("the flash does not say that the yes went and that its card is not marked elsewhere\n%s", s.Text())
	}
	waitCard(t, s, "the sender", "PR 101", "Merge", "merging · yes ", 0)
	w.MergeQueue(it, other) // once its card is drawn, the queue was read again
	waitCard(t, s, "the sender, the queue read again", "PR 102", "For you", "", 1)
	waitCard(t, s, "the sender, the queue read again", "PR 101", "Merge", "merging · yes ", 1)
	ClickCard(t, s, "PR 101")
	refusesM(t, s, "the sender")
	if e, p := w.Yeses(101); e != 1 || p != 1 {
		t.Errorf("%d entries to master and %d proofs, want one yes", e, p)
	}
	waitCard(t, w.Launch(refCols, refRows), "another busmon", "PR 101", "For you", "", 2)
	it.Head = strings.Repeat("d", 40) // pushed since: the yes was for the head before
	w.MergeQueue(it, other)
	waitCard(t, s, "the sender, a new head", "PR 101", "For you", "", 2)
	ClickCard(t, s, "PR 101")
	takesM(t, s, "the sender, a new head")
}

// TestDrF2AYesThatIsRefused: the broker takes no proof from this busmon any
// more. Nothing went, so the card still waits for the person.
func TestDrF2AYesThatIsRefused(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "drF2"))
	it, other := mergeItem(101, "A first one", "someone/first", true), mergeItem(102, "Another one", "someone/other", true)
	w.MergeQueue(it)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "before", "PR 101", "For you", "", 1)
	if err := w.R.Do(bgCtx(), "ACL", "SETUSER", bus.ACLBusmon, "resetkeys", "%R~*").Err(); err != nil {
		t.Fatal(err)
	}
	ClickCard(t, s, "PR 101")
	opensMerge(t, s, "the sender")
	saysYes(t, s, "")
	s.WaitText(5*time.Second, "merge yes not sent")
	waitCard(t, s, "the yes was refused", "PR 101", "For you", "", 1)
	w.MergeQueue(it, other) // once its card is drawn, the queue was read again
	waitCard(t, s, "the yes was refused, the queue read again", "PR 102", "For you", "", 2)
	waitCard(t, s, "the yes was refused, the queue read again", "PR 101", "For you", "", 2)
	if e, p := w.Yeses(101); e != 0 || p != 0 {
		t.Errorf("setup: %d entries to master and %d proofs, want none", e, p)
	}
	ClickCard(t, s, "PR 101")
	takesM(t, s, "the yes was refused")
}
