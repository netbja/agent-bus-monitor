package busmon

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFalseWaitingIsOnlyItsWords: an agent that declares waiting with no
// question open is no decision of the person's, whether it holds a task or not:
// no entry on the For you line, nothing in the counts, no mark on its card; its
// words are in the agents' list. The same declaration with its terminal seen
// stopped at a prompt is one, and so it is once the agent asks a question; what
// was no decision becomes one while busmon runs.
func TestFalseWaitingIsOnlyItsWords(t *testing.T) {
	w := NewWorld(t, forPR(t, "falseWaiting"))
	w.Set("waiting.popup_after", `"0"`)
	agents := []string{"coder", "coder2", "docs", "architect"}
	w.Accepted("fw-says", "coder")
	w.Accepted("fw-stopped", "coder2")
	w.Status("coder", "waiting", "for-pr-twelve")
	w.PromptSeen("coder2", "waiting", "asks for a permission")
	w.Status("docs", "waiting", "for-the-release") // these two hold no task
	w.PromptSeen("architect", "waiting", "asks for a permission")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "fw-says")

	// waits holds when the line and the header count want, and want alone.
	waits := func(what string, want ...string) {
		t.Helper()
		var l youLine
		if !s.WaitFor(10*time.Second, func(string) bool {
			l, _ = readYou(s)
			return l.N == len(want) && len(l.Entries) == len(want) && forYouN(s) == len(want)
		}) {
			t.Fatalf("%s: the header counts %d, the line %d with the entries %+v, want %v\n%s", what, forYouN(s), l.N, l.Entries, want, s.Text())
		}
		for _, n := range want {
			if !slices.ContainsFunc(l.Entries, func(e youEntry) bool { return e.is(n) }) {
				t.Errorf("%s: %s has no entry: %+v", what, n, l.Entries)
			}
		}
	}
	// marked is whether the card of task says that it waits for the person.
	marked := func(task string) bool {
		t.Helper()
		cols := Columns(t, s)
		_, y, col, ok := CardPos(s, cols, task)
		if !ok || col != "In progress" {
			t.Fatalf("%s is in %q, want In progress\n%s", task, col, s.Text())
		}
		return strings.Contains(colText(s, cols[col], y)+colText(s, cols[col], y+1), "◆")
	}
	waits("at the start", "fw-stopped", "architect")
	time.Sleep(2500 * time.Millisecond) // two more polls: an entry that must not come would be here
	waits("two polls later", "fw-stopped", "architect")
	if marked("fw-says") {
		t.Errorf("a declared wait puts ◆ on its card:\n%s", s.Text())
	}
	if !marked("fw-stopped") {
		t.Errorf("a prompt in the terminal puts no ◆ on its card:\n%s", s.Text())
	}

	s.Press("E", "E")
	all := untilView(t, s, "E twice", viewAll, agents...)
	for n, words := range map[string]string{"coder": "for-pr-twelve", "docs": "for-the-release"} {
		if r, ok := all.row(n); !ok || !strings.Contains(r.Text, words) || strings.Contains(r.Text, "for you") {
			t.Errorf("%s's row is %q, want its words %q and not that it waits for the person\n%s", n, r.Text, words, s.Text())
		}
	}
	s.Press("E")
	untilView(t, s, "E again", viewLine, agents...)

	d := askDef("coder", "fw-says", "Which way now?")
	d.Task = "fw-says"
	w.Ask(d)
	waits("coder asks", "fw-stopped", "architect", "fw-says")
	if !marked("fw-says") {
		t.Errorf("a question puts no ◆ on its task's card:\n%s", s.Text())
	}
	w.PromptSeen("docs", "waiting", "for-the-release")
	waits("docs is stopped at a prompt", "fw-stopped", "architect", "fw-says", "docs")
}
