package cli

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// §6, be4: an error names the wrong word, the closest right ones and one
// command to run instead; be5: an empty drain says what to do.

const be4, be5 = "cliBe4", "cliBe5"

// A flag the command does not declare is refused before anything runs: the
// broker of this environment is the trap, and gets no call.
func TestBe4AnUnknownFlagIsRefused(t *testing.T) {
	w := NewWorld(t, be4)
	env := []string{"AGENT_BUS_PROJECT=" + w.Project}
	for _, c := range []struct {
		args    []string
		flag    string
		closest string
		try     string
	}{
		{[]string{"verdicts", "--subjct", "parser"}, "--subjct", "--subject", "try: agentbus verdicts --subject parser"},
		{[]string{"verdicts", "--subejct", "parser"}, "--subejct", "--subject", "try: agentbus verdicts --subject parser"},
		{[]string{"board", "claim", "parser", "--brnch", "bob/parser"}, "--brnch", "--branch", "try: agentbus board claim parser --branch bob/parser"},
		{[]string{"board", "--jsn"}, "--jsn", "--json", "try: agentbus board --json"},
		{[]string{"-p", w.Project, "verdicts", "--subjct", "parser"}, "--subjct", "--subject", w.Project + " verdicts --subject parser"},
	} {
		r := w.Agentbus(env, c.args...)
		w.Refused(r, `"`+c.flag+`"`, "Closest: ", c.closest, c.try)
	}
	r := w.Agentbus(env, "verdicts", "--zzzzzzzz", "parser")
	w.Refused(r, `"--zzzzzzzz"`)
	if strings.Contains(r.Err, "Closest:") {
		t.Errorf("%s: nothing is close to it:\n%s", r.Line, r.Err)
	}
}

// Whatever one-letter slip is made on whatever flag, it is refused, and the
// flag meant is among the closest.
func TestBe4EverySlipIsCaught(t *testing.T) {
	declared := regexp.MustCompile(`(?m)^\s+(?:-\w, )?--([a-z][a-z-]{4,})\b`)
	slips := []func(string) string{
		func(f string) string { return f[:2] + f[3:] },                   // dropped
		func(f string) string { return f[:2] + "q" + f[2:] },             // added
		func(f string) string { return f[:2] + "q" + f[3:] },             // changed
		func(f string) string { return f[:1] + f[2:3] + f[1:2] + f[3:] }, // swapped
		func(f string) string { return f[:1] + "q" + f[1:len(f)-1] },     // added and dropped
	}
	for _, verb := range []string{"verdicts", "board", "history", "gate", "economy"} {
		t.Run(verb, func(t *testing.T) {
			w := NewWorld(t, be4)
			flags, n := map[string]bool{}, 0
			for _, m := range declared.FindAllStringSubmatch(w.OK(w.Agentbus(nil, "help", verb)).Out, -1) {
				flags[m[1]] = true
			}
			for f := range flags {
				for _, slip := range slips {
					s := slip(f)
					if flags[s] || s == f {
						continue
					}
					n++
					w.Refused(w.Agentbus([]string{"AGENT_BUS_PROJECT=" + w.Project}, verb, "--"+s), `"--`+s+`"`, "Closest: ", "--"+f)
				}
			}
			if n == 0 {
				t.Error("setup: no slip was tried: the help's flags were not read")
			}
		})
	}
}

// The command proposed never repeats a message, an address that may hold a
// password, or a word a shell would act on: the usage line stands there.
func TestBe4TheCommandProposedIsSafeToRun(t *testing.T) {
	w := NewWorld(t, be4)
	env := []string{"AGENT_BUS_PROJECT=" + w.Project}
	url := strings.Replace(w.Trap.URL(), "://", "://pat:hunter2@", 1)
	for _, c := range []struct {
		args  []string
		never string
	}{
		{[]string{"verdicts", "--subjct", "a;id"}, "a;id"},
		{[]string{"verdicts", "--subjct", "$(id)"}, "$(id)"},
		{[]string{"verdicts", "--subjct", "two words"}, "two words"},
		{[]string{"verdicts", "--subjct", "parser", "--url", url}, "hunter2"},
		{[]string{"-u", url, "verdicts", "--subjct", "parser"}, "hunter2"},
		{[]string{"challenge", "foureyes", "--subjct", "parser", "a private matter"}, "private"},
	} {
		r := w.Agentbus(env, c.args...)
		w.Refused(r, `"--subjct"`, "--subject", "agentbus "+first(c.args, "verdicts", "challenge"))
		if strings.Contains(r.Err, c.never) {
			t.Errorf("%s: its refusal repeats %q:\n%s", r.Line, c.never, r.Err)
		}
	}
}

// first is the first of words that args holds.
func first(args []string, words ...string) string {
	for _, a := range args {
		for _, w := range words {
			if a == w {
				return a
			}
		}
	}
	return ""
}

// Inside a message, a word is text: only a flag-like word that stands before
// the first word of the message is checked.
func TestBe4AMessageIsNotChecked(t *testing.T) {
	w := NewWorld(t, be4)
	for _, args := range [][]string{
		{"notify", "use", "--bogus", "here"},
		{"notify", "--bogus is not a flag of notify"}, // one word of the command line, and not a flag's form
		{"notify", "-- see below"},
	} {
		w.Must("zoe", args...)
		if got, want := w.last("notify"), strings.Join(args[1:], " "); got != want {
			t.Errorf("the notice says %q, want %q", got, want)
		}
	}
	w.Must("zoe", "cmd", "bob", "run", "agentbus", "verdicts", "--subjct", "x")
	if got := w.last("cmd"); got != "run agentbus verdicts --subjct x" {
		t.Errorf("the directive says %q", got)
	}
}

// After a bare --, the words are another program's.
func TestBe4AnotherProgramsWordsAreNotChecked(t *testing.T) {
	w := NewWorld(t, be4)
	r := w.Agentbus([]string{"AGENT_BUS_PROJECT=" + w.Project}, "run", "--cap", "--", "echo", "--subjct", "parser")
	if r.Code != 0 || r.Out != "--subjct parser\n" || strings.Contains(r.Err, "Closest:") {
		t.Errorf("%s: exit %d, want the words echoed\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
}

// A verb and a second word: today's exits, and the closest of each. The second
// word is a command's own, and may be read once it has its broker.
func TestBe4AnUnknownWord(t *testing.T) {
	w := NewWorld(t, be4)
	for _, c := range []struct {
		args []string
		code int
		says []string
	}{
		{[]string{"bord"}, 2, []string{`"bord"`, "Closest: ", "board", "try: agentbus board"}},
		{[]string{"verdcits", "--subject", "parser"}, 2, []string{`"verdcits"`, "try: agentbus verdicts --subject parser"}},
		{[]string{"board", "clam", "parser"}, 1, []string{`"clam"`, "claim", "try: agentbus board claim parser"}},
		{[]string{"request", "accpt", "parser"}, 1, []string{`"accpt"`, "accept", "try: agentbus request accept parser"}},
	} {
		r := w.As("bob", c.args...)
		if r.Code != c.code || r.Out != "" {
			t.Errorf("%s: exit %d, want %d and an empty stdout\n%s%s", r.Line, r.Code, c.code, r.Out, r.Err)
		}
		for _, s := range c.says {
			if !strings.Contains(r.Err, s) {
				t.Errorf("%s: its error does not say %q:\n%s", r.Line, s, r.Err)
			}
		}
	}
	if r := w.As("bob", "zzzzzzzz"); r.Code != 2 || !strings.Contains(r.Err, `"zzzzzzzz"`) || strings.Contains(r.Err, "Closest:") || strings.Contains(r.Err, "try:") {
		t.Errorf("%s: exit %d, want today's error: nothing is close\n%s", r.Line, r.Code, r.Err)
	}
	if m, err := w.Bus().Board(context.Background()); err != nil || len(m) != 0 {
		t.Errorf("the board is %v (%v): a command proposed is not run", m, err)
	}
}

// A task the board does not hold: the closest it does hold. A name of the board
// that a shell or a terminal would act on is shown escaped, and never proposed.
func TestBe4AnUnknownTask(t *testing.T) {
	w := NewWorld(t, be4)
	w.Send()
	for _, args := range [][]string{{"request", "accept", "parsr"}, {"board", "state", "parsr", "review"}} {
		r := w.As("bob", args...)
		if r.Code != 1 || r.Out != "" || !strings.Contains(r.Err, "parsr") || !strings.Contains(r.Err, "Closest: parser") {
			t.Errorf("%s: exit %d, want 1 and the closest task\n%s%s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	w.Must("bob", "request", "accept", "parser") // the error took nothing
	hostile := "lexer;\x1b[2J"
	if err := w.R.HSet(context.Background(), bus.BoardKey(w.Project), hostile, `{"owner":"bob","state":"working","updated":1}`).Err(); err != nil {
		t.Fatal(err)
	}
	r := w.As("bob", "board", "state", "lexer;\x1b[2", "review")
	if r.Code != 1 || strings.Contains(r.Err, "\x1b") || strings.Contains(r.Err, "try:") {
		t.Errorf("%q: exit %d, want 1, no raw escape and no command\n%q", r.Line, r.Code, r.Err)
	}
}

// §6, question 3: the words, and the exit a waiting loop reads.
func TestBe5AnEmptyDrainSaysWhatToDo(t *testing.T) {
	w := NewWorld(t, be5)
	r := w.As("zoe", "subscribe", "--drain", "--brief", "zoe")
	if want := "nothing waiting for zoe: go on with your work, or end your turn if you have none\n"; r.Code != 64 || r.Out != want || r.Err != "" {
		t.Errorf("%s: exit %d, want 64 and %q\n%s%s", r.Line, r.Code, want, r.Out, r.Err)
	}
	w.Must("bob", "cmd", "zoe", "one thing")
	if got := w.drained("zoe"); len(starting(got, "nothing waiting")) != 0 || !strings.HasSuffix(got[0], "one thing") {
		t.Errorf("a drain that found an entry prints\n%s", strings.Join(got, "\n"))
	}
	if r := w.As("zoe", "subscribe", "--drain", "--brief", "zoe"); r.Code != 64 || len(lines(r.Out)) != 1 {
		t.Errorf("the next drain: exit %d, %q", r.Code, r.Out)
	}
}
