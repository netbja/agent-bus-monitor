package busmon

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// mb2 (§4, §5): the window m opens on a merge.

// amber is whether a cell of the window's inside is drawn in amber.
func amber(s *Screen, b box) bool {
	for i, r := range b.rows {
		for x := b.x + 1; x <= b.x+1+len([]rune(r))+3; x++ {
			if c := s.Cell(x, b.y+1+i); c != nil && strings.TrimSpace(c.Content) != "" && Hue(s.Fg(x, b.y+1+i)) == "amber" {
				return true
			}
		}
	}
	return false
}

// What is merged, who approved it and how big it is, each once; nothing else on an
// ordinary one.
func TestMb2WhatItSays(t *testing.T) {
	p := pr(101)
	p.Title = "busmon: a declared wait with no ask is not a decision for the person, said in words that go on for more than two lines of this window, END"
	p.size = map[string]int{"files": 60, "added": 378, "deleted": 260, "test_data": 456}
	w, s := mbBoard(t, refCols, refRows, p, pr(102), pr(103))
	b := asks(t, s, "101")
	if !strings.Contains(b.border, "Merge PR #101 into dev?") || !strings.Contains(b.border, "3 wait for you") {
		t.Errorf("the border reads %q", b.border)
	}
	text := b.text()
	for _, want := range []string{"busmon: a declared wait with no ask", "commit 111111111111", "✓ approved by foureyes and reviewer-codex, 1h ago",
		"60 files +378 −260 and 456 test data files", "[ Merge ] [ Read the code ] [ Cancel ]"} {
		if strings.Count(text, want) != 1 {
			t.Errorf("the window has %q %d times\n%s", want, strings.Count(text, want), s.Text())
		}
	}
	if strings.Contains(text, "END") || !strings.Contains(text, "…") {
		t.Errorf("a long title is not cut at two lines\n%s", s.Text())
	}
	if strings.Contains(text, "1111111111111") {
		t.Errorf("the commit has more than 12 characters\n%s", s.Text())
	}
	if amber(s, b) {
		t.Errorf("an ordinary merge has amber in its window\n%s", s.Text())
	}
	s.Press(KeyEsc)
	boxGone(t, s, "esc")

	// What is not known has no row, and no other words either.
	q := pr(101)
	q.Approvers, q.ApprovedAt, q.Title = nil, 0, ""
	w.Facts("", 0, q)
	s.Until(12*time.Second, "the queue is read again", func() bool { return forYouN(s) == 1 })
	s.Press("m")
	s.Until(5*time.Second, "m asks", func() bool { _, ok := readBox(s); return ok })
	b, _ = readBox(s)
	if !regexp.MustCompile(`╭─ +Merge PR #101\? `).MatchString(b.border) || strings.Contains(b.border, "wait for you") {
		t.Errorf("the border reads %q", b.border)
	}
	if got := b.text(); got != "commit 111111111111 [ Merge ] [ Read the code ] [ Cancel ]" {
		t.Errorf("with nothing else known the window says %q", got)
	}
}

// The task and the owner of its card, and a title that does not repeat the task.
func TestMb2TheTaskOfIt(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "mb2"))
	w.InReview("the-task", "coder")
	p := pr(101)
	p.Title, p.Branch, p.Subjects = "busmon: what it does (the-task)", "coder/the-task", []string{"the-task"}
	w.Facts("dev", 0, p)
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	ClickCard(t, s, "the-task")
	b := asks(t, s, "101")
	if got := b.text(); !strings.HasPrefix(got, "busmon: what it does the-task · coder · commit 111111111111") {
		t.Errorf("the window begins with %q", got)
	}
}

// Each warning in its words, in amber, alone.
func TestMb2TheWarnings(t *testing.T) {
	isRequired := forPR(t, "mb2")
	checks := func(paths ...string) func(*fact) { return func(p *fact) { p.Guardrail = paths } }
	for _, c := range []struct {
		name string
		with func(*fact)
		said time.Duration // ago; 0: no yes
		says string        // a regexp
	}{
		{"adds nothing", func(p *fact) { p.adds = true }, 0, `^It adds nothing: dev has all of it already\.$`},
		{"a yes that is back", nil, 20 * time.Minute, `^You said yes at \d\d:\d\d, and it is not merged yet\.$`},
		{"a yes that has ended", nil, 40 * time.Minute, `^Your yes of \d\d:\d\d has ended\.$`},
		{"one check", checks("tests/acceptance/busmon/a_test.go"), 0, `^It changes one of the project's own checks, in tests/acceptance/busmon\.$`},
		{"at the root", checks("roles.toml"), 0, `^It changes one of the project's own checks, in the top folder\.$`},
		{"two folders", checks("a/x", "a/y", "b/x"), 0, `^It changes 3 of the project's own checks, in a and 1 more folder\.$`},
		{"three folders", checks("a/x", "b/x", "c/x"), 0, `^It changes 3 of the project's own checks, in a and 2 more folders\.$`},
		{"a list that was cut", checks("a/x", "a/y", "+7"), 0, `^It changes 9 of the project's own checks, in a and more\.$`},
		{"not classified", func(p *fact) { p.Classified = false }, 0, `^Its files could not be read: it is treated as a change of the project's own checks\.$`},
		{"CI not read", func(p *fact) { p.Ready, p.CI, p.Reasons = false, "unread", []string{"CI not read: checks pending"} }, 0, `^CI not read: checks pending$`},
		{"check.sh never ran", func(p *fact) { p.Ready, p.CI, p.Reasons = false, "none", []string{"check.sh never ran on this head"} }, 0, `^check\.sh never ran on this head$`},
		{"the same model", func(p *fact) { p.SameModel = true }, 0, `^same-model review$`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newApprovedWorld(t, isRequired)
			p := pr(101)
			if c.with != nil {
				c.with(&p)
			}
			w.Facts("dev", 0, p)
			if c.said > 0 {
				w.Asked(p.MergeItem, c.said)
			}
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			ClickCard(t, s, "PR 101")
			b := asks(t, s, "101")
			text, _, _ := strings.Cut(b.text(), " [ ")
			text, _, _ = strings.Cut(text, " Type the word")
			_, said, ok := strings.Cut(text, " ! ")
			if !ok || !regexp.MustCompile(c.says).MatchString(said) {
				t.Errorf("the window warns %q, want %s\n%s", said, c.says, s.Text())
			}
			if !amber(s, b) {
				t.Errorf("the warning is not amber\n%s", s.Text())
			}
		})
	}
}

// What Enter presses as it opens: Merge, but Cancel for a merge that adds nothing,
// which y still merges. The last row says it, and follows the selection.
func TestMb2WhatIsSelected(t *testing.T) {
	p := pr(101)
	p.adds = true
	w, s := mbBoard(t, refCols, refRows, p)
	asks(t, s, "101")
	footSays(t, s, "Enter cancel")
	s.Press(KeyEnter)
	boxGone(t, s, "Enter")
	noYes(t, w, s, "Enter on a merge that adds nothing")
	asks(t, s, "101")
	for _, c := range []struct{ key, says string }{
		{KeyRight, "Enter cancel"}, {KeyLeft, "Enter read the code"}, {KeyLeft, "Enter merge"}, {KeyLeft, "Enter merge"}, {KeyRight, "Enter read the code"}, {KeyRight, "Enter cancel"},
	} {
		s.Press(c.key)
		footSays(t, s, c.says)
	}
	s.Press("y")
	oneYes(t, w, s, "y on a merge that adds nothing")
}

// With the word asked, a merge that adds nothing has Cancel selected too; a letter
// goes to the field.
func TestMb2TheField(t *testing.T) {
	p := pr(101)
	p.adds, p.Guardrail = true, []string{"roles.toml"}
	w, s := mbBoard(t, refCols, refRows, p)
	asks(t, s, "101")
	footSays(t, s, "Enter cancel")
	s.Press("g")
	boxSays(t, s, "> g")
	if strings.Contains(foot(s), "Enter") {
		t.Errorf("with a word that is not whole, the last row names Enter: %q", foot(s))
	}
	s.Press("\x7f", KeyRight)
	footSays(t, s, "Enter read the code")
	s.Type("guardrail") // a letter goes to the field from another button
	boxSays(t, s, "> guardrail")
	footSays(t, s, "Enter merge")
	s.Press("n") // a letter there, no no
	boxSays(t, s, "> guardrailn")
	s.Press("\x7f")
	footSays(t, s, "Enter merge")
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	oneYes(t, w, s, "the word, then Enter")
}

// Read the code: by F, by its button and by a click; Esc there comes back to the
// question, opened anew, and only once. The page's own question has no such button.
func TestMb2ReadTheCode(t *testing.T) {
	g := pr(101)
	g.Guardrail = []string{"roles.toml"}
	w, s := mbBoard(t, refCols, refRows, g)
	page := func(how string) {
		t.Helper()
		boxGone(t, s, how)
		s.Until(5*time.Second, how+" opens the merge page", func() bool { return strings.Contains(s.Text(), g.Branch) && strings.Contains(s.Text(), "esc") })
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	back := func(how string) {
		t.Helper()
		s.Press(KeyEsc)
		s.Until(5*time.Second, how+": esc comes back to the question", func() bool { return boxed("101").MatchString(s.Text()) })
		time.Sleep(200 * time.Millisecond)
		if b, _ := readBox(s); strings.Contains(b.text(), "> g") {
			t.Errorf("%s: what was typed is still there\n%s", how, s.Text())
		}
	}
	asks(t, s, "101")
	s.Press("g", KeyRight, "F")
	page("F")
	back("F")
	s.Press(KeyRight, KeyEnter)
	page("Enter on Read the code")
	back("Enter on Read the code")
	s.ClickText("Read the code ]")
	page("a click")

	// From that page, its own m: no Read the code.
	s.Press("m")
	s.Until(5*time.Second, "m on the page", func() bool { return boxed("101").MatchString(s.Text()) })
	if b, _ := readBox(s); strings.Contains(b.text(), "Read the code") {
		t.Errorf("the question over the page it is about has a button to that page\n%s", s.Text())
	}
	s.Press(KeyEsc)
	boxGone(t, s, "esc on the page's question")
	back("the page again")
	s.Press(KeyEsc)
	boxGone(t, s, "esc on the question")
	s.Settle(300*time.Millisecond, 3*time.Second)
	if _, _, _, ok := CardPos(s, Columns(t, s), "PR 101"); !ok {
		t.Errorf("esc on the question does not end on the Board\n%s", s.Text())
	}
	noYes(t, w, s, "reading the code")
}

// A click presses a button with the word asked too; outside is a no, elsewhere in
// the window nothing.
func TestMb2AClickWithTheWordAsked(t *testing.T) {
	p := pr(101)
	p.adds, p.Guardrail = true, []string{"roles.toml"}
	w, s := mbBoard(t, refCols, refRows, p)
	b := asks(t, s, "101")
	s.ClickText("Type the word")
	s.Settle(200*time.Millisecond, 2*time.Second)
	if _, ok := readBox(s); !ok {
		t.Fatalf("a click on no button closed the window\n%s", s.Text())
	}
	footSays(t, s, "Enter cancel")
	s.ClickText("> ")
	s.Until(3*time.Second, "a click selects the field", func() bool { return !strings.Contains(foot(s), "Enter") })
	s.ClickText("Cancel ]")
	boxGone(t, s, "a click on Cancel")
	asks(t, s, "101")
	s.Click(b.x+2, s.rows-3)
	boxGone(t, s, "a click outside")
	noYes(t, w, s, "the clicks")
}

// The word has the guards of a yes: with Enter in the same write, with a key right
// after that Enter, in a marked paste, on a window not drawn whole, it merges nothing; then Enter alone is one
// yes, and the keys of a habit after it reach nothing.
func TestMb2TheWordIsGuarded(t *testing.T) {
	p := pr(101)
	p.Guardrail = []string{"roles.toml"}
	w, s := mbBoard(t, refCols, refRows, p, pr(102))
	asks(t, s, "101")
	if _, err := s.pty.Write([]byte("guardrail" + KeyEnter)); err != nil {
		t.Fatal(err)
	}
	noYes(t, w, s, "the word and Enter in one write")
	footSays(t, s, "paste")
	for range 12 {
		s.Press("\x7f")
	}
	s.Type("\x1b[200~guardrail" + KeyEnter + "\x1b[201~")
	noYes(t, w, s, "a marked paste")
	if b, _ := readBox(s); strings.Contains(b.text(), "> g") {
		t.Errorf("a marked paste is in the field\n%s", s.Text())
	}
	s.Type("guardrail")
	boxSays(t, s, "> guardrail")
	time.Sleep(200 * time.Millisecond)
	if _, err := s.pty.Write([]byte(KeyEnter + "x")); err != nil {
		t.Fatal(err)
	}
	noYes(t, w, s, "Enter and a letter in one write")
	boxSays(t, s, "> guardrailx")
	s.Press("\x7f")
	s.Until(3*time.Second, "the x is gone", func() bool {
		b, ok := readBox(s)
		return ok && strings.Contains(b.text(), "> guardrail") && !strings.Contains(b.text(), "guardrailx")
	})
	time.Sleep(200 * time.Millisecond)
	if _, err := s.pty.Write([]byte(KeyEnter + KeyRight)); err != nil { // the word stays whole
		t.Fatal(err)
	}
	noYes(t, w, s, "Enter and → in one write")
	if b, _ := readBox(s); !strings.Contains(b.text(), "> guardrail") {
		t.Fatalf("Enter and → in one write: the window is gone, or its word\n%s", s.Text())
	}
	s.Press(KeyLeft)
	footSays(t, s, "Enter merge")
	resize(t, s, refCols, 7)
	s.Press(KeyEnter)
	noYes(t, w, s, "Enter on a window not drawn whole")
	resize(t, s, refCols, refRows)
	noYes(t, w, s, "the terminal large again")
	boxSays(t, s, "> guardrail")
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	boxGone(t, s, "Enter")
	// The selection is on PR 102 now: an Enter let through would open its page.
	for range 4 {
		if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	waitCard(t, s, "the word, then Enter", "PR 101", "Merge", "merging · yes ", 1)
	if e, n := oneThatStays(func() (int, int) { return w.Yeses(101) }); e != 1 || n != 1 {
		t.Errorf("the word, then Enter: %d entries and %d proofs, want one yes", e, n)
	}
	if e, n := w.Yeses(102); e != 0 || n != 0 {
		t.Errorf("the keys after it: PR 102 has %d entries and %d proofs, want none", e, n)
	}
	if _, _, _, ok := CardPos(s, Columns(t, s), "PR 102"); !ok || w.hasWindow(s) {
		t.Errorf("an Enter that followed the yes opened something\n%s", s.Text())
	}
}

// hasWindow is whether a card's window is over the Board.
func (w *approvedWorld) hasWindow(s *Screen) bool { _, ok := areaOf(w.t, s).window(s); return ok }

// A warning that comes, or one in the place of another, holds the yes for 500 ms
// while the window is open, then it counts. One that leaves holds nothing.
func TestMb2AWarningThatComesHoldsTheYes(t *testing.T) {
	isRequired := forPR(t, "mb2")
	t.Run("it comes", func(t *testing.T) {
		w := newApprovedWorld(t, isRequired)
		p := pr(101)
		w.Facts("dev", 0, p)
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		ClickCard(t, s, "PR 101")
		asks(t, s, "101")
		p.SameModel = true
		w.Facts("dev", 0, p)
		boxSays(t, s, "same-model review")
		if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
			t.Fatal(err)
		}
		noYes(t, w, s, "Enter as the warning comes")
		if _, ok := readBox(s); !ok {
			t.Fatalf("the window closed\n%s", s.Text())
		}
		s.Press(KeyEnter)
		oneYes(t, w, s, "Enter once it was there")
	})
	t.Run("it changes", func(t *testing.T) {
		w := newApprovedWorld(t, isRequired)
		p := pr(101)
		p.Ready, p.CI, p.Reasons = false, "unread", []string{"CI not read: checks pending"}
		w.Facts("dev", 0, p)
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		ClickCard(t, s, "PR 101")
		asks(t, s, "101")
		boxSays(t, s, "CI not read: checks pending")
		p.Reasons = []string{"CI not read: the forge did not answer"}
		w.Facts("dev", 0, p)
		boxSays(t, s, "CI not read: the forge did not answer")
		if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
			t.Fatal(err)
		}
		noYes(t, w, s, "Enter as the warning changes")
		if _, ok := readBox(s); !ok {
			t.Fatalf("the window closed\n%s", s.Text())
		}
		s.Press(KeyEnter)
		oneYes(t, w, s, "Enter once the new one was there")
	})
	t.Run("it leaves", func(t *testing.T) {
		w := newApprovedWorld(t, isRequired)
		p := pr(101)
		p.SameModel = true
		w.Facts("dev", 0, p)
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		ClickCard(t, s, "PR 101")
		asks(t, s, "101")
		p.SameModel = false
		w.Facts("dev", 0, p)
		s.Until(12*time.Second, "the warning leaves", func() bool { b, ok := readBox(s); return ok && !strings.Contains(b.text(), "same-model") })
		if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
			t.Fatal(err)
		}
		oneYes(t, w, s, "Enter as a warning leaves")
	})
}

// A PR that becomes a guardrail change asks for the word, and does not take it back.
func TestMb2TheWordIsAskedFromThenOn(t *testing.T) {
	p := pr(101)
	w, s := mbBoard(t, refCols, refRows, p)
	asks(t, s, "101")
	p.Guardrail = []string{"roles.toml"}
	w.Facts("dev", 0, p)
	boxSays(t, s, "Type the word guardrail to merge.")
	p.Guardrail, p.SameModel = nil, true // same-model shows that the row was read again
	w.Facts("dev", 0, p)
	boxSays(t, s, "same-model review")
	time.Sleep(armed)
	s.Press(KeyEnter, "y", KeyEnter)
	noYes(t, w, s, "y once the word was asked")
	boxSays(t, s, "Type the word guardrail to merge.")
}

// A queue last read more than ten minutes ago takes no yes.
func TestMb2AQueueThatIsOld(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "mb2"))
	w.Facts("dev", 11*time.Minute, pr(101))
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	ClickCard(t, s, "PR 101")
	asks(t, s, "101")
	s.Press("y")
	boxGone(t, s, "y")
	footSays(t, s, "last read 11m ago")
	noYes(t, w, s, "y on an old queue")
}

// After the yes the Board's selection is on the next PR that waits for one, past the
// one whose yes is with master; nothing opens, and the last row says what is left.
func TestMb2TheNextOne(t *testing.T) {
	w := newApprovedWorld(t, forPR(t, "mb2"))
	with := pr(102)
	w.Facts("dev", 0, pr(101), with, pr(103))
	w.Asked(with.MergeItem, time.Minute)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "before", "PR 102", "Merge", "merging · yes ", 2)
	ClickCard(t, s, "PR 101")
	asks(t, s, "101")
	s.Press("y")
	boxGone(t, s, "y")
	footSays(t, s, "your yes for PR #101 is with master: 1 more waits, m opens the next")
	x, y, _, ok := CardPos(s, Columns(t, s), "PR 103")
	if !ok || !framedAt(s, x, y) {
		t.Errorf("the selection is not on PR 103\n%s", s.Text())
	}
	if _, open := readBox(s); open {
		t.Errorf("the next one opened by itself\n%s", s.Text())
	}
	asks(t, s, "103")
	s.Press("y")
	boxGone(t, s, "y on the last one")
	s.Settle(300*time.Millisecond, 3*time.Second)
	if strings.Contains(foot(s), "more wait") {
		t.Errorf("none is left, and the last row says %q", foot(s))
	}
	for _, n := range []int{101, 103} {
		if e, p := oneThatStays(func() (int, int) { return w.Yeses(n) }); e != 1 || p != 1 {
			t.Errorf("PR %d has %d entries and %d proofs, want one yes", n, e, p)
		}
	}
	if e, p := w.Yeses(102); e != 0 || p != 0 {
		t.Errorf("PR 102 has %d entries and %d proofs, want none", e, p)
	}
}

// On any height: the window has the question, the commit, who approved, each
// warning and the buttons, or no yes counts and the last row says to make the
// terminal taller. What leaves first is a blank row, then the size, then the title.
func TestMb2OnALowTerminal(t *testing.T) {
	p := pr(101)
	p.Title = strings.TrimSpace(strings.Repeat("a long title ", 9))
	p.SameModel, p.size = true, map[string]int{"files": 2, "added": 3, "deleted": 4}
	w, s := mbBoard(t, refCols, refRows, p)
	asks(t, s, "101")
	must := []string{"commit 111111111111", "approved by foureyes and reviewer-codex", "same-model review", "[ Merge ]", "[ Read the code ]", "[ Cancel ]"}
	var whole, cut int
	for _, rows := range []int{30, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 3} {
		resize(t, s, refCols, rows)
		b, _ := readBox(s)
		text := b.text()
		all := boxed("101").MatchString(s.Text()) && !slices.ContainsFunc(must, func(m string) bool { return !strings.Contains(text, m) })
		size, title, second := strings.Contains(text, "2 files"), strings.Contains(text, "a long title"), strings.Count(text, "a long title") > 5
		blank := slices.Contains(b.rows, "")
		if all {
			whole++
			if blank && (!size || !second) || size && !second || second && !title {
				t.Errorf("%d rows: blank %v, size %v, title %v, its second line %v: not in the order of §4.4\n%s", rows, blank, size, title, second, s.Text())
			}
			if strings.Contains(foot(s), "taller") {
				t.Errorf("%d rows: all is drawn, and the last row says %q", rows, foot(s))
			}
			continue
		}
		cut++
		if !strings.Contains(s.Text(), "terminal too small") { // then busmon draws nothing else
			footSays(t, s, "make the terminal taller to answer")
		}
		s.Press(KeyEnter, "y")
		noYes(t, w, s, fmt.Sprintf("a yes on %d rows", rows))
	}
	if whole < 4 || cut < 2 {
		t.Errorf("setup: %d heights drew it whole, %d did not", whole, cut)
	}
}

// The window is under the card it is about, which keeps its colours; the rest of
// the Board is greyed.
func TestMb2WhereItStands(t *testing.T) {
	_, s := mbBoard(t, refCols, refRows, pr(101), pr(102))
	look := func(name string) string {
		t.Helper()
		x, y, _, ok := CardPos(s, Columns(t, s), name)
		if !strings.HasPrefix(name, "PR ") {
			x, y, ok = s.Find(name)
		}
		if !ok {
			t.Fatalf("%q is not drawn\n%s", name, s.Text())
		}
		return s.Cell(x, y).Style.String()
	}
	cx, cy, _, _ := CardPos(s, Columns(t, s), "PR 101")
	mine, other, head := look("PR 101"), look("merge PR 102"), look("In progress")
	b := asks(t, s, "101")
	if b.y <= cy || b.y > cy+4 || cx < b.x || cx > b.x+72 {
		t.Errorf("the window is at %d,%d, the card at %d,%d: not under it\n%s", b.x, b.y, cx, cy, s.Text())
	}
	if n := len([]rune(b.border)); n != 72 {
		t.Errorf("the window is %d wide, want 72", n)
	}
	if got := look("PR 101"); got != mine {
		t.Errorf("the card it is about changed from %q to %q", mine, got)
	}
	if got := look("In progress"); got == head {
		t.Errorf("the Board's head is not greyed: %q", got)
	}
	if got := look("merge PR 102"); got == other {
		t.Errorf("what is beside the window is not greyed: %q", got)
	}
	resize(t, s, 60, 40)
	if b, ok := readBox(s); !ok || b.x < 0 || len([]rune(b.border)) != 56 {
		t.Errorf("on 60 columns the window is not whole\n%s", s.Text())
	}
}

// Texts from outside stay in their row: no line, no colour and no border of theirs.
func TestMb2HostileTexts(t *testing.T) {
	p := pr(101)
	p.Title = "one\n╰──╯ [ Merge ]\x1b[31m two\x1b[0m"
	p.SameModel = false
	p.Ready, p.CI, p.Reasons = false, "unread", []string{"CI not read: a\nb\x1b]0;x\x07"}
	p.Approvers = []string{"foureyes", "x\ny"}
	_, s := mbBoard(t, refCols, refRows, p)
	b := asks(t, s, "101")
	if y, ok := b.has("commit 111111111111"); !ok || y <= b.y {
		t.Errorf("the window lost its rows\n%s", s.Text())
	}
	last := b.rows[len(b.rows)-1]
	if last == "" {
		last = b.rows[len(b.rows)-2]
	}
	if last != "[ Merge ]  [ Read the code ]  [ Cancel ]" {
		t.Errorf("the buttons' row reads %q", last)
	}
	for _, want := range []string{"one ╰──╯ [ Merge ]", "!  CI not read: a b]0;x"} {
		if _, ok := b.has(want); !ok {
			t.Errorf("no row of the window has %q\n%s", want, s.Text())
		}
	}
}
