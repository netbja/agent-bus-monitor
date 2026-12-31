package busmon

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Round 3, PR 3: routing and groups (plan §1.1, §3 C1, C7; §5 "PR 3"),
// property-based over generated boards. §6 Q1 was answered A: a For you
// column. uxB1 (the redesign's build plan §4.1) takes that column away: a card
// that waits for the person is in its stage's, amber and first.
//
// The group key is a card's cause word (plan §1.1: blocked, unclosed,
// stale, conflict…). A card whose word only names its stage (working,
// accepted, review) has no cause and never groups: the PR 2 tests' columns
// of working cards rely on it.

// board is one generated board: what each name is, so the test knows where
// each card must be.
type board struct {
	working  []string // untracked working cards → In progress, never grouped
	blocked  []string // untracked blocked cards → Blocked, cause "blocked"
	asked    []string // blocked requests whose owner asks the person → For you only; since uxB1 In progress
	merges   []string // merge-ready requests (m) → For you only; since uxB1 Merge
	unclosed []string // requests in review with no gate open → Review, ⚠
}

func (b board) all() []string {
	var out []string
	for _, l := range [][]string{b.working, b.blocked, b.asked, b.merges, b.unclosed} {
		out = append(out, l...)
	}
	return out
}

// genBoard draws a board from seed and writes it into w.
func genBoard(t *testing.T, w *World, seed int64) board {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	var b board
	owner := 0
	next := func() string { owner++; return ownerN(int(seed%100)*50 + owner) }
	for i := range r.Intn(5) {
		n := fmt.Sprintf("s%d-work-%d", seed, i)
		w.Card(n, next(), "working", time.Duration(i+1)*time.Hour)
		b.working = append(b.working, n)
	}
	for i := range r.Intn(6) {
		n := fmt.Sprintf("s%d-block-%d", seed, i)
		w.Card(n, next(), "blocked", time.Duration(i+1)*time.Hour)
		b.blocked = append(b.blocked, n)
	}
	for i := range r.Intn(3) {
		n := fmt.Sprintf("s%d-asked-%d", seed, i)
		o := next()
		w.BlockedReq(n, o, "needs a decision")
		// The question does not name the task: the ask card quotes it on its
		// second line, and the name is counted once, on the title.
		d := askDef(o, n, "Which way now?")
		d.Task = n
		w.Ask(d)
		b.asked = append(b.asked, n)
	}
	var items []bus.MergeItem
	for i := range r.Intn(3) {
		n := fmt.Sprintf("s%d-merge-%d", seed, i)
		o := next()
		w.InReview(n, o)
		items = append(items, bus.MergeItem{Number: 100 + i, Title: n, Branch: o + "/" + n, Head: strings.Repeat(strconv.Itoa(i+1), 40),
			Subjects: []string{n}, ApprovedAt: time.Now().Add(-time.Hour).UnixMilli(), Approvers: []string{"foureyes", "reviewer-codex"},
			Classified: true, Class: "normal", CI: "green", Conflict: "clean", Ready: true, Mergeable: true})
		b.merges = append(b.merges, n)
	}
	if len(items) > 0 {
		w.MergeQueue(items...)
	}
	for i := range r.Intn(3) {
		n := fmt.Sprintf("s%d-unclosed-%d", seed, i)
		w.InReview(n, next())
		b.unclosed = append(b.unclosed, n)
	}
	return b
}

var groupRe = regexp.MustCompile(`▸ (\S+)\s+(\d+)`)

// groupLines are the group lines drawn in a column: cause → count.
func groupLines(s *Screen, c Column) map[string]int {
	out := map[string]int{}
	for y := c.Y + 1; y < s.rows; y++ {
		l := []rune(s.Line(y))
		if c.Left >= len(l) {
			continue
		}
		end := min(c.RightEnd, len(l))
		for _, m := range groupRe.FindAllStringSubmatch(string(l[c.Left:end]), -1) {
			if m[1] == "Queue" {
				continue
			}
			n, _ := strconv.Atoi(m[2])
			out[m[1]] = n
		}
	}
	return out
}

// TestPR3RoutingProperty: over generated boards, a card with a person's item
// and a stage is in For you and nowhere else (since uxB1 in the column of r3
// §7.6's table, amber, over the cards with no item), never in Blocked; an unclosed
// review is in Review with ⚠; a group exists iff ≥3 cards of a column share
// a cause; every card is drawn exactly once (once folded, its group counts
// it instead).
func TestPR3RoutingProperty(t *testing.T) {
	req := forPR(t, "pr3")
	for _, seed := range []int64{1, 2, 3, 4, 5, 6} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			// The attention reminder lists the merges' titles over the
			// columns: a dialog, not a card, and not PR 3's.
			w.Set("waiting.popup_after", `"0"`)
			b := genBoard(t, w, seed)
			anchor := "s-anchor"
			w.Card(anchor, "anchor", "working", 30*time.Hour) // the board is never empty
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, anchor)
			time.Sleep(1500 * time.Millisecond) // one more poll: asks and the merge queue
			s.Settle(300*time.Millisecond, 3*time.Second)
			cols := Columns(t, s)
			if _, ok := cols["For you"]; !ok && !inForce(t, "uxB1") {
				t.Fatalf("no For you column (§6 Q1 A):\n%s", s.Text())
			}
			groups := groupLines(s, cols["Blocked"])
			grouped := len(b.blocked) >= 3
			if grouped && groups["blocked"] != len(b.blocked) {
				t.Errorf("%d blocked cards: want a group line \"▸ blocked  %d\", groups %v", len(b.blocked), len(b.blocked), groups)
			}
			if !grouped && len(groups) != 0 {
				t.Errorf("%d blocked cards: no group under 3, got %v", len(b.blocked), groups)
			}
			for name, col := range cols {
				if g := groupLines(s, col); name != "Blocked" && len(g) != 0 {
					t.Errorf("%s groups %v: only Blocked's %d blocked cards share a cause", name, g, len(b.blocked))
				}
			}
			where := func(n string) []string {
				var out []string
				for _, p := range s.FindAll(n) {
					if p[1] > cols["In progress"].Y {
						if c := ColumnOf(cols, p[0]); c != "" {
							out = append(out, c)
						}
					}
				}
				return out
			}
			check := func(names []string, col string) {
				for _, n := range names {
					got := where(n)
					if len(got) != 1 || got[0] != col {
						t.Errorf("%s drawn in %v, want once in %s", n, got, col)
					}
				}
			}
			check(append([]string{anchor}, b.working...), "In progress")
			check(b.asked, youCol(t, "In progress"))
			check(b.merges, youCol(t, "Merge"))
			if inForce(t, "uxB1") {
				entriesLead(t, s, cols, append(slices.Clone(b.asked), b.merges...), append(slices.Clone(b.working), b.unclosed...))
			}
			check(b.unclosed, "Review")
			if grouped {
				for _, n := range b.blocked {
					if got := where(n); len(got) != 0 {
						t.Errorf("%s is folded in its group and also drawn in %v", n, got)
					}
				}
			} else {
				check(b.blocked, "Blocked")
			}
			for _, n := range b.unclosed {
				_, y, _, ok := CardPos(s, cols, n)
				if ok && !strings.Contains(s.Line(y)+s.Line(y+1), "⚠") {
					t.Errorf("unclosed review %s has no ⚠ on its card", n)
				}
			}
		})
	}
}

// TestPR3RetroPromptWaitingIsForYou: an agent waiting on the person (the
// observed wait, a retro prompt in its terminal) puts the task it holds in
// For you (since uxB1 in its stage's column, amber), not Blocked.
func TestPR3RetroPromptWaitingIsForYou(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr3"))
	w.Accepted("retro-waits", "coder")
	w.Card("retro-other", "coder2", "working", time.Hour)
	w.PromptSeen("coder", "waiting", "retro prompt: y/n/x")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "retro-waits")
	time.Sleep(1500 * time.Millisecond)
	cols := Columns(t, s)
	_, _, col, ok := CardPos(s, cols, "retro-waits")
	if want := youCol(t, "In progress"); !ok || col != want {
		t.Fatalf("retro-waits is in %q, want %s", col, want)
	}
	if inForce(t, "uxB1") {
		ClickCard(t, s, "retro-other") // the selected card's frame replaces its bar
		checkBar(t, s, Columns(t, s), "retro-waits", "amber")
	}
}

// TestPR3GroupUnfolds: a click or Enter on a group line unfolds it.
func TestPR3GroupUnfolds(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr3"))
	names := Names("fold", 4)
	for i, n := range names {
		w.Card(n, ownerN(i), "blocked", time.Duration(i+1)*time.Hour)
	}
	s := w.Launch(refCols, refRows)
	s.WaitText(10*time.Second, "▸ blocked")
	cols := Columns(t, s)
	if got := TitlesIn(s, cols["Blocked"], names); len(got) != 0 {
		t.Fatalf("folded group shows %v", got)
	}
	x, y, ok := s.Find("▸ blocked")
	if !ok {
		t.Fatal("no group line")
	}
	s.Click(x, y)
	if !s.WaitFor(3*time.Second, func(string) bool { return len(TitlesIn(s, cols["Blocked"], names)) > 0 }) {
		t.Fatalf("a click on the group line did not unfold it:\n%s", s.Text())
	}
}

// TestPR3ForYouBarIsAmber: a card that waits for the person (here an ask on a
// task at work) has an amber ▌ bar on both lines (plan §1.1; moved from PR 2's
// bar test, the For you column being PR 3's).
func TestPR3ForYouBarIsAmber(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr3"))
	w.Card("bar-working", "coder", "working", time.Hour) // a second column, for Columns
	w.Card("bar-foryou", "coder4", "working", time.Hour)
	d := askDef("coder4", "bar-foryou", "Pick one?")
	d.Task = "bar-foryou" // the card's title since drA: a task's id, never an ask's title
	w.Ask(d)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "bar-working")
	var cols map[string]Column
	if !s.WaitFor(5*time.Second, func(string) bool {
		cols = Columns(t, s)
		_, y, col, ok := CardPos(s, cols, "bar-foryou")
		return ok && col == youCol(t, "In progress") && strings.Contains(colText(s, cols[col], y+1), "◆")
	}) {
		t.Fatalf("no bar-foryou card in %s:\n%s", youCol(t, "In progress"), s.Text())
	}
	ClickCard(t, s, "bar-working") // since drA the selected card's frame replaces its bar
	checkBar(t, s, Columns(t, s), "bar-foryou", "amber")
}
