package busmon

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// cc2 (2027-01-02-code-of-card-design.md §3, §5): the sign of the code, and F.

// inReview puts an accepted task in review at head, on its branch.
func (w *codeWorld) inReview(task, owner, head string, more map[string]any) {
	w.t.Helper()
	w.accept(task, owner, owner+"/"+task)
	if err := w.Bus.ReviewRequest(bgCtx(), task, owner, owner+"/"+task, head[:9]); err != nil {
		w.t.Fatal(err)
	}
	f := map[string]any{"commit": head, "review_base": w.first}
	for k, v := range more {
		f[k] = v
	}
	w.PatchRequest(task, f)
}

// change commits files (path, text) on branch, from dev's first commit, and
// leaves no worktree of it.
func (w *codeWorld) change(branch string, files ...string) string {
	w.t.Helper()
	dir := strings.ReplaceAll("tmp-"+branch, "/", "-")
	g := w.worktree(dir, branch)
	for i := 0; i < len(files); i += 2 {
		g.put(files[i], files[i+1])
	}
	head := g.commit("work on " + branch)
	w.g.git("worktree", "remove", "--force", g.dir)
	return head
}

// squash is the forge's merge of head as one commit of dev, which origin/dev has
// then, and its branch gone.
func (w *codeWorld) squash(branch, head, title string) string {
	w.t.Helper()
	w.g.git("checkout", "-q", "dev")
	w.g.git("merge", "-q", "--squash", head)
	sha := w.g.commit(title)
	w.toOrigin(sha)
	if branch != "" {
		w.g.git("branch", "-q", "-D", branch)
	}
	return sha
}

// gone removes every commit no branch has: a head of a merged branch, as on a
// machine that never had it.
func (w *codeWorld) gone(head string) {
	w.t.Helper()
	w.g.git("reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	w.g.git("gc", "-q", "--prune=now")
	if _, err := os.Stat(filepath.Join(w.g.dir, ".git/objects", head[:2], head[2:])); err == nil {
		w.t.Fatalf("setup: %s is still here", head)
	}
}

const ghost = "00112233445566778899aabbccddeeff00112233" // a commit that is on no machine

// sourcesWorld has a card for each place the code of a card can be (§3.1).
func sourcesWorld(t *testing.T) *codeWorld {
	w := newCodeWorld(t, "cc2")
	body := func(n int) string { return strings.Repeat("line\n", n) }

	// merged as PR 71, its branch and its commit gone; another commit names #71 in its middle
	h := w.change("coder/s-squash", "sq1.go", body(3), "sq2.go", body(2), "x/testdata/p.golden", body(50))
	w.squash("coder/s-squash", h, "the squashed one (#71)")
	r := w.change("coder9/trap", "trap.go", body(1))
	w.squash("coder9/trap", r, "Revert \"the squashed one (#71)\" (#72)")
	w.gone(h)
	w.inReview("s-squash", "coder", h, map[string]any{"delivered": map[string]any{"pr": 71, "head": h, "branch": "coder/s-squash", "base": "dev"}})

	// in review, its branch here with no worktree; delivered later with one file more
	old := w.change("coder2/s-head", "h1.go", body(1))
	w.g.git("branch", "-q", "-f", "keep/old", old)
	g := w.worktree("later", "later")
	g.git("reset", "-q", "--hard", old)
	g.put("h2.go", body(4))
	late := g.commit("one file more")
	w.inReview("s-head", "coder2", old, map[string]any{"delivered": map[string]any{"head": late, "branch": "coder2/s-head", "base": "dev"}})

	// merged by a fast-forward: its head is in dev
	w.g.git("checkout", "-q", "dev")
	base := w.g.git("rev-parse", "HEAD")
	for i := range 3 {
		w.g.put(fmt.Sprintf("ff%d.go", i), body(1))
	}
	ff := w.g.commit("fast-forwarded")
	w.toOrigin(ff)
	w.inReview("s-ff", "coder3", ff, map[string]any{"review_base": base})

	// in progress: a worktree with a file not committed; a branch alone, which the bus does not name
	w.accept("s-tree", "coder4", "coder4/s-tree")
	tree := w.worktree("s-tree", "coder4/s-tree")
	tree.put("t1.go", body(2))
	tree.commit("t1")
	tree.put("a.go", "package a\n")
	w.change("coder5/s-branch", "b1.go", body(6))
	w.accept("s-branch", "coder5", "")

	// no code, and a commit that is not here
	w.accept("s-none", "coder6", "")
	w.inReview("s-away", "coder7", ghost, nil)
	return w
}

// signOn is the number of files on name's card, "" with no sign.
func signOn(s *Screen, name string) string {
	if m := signRe.FindStringSubmatch(secondWhole(s, name)); m != nil {
		return m[1]
	}
	return ""
}

// unfold opens the group the Board makes of three cards or more that wait for one
// thing (cmd/busmon/board_model.go).
func unfold(s *Screen) {
	s.t.Helper()
	s.ClickText("▸ unclosed")
	s.Settle(300*time.Millisecond, 3*time.Second)
}

var sources = []struct {
	task, files, line string
	review            bool
}{
	{"s-squash", "2", `PR #71, merged into dev on \d+ \w+ \d\d:\d\d · 2 files \+5 −0`, true},
	{"s-head", "2", `commit \w+, 2 commits · 2 files \+5 −0`, true},
	{"s-ff", "3", `commit \w+, 1 commit · 3 files \+3 −0`, true},
	{"s-tree", "2", `branch coder4/s-tree, 1 commit · 2 files \+2 −2`, false},
	{"s-branch", "1", `branch coder5/s-branch, 1 commit · 1 file \+6 −0`, false},
	{"s-none", "", `no code yet`, false},
	{"s-away", "", ``, true},
}

// TestCc2TheSign: every card whose code is found has the sign with its number of
// files, and no other has one, at each width; U+F022E with the icons (§5.1).
func TestCc2TheSign(t *testing.T) {
	w := sourcesWorld(t)
	for _, c := range []struct {
		cols  int
		icons string
	}{{236, "off"}, {120, "nerd"}, {100, "off"}} {
		w.Set("display.icons", `"`+c.icons+`"`)
		s := w.Launch(c.cols, refRows)
		s.WaitAny(10*time.Second, "s-tree")
		for _, review := range []bool{false, true} { // a narrow screen shows one of the two columns
			if review {
				unfold(s)
			}
			for _, src := range sources {
				if review != src.review {
					continue
				}
				if !s.WaitFor(codeWait, func(string) bool { return signOn(s, src.task) == src.files }) {
					t.Errorf("%d columns: %s's card says %q, want the sign of %q files", c.cols, src.task, secondWhole(s, src.task), src.files)
				}
				if src.files != "" && strings.Contains(secondWhole(s, src.task), "±") == (c.icons == "nerd") {
					t.Errorf("%d columns, icons %s: %s's card says %q", c.cols, c.icons, src.task, secondWhole(s, src.task))
				}
			}
		}
		s.close()
	}
}

// bottom is the screen's last rows, where the selected card and the keys are.
func bottom(s *Screen) string {
	var b []string
	for y := max(0, s.rows-6); y < s.rows; y++ {
		b = append(b, s.Line(y))
	}
	return strings.Join(b, "\n")
}

// pageUp is whether the page of the code is open.
func pageUp(s *Screen) bool {
	return !strings.Contains(s.Text(), "In progress") && strings.Contains(s.Text(), "Esc close")
}

// TestCc2WhereTheCodeIs: the selected card's line says where its code is and its
// size; F is named only with code, and with none it opens nothing and says why
// (§5.2, §5.3).
func TestCc2WhereTheCodeIs(t *testing.T) {
	w := sourcesWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "s-tree")
	unfold(s)
	ClickCard(t, s, "s-squash")
	says(t, s, "the inspector of what is merged", "PR #71, merged into dev on ")
	s.Press("c") // the chat takes the inspector's place: the selected card's line is drawn
	s.Until(5*time.Second, "the chat in the inspector's place", func() bool { return inspector(s) == nil && columnsDrawn(s) != nil })
	s.Settle(500*time.Millisecond, 3*time.Second)
	for _, src := range sources {
		ClickCard(t, s, src.task)
		re := regexp.MustCompile(src.line)
		if !s.WaitFor(codeWait, func(string) bool { return re.MatchString(bottom(s)) }) {
			t.Errorf("%s: the selected card's line is not %s:\n%s", src.task, src.line, bottom(s))
		}
		if got := strings.Contains(s.Line(s.rows-1), "F read the code"); got != (src.files != "") {
			t.Errorf("%s: the keys name F: %v, want %v:\n%s", src.task, got, src.files != "", bottom(s))
		}
	}
	for task, why := range map[string]string{
		"s-none": "no code yet: no branch and no commit to read",
		"s-away": "this head is not on this machine: git fetch origin, then F again",
	} {
		ClickCard(t, s, task)
		s.Press("F")
		if !s.WaitFor(5*time.Second, func(text string) bool { return strings.Contains(text, why) }) {
			t.Errorf("F on %s does not say %q:\n%s", task, why, bottom(s))
		}
		if pageUp(s) || columnsDrawn(s) == nil {
			t.Fatalf("F on %s opened something:\n%s", task, s.Text())
		}
	}
}

// openCode is F on task's card, the page then open.
func openCode(t *testing.T, s *Screen, task string) {
	t.Helper()
	s.WaitAny(10*time.Second, task)
	s.Until(codeWait, "the sign of "+task, func() bool { return signOn(s, task) != "" })
	ClickCard(t, s, task)
	s.Press("F")
	s.Until(10*time.Second, "F opens the code of "+task, func() bool { return pageUp(s) })
	s.Settle(200*time.Millisecond, 3*time.Second)
}

// pageWorld has one task in review whose change has every kind of file.
func pageWorld(t *testing.T) *codeWorld { return pageWorldIn(t, true) }

func pageWorldIn(t *testing.T, review bool) *codeWorld {
	w := newCodeWorld(t, "cc2")
	long := "package a\n"
	for i := range 120 {
		long += fmt.Sprintf("var V%03d = %d\n", i, i)
	}
	w.g.put("long.go", long)
	w.first = w.g.commit("long")
	w.toOrigin(w.first)
	edited := strings.NewReplacer("var V005 = 5\n", "var V005 = 500\n", "var V060 = 60\n", "var V060 = 61\n", "var V110 = 110\n", "").Replace(long)
	h := w.change("coder/the-page",
		"long.go", edited, // +2 -3
		"a.go", "package a\n\nfunc One() int { return 2 }\n", // +1 -1
		"a_test.go", "package a\n\nimport \"testing\"\n", // +3
		"tests/x/run.sh", "echo\n", // +1
		"doc.md", "# A\n\nother\n", // +1 -1
		"x/testdata/1.golden", "1\n", "x/testdata/2.golden", "2\n",
		"pic.bin", "\x00\x01\x02\x00")
	if review {
		w.inReview("the-page", "coder", h, nil)
	} else {
		w.accept("the-page", "coder", "coder/the-page")
	}
	return w
}

// left is the page's list, its right side left out.
func left(s *Screen) (out []string) {
	for y := 0; y < s.rows; y++ {
		if l, _, ok := strings.Cut(s.Line(y), "│"); ok {
			out = append(out, strings.Join(strings.Fields(strings.ReplaceAll(l, "▌", " ")), " "))
		}
	}
	return out
}

// right is the page's text, the list left out.
func right(s *Screen) string {
	var out []string
	for y := 0; y < s.rows; y++ {
		if _, r, ok := strings.Cut(s.Line(y), "│"); ok {
			out = append(out, strings.TrimRight(r, " "))
		}
	}
	return strings.Join(out, "\n")
}

// cellOf is the cell where needle starts, right of the list.
func cellOf(t *testing.T, s *Screen, needle string) (x, y int) {
	t.Helper()
	for _, p := range s.FindAll(needle) {
		if i := strings.Index(s.Line(p[1]), "│"); i >= 0 && p[0] > cellCol(s.Line(p[1]), i) {
			return p[0], p[1]
		}
	}
	t.Fatalf("%q is not in the text:\n%s", needle, s.Text())
	return 0, 0
}

// TestCc2ThePage: the files in their groups, the first one's changes at once,
// with their numbers, their colours and the words that changed (§5.4).
func TestCc2ThePage(t *testing.T) {
	w := pageWorld(t)
	s := w.Launch(160, 44)
	openCode(t, s, "the-page")
	got := strings.Join(left(s), "\n")
	want := `(?s)Code 3\nlong\.go \+2 −3\na\.go \+1 −1\npic\.bin.*?\n\n?Tests 2\na_test\.go \+3\nrun\.sh \+1\n\n?Documents 1\ndoc\.md \+1 −1\n\n?▸ 2 test pictures, folded`
	if !regexp.MustCompile(want).MatchString(got) {
		t.Errorf("the list is:\n%s\nwant\n%s", got, want)
	}
	head := s.Line(0) + "\n" + s.Line(1) + "\n" + s.Line(2)
	if !regexp.MustCompile(`coder · commit \w+, 1 commit · 6 files \+8 −5`).MatchString(head) {
		t.Errorf("the page's head is:\n%s", head)
	}
	r := right(s)
	for _, re := range []string{`long\.go +3 changes`, `\b7 − ?var V005 = 5\b`, `\b7 \+ ?var V005 = 500`, `\b62 − ?var V060 = 60`} {
		if !regexp.MustCompile(re).MatchString(r) {
			t.Errorf("the text has no %s:\n%s", re, r)
		}
	}
	if strings.Contains(r, "V030") {
		t.Error("a line far from any change is shown")
	}
	// the backgrounds: an added line, a removed one, and the word that changed, stronger
	x, y := cellOf(t, s, "var V005 = 500")
	add, word := hexOf(s.Bg(x, y)), hexOf(s.Bg(x+11, y))
	x2, y2 := cellOf(t, s, "var V005 = 5")
	if y2 == y {
		t.Fatal("setup: the removed line is not before the added one")
	}
	del := hexOf(s.Bg(x2, y2))
	if add == "" || del == "" || add == del || word == add || word == "" {
		t.Errorf("an added line is on %q, its changed word on %q, a removed line on %q: want three backgrounds", add, word, del)
	}
	if !greenish(s.Bg(x, y)) {
		t.Errorf("an added line is on %q, want a green", add)
	}
	_, y3 := cellOf(t, s, "var V006 = 6")
	if x3, _ := cellOf(t, s, "var V006 = 6"); hexOf(s.Bg(x3, y3)) == add {
		t.Error("a line that did not change has the background of an added one")
	}
	if strings.Contains(s.Text(), "Task inspector") || strings.Contains(s.Text(), "1 Board  ") && strings.Contains(s.Text(), "Review ") {
		t.Errorf("the Board is still drawn around the page:\n%s", s.Text())
	}
	s.Press(KeyEsc)
	s.Until(5*time.Second, "Esc gives the Board back", func() bool { return columnsDrawn(s) != nil })
}

// TestCc2ThePageKeys: files, text, changes, and the way back (§5.4).
func TestCc2ThePageKeys(t *testing.T) {
	w := pageWorld(t)
	s := w.Launch(160, 24)
	openCode(t, s, "the-page")
	file := func(what, name string) {
		t.Helper()
		if !s.WaitFor(5*time.Second, func(string) bool {
			for y := 0; y < s.rows; y++ {
				if _, r, ok := strings.Cut(s.Line(y), "│"); ok {
					return strings.Contains(r, name)
				}
			}
			return false
		}) {
			t.Fatalf("%s: the file shown is not %s:\n%s", what, name, s.Text())
		}
	}
	shows := func(what, needle string, want bool) {
		t.Helper()
		if !s.WaitFor(5*time.Second, func(string) bool { return strings.Contains(right(s), needle) == want }) {
			t.Fatalf("%s: %q in the text, want %v:\n%s", what, needle, want, right(s))
		}
	}
	file("open", "long.go")
	shows("open", "V005 = 500", true)
	shows("open", "V110 = 110", false)
	s.Press("n")
	s.Press("n")
	shows("n n", "V110 = 110", true)
	s.Press("N")
	s.Press("N")
	shows("N N", "V005 = 500", true)
	s.Press("n")
	s.Press("n")
	s.Press("n") // past the last change: the next file
	file("n past the last change", "a.go")
	s.Press("]")
	file("]", "pic.bin")
	shows("a binary file", "binary, not shown", true)
	s.Press("[")
	s.Press("[")
	file("[ [", "long.go")
	s.Press(KeyDown)
	file("down in the list", "a.go")
	s.Press(KeyUp)
	file("up in the list", "long.go")
	s.Press(KeyEnter) // to the text: the arrows scroll it now
	before := right(s)
	s.Press(KeyDown)
	s.Until(3*time.Second, "down scrolls the text", func() bool { return right(s) != before })
	file("down in the text", "long.go")
	s.Press(KeyTab)
	s.Press(KeyDown)
	file("Tab gives the list back", "a.go")
	s.Press("y")
	s.Until(3*time.Second, "y copies the path", func() bool { return strings.Contains(s.Text(), "a.go copied") })
}

// TestCc2OneSideAtATime: under 100 columns the files, then the changes, and Esc
// comes back one step at a time (§5.4).
func TestCc2OneSideAtATime(t *testing.T) {
	for _, cols := range []int{99, 80} {
		w := pageWorldIn(t, false) // in the column such a screen shows
		s := w.Launch(cols, 40)
		openCode(t, s, "the-page")
		if text := s.Text(); !strings.Contains(text, "long.go") || strings.Contains(text, "V005") {
			t.Fatalf("%d columns: want the files alone:\n%s", cols, text)
		}
		s.Press(KeyEnter)
		s.Until(5*time.Second, "Enter shows the changes alone", func() bool {
			return strings.Contains(s.Text(), "V005 = 500") && !strings.Contains(s.Text(), "a_test.go")
		})
		s.Press(KeyEsc)
		s.Until(5*time.Second, "Esc gives the files back", func() bool {
			return strings.Contains(s.Text(), "a_test.go") && !strings.Contains(s.Text(), "V005")
		})
		s.Press(KeyEsc)
		s.Until(5*time.Second, "Esc gives the Board back", func() bool { return columnsDrawn(s) != nil })
		s.close()
	}
}

// signLook is how the sign of task's card is drawn.
func signLook(t *testing.T, s *Screen, task string) (hue string, bold bool) {
	t.Helper()
	_, y, col, ok := CardPos(s, Columns(t, s), task)
	if !ok {
		t.Fatalf("no card %s", task)
	}
	c := Columns(t, s)[col]
	for x := c.RightEnd - 1; x > c.Left; x-- {
		if cell := s.Cell(x, y+1); cell != nil && cell.Content == "±" {
			return Hue(s.Fg(x, y+1)), cell.Style.Attrs&1 != 0
		}
	}
	t.Fatalf("no sign on %s's card: %q", task, secondWhole(s, task))
	return "", false
}

// TestCc2TheSignSaysWhatIsNew: blue and bold until its code is opened, then
// muted, also in another busmon; a commit makes it new again, a file does not (§5.1).
func TestCc2TheSignSaysWhatIsNew(t *testing.T) {
	w := newCodeWorld(t, "cc2")
	w.accept("seen", "coder", "coder/seen")
	g := w.worktree("seen", "coder/seen")
	g.put("b.go", "package b\n")
	g.commit("one")
	w.accept("neighbour", "coder2", "coder2/neighbour")
	w.worktree("neighbour", "coder2/neighbour").put("c.go", "package c\n")
	isNew := func(s *Screen, what string, want bool) {
		t.Helper()
		if !s.WaitFor(codeWait, func(string) bool {
			if signOn(s, "seen") == "" {
				return false
			}
			hue, bold := signLook(t, s, "seen")
			return (hue == "blue" && bold) == want && bold == want
		}) {
			hue, bold := signLook(t, s, "seen")
			t.Fatalf("%s: the sign is %s, bold %v, want new: %v", what, hue, bold, want)
		}
	}
	s := w.Launch(refCols, refRows)
	openLook := func() {
		openCode(t, s, "seen")
		s.Press(KeyEsc)
		s.Until(5*time.Second, "the Board", func() bool { return columnsDrawn(s) != nil })
		ClickCard(t, s, "neighbour")
	}
	s.WaitAny(10*time.Second, "seen")
	ClickCard(t, s, "neighbour")
	isNew(s, "never opened", true)
	openLook()
	isNew(s, "opened", false)
	g.put("d.go", "package d\n")
	s.Until(codeWait, "the new file is counted", func() bool { return signOn(s, "seen") == "2" })
	isNew(s, "a file written since", false)
	time.Sleep(time.Second) // the cache is written
	s.close()
	s = w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "seen")
	ClickCard(t, s, "neighbour")
	isNew(s, "in another busmon", false)
	g.commit("two")
	isNew(s, "a new commit", true)
}

// TestCc2AClickOnTheSign opens the page; one beside it selects the card (§5.1).
func TestCc2AClickOnTheSign(t *testing.T) {
	w := pageWorld(t)
	w.accept("plain", "coder2", "")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "the-page")
	s.Until(codeWait, "the sign", func() bool { return signOn(s, "the-page") != "" })
	ClickCard(t, s, "plain")
	at := func() (x, y int) {
		_, y, col, _ := CardPos(s, Columns(t, s), "the-page")
		for x := Columns(t, s)[col].RightEnd - 1; x > 0; x-- {
			if c := s.Cell(x, y+1); c != nil && c.Content == "±" {
				return x, y + 1
			}
		}
		t.Fatal("no sign")
		return 0, 0
	}
	x, y := at()
	s.Click(x-3, y)
	s.Settle(300*time.Millisecond, 3*time.Second)
	if pageUp(s) {
		t.Fatal("a click beside the sign opens the page")
	}
	ClickCard(t, s, "plain")
	x, y = at()
	s.Click(x+1, y)
	s.Until(10*time.Second, "a click on the sign opens its page", func() bool { return pageUp(s) && strings.Contains(s.Text(), "long.go") })
}

// TestCc2ThePageHoldsStill: what is read does not move when the agent writes; the
// page says so, and F reads again (§5.4).
func TestCc2ThePageHoldsStill(t *testing.T) {
	w := newCodeWorld(t, "cc2")
	w.accept("live", "coder", "coder/live")
	g := w.worktree("live", "coder/live")
	g.put("b.go", "package b\n\nvar First = 1\n")
	g.commit("one")
	g.put("new.go", "package b\n")
	s := w.Launch(160, 40)
	openCode(t, s, "live")
	top := strings.Join(strings.Fields(s.Line(0)+" "+s.Line(1)+" "+s.Line(2)), " ")
	if !strings.Contains(top, "1 file not committed") || !strings.Contains(top, "wt/live") {
		t.Errorf("the page's head does not say the worktree and what is not committed: %q", top)
	}
	g.put("b.go", "package b\n\nvar Second = 2\n")
	g.commit("two")
	s.Until(codeWait, "the page says the code changed", func() bool { return strings.Contains(s.Text(), "changed since: F reads it again") })
	if !strings.Contains(right(s), "var First = 1") || strings.Contains(right(s), "Second") {
		t.Errorf("the text moved under the reader:\n%s", right(s))
	}
	s.Press("F")
	s.Until(10*time.Second, "F reads it again", func() bool {
		return strings.Contains(right(s), "var Second = 2") && !strings.Contains(s.Text(), "changed since")
	})
}

// TestCc2TheWorktreeMoved: a card in review shows its head, never what came after
// in its worktree, and says that it moved (§5.4).
func TestCc2TheWorktreeMoved(t *testing.T) {
	w := newCodeWorld(t, "cc2")
	g := w.worktree("moved", "coder/moved")
	g.put("b.go", "package b\n\nvar Reviewed = 1\n")
	h := g.commit("one")
	w.inReview("moved", "coder", h, nil)
	g.put("b.go", "package b\n\nvar Later = 1\n")
	g.commit("two")
	g.commit("three")
	g.put("late.go", "package b\n")
	g.put("late2.go", "package b\n")
	s := w.Launch(160, 40)
	openCode(t, s, "moved")
	if r := right(s); !strings.Contains(r, "Reviewed") || strings.Contains(r, "Later") || strings.Contains(s.Text(), "late.go") {
		t.Errorf("the page shows another thing than the head in review:\n%s", s.Text())
	}
	if !strings.Contains(s.Text(), "the worktree has moved since: 2 commits after this head, 2 files not committed") {
		t.Errorf("the page does not say that the worktree moved:\n%s", s.Text())
	}
}

// TestCc2HostileText: names and lines that an agent wrote are text, never orders
// to the terminal, and a link is not followed (§5.4).
func TestCc2HostileText(t *testing.T) {
	w := newCodeWorld(t, "cc2")
	w.accept("evil", "coder", "coder/evil")
	g := w.worktree("evil", "coder/evil")
	g.put("a\x1b[31mred.go", "package a\n\n// \x1b]0;OWNED\x07 \x1b[2J end\n")
	w.write("secret", "the secret text\n")
	if err := os.Symlink(w.path("secret"), filepath.Join(g.dir, "link.go")); err != nil {
		t.Fatal(err)
	}
	g.commit("evil")
	s := w.Launch(160, 40)
	s.WaitAny(10*time.Second, "evil")
	s.Until(codeWait, "the sign", func() bool { return signOn(s, "evil") == "2" })
	mark := s.Mark()
	openCode(t, s, "evil")
	s.Press("]")
	s.Settle(300*time.Millisecond, 3*time.Second)
	s.Press("[")
	s.Settle(300*time.Millisecond, 3*time.Second)
	raw := s.RawSince(mark)
	for _, bad := range []string{"\x1b]0;OWNED", "OWNED\x07", "a\x1b[31mred"} {
		if strings.Contains(raw, bad) {
			t.Errorf("%q reached the terminal", bad)
		}
	}
	if strings.Contains(s.Text(), "the secret text") {
		t.Error("the link's target was read")
	}
	if !strings.Contains(s.Text(), "end") {
		t.Errorf("the line's own text is not shown:\n%s", s.Text())
	}
}

// TestCc2NoRepositoryHere: with no checkout no card has a sign, and F says so (§3.1).
func TestCc2NoRepositoryHere(t *testing.T) {
	w := pageWorld(t)
	if err := os.Remove(w.path("config/agentbus/projects/" + w.Project + ".toml")); err != nil {
		t.Fatal(err)
	}
	s := w.Launch(140, 40)
	s.WaitAny(10*time.Second, "the-page")
	time.Sleep(12 * time.Second)
	if got := signOn(s, "the-page"); got != "" {
		t.Errorf("a sign of %s files with no repository here", got)
	}
	ClickCard(t, s, "the-page")
	s.Press("F")
	s.Until(5*time.Second, "F says why", func() bool { return strings.Contains(s.Text(), "no checkout of") })
	if columnsDrawn(s) == nil {
		t.Errorf("F opened something:\n%s", s.Text())
	}
}
