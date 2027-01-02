package mergequeue

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Spec 2027-01-01-merge-box-design §3, what tests/acceptance cannot reach: a
// read that fails leaves its field out and changes no verdict, and the two
// facts are read once every candidate is judged, in a share of the time left.

// fakeGit is w's environment with a git that runs body first (a shell case on
// "$*"), then the real one.
func fakeGit(t *testing.T, w guardWorld, body string) []string {
	t.Helper()
	real, err := lookIn(w.env, "git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+body+"\nexec "+real+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(slices.Clone(w.env), func(kv string) bool { return strings.HasPrefix(kv, "PATH=") })
	return append(env, "PATH="+dir+":"+os.Getenv("PATH"))
}

func judge(t *testing.T, ctx context.Context, w guardWorld, env []string, names ...string) map[string]Judged {
	t.Helper()
	got, why := CheckConflicts(ctx, ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: env, Fetch: true, Call: 20 * time.Second}, w.mainTip, w.cands(names...))
	if why != "" || len(got) != len(names) {
		t.Fatalf("judged %d of %d: %q", len(got), len(names), why)
	}
	for k, j := range got {
		if j.Why != "" || j.Conflict || !j.Classified {
			t.Fatalf("%s: its verdict changed: %+v", k, j)
		}
	}
	return got
}

// sized are the keys of got that have a size.
func sized(got map[string]Judged) []string {
	var out []string
	for k, j := range got {
		if j.Size != nil {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func TestAFailedSizeIsLeftOut(t *testing.T) {
	w := newGuardWorld(t, true)
	for name, body := range map[string]string{
		"git fails":             `case "$*" in *--numstat*` + w.heads["docs"] + `*) exit 128;; esac`,
		"git fails after a row": `case "$*" in *--numstat*` + w.heads["docs"] + `*) printf '1\t0\ta\0'; exit 128;; esac`,
		"no record":             `case "$*" in *--numstat*` + w.heads["docs"] + `*) printf 'boom\0'; exit 0;; esac`,
		"a record cut":          `case "$*" in *--numstat*` + w.heads["docs"] + `*) printf '1\t0\ta\0001\t0\tb'; exit 0;; esac`,
	} {
		t.Run(name, func(t *testing.T) {
			got := judge(t, context.Background(), w, fakeGit(t, w, body), "docs", "code")
			if s := sized(got); !slices.Equal(s, []string{"code"}) {
				t.Errorf("sizes of %v, want of code alone", s)
			}
			raw, err := json.Marshal(got["docs"].Apply(bus.MergeItem{}))
			if err != nil || strings.Contains(string(raw), `"size"`) {
				t.Errorf("the row says a size: %s %v", raw, err)
			}
		})
	}
}

func TestAnUnreadBaseTreeAddsNothingToNoRow(t *testing.T) {
	w := newGuardWorld(t, true)
	w.heads["same"] = w.mainTip // the base's own tip: it adds nothing
	if got := judge(t, context.Background(), w, w.env, "same", "code"); !got["same"].AddsNothing || got["code"].AddsNothing {
		t.Fatalf("setup: %+v", got)
	}
	for name, body := range map[string]string{
		"git fails": `case "$*" in *'^{tree}'*) exit 128;; esac`,
		"no tree":   `case "$*" in *'^{tree}'*) exit 0;; esac`,
	} {
		t.Run(name, func(t *testing.T) {
			got := judge(t, context.Background(), w, fakeGit(t, w, body), "same", "code")
			if got["same"].AddsNothing || got["code"].AddsNothing {
				t.Errorf("said with the base's tree unread: %+v", got)
			}
			if s := sized(got); !slices.Equal(s, []string{"code", "same"}) {
				t.Errorf("sizes of %v, want of both", s)
			}
		})
	}
}

// A conflict has no merged tree and an unread base none either: two unknowns
// are not one tree.
func TestAConflictWithTheBaseTreeUnreadIsNotNothing(t *testing.T) {
	w := newGuardWorld(t, true)
	env := fakeGit(t, w, `case "$*" in *'^{tree}'*) exit 128;; *--write-tree*) printf '4b825dc642cb6eb9a060e54bf8d69288fbee4904\nf\n'; exit 1;; esac`)
	got, why := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: env, Fetch: true}, w.mainTip, w.cands("code"))
	if j := got["code"]; why != "" || !j.Conflict || j.AddsNothing || j.Size == nil {
		t.Errorf("%+v %q, want a conflict with its size, that adds something", j, why)
	}
}

// The facts come after the last merge-tree, and a git that hangs on them
// leaves most of the pass's time to what comes next (reviewer-codex: the
// undelivered heads share the deadline, and fail the whole pass without it).
func TestTheFactsAreReadLastInAShareOfTheTime(t *testing.T) {
	w := newGuardWorld(t, true)
	log := filepath.Join(t.TempDir(), "calls")
	got := judge(t, context.Background(), w, fakeGit(t, w, `echo "$*" >> `+log), "docs", "code", "hooks")
	if s := sized(got); len(s) != 3 {
		t.Fatalf("sizes of %v, want of all three", s)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	merges, facts := 0, 0
	for _, l := range strings.Split(string(raw), "\n") {
		switch {
		case strings.Contains(l, "--write-tree"):
			if merges++; facts > 0 {
				t.Errorf("a candidate is judged after a fact was read: %s", l)
			}
		case strings.Contains(l, "--numstat"), strings.Contains(l, "^{tree}"):
			facts++
		}
	}
	if merges != 3 || facts != 4 {
		t.Errorf("%d merges and %d facts read, want 3 and 4 (the base's tree, three sizes)", merges, facts)
	}

	for name, body := range map[string]string{
		"a size hangs":          `case "$*" in *--numstat*) exec sleep 60;; esac`,
		"the base's tree hangs": `case "$*" in *'^{tree}'*) exec sleep 60;; esac`,
	} {
		t.Run(name, func(t *testing.T) {
			const all = 20 * time.Second
			ctx, cancel := context.WithTimeout(context.Background(), all)
			defer cancel()
			got := judge(t, ctx, w, fakeGit(t, w, body), "docs", "code", "hooks")
			if s := sized(got); len(s) != 0 {
				t.Errorf("sizes of %v, want none", s)
			}
			end, _ := ctx.Deadline()
			if left := time.Until(end); left < all/2 {
				t.Errorf("%s left of %s for the rest of the pass", left, all)
			}
		})
	}
}

func TestNumstatSize(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bus.MergeSize
		ok   bool
	}{
		{"", bus.MergeSize{}, true},
		{"1\t2\ta\x00-\t-\tpic\x00", bus.MergeSize{Files: 2, Added: 1, Deleted: 2}, true},
		{"1\t2\ttestdata\x003\t4\ttestdata/x\x00", bus.MergeSize{Files: 1, Added: 1, Deleted: 2, TestData: 1}, true},
		{"1\t2\ta\tb\nc\x00", bus.MergeSize{Files: 1, Added: 1, Deleted: 2}, true},
		{"-\t2\ta\x00", bus.MergeSize{}, false},
		{"1\t-\ta\x00", bus.MergeSize{}, false},
		{"-1\t2\ta\x00", bus.MergeSize{}, false},
		{"+1\t2\ta\x00", bus.MergeSize{}, false},
		{"1\t2\t\x00", bus.MergeSize{}, false}, // -z's rename form: the names come apart
		{"1\t2\x00", bus.MergeSize{}, false},
		{"x\t2\ttestdata/x\x00", bus.MergeSize{}, false},
		{"1\t2\ta\x00\x00", bus.MergeSize{}, false},
		{"1\t2\ta", bus.MergeSize{}, false},
	} {
		got, ok := numstatSize(c.in)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%q: %+v %v, want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
