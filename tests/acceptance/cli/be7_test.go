package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// §9, be7: a challenge names its head, its base, its paths and what it needs in
// fields, not in its text.

// Typed is bob's challenge of foureyes on head, ref r1, saying text.
func (w *World) Typed(base, head, text string) {
	w.t.Helper()
	w.Must("bob", "challenge", "foureyes", "--subject", "parser", "--ref", "r1", "--head", head, "--base", base,
		"--paths", "docs/**", "--need", "1", text)
}

func TestBe7TheFieldsAreReadApart(t *testing.T) {
	w := NewWorld(t, be7)
	base, head := w.Checkout(doc)
	w.Typed(base, head, "why it matters")
	if got := w.last("cmd"); got != "why it matters" {
		t.Errorf("the challenge says %q", got)
	}
	// The same entry, read as JSON and as lines: a peek of each.
	all := []string{head, base, "docs/**", "need 1"}
	has := func(where, l string) {
		t.Helper()
		for _, s := range all {
			if !strings.Contains(l, s) {
				t.Errorf("%s does not say %q: %q", where, s, l)
			}
		}
	}
	got := lines(w.Must("zoe", "thread", "r1").Out)
	if len(got) < 3 || strings.Contains(got[1], head) {
		t.Fatalf("thread has no line for the fields:\n%s", strings.Join(got, "\n"))
	}
	has("thread", got[2])
	got = w.drained("foureyes")
	if len(got) < 2 || !strings.HasSuffix(got[0], "[challenge r1]: why it matters") {
		t.Fatalf("drain has no line for the fields:\n%s", strings.Join(got, "\n"))
	}
	has("drain", got[1])
	header, _ := w.shown(strings.Fields(got[0])[0])
	for _, l := range []string{"head: " + head, "base: " + base, "paths: docs/**", "need: 1"} {
		if len(starting(header, l)) != 1 {
			t.Errorf("show's header has no %q:\n%s", l, strings.Join(header, "\n"))
		}
	}
}

// shown is what show prints of an entry: its header, then the sender's text.
func (w *World) shown(id string) (header []string, text string) {
	w.t.Helper()
	h, text, ok := strings.Cut(w.Must("zoe", "show", id).Out, "\n\n")
	if !ok {
		w.t.Fatalf("show %s: no empty line ends its header:\n%s", id, h)
	}
	return lines(h), text
}

func TestBe7TheFieldsInJSON(t *testing.T) {
	w := NewWorld(t, be7)
	base, head := w.Checkout(doc)
	w.Typed(base, head, "why it matters")
	var ev map[string]any
	if err := json.Unmarshal([]byte(w.Must("foureyes", "subscribe", "--drain", "foureyes").Out), &ev); err != nil {
		t.Fatal(err)
	}
	if ev["v"] != 1.0 || ev["body"] != "why it matters" || ev["head"] != head || ev["base"] != base ||
		fmt.Sprint(ev["need"]) != "1" || !strings.Contains(fmt.Sprint(ev["paths"]), "docs/**") {
		t.Errorf("drain's JSON is %v", ev)
	}
}

// A bad value, or a flag given twice, opens nothing and sends nothing.
func TestBe7ABadValueWritesNothing(t *testing.T) {
	w := NewWorld(t, be7)
	base, head := w.Checkout(doc)
	for _, bad := range [][]string{
		{"--head", head[:12]},
		{"--head", "main"},
		{"--head", head + ";id"},
		{"--head", head, "--base", base[:12]},
		{"--head", head, "--need", "0"},
		{"--head", head, "--need", "3"},
		{"--head", head, "--need", "code"},
		{"--head", head, "--paths", "/etc/passwd"},
		{"--head", head, "--paths", "../a"},
		{"--head", head, "--head", base},
		{"--head", head, "--need", "1", "--need", "2"},
	} {
		r := w.As("bob", append(append([]string{"challenge", "foureyes", "--subject", "parser"}, bad...), "why")...)
		if r.Code == 0 || r.Err == "" || w.Written("cmd") != 0 || w.Gated("foureyes") {
			t.Fatalf("%s: exit %d, %d sent, gated: %v; want a refusal and nothing written\n%s", r.Line, r.Code, w.Written("cmd"), w.Gated("foureyes"), r.Err)
		}
	}
}

// In the text, --head and the others are words, as they were.
func TestBe7TheTextKeepsItsWords(t *testing.T) {
	w := NewWorld(t, be7)
	w.Must("bob", "challenge", "foureyes", "--subject", "parser", "is", "--base", "main", "right,", "--need", "you", "ask")
	if got := w.last("cmd"); got != "is --base main right, --need you ask" {
		t.Errorf("the challenge says %q", got)
	}
	if got := w.drained("foureyes"); len(got) != 1 {
		t.Errorf("drain prints a line for fields that were not given:\n%s", strings.Join(got, "\n"))
	}
}

// The gate keeps its head: task then knows whether it is still about this one,
// and a verdict still closes it.
func TestBe7TheGateKeepsItsHead(t *testing.T) {
	w := NewWorld(t, be7)
	base, head := w.Checkout(doc)
	w.InReview()
	w.Typed(base, head, "why it matters")
	if ls, got := w.task(); !names(got, "foureyes") || names(got, "bob") {
		t.Errorf("it waits on %q, want foureyes alone: the gate is on this head\n%s", got, strings.Join(ls, "\n"))
	}
	// The stream keeps an entry about a day, and the gate stays open longer.
	if err := w.R.Del(context.Background(), bus.StreamKey(w.Project, "cmd")).Err(); err != nil {
		t.Fatal(err)
	}
	if ls, got := w.task(); !names(got, "foureyes") || names(got, "bob") {
		t.Errorf("its entry gone, it waits on %q, want foureyes alone: the gate is still on this head\n%s", got, strings.Join(ls, "\n"))
	}
	w.Commit(doc)
	if ls, got := w.task(); !names(got, "bob") || names(got, "foureyes") {
		t.Errorf("it waits on %q, want bob: the gate is on an older head\n%s", got, strings.Join(ls, "\n"))
	}
	w.Verdict("foureyes", head, "approve")
	if w.Gated("foureyes") {
		t.Error("a verdict on the subject left the gate open")
	}
}

// Every build reads the gate's one text, so it stays as it was; and a head kept
// beside it is the head of that challenge only, not of one opened again under
// the same ref by a build that keeps none.
func TestBe7TheGatesTextIsUnchanged(t *testing.T) {
	w := NewWorld(t, be7)
	base, head := w.Checkout(doc)
	w.InReview()
	w.Typed(base, head, "why it matters")
	ctx := context.Background()
	gates, err := w.Bus().AllGates(ctx)
	if got, want := gates["foureyes"]["r1"], "bob|[subject parser] why it matters"; err != nil || got != want || len(gates) != 1 {
		t.Errorf("the gates are %v (%v), want foureyes's r1 alone, saying %q", gates, err, want)
	}
	if err := w.R.HSet(ctx, bus.GateKey(w.Project, "foureyes"), "r1", "bob|[subject parser] look again").Err(); err != nil {
		t.Fatal(err)
	}
	if ls, got := w.task(); !names(got, "foureyes") || !names(got, "bob") {
		t.Errorf("it waits on %q, want foureyes or bob: the gate opened again names no head\n%s", got, strings.Join(ls, "\n"))
	}
}

// Opened again under the same ref and with the same words, but naming no head,
// a challenge does not keep the head of the one before.
func TestBe7AChallengeOpenedAgainForgetsTheHead(t *testing.T) {
	w := NewWorld(t, be7)
	base, head := w.Checkout(doc)
	w.InReview()
	w.Typed(base, head, "please read again")
	w.Commit(doc)
	w.Must("bob", "challenge", "foureyes", "--subject", "parser", "--ref", "r1", "please read again")
	if ls, got := w.task(); !names(got, "foureyes") || !names(got, "bob") {
		t.Errorf("it waits on %q, want foureyes or bob: the challenge opened again names no head\n%s", got, strings.Join(ls, "\n"))
	}
	w.Typed(base, w.git("rev-parse", "HEAD"), "please read again")
	if ls, got := w.task(); !names(got, "foureyes") || names(got, "bob") {
		t.Errorf("it waits on %q, want foureyes alone: the challenge opened again is on this head\n%s", got, strings.Join(ls, "\n"))
	}
}
