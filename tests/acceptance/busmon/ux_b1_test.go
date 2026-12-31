package busmon

import (
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// uxB1, the For you line (the redesign's build plan §4.1): no For you column;
// what waits for the person is one line over the columns, and a card that waits
// is in its stage's column, amber and first.

// youWant is one thing that waits for the person in a generated world.
type youWant struct {
	title string // its entry's, and its card's
	col   string // its card's column, "" when it has no card
	word  string // the word after ◆ on its card, "" when the test does not say
	seen  string // what its page or the chat shows once T has reached it; its card selected, when it has one
}

// youWorld is a generated world: what waits, and the cards that ask nothing.
type youWorld struct {
	want  []youWant
	plain []string
	asks  []string
}

// genYou draws a world from seed: each way an item can wait for the person but a
// draft and a promotion (TestUxB1ADraftAndAPromotion has those), zero to two
// times each (one for a report and a waiting agent: the chat draws all of
// master's at once), eleven at most, among cards that ask nothing and three
// blocked cards with one cause. A title's first letter is its own, so a cut one
// is still told from the others.
func genYou(t *testing.T, w *World, seed int64) youWorld {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	var g youWorld
	n := 0
	name := func(kind string) string {
		n++
		return fmt.Sprintf("%c%d-%s", 'a'+n-1, seed, kind)
	}
	for i := range 3 {
		b := name("block")
		w.Card(b, ownerN(200+i), "blocked", time.Duration(i+1)*time.Hour)
		g.plain = append(g.plain, b)
	}
	work, review := name("work"), name("review")
	w.Card(work, ownerN(210), "working", 90*time.Minute)
	w.InReview(review, ownerN(211))
	g.plain = append(g.plain, work, review)

	ask := func(title, owner, col, word string) {
		d := askDef(owner, title, "Which way now?")
		d.Task = title
		d.Questions[0].Options[0].Label = "opt-" + title
		apart() // two asks of one millisecond have no order
		g.asks = append(g.asks, w.Ask(d))
		g.want = append(g.want, youWant{title, col, word, "opt-" + title})
	}
	many := func(most int) int { return min(r.Intn(most+1), 11-len(g.want)) }
	var items []bus.MergeItem
	for i := range many(2) {
		m := name("merge")
		o := ownerN(100 + n)
		w.InReview(m, o)
		it := mergeItem(100+i, m, o+"/"+m, true, m)
		it.ApprovedAt = time.Now().Add(-time.Duration(5-i) * time.Hour).UnixMilli()
		items = append(items, it)
		g.want = append(g.want, youWant{m, "Merge", "merge", ""})
	}
	w.MergeQueue(items...)
	var tasks, ids []string
	for range many(2) {
		m := name("mine")
		tasks = append(tasks, fmt.Sprintf(`{"id":%q,"title":%q,"owner":"person","group":"g1"}`, m, m))
		ids = append(ids, m)
		g.want = append(g.want, youWant{m, "In progress", "yours", ""})
	}
	if len(ids) > 0 {
		w.Plan(`{"plan":"acc","goal":"g","groups":[{"id":"g1","title":"g1"}],"tasks":[`+strings.Join(tasks, ",")+`]}`, ids...)
	}
	for range many(2) {
		m, o := name("asked"), ownerN(100+n)
		w.Accepted(m, o)
		ask(m, o, "In progress", "")
	}
	for range many(2) { // blocked with an item: never in Blocked
		m, o := name("held"), ownerN(100+n)
		w.BlockedReq(m, o, "needs a decision")
		ask(m, o, "In progress", "")
	}
	for range many(1) {
		m, o := name("revask"), ownerN(100+n)
		w.InReview(m, o)
		ask(m, o, "Review", "")
	}
	for range many(1) { // not accepted yet: never hidden in the Queue
		m, o := name("queued"), ownerN(100+n)
		w.Request(m, o, m)
		ask(m, o, "In progress", "")
	}
	for range many(2) { // names a task that has no record
		m := name("norec")
		ask(m, ownerN(100+n), "", "")
	}
	for range many(1) {
		m := name("report")
		if _, err := w.Bus.ReportNeeds(bgCtx(), "master", "report", m+": read this\n\nmore", []string{person}, "read"); err != nil {
			t.Fatal(err)
		}
		g.want = append(g.want, youWant{m, "", "", m})
	}
	for range many(1) {
		m := name("waits") // the agent's name
		w.PromptSeen(m, "waiting", "asks for a permission")
		g.want = append(g.want, youWant{m, "", "", m})
	}
	return g
}

// TestUxB1OneCount: over generated boards and three widths, the header's count,
// the line's and its entries plus "+n more" are the number of things that wait;
// each entry is one of them, drawn once; the oldest is first.
func TestUxB1OneCount(t *testing.T) {
	req := forPR(t, "uxB1")
	for _, seed := range []int64{1, 2, 3, 4, 5} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			g := genYou(t, w, seed)
			s := w.Launch(refCols, refRows)
			for _, cols := range []int{refCols, 120, 80} {
				if cols != refCols {
					resize(t, s, cols, refRows)
				}
				var l youLine
				if !s.WaitFor(15*time.Second, func(string) bool {
					l, _ = readYou(s)
					return l.N == len(g.want) && len(l.Entries)+l.More == l.N
				}) {
					t.Fatalf("%d columns: %d things wait; the line says %d, with %d entries and %d more\n%s", cols, len(g.want), l.N, len(l.Entries), l.More, s.Text())
				}
				if n := forYouN(s); cols >= 120 && n != l.N { // narrower, the header may say it without its words
					t.Errorf("%d columns: the header counts %d, the line %d", cols, n, l.N)
				}
				if len(g.want) > 0 && len(l.Entries) == 0 {
					t.Errorf("%d columns: the line counts and names nothing: %q", cols, s.Line(l.Y))
				}
				seen := map[string]int{}
				for _, e := range l.Entries {
					i := slices.IndexFunc(g.want, func(x youWant) bool { return e.is(x.title) })
					if i < 0 {
						t.Errorf("%d columns: the entry %+v is nothing that waits", cols, e)
						continue
					}
					seen[g.want[i].title]++
					if want := g.want[i].word; want == "merge" && e.Word != want || strings.Contains(e.Word, "…") {
						t.Errorf("%d columns: %s's word is %q: want it whole, merge for a merge", cols, g.want[i].title, e.Word)
					}
				}
				for n, c := range seen {
					if c != 1 {
						t.Errorf("%d columns: %s has %d entries", cols, n, c)
					}
				}
				// The merges were approved hours ago, the asks came in their order.
				var order []int
				for _, e := range l.Entries {
					i := slices.IndexFunc(g.want, func(x youWant) bool { return e.is(x.title) })
					if i >= 0 && (g.want[i].word == "merge" || strings.HasPrefix(g.want[i].seen, "opt-")) {
						order = append(order, i)
					}
				}
				if !slices.IsSorted(order) {
					t.Errorf("%d columns: the entries are not oldest first: %q", cols, s.Line(l.Y))
				}
			}
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
}

// TestUxB1CardsKeepTheirStage: over the same boards, a card that waits is drawn
// once, amber and first, in the column of r3 §7.6's table, in no group and never
// in Blocked, with its word; what has no stage has no card.
func TestUxB1CardsKeepTheirStage(t *testing.T) {
	req := forPR(t, "uxB1")
	for _, seed := range []int64{1, 2, 3, 4, 5} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			g := genYou(t, w, seed)
			s := w.Launch(refCols, refRows)
			s.Until(15*time.Second, "the line counts what waits", func() bool { l, _ := readYou(s); return l.N == len(g.want) })
			s.Settle(300*time.Millisecond, 3*time.Second)
			cols := Columns(t, s)
			var with []string
			for _, x := range g.want {
				at := map[string]int{}
				for name, c := range cols {
					for _, p := range s.FindAll(x.title) {
						if p[1] > c.Y && c.Holds(p[0]) {
							at[name]++
						}
					}
				}
				if x.col == "" {
					if len(at) != 0 {
						t.Errorf("%s has no stage and is on the columns: %v", x.title, at)
					}
					continue
				}
				with = append(with, x.title)
				if len(at) != 1 || at[x.col] != 1 {
					t.Errorf("%s is drawn in %v, want once in %s", x.title, at, x.col)
					continue
				}
				if _, _, word := markAt(t, s, x.title); x.word != "" && word != x.word {
					t.Errorf("%s's card says ◆ %s, want ◆ %s", x.title, word, x.word)
				}
			}
			entriesLead(t, s, cols, with, g.plain[3:])
			if groups := groupLines(s, cols["Blocked"]); groups["blocked"] != 3 {
				t.Errorf("Blocked groups %v, want its 3 cards that ask nothing", groups)
			}
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
}

// TestUxB1TwoThingsOnOneCard: a task whose merge waits and that asks a question
// has two things for the person: the header and the line count both, with an
// entry each, on one card.
func TestUxB1TwoThingsOnOneCard(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("z-work", "coder", "working", time.Hour)
	w.InReview("b-both", "coder2")
	w.MergeQueue(mergeItem(101, "b-both", "coder2/b-both", true, "b-both"))
	d := askDef("coder2", "b-both", "Which way now?")
	d.Task = "b-both"
	w.Ask(d)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the line counts two and names both", func() bool {
		l, _ := readYou(s)
		return l.N == 2 && l.More == 0 && len(l.Entries) == 2 && l.Entries[0].is("b-both") && l.Entries[1].is("b-both")
	})
	l, _ := readYou(s)
	if a, b := l.Entries[0].Word, l.Entries[1].Word; (a == "merge") == (b == "merge") {
		t.Errorf("the two entries say %q and %q, want one merge", a, b)
	}
	if n := forYouN(s); n != 2 {
		t.Errorf("the header counts %d, the line 2", n)
	}
	at := 0
	cols := Columns(t, s)
	for _, p := range s.FindAll("b-both") {
		if name := ColumnOf(cols, p[0]); name != "" && p[1] > cols[name].Y {
			at++
		}
	}
	if _, _, col, _ := CardPos(s, cols, "b-both"); col != "Merge" || at != 1 {
		t.Errorf("b-both is drawn %d times, in %q, want once in Merge", at, col)
	}
	if n := projectsCount(t, w, s); n != "2" {
		t.Errorf("the projects page counts %s, the line 2:\n%s", n, s.Text())
	}
}

// TestUxB1ADoneTaskThatAsks: Done is drawn only with d, so a done task with a
// question is in In progress, d or not; answered, it has no card there.
func TestUxB1ADoneTaskThatAsks(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("z-work", "coder", "working", time.Hour)
	w.Card("d-asks", "coder2", "done", time.Hour)
	d := askDef("coder2", "d-asks", "Which way now?")
	d.Task = "d-asks"
	id := w.Ask(d)
	s := w.Launch(refCols, refRows)
	in := func(want string) func() bool {
		return func() bool { _, _, col, _ := CardPos(s, Columns(t, s), "d-asks"); return col == want }
	}
	s.Until(10*time.Second, "the done task that asks is in In progress", in("In progress"))
	s.Press("d")
	time.Sleep(700 * time.Millisecond)
	s.Until(3*time.Second, "with d too", in("In progress"))
	s.Press("d")
	if _, _, err := w.Bus.Answer(bgCtx(), id, "q1", person, "yes", ""); err != nil {
		t.Fatal(err)
	}
	s.Until(10*time.Second, "answered, it leaves In progress", in(""))
	s.Until(10*time.Second, "and nothing waits", func() bool { _, ok := readYou(s); return !ok && forYouN(s) == 0 })
}

// TestUxB1TGoesToEachAndSendsNothing: T pressed twelve times, from any card,
// reaches each thing that waits: its card is selected, or what has none is open
// in the chat (from uxB2 a question in its window). It sends and answers
// nothing, whether the chat it opened is closed in between or typed into.
func TestUxB1TGoesToEachAndSendsNothing(t *testing.T) {
	req := forPR(t, "uxB1")
	for _, seed := range []int64{1, 2, 3} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			g := genYou(t, w, seed)
			s := w.Launch(refCols, refRows)
			s.Until(15*time.Second, "the line counts what waits", func() bool { l, _ := readYou(s); return l.N == len(g.want) })
			s.Settle(300*time.Millisecond, 3*time.Second)
			area, mark := areaOf(t, s), w.LastCmdID()
			reached := map[string]bool{}
			look := func() {
				chat, win := chatText(s), area.windowText(s)
				for _, x := range g.want {
					if x.col == "" {
						if strings.Contains(chat, x.seen) || strings.Contains(win, x.seen) {
							reached[x.title] = true
						}
					} else if chat == "" && win == "" {
						if cx, cy, _, ok := CardPos(s, area.cols, x.title); ok && framedAt(s, cx, cy) {
							reached[x.title] = true
						}
					}
				}
			}
			for range 12 {
				s.Press("T")
				s.Settle(300*time.Millisecond, 3*time.Second)
				look()
				closeChat(t, s)
			}
			for _, x := range g.want {
				if !reached[x.title] {
					t.Errorf("twelve T never reach %s (its card: %q)", x.title, x.col)
				}
			}
			nothingSent(t, w, s, mark, "twelve T", g.asks...)
			for range 12 {
				s.Press("T")
			}
			nothingSent(t, w, s, mark, "twelve T more, nothing closed in between", g.asks...)
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
}

// TestUxB1AClickOnAnEntryGoesToIt: a click selects the entry's card, the
// question's, the merge's or the person's own task's, and does nothing more.
func TestUxB1AClickOnAnEntryGoesToIt(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("z-work", "coder", "working", time.Hour)
	w.Card("a-asked", "coder2", "working", time.Hour)
	d := askDef("coder2", "a-asked", "Which way now?")
	d.Task = "a-asked"
	id := w.Ask(d)
	w.InReview("m-merge", "coder3")
	w.MergeQueue(mergeItem(101, "m-merge", "coder3/m-merge", true, "m-merge"))
	w.Plan(`{"plan":"acc","goal":"g","groups":[{"id":"g1","title":"g1"}],"tasks":[{"id":"y-mine","title":"y-mine","owner":"person","group":"g1"}]}`, "y-mine")
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "three things wait", func() bool { l, _ := readYou(s); return l.N == 3 })
	area, mark := areaOf(t, s), w.LastCmdID()
	for _, n := range []string{"a-asked", "m-merge", "y-mine"} {
		ClickCard(t, s, "z-work")
		clickEntry(t, s, n)
		s.Until(3*time.Second, "a click on "+n+"'s entry selects its card", func() bool {
			x, y, _, ok := CardPos(s, area.cols, n)
			return ok && framedAt(s, x, y)
		})
		if chatLeft(s) > 0 || area.windowText(s) != "" || mergeQuestion.MatchString(s.Text()) {
			t.Fatalf("a click on %s's entry did more than select its card:\n%s", n, s.Text())
		}
	}
	nothingSent(t, w, s, mark, "the clicks", id)
	s.Press("2")
	s.WaitText(5*time.Second, "0/1")
	s.Press("T")
	s.Until(5*time.Second, "T on the Plan goes to the Board, on a card that waits", func() bool {
		cols := columnsDrawn(s)
		for _, n := range []string{"a-asked", "m-merge", "y-mine"} {
			if cols == nil {
				return false
			}
			if x, y, _, ok := CardPos(s, cols, n); ok && framedAt(s, x, y) {
				return true
			}
		}
		return false
	})
}

// TestUxB1NothingOnlyWhenEverySourceIsRead: "Nothing waits for you" is said when
// every source was read, and by no board with one that was not, from the start
// or once it can be read no more: the line then names that one, and no other.
func TestUxB1NothingOnlyWhenEverySourceIsRead(t *testing.T) {
	req := forPR(t, "uxB1")
	says := func(s *Screen) bool { return strings.Contains(s.Text(), nothingWaits) }
	broken := func(w *World, key string) {
		w.t.Helper()
		if err := w.R.Set(bgCtx(), key, "not what busmon reads", 0).Err(); err != nil {
			w.t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		word string // what the line calls it
		do   func(w *World)
	}{
		{"the asks", "questions", func(w *World) { broken(w, bus.AsksKey(w.Project)) }},
		{"the merge queue", "merges", func(w *World) { broken(w, w.Project+":mergequeue") }},
		{"the terminal of an agent at work", "coder", func(w *World) { w.Status("coder", "working", "on z-work") }}, // never observed
	} {
		for _, later := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/later=%v", c.name, later), func(t *testing.T) {
				w := NewWorld(t, req)
				w.Set("waiting.popup_after", `"0"`)
				w.Card("z-work", "coder", "working", time.Hour)
				w.MergeQueue()
				if !later {
					c.do(w)
				}
				s := w.Launch(refCols, refRows)
				s.WaitAny(10*time.Second, "z-work")
				if later {
					s.Until(10*time.Second, "every source read, nothing waits", func() bool { return says(s) })
					c.do(w)
					s.Until(15*time.Second, c.name+" not read, the line says nothing waits no more", func() bool { return !says(s) })
				}
				s.Until(10*time.Second, "the line says that "+c.word+" alone is not known", func() bool { return youNotKnown(s) == c.word })
				for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
					if says(s) {
						t.Fatalf("%s not read, the line says that nothing waits:\n%s", c.name, s.Text())
					}
				}
			})
		}
	}
}

// TestUxB1AChatReplyIsNoEntry: master's reply to what the person said on a card
// marks the card ◆ answer, and is not counted: the line has no entry.
func TestUxB1AChatReplyIsNoEntry(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("c-work", "coder", "working", time.Hour)
	w.Card("z-work", "coder2", "working", 2*time.Hour)
	w.MergeQueue()
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "c-work")
	id, err := w.Bus.TypedCmdIntent(bgCtx(), person, "master", "how is it going?", "", "task:c-work")
	if err != nil {
		t.Fatal(err)
	}
	apart()
	if _, err := w.Bus.Cmd(bgCtx(), "master", person, "reply", id, "it goes well"); err != nil {
		t.Fatal(err)
	}
	s.Until(10*time.Second, "the reply marks the card ◆ answer", func() bool {
		cols := Columns(t, s)
		_, y, col, ok := CardPos(s, cols, "c-work")
		return ok && strings.Contains(colText(s, cols[col], y+1), "◆ answer")
	})
	s.Settle(500*time.Millisecond, 3*time.Second)
	if l, ok := readYou(s); ok || forYouN(s) != 0 {
		t.Errorf("a chat reply is counted: the line %v %+v, the header %d\n%s", ok, l, forYouN(s), s.Text())
	}
	if n := projectsCount(t, w, s); n != "0" {
		t.Errorf("a chat reply is counted on the projects page: %s\n%s", n, s.Text())
	}
}

// TestUxB1ADraftAndAPromotion: a plan draft and a promotion that wait for the
// person's typed yes are counted, on the line and no card; T reaches both in the
// chat and sends nothing.
func TestUxB1ADraftAndAPromotion(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("z-work", "coder", "working", time.Hour)
	d := askDef("architect", "draft-of-v9", "Take the draft of v9?")
	draft := w.Ask(d)
	if err := w.Bus.SetPlanDraft(bgCtx(), bus.PlanDraft{Plan: "v9", Path: "docs/plans/v9.json", Commit: "c1", By: "architect", QID: "q1", Ask: draft,
		File: `{"plan":"v9","goal":"g","groups":[{"id":"g1","title":"g1"}],"tasks":[{"id":"n1","title":"n1","owner":"coder","group":"g1"}]}`}, bus.PlanDraft{}); err != nil {
		t.Fatal(err)
	}
	apart()
	promotion, err := w.Bus.ProposePromotion(bgCtx(), strings.Repeat("ab12", 10), 3, []string{"suite green"})
	if err != nil {
		t.Fatal(err)
	}
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the line counts the draft and the promotion", func() bool {
		l, _ := readYou(s)
		return l.N == 2 && len(l.Entries) == 2 && forYouN(s) == 2
	})
	cols, mark := Columns(t, s), w.LastCmdID()
	for name, c := range cols {
		want := "empty"
		if name == "In progress" {
			want = "z-work"
		}
		if text := colText(s, c, c.Y+2) + colText(s, c, c.Y+3); !strings.Contains(text, want) {
			t.Errorf("%s holds %q, want %s alone: a draft and a promotion have no card", name, text, want)
		}
	}
	reached, last := map[string]bool{}, ""
	for range 4 {
		s.Press("T")
		s.Settle(300*time.Millisecond, 3*time.Second)
		text := chatText(s)
		last = text
		reached["the draft"] = reached["the draft"] || strings.Contains(text, "v9")
		reached["the promotion"] = reached["the promotion"] || strings.Contains(text, "promotion to main")
		closeChat(t, s)
	}
	for _, x := range []string{"the draft", "the promotion"} {
		if !reached[x] {
			t.Errorf("four T never open %s in the chat; the last T shows:\n%s", x, last)
		}
	}
	nothingSent(t, w, s, mark, "T on a draft and a promotion", draft, promotion)
}

// TestUxB1TheLineStaysToTheLast: on fewer and fewer rows, the For you line is
// there as long as a card is.
func TestUxB1TheLineStaysToTheLast(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB1"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("a-asked", "coder", "working", time.Hour)
	d := askDef("coder", "a-asked", "Which way now?")
	d.Task = "a-asked"
	w.Ask(d)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "one thing waits", func() bool { l, _ := readYou(s); return l.N == 1 })
	cards := 0
	for rows := 40; rows >= 12; rows -= 2 {
		resize(t, s, refCols, rows)
		cols := columnsDrawn(s)
		if cols == nil {
			continue
		}
		if _, _, _, ok := CardPos(s, cols, "a-asked"); !ok {
			continue
		}
		cards++
		if l, ok := readYou(s); !ok || l.N != 1 || l.Y >= cols["In progress"].Y {
			t.Errorf("%s rows: the card is drawn and the For you line is not over the columns:\n%s", strconv.Itoa(rows), s.Text())
		}
	}
	if cards == 0 {
		t.Fatal("setup: no size drew the card")
	}
}
