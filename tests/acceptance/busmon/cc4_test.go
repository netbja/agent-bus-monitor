package busmon

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// cc4 (2027-01-02-code-of-card-design.md §7): the merge and the editor.

// codeQueueWorld is a broker with its users, a repository, and PR 101 to merge, whose
// branch is task's. Its second head has another file.
type codeQueueWorld struct {
	*approvedWorld
	code         *codeWorld
	first, later string
}

func newCodeQueueWorld(t *testing.T) *codeQueueWorld {
	a := newApprovedWorld(t, forPR(t, "cc4"))
	c := codeIn(t, a.World)
	q := &codeQueueWorld{approvedWorld: a, code: c}
	g := c.worktree("q", "someone/ba") // pr(101)'s branch
	g.put("roles.toml", "[a]\n")
	g.put("z.go", "package a\n\nvar Queued = 1\n")
	g.put("z_test.go", "package a\n")
	q.first = g.commit("one")
	g.put("later.go", "package a\n\nvar Later = 1\n")
	q.later = g.commit("two")
	q.row(q.first)
	return q
}

// row puts PR 101 in the queue at head.
func (q *codeQueueWorld) row(head string) {
	p := pr(101)
	p.Head, p.ApprovedHead, p.Branch = head, head, "someone/ba"
	p.Guardrail = []string{"roles.toml"}
	q.Facts("dev", 0, p)
}

func (q *codeQueueWorld) board(t *testing.T) *Screen {
	t.Helper()
	s := q.Launch(160, 50)
	s.Until(12*time.Second, "PR 101's card", func() bool { return strings.Contains(s.Text(), "PR 101") })
	s.Settle(300*time.Millisecond, 5*time.Second)
	return s
}

// TestCc4TheQueuesHead: the page of a PR to merge is the head the yes is bound to,
// its guardrail files first (§7).
func TestCc4TheQueuesHead(t *testing.T) {
	q := newCodeQueueWorld(t)
	s := q.board(t)
	openCode(t, s, "PR 101")
	got := strings.Join(left(s), "\n")
	if !regexp.MustCompile(`(?s)Guardrail files 1\nroles\.toml \+1 −0\n\n?Code 1\nz\.go \+3 −0\n\n?Tests 1\nz_test\.go`).MatchString(got) {
		t.Errorf("the list is:\n%s", got)
	}
	if strings.Contains(s.Text(), "later.go") {
		t.Error("the branch's newer commit is shown, which the yes is not bound to")
	}
	if !strings.Contains(s.Text(), q.first[:8]) {
		t.Errorf("the page does not name the head %s:\n%s", q.first[:8], s.Text())
	}
}

// TestCc4MAsks: m opens the question for the head that was read, and sends
// nothing; with another head by then, or no row, none opens and it says why (§7).
func TestCc4MAsks(t *testing.T) {
	q := newCodeQueueWorld(t)
	s := q.board(t)
	openCode(t, s, "PR 101")
	s.Press("m")
	s.Until(5*time.Second, "m opens the question", func() bool { return boxed("101").MatchString(s.Text()) })
	noYes(t, q.approvedWorld, s, "m on the page")
	s.Press(KeyEsc)
	boxGone(t, s, "esc")
	for what, act := range map[string]func(){
		"another head": func() { q.row(q.later) },
		"no row":       func() { q.Facts("dev", 0) },
	} {
		q.row(q.first)
		s.Until(12*time.Second, "the row at its first head", func() bool { return strings.Contains(s.Text(), "PR 101") && signOn(s, "PR 101") == "3" })
		openCode(t, s, "PR 101")
		act()
		time.Sleep(3 * time.Second) // busmon has read it
		s.Press("m")
		s.Settle(500*time.Millisecond, 3*time.Second)
		if boxed("101").MatchString(s.Text()) {
			t.Errorf("%s: m opens the question", what)
			s.Press(KeyEsc)
		}
		want := map[string]string{"another head": "PR 101 has another head now", "no row": "PR 101 is not in the merge queue any more"}[what]
		if !strings.Contains(s.Text(), want) {
			t.Errorf("%s: it does not say %q:\n%s", what, want, s.Text())
		}
		noYes(t, q.approvedWorld, s, what)
		for range 2 {
			if columnsDrawn(s) == nil {
				s.Press(KeyEsc)
				s.Settle(300*time.Millisecond, 3*time.Second)
			}
		}
	}
}

// TestCc4ReadTheCode: the question's button opens this page, and Esc comes back to
// the question, opened anew (§7).
func TestCc4ReadTheCode(t *testing.T) {
	q := newCodeQueueWorld(t)
	s := q.board(t)
	s.Until(codeWait, "the sign", func() bool { return signOn(s, "PR 101") != "" })
	ClickCard(t, s, "PR 101")
	asks(t, s, "101")
	s.Press(KeyRight, "F") // out of the field of a guardrail change's word, where F is a letter
	s.Until(5*time.Second, "the page of the code", func() bool { return pageUp(s) && strings.Contains(right(s), "roles.toml") })
	s.Press(KeyEsc)
	s.Until(5*time.Second, "esc comes back to the question", func() bool { return boxed("101").MatchString(s.Text()) })
	noYes(t, q.approvedWorld, s, "read the code")
}

// editorWorld has a worktree whose agent works, and an editor that writes its
// argument.
func editorWorld(t *testing.T) (*codeWorld, gitRepo) {
	w := newCodeWorld(t, "cc4")
	w.write("bin/ed", "#!/bin/sh\nprintf '%s\\n' \"$#\" \"$@\" > "+w.path("edited")+"\n")
	if err := os.Chmod(w.path("bin/ed"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.Extra = append(w.Extra, "VISUAL=ed", "EDITOR=false")
	w.accept("the-edit", "coder", "coder/the-edit")
	w.Status("coder", "working", "")
	g := w.worktree("the-edit", "coder/the-edit")
	g.put("b.go", "package b\n\nvar B = 1\n")
	g.commit("one")
	return w, g
}

// TestCc4TheEditor: e asks once, says what it can break, and opens the file by its
// whole path; any other key than y is a no (§7).
func TestCc4TheEditor(t *testing.T) {
	w, g := editorWorld(t)
	s := w.Launch(160, 40)
	openCode(t, s, "the-edit")
	file := filepath.Join(g.dir, "b.go")
	ask := func() {
		t.Helper()
		s.Press("e")
		s.Until(5*time.Second, "e asks", func() bool {
			return strings.Contains(s.Text(), "coder is working in this worktree") && strings.Contains(s.Text(), "your editor may read its project settings")
		})
	}
	for _, k := range []string{"e", "n", KeyEsc, KeyEnter} {
		ask()
		s.Press(k)
		s.Settle(500*time.Millisecond, 3*time.Second)
		if b, err := os.ReadFile(w.path("edited")); err == nil {
			t.Fatalf("%q opened the editor: %q", k, b)
		}
		if !pageUp(s) {
			t.Fatalf("%q closed the page:\n%s", k, s.Text())
		}
		if strings.Contains(s.Text(), "is working in this worktree") { // e is not an answer: the question stands
			s.Press(KeyEsc)
			s.Settle(300*time.Millisecond, 3*time.Second)
		}
	}
	ask()
	s.Press("y")
	s.Until(8*time.Second, "the editor has run", func() bool { _, err := os.Stat(w.path("edited")); return err == nil })
	if b, _ := os.ReadFile(w.path("edited")); string(b) != "1\n"+file+"\n" {
		t.Errorf("the editor was given %q, want %s alone", b, file)
	}
	s.Until(8*time.Second, "the page is back", func() bool { return pageUp(s) })
}

// TestCc4NoEditor: a link, a file with no worktree here and an agent's busmon open
// nothing (§7).
func TestCc4NoEditor(t *testing.T) {
	no := func(t *testing.T, w *codeWorld, s *Screen, want string) {
		t.Helper()
		s.Press("e")
		s.Settle(500*time.Millisecond, 3*time.Second)
		if !strings.Contains(s.Text(), want) {
			t.Errorf("e does not say %q:\n%s", want, s.Text())
		}
		s.Press("y")
		time.Sleep(time.Second)
		if b, err := os.ReadFile(w.path("edited")); err == nil {
			t.Errorf("the editor was opened: %q", b)
		}
	}
	t.Run("a link", func(t *testing.T) {
		w, g := editorWorld(t)
		w.write("out/secret", "secret\n")
		_ = os.Remove(filepath.Join(g.dir, "b.go"))
		if err := os.Symlink(w.path("out/secret"), filepath.Join(g.dir, "b.go")); err != nil {
			t.Fatal(err)
		}
		g.commit("a link")
		s := w.Launch(160, 40)
		openCode(t, s, "the-edit")
		no(t, w, s, "is a link")
	})
	t.Run("a folder that is a link", func(t *testing.T) {
		w, g := editorWorld(t)
		g.put("sub/c.go", "package c\n\nvar C = 1\nvar D = 1\nvar E = 1\n") // the biggest: the first
		g.commit("sub")
		s := w.Launch(160, 40)
		openCode(t, s, "the-edit")
		if err := os.Rename(filepath.Join(g.dir, "sub"), w.path("moved")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(w.path("moved"), filepath.Join(g.dir, "sub")); err != nil {
			t.Fatal(err)
		}
		no(t, w, s, "is a link")
	})
	t.Run("no worktree", func(t *testing.T) {
		w, g := editorWorld(t)
		w.g.git("worktree", "remove", "--force", g.dir)
		s := w.Launch(160, 40)
		openCode(t, s, "the-edit")
		if strings.Contains(s.Line(s.rows-1), "e edit") {
			t.Error("the keys name e with no worktree here")
		}
		no(t, w, s, "no worktree")
	})
	t.Run("an agent's busmon", func(t *testing.T) {
		w, _ := editorWorld(t)
		w.Extra = append(w.Extra, "AGENT_BUS_AGENT=coder")
		s := w.Launch(160, 40)
		openCode(t, s, "the-edit")
		no(t, w, s, "is the person's act")
	})
}
