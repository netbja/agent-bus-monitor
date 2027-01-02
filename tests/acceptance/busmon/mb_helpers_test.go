package busmon

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The question of a merge, in a window that says what is merged
// (2027-01-01-merge-box-design.md).

// fact is a row of the queue with the two facts of §3, which bus.MergeItem has
// only once mb1 is built: written as the dispatcher's JSON.
type fact struct {
	bus.MergeItem
	adds bool
	size map[string]int // nil: not known
}

// Facts writes the merge queue as FencedPutMergeQueue does (bus/mergequeue.go), in
// one write, read age ago.
func (w *World) Facts(base string, age time.Duration, rows ...fact) {
	w.t.Helper()
	items := []map[string]any{}
	for _, r := range rows {
		b, err := json.Marshal(r.MergeItem)
		if err != nil {
			w.t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(b, &m); err != nil {
			w.t.Fatal(err)
		}
		if r.adds {
			m["adds_nothing"] = true
		}
		if r.size != nil {
			m["size"] = r.size
		}
		items = append(items, m)
	}
	b, err := json.Marshal(items)
	if err != nil {
		w.t.Fatal(err)
	}
	at := w.Now() - age.Milliseconds()
	if err := w.R.HSet(bgCtx(), w.Project+":mergequeue", "source", "github", "forge", "github", "reason", "", "base", base,
		"attempted_at", at, "items_at", at, "pr_bases_at", at, "unapproved", 0, "base_tip", "",
		"items", string(b), "blocked", "[]", "conflicting", "[]", "undelivered", "[]", "pr_bases", "{}").Err(); err != nil {
		w.t.Fatal(err)
	}
}

// boxed is the question of PR n's merge, on the border of its window.
func boxed(n string) *regexp.Regexp {
	return regexp.MustCompile(`╭─ +Merge PR #` + n + ` into \S+\?`)
}

// box is the window of a merge as drawn: its place, its border and the rows in it.
type box struct {
	x, y   int
	border string
	rows   []string
}

func readBox(s *Screen) (b box, ok bool) {
	for y := 0; y < s.rows; y++ {
		l := s.Line(y)
		at := regexp.MustCompile(`╭─ +Merge [^╮]*\?`).FindStringIndex(l)
		if at == nil {
			continue
		}
		b.x, b.y = cellCol(l, at[0]), y
		end := strings.Index(l[at[0]:], "╮")
		if end < 0 {
			return b, false
		}
		b.border = l[at[0] : at[0]+end+len("╮")]
		w := len([]rune(b.border))
		for y++; y < s.rows; y++ {
			r := []rune(s.Line(y))
			if b.x+w > len(r) {
				return b, false
			}
			in := r[b.x : b.x+w]
			if in[0] == '╰' {
				return b, true
			}
			if in[0] != '│' || in[w-1] != '│' {
				return b, false
			}
			b.rows = append(b.rows, strings.TrimSpace(string(in[1:w-1])))
		}
		return b, false
	}
	return b, false
}

func (b box) text() string { return strings.Join(strings.Fields(strings.Join(b.rows, " ")), " ") }

// has is the screen's row of the window's row that holds text.
func (b box) has(text string) (y int, ok bool) {
	for i, r := range b.rows {
		if strings.Contains(r, text) {
			return b.y + 1 + i, true
		}
	}
	return 0, false
}

// foot is the screen's last row.
func foot(s *Screen) string { return strings.TrimSpace(s.Line(s.rows - 1)) }

// boxSays waits until the window holds want, its rows read as one line.
func boxSays(t *testing.T, s *Screen, want string) {
	t.Helper()
	if !s.WaitFor(12*time.Second, func(string) bool { b, ok := readBox(s); return ok && strings.Contains(b.text(), want) }) {
		t.Fatalf("the window does not say %q\n%s", want, s.Text())
	}
}

func footSays(t *testing.T, s *Screen, want string) {
	t.Helper()
	if !s.WaitFor(5*time.Second, func(string) bool { return strings.Contains(foot(s), want) }) {
		t.Fatalf("the last row does not say %q: %q\n%s", want, foot(s), s.Text())
	}
}

// boxGone waits until no question of a merge is open.
func boxGone(t *testing.T, s *Screen, where string) {
	t.Helper()
	if !s.WaitFor(5*time.Second, func(string) bool { _, ok := readBox(s); return !ok }) {
		t.Fatalf("%s: the question is still open\n%s", where, s.Text())
	}
}

// mbBoard is the Board with rows in the queue, PR 101's card selected.
func mbBoard(t *testing.T, cols, rows int, prs ...fact) (*approvedWorld, *Screen) {
	t.Helper()
	w := newApprovedWorld(t, forPR(t, "mb2"))
	w.Facts("dev", 0, prs...)
	s := w.Launch(cols, rows)
	s.Until(12*time.Second, "PR 101's card", func() bool { return strings.Contains(s.Text(), "PR 101") })
	s.Settle(300*time.Millisecond, 5*time.Second)
	ClickCard(t, s, "PR 101")
	return w, s
}

// asks opens the question with m, and leaves the time that tells the next key from a paste.
func asks(t *testing.T, s *Screen, n string) box {
	t.Helper()
	s.Press("m")
	s.Until(5*time.Second, "m asks about PR "+n, func() bool { return boxed(n).MatchString(s.Text()) })
	time.Sleep(200 * time.Millisecond)
	b, ok := readBox(s)
	if !ok {
		t.Fatalf("the window is not whole\n%s", s.Text())
	}
	return b
}

// pr is PR n, ordinary and mergeable.
func pr(n int) fact {
	return fact{MergeItem: mergeItem(n, map[int]string{101: "A first one", 102: "Another one", 103: "A third one"}[n], "someone/b"+string(rune('a'+n-101)), true)}
}
