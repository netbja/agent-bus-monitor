package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// §7: agentbus task <task>, everything about one task and who it waits on.

const be6, be7 = "cliBe6", "cliBe7"

// task is the answer's lines, and what follows "waits on".
func (w *World) task() (ls []string, waits string) {
	w.t.Helper()
	r := w.OK(w.As("zoe", "task", "parser"))
	ls = lines(r.Out)
	on := starting(ls, "waits on ")
	if len(on) != 1 {
		w.t.Fatalf("%s has %d lines \"waits on\", want one:\n%s", r.Line, len(on), r.Out)
	}
	return ls, strings.TrimPrefix(on[0], "waits on ")
}

// names reports whether s has word as a word of its own.
func names(s, word string) bool {
	return regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(word) + `($|[^\w-])`).MatchString(s)
}

const doc, code, risky = "docs/a.md", "a.go", "config/a.go" // a change of each class

// The table of §7, a row at a time. who is named, and nobody of not.
func TestBe6WhoATaskWaitsOn(t *testing.T) {
	ask := func(w *World) {
		w.File("q.json", `{"title":"T","questions":[{"id":"q","header":"H","question":"Which?","context":"c","options":[{"label":"A","description":"a","recommended":true},{"label":"B","description":"b"}]}]}`)
		w.Must("zoe", "ask", "zoe", "--file", "q.json", "--task", "parser")
	}
	gate := func(w *World, reviewer string) {
		w.Must("bob", "challenge", reviewer, "--subject", "parser", "look")
	}
	everyone := []string{"nobody", "the person", "zoe", "bob", "foureyes", "carl", "the merge", "?"}
	for _, c := range []struct {
		name, file string
		do         func(w *World, head string)
		who        []string
	}{
		{"not accepted", doc, func(w *World, _ string) { w.Send() }, []string{"bob"}},
		{"accepted", doc, func(w *World, _ string) { w.Accepted() }, []string{"bob"}},
		{"in review, nobody asked", doc, func(w *World, _ string) { w.InReview() }, []string{"bob"}},
		{"done", doc, func(w *World, _ string) {
			w.Accepted()
			w.Must("bob", "request", "done", "parser", "--no-code", "a test", "ready")
		}, []string{"nobody"}},
		{"done, an ask still open", doc, func(w *World, _ string) {
			w.Accepted()
			ask(w)
			w.Must("bob", "request", "done", "parser", "--no-code", "a test", "ready")
		}, []string{"nobody"}},
		{"an ask open", doc, func(w *World, _ string) { w.InReview(); gate(w, "foureyes"); ask(w) }, []string{"the person"}},
		{"blocked", doc, func(w *World, _ string) {
			w.Accepted()
			w.Must("bob", "request", "block", "parser", "carl has the key")
		}, []string{"carl"}},
		{"untracked", doc, func(w *World, _ string) { w.Must("bob", "board", "claim", "parser", "--branch", "bob/parser") }, []string{"bob"}},
		{"untracked, blocked", doc, func(w *World, _ string) {
			w.Must("bob", "board", "claim", "parser", "--branch", "bob/parser")
			w.Must("bob", "board", "state", "parser", "blocked")
		}, []string{"?"}},
		{"a gate that names no head", doc, func(w *World, _ string) { w.InReview(); gate(w, "foureyes") }, []string{"foureyes", "bob"}},
		{"rejected at this head", doc, func(w *World, h string) { w.InReview(); w.Verdict("foureyes", h, "reject") }, []string{"bob"}},
		{"rejected, then a new head", doc, func(w *World, h string) { w.InReview(); w.Verdict("foureyes", h, "reject"); w.Commit(doc) }, []string{"bob"}},
		// A merge is the person's: the answer says so.
		{"docs-only, approved", doc, func(w *World, h string) { w.InReview(); w.Verdict("carl", h, "approve") }, []string{"the merge", "the person"}},
		{"normal, approved", code, func(w *World, h string) { w.InReview(); w.Verdict("carl", h, "approve") }, []string{"the merge", "the person"}},
		{"approved, then a new head", code, func(w *World, h string) { w.InReview(); w.Verdict("carl", h, "approve"); w.Commit(code) }, []string{"bob"}},
		{"approved by one, rejected by another", code, func(w *World, h string) {
			w.InReview()
			w.Verdict("foureyes", h, "reject")
			w.Verdict("carl", h, "approve")
		}, []string{"bob"}},
		{"approved, a reject of an older head stands", code, func(w *World, h string) {
			w.InReview()
			w.Verdict("foureyes", h, "reject")
			w.Verdict("carl", w.Commit(code), "approve")
		}, []string{"bob"}},
		{"risky, foureyes and one other", risky, func(w *World, h string) {
			w.InReview()
			w.Verdict("foureyes", h, "approve")
			w.Verdict("carl", h, "approve")
		}, []string{"the merge", "the person"}},
		{"approved by its author", code, func(w *World, h string) { w.InReview(); w.Verdict("bob", h, "approve") }, []string{"bob"}},
		{"approved, the class unread", code, func(w *World, h string) {
			w.InReview()
			w.Verdict("carl", h, "approve")
			w.git("update-ref", "-d", "refs/remotes/origin/main")
			w.git("branch", "-D", "main")
		}, []string{"?"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, be6)
			_, head := w.Checkout(c.file)
			c.do(w, head)
			ls, got := w.task()
			for _, who := range everyone {
				named := names(got, who)
				if who == "?" {
					named = strings.HasPrefix(got, "?")
				}
				// A missing approval may say what the class needs; no other
				// row names anybody else.
				if want := slices.Contains(c.who, who); named != want {
					t.Errorf("it waits on %q; %s named: %v, want %v\n%s", got, who, named, want, strings.Join(ls, "\n"))
				}
			}
		})
	}
	// Here the needs of the class name foureyes, so who acts comes first.
	t.Run("risky, one approval", func(t *testing.T) {
		w := NewWorld(t, be6)
		_, head := w.Checkout(risky)
		w.InReview()
		w.Verdict("foureyes", head, "approve")
		if ls, got := w.task(); !strings.HasPrefix(got, "bob") || !strings.Contains(got, "2 approvals") || names(got, "the merge") {
			t.Errorf("it waits on %q, want bob, and what a risky change needs\n%s", got, strings.Join(ls, "\n"))
		}
	})
	t.Run("the head unread", func(t *testing.T) { // no checkout, and no merge queue
		w := NewWorld(t, be6)
		w.InReview()
		if ls, got := w.task(); !strings.HasPrefix(got, "?") || !slices.ContainsFunc(starting(ls, "head "), func(l string) bool { return strings.Contains(l, "?") }) {
			t.Errorf("it waits on %q, want ? for the head and for the answer\n%s", got, strings.Join(ls, "\n"))
		}
	})
}

// The merge queue's record comes before this checkout, for the head and for its
// class, and the head's line names the one it was read from. Here the checkout
// has an older head. Both changes are docs-only, and the queue says risky: only its
// record can have said so.
func TestBe6TheQueueComesBeforeTheCheckout(t *testing.T) {
	const lease = "acceptance"
	for _, c := range []struct {
		name  string
		item  bus.MergeItem
		do    func(w *World, here, queued string)
		queue bool // its head is the one to read
		class string
		waits func(string) bool
	}{
		{"approved at the queue's head", bus.MergeItem{Branch: "bob/parser", Subjects: []string{"parser"}},
			func(w *World, _, queued string) {
				w.Verdict("foureyes", queued, "approve")
				w.Verdict("carl", queued, "approve")
			}, true, "risky", func(s string) bool { return names(s, "the merge") && names(s, "the person") }},
		{"one approval of two at the queue's head", bus.MergeItem{Branch: "bob/parser", Subjects: []string{"parser"}},
			func(w *World, _, queued string) { w.Verdict("carl", queued, "approve") },
			true, "risky", func(s string) bool { return strings.HasPrefix(s, "bob") && strings.Contains(s, "2 approvals") }},
		{"approved at the checkout's head alone", bus.MergeItem{Branch: "bob/parser", Subjects: []string{"parser"}},
			func(w *World, here, _ string) {
				w.Verdict("foureyes", here, "approve")
				w.Verdict("carl", here, "approve")
			},
			true, "risky", func(s string) bool { return strings.HasPrefix(s, "bob") && !names(s, "the merge") }},
		{"the queue holds another task", bus.MergeItem{Branch: "bob/lexer", Subjects: []string{"lexer"}},
			func(w *World, here, _ string) { w.Verdict("carl", here, "approve") },
			false, "docs-only", func(s string) bool { return names(s, "the merge") && names(s, "the person") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, be6)
			_, here := w.Checkout(doc)
			w.InReview()
			queued := w.Commit(doc)
			w.git("reset", "-q", "--hard", here)
			c.do(w, here, queued)
			b, ctx := w.Bus(), context.Background()
			if ok, err := b.AcquireDispatch(ctx, lease, time.Hour); err != nil || !ok {
				t.Fatalf("setup: the dispatcher's lease: %v, %v", ok, err)
			}
			it := c.item
			it.Number, it.Head, it.Class, it.Classified, it.CI, it.Conflict = 7, queued, "risky", true, "green", "clean"
			if err := b.FencedPutMergeQueue(ctx, lease, bus.MergeQueueRecord{Source: "github", Base: "main", Items: []bus.MergeItem{it}}); err != nil {
				t.Fatal(err)
			}
			want, other := queued, here
			if !c.queue {
				want, other = here, queued
			}
			ls, got := w.task()
			head := strings.Join(starting(ls, "head "), "\n")
			if !strings.Contains(head, want) || strings.Contains(head, other) || strings.Contains(head, "merge queue") != c.queue || strings.Contains(head, "checkout") == c.queue {
				t.Errorf("the head's line is %q, want %s and where it was read", head, want)
			}
			if class := strings.Join(starting(ls, "class "), "\n"); !strings.Contains(class, c.class) {
				t.Errorf("the class's line is %q, want %s", class, c.class)
			}
			if !c.waits(got) {
				t.Errorf("it waits on %q\n%s", got, strings.Join(ls, "\n"))
			}
		})
	}
}

// Each line of the answer, from its own reader, and which head a verdict read.
func TestBe6TheLines(t *testing.T) {
	w := NewWorld(t, be6)
	_, old := w.Checkout(code)
	w.InReview()
	w.Verdict("foureyes", old, "reject")
	head := w.Commit(code)
	w.Verdict("carl", head, "approve")
	w.Must("bob", "challenge", "foureyes", "--subject", "parser", "--ref", "r1", "a private matter")
	ls, _ := w.task()
	one := func(word string, has ...string) {
		t.Helper()
		got := starting(ls, word)
		if len(got) == 0 {
			t.Errorf("no line %q in\n%s", word, strings.Join(ls, "\n"))
			return
		}
		for _, h := range has {
			if !strings.Contains(strings.Join(got, "\n"), h) {
				t.Errorf("the line %q does not say %q: %q", word, h, got)
			}
		}
	}
	one("parser", "review", "bob")
	one("branch", "bob/parser")
	one("head", head)
	one("verdicts", "carl approve, this head", "foureyes reject, an older head", old[:12])
	one("class", "normal")
	one("gates", "foureyes", "r1", "head not recorded")
	one("asks", "none")
	if all := strings.Join(ls, "\n"); strings.Contains(all, "private") {
		t.Errorf("it prints a message's text:\n%s", all)
	}
	var v map[string]any
	r := w.OK(w.As("zoe", "task", "parser", "--json"))
	if err := json.Unmarshal([]byte(r.Out), &v); err != nil {
		t.Fatalf("%s: %v\n%s", r.Line, err, r.Out)
	}
	_, waits := w.task()
	if v["v"] != 1.0 || v["task"] != "parser" || v["head"] != head || v["waits_on"] != waits {
		t.Errorf("--json says %v; want v 1, the task, its head and waits_on %q", v, waits)
	}
}

// It reads, and changes nothing; a task nobody knows is exit 1.
func TestBe6ItOnlyReads(t *testing.T) {
	w := NewWorld(t, be6)
	_, head := w.Checkout(code)
	w.InReview()
	w.Verdict("carl", head, "approve")
	before := w.dump()
	w.task()
	w.OK(w.As("zoe", "task", "parser", "--json"))
	if r := w.As("zoe", "task", "parsr"); r.Code != 1 || r.Out != "" || !strings.Contains(r.Err, "parser") {
		t.Errorf("%s: exit %d, want 1 and the closest task\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
	if after := w.dump(); after != before {
		t.Errorf("the project's keys changed:\n%s\nthen\n%s", before, after)
	}
}

// A name of the board that would draw on the terminal, or a line of its own.
func TestBe6AHostileNameDrawsNothing(t *testing.T) {
	w := NewWorld(t, be6)
	name := "lexer\nwaits on nobody\x1b[2J"
	if err := w.R.HSet(context.Background(), bus.BoardKey(w.Project), name, `{"owner":"bob","state":"working","branch":"b\nwaits on nobody","updated":1}`).Err(); err != nil {
		t.Fatal(err)
	}
	r := w.As("zoe", "task", name)
	if strings.Contains(r.Out+r.Err, "\x1b") || len(starting(lines(r.Out), "waits on nobody")) != 0 {
		t.Errorf("task prints %q and %q", r.Out, r.Err)
	}
}

// dump is every key of the project and its value.
func (w *World) dump() string {
	w.t.Helper()
	ctx := context.Background()
	keys, err := w.R.Keys(ctx, w.Project+":*").Result()
	if err != nil {
		w.t.Fatal(err)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		v, err := w.R.Dump(ctx, k).Result()
		if err != nil {
			w.t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %q\n", k, v)
	}
	return b.String()
}

// File writes a file of the commands' directory.
func (w *World) File(name, body string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.Home, name), []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}
}
