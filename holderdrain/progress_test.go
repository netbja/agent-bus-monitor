package holderdrain

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func progressOf(t *testing.T, lines ...string) Progress {
	t.Helper()
	path := filepath.Join(t.TempDir(), RecordFile)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	return ReadProgress(path)
}

func TestReadProgress(t *testing.T) {
	r := progressOf(t,
		`{"role":"docs","state":"waiting","text":"waiting: a\u001b[31m"}`,
		`{"role":"coder","state":"moving","text":"moving"}`,
		`{"role":"coder","state":"closing"}`, // within its move: it still reads moving
		`{"state":"asking"}`,
		`{"role":"docs","state":"moved","text":"moved"}`,
	)
	if len(r.Agents) != 2 || r.Agents[0].Role != "docs" || r.Agents[0].Text != "moved" || r.Agents[1].Text != "moving" || !r.Asking || r.Ended {
		t.Errorf("%+v", r)
	}
	r = progressOf(t, `{"state":"asking"}`, `{"state":"answered"}`, `{"state":"ended","text":"done\nnow","at":7}`)
	if r.Asking || !r.Ended || strings.Contains(r.Summary, "\n") || r.At != 7 {
		t.Errorf("%+v", r)
	}
	if r = progressOf(t, `{"role":"docs","state":"closing"}`); len(r.Agents) != 1 || r.Agents[0].Text == "" {
		t.Errorf("an agent carried over from a cut run: %+v", r)
	}
}

// Every agent can write the record: what is not well formed is no line.
func TestReadProgressForged(t *testing.T) {
	left := func(role, term string) string {
		return `{"role":"` + role + `","state":"left","term":"` + term + `","unknown_background":true}`
	}
	for _, l := range []string{
		left("docs", "b1/t1,coder=b1/t2"), left("docs,x", "b1/t1"), left("a=b", "b1/t1"), left("docs", "b1/t1 --new-conversation"),
		left("docs", "--x/t1"), left("docs", ""), left("", "b1/t1"), left("docs", `b1/t1\n`), "not json",
		`{"role":"docs","state":"left","term":"b1/t1"}`,
		`{"role":"docs","state":"forged","term":"b1/t1","unknown_background":true}`,
	} {
		if got := progressOf(t, l).NeedYes(); len(got) != 0 {
			t.Errorf("%s: %+v", l, got)
		}
	}
	if r := progressOf(t, `{"role":"docs","state":"forged","text":"x"}`); len(r.Agents) != 0 {
		t.Errorf("an unknown state is drawn: %+v", r)
	}
	if got := progressOf(t, `{"role":"docs","state":"moved","term":"b1/t1","unknown_background":true}`).NeedYes(); len(got) != 0 {
		t.Errorf("an agent that moved needs a yes: %+v", got)
	}
	if got := progressOf(t, left("docs", "b1/t1")).NeedYes(); len(got) != 1 {
		t.Errorf("a good line: %+v", got)
	}
	if got := progressOf(t, left("docs", "b1/t1"), `{"role":"docs","state":"moved"}`).NeedYes(); len(got) != 0 {
		t.Errorf("moved since: %+v", got)
	}
}

func TestReadProgressIsNoFile(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, p := range []string{pipe, dir, filepath.Join(dir, "none")} {
			if r := ReadProgress(p); len(r.Agents) != 0 || r.Ended {
				t.Errorf("%s: %+v", p, r)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a pipe holds the reader")
	}
}

// What YesArgs writes, ParsePairs reads back whole.
func TestYesArgsRoundTrip(t *testing.T) {
	args := YesArgs([]Line{
		{Role: "docs", Term: "b1/t2", UnknownBackground: true},
		{Role: "coder", Term: "b1/t1", UnknownBackground: true, NewConversation: true},
	})
	if want := []string{"--unknown-background", "docs=b1/t2,coder=b1/t1", "--new-conversation", "coder=b1/t1"}; !slices.Equal(args, want) {
		t.Fatalf("%q, want %q", args, want)
	}
	if m, ok := ParsePairs(args[1]); !ok || len(m) != 2 || m["docs"] != "b1/t2" || m["coder"] != "b1/t1" {
		t.Errorf("%v %v", m, ok)
	}
	if got := YesArgs(nil); len(got) != 0 {
		t.Errorf("no agent: %q", got)
	}
}
