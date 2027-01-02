package main

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/cli"
)

func TestExpandArgs(t *testing.T) {
	cases := []struct{ in, want []string }{
		{[]string{"-p", "demo", "agents", "-j"}, []string{"--project", "demo", "agents", "--json"}},
		{[]string{"-H", "h1", "-p", "demo", "verdicts", "-P", "12"}, []string{"--host", "h1", "--project", "demo", "verdicts", "--pr", "12"}},
		{[]string{"--project=demo", "cmd", "-r", "T", "-n", "coder", "go"}, []string{"--project", "demo", "cmd", "--ref", "T", "--no-wake", "coder", "go"}},
		{[]string{"subscribe", "-d", "coder"}, []string{"subscribe", "--drain", "coder"}},
		{[]string{"watch", "-s", "0", "coder"}, []string{"watch", "--since", "0", "coder"}},
		// A short another command defines is left alone.
		{[]string{"notify", "-j", "hi"}, []string{"notify", "-j", "hi"}},
		// service logs keeps its -n count.
		{[]string{"-p", "demo", "service", "logs", "-n", "50"}, []string{"--project", "demo", "service", "logs", "-n", "50"}},
		// up passes bootstrap's -y through.
		{[]string{"up", "demo", "-n", "-y"}, []string{"up", "demo", "--dry-run", "-y"}},
		// Internal commands and the scripts' roles verbs: globals only.
		{[]string{"-p", "demo", "service", "run", "dispatch"}, []string{"--project", "demo", "service", "run", "dispatch"}},
		{[]string{"statusline", "-j"}, []string{"statusline", "-j"}},
		{[]string{"roles", "launch", "coder", "demo", "-j"}, []string{"roles", "launch", "coder", "demo", "-j"}},
		{[]string{"-p", "demo", "roles", "doctor", "-j", "-u"}, []string{"--project", "demo", "roles", "doctor", "--json", "--publish"}},
		// An unknown command: only the leading globals.
		{[]string{"-p", "demo", "nope", "-j"}, []string{"--project", "demo", "nope", "-j"}},
		// Global shorts only before the command: in a message, -p is a word.
		{[]string{"notify", "fixed", "with", "mkdir", "-p", "fe-build"}, []string{"notify", "fixed", "with", "mkdir", "-p", "fe-build"}},
		{[]string{"-p", "demo", "notify", "mkdir", "-p", "x", "-H"}, []string{"--project", "demo", "notify", "mkdir", "-p", "x", "-H"}},
		{[]string{"report", "coder", "-t", "master", "git", "log", "-p"}, []string{"report", "coder", "--to", "master", "git", "log", "-p"}},
		{[]string{"notify", "see", "--project=x"}, []string{"notify", "see", "--project=x"}},
		{[]string{"-u", "redis://h", "-V", "history", "-u", "2d"}, []string{"--url", "redis://h", "--version", "history", "--until", "2d"}},
		{nil, []string{}},
	}
	for _, c := range cases {
		if got := expandArgs(c.in); !slices.Equal(got, c.want) {
			t.Errorf("expandArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHelpRequest(t *testing.T) {
	cases := []struct {
		in   []string
		name string
		ok   bool
	}{
		{[]string{"help"}, "", true},
		{[]string{"--help"}, "", true},
		{[]string{"-h"}, "", true},
		{[]string{"help", "verdict"}, "verdict", true},
		{[]string{"verdict", "--help"}, "verdict", true},
		{[]string{"board", "-h"}, "board", true},
		{[]string{"watch", "--help"}, "watch", true},
		// A word of its own anywhere before "--": typed to ask, it was sent or stored as text.
		{[]string{"idea", "add", "--help"}, "idea", true},
		{[]string{"idea", "add", "a", "title", "--help"}, "idea", true},
		{[]string{"idea", "add", "-h"}, "idea", true},
		{[]string{"report", "coder", "the text", "--help"}, "report", true},
		{[]string{"request", "send", "coder", "t", "--help"}, "request", true},
		{[]string{"merge-queue", "drop", "h", "why", "--help"}, "merge-queue", true},
		// In a message's quotes, or after "--", it is text; -h is a word past the verb.
		{[]string{"report", "coder", "see idea --help"}, "", false},
		{[]string{"run", "--", "go", "--help"}, "", false},
		{[]string{"notify", "use", "-h"}, "", false},
		{[]string{"cmd", "coder", "-h"}, "", false},
		// An internal command's words are another program's.
		{[]string{"agent-enter", "claude", "--help"}, "", false},
		{[]string{"agents"}, "", false},
		{nil, "", false},
	}
	for _, c := range cases {
		name, ok := helpRequest(c.in)
		if name != c.name || ok != c.ok {
			t.Errorf("helpRequest(%q) = %q, %v, want %q, %v", c.in, name, ok, c.name, c.ok)
		}
	}
}

// No command that takes a message takes --help as its text.
func TestHelpInEveryTextCommand(t *testing.T) {
	n := 0
	for _, c := range commands {
		if !c.Text || c.Internal {
			continue
		}
		n++
		if name, ok := helpRequest([]string{c.Name, "a", "b", "--help"}); !ok || name != c.Name {
			t.Errorf("%s a b --help: %q, %v", c.Name, name, ok)
		}
	}
	if n < 10 {
		t.Fatalf("%d commands with a text, want them all", n)
	}
}

// Help runs with no project and no broker: an empty environment and a Redis
// port nothing listens on.
func TestHelpNeedsNoProjectOrBroker(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	run := func(args ...string) (string, string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "REDIS_HOST=127.0.0.1", "REDIS_PORT=1"}
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return stdout.String(), stderr.String(), code
	}
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}, {"-p", "demo", "-h"}} {
		out, errOut, code := run(args...)
		if code != 0 || !strings.HasPrefix(out, "USAGE\n  agentbus [flags] <command>") || !strings.Contains(out, "\n  subscribe: ") {
			t.Errorf("%q: code %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"help", "verdict"}, {"verdict", "--help"}, {"verdict", "-h"}, {"-p", "demo", "verdict", "-h"}} {
		out, errOut, code := run(args...)
		if code != 0 || !strings.HasPrefix(out, "usage: agentbus verdict [--as <you>] (--pr <n>") || !strings.Contains(out, "-P, --pr <n>") {
			t.Errorf("%q: code %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
	// No broker answers here: what printed help wrote nothing. Words typed with it are said unsent.
	for _, c := range []struct {
		args []string
		said bool
	}{{[]string{"-p", "demo", "idea", "add", "--help"}, false}, {[]string{"-p", "demo", "report", "coder", "the text", "--help"}, true}} {
		out, errOut, code := run(c.args...)
		if code != 0 || !strings.HasPrefix(out, "usage: agentbus "+c.args[2]) || strings.Contains(errOut, "nothing was done") != c.said {
			t.Errorf("%q: code %d stdout %q stderr %q", c.args, code, out, errOut)
		}
	}
	if out, errOut, code := run("help", "nope"); code != 2 || out != "" || !strings.Contains(errOut, `unknown command "nope"`) {
		t.Errorf("help nope: code %d stdout %q stderr %q", code, out, errOut)
	}
	// No command: the index on stderr, exit 1, and -p was read as the project.
	for _, args := range [][]string{{}, {"-p", "demo"}} {
		out, errOut, code := run(args...)
		if code != 1 || out != "" || !strings.HasPrefix(errOut, "USAGE\n  agentbus [flags] <command>") {
			t.Errorf("%q: code %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
}

// The long globals are read before the command, and after it too unless its
// trailing words are a message, in both spellings; a short one only before it.
func TestGlobalArgs(t *testing.T) {
	const url = "redis://h:1/2?a=b"
	cases := []struct {
		in                 []string
		host, url, project string
		rest               []string
	}{
		{[]string{"--project", "demo", "agents"}, "", "", "demo", []string{"agents"}},
		{[]string{"--host", "h1", "--project", "demo", "notify", "hi"}, "h1", "", "demo", []string{"notify", "hi"}},
		{[]string{"-u", url, "-p", "demo", "agents"}, "", url, "demo", []string{"agents"}},
		{[]string{"--url=" + url, "agents"}, "", url, "", []string{"agents"}},
		// Back-compat: a command without free text still reads them anywhere.
		{[]string{"agents", "--project", "demo"}, "", "", "demo", []string{"agents"}},
		{[]string{"board", "--json", "--host", "h1", "--project", "demo"}, "h1", "", "demo", []string{"board", "--json"}},
		{[]string{"board", "--project=demo", "--json", "--host=h1"}, "h1", "", "demo", []string{"board", "--json"}},
		{[]string{"board", "--url", url}, "", url, "", []string{"board"}},
		{[]string{"board", "--url=" + url}, "", url, "", []string{"board"}},
		// The same value twice is one.
		{[]string{"-p", "demo", "-H", "h", "-u", url, "board", "--project=demo", "--host", "h", "--url", url}, "h", url, "demo", []string{"board"}},
		// -u after the command is the command's own, or a word.
		{[]string{"-u", url, "history", "-u", "2d"}, "", url, "", []string{"history", "--until", "2d"}},
		{[]string{"board", "-u", "x", "-p", "y", "-H", "z", "-V"}, "", "", "", []string{"board", "-u", "x", "-p", "y", "-H", "z", "-V"}},
		// A message: the words stay, neither the project nor the broker is switched.
		{[]string{"notify", "hi", "--project", "x"}, "", "", "", []string{"notify", "hi", "--project", "x"}},
		{[]string{"--project", "demo", "report", "coder", "use", "--project", "x", "--host", "h", "--url=u", "--url"}, "", "", "demo", []string{"report", "coder", "use", "--project", "x", "--host", "h", "--url=u", "--url"}},
		{[]string{"status", "coder", "idle", "--project", "x"}, "", "", "", []string{"status", "coder", "idle", "--project", "x"}},
		// Words after a bare -- are never read, whatever the command.
		{[]string{"board", "--host", "h", "--", "--project", "x", "--url", "", "--host="}, "h", "", "", []string{"board", "--", "--project", "x", "--url", "", "--host="}},
		{[]string{"-p", "demo", "run", "--", "x", "--project=y", "--project"}, "", "", "demo", []string{"run", "--", "x", "--project=y", "--project"}},
		// backup, restore, external and mem person recall keep the projects after the first.
		{[]string{"backup", "--project", "a", "--project=b"}, "", "", "a", []string{"backup", "--project", "b"}},
		{[]string{"external", "add", "timon", "--project", "a", "--project", "b"}, "", "", "a", []string{"external", "add", "timon", "--project", "b"}},
		{[]string{"-p", "a", "restore", "f", "--project", "b", "--host", "h"}, "h", "", "a", []string{"restore", "f", "--project", "b"}},
		{[]string{"-p", "a", "mem", "person", "recall", "x", "--project", "b"}, "", "", "a", []string{"mem", "person", "recall", "x", "--project", "b"}},
		{[]string{"-p", "a", "mem", "--url", "unix:///r", "person", "recall", "x", "--project", "b"}, "", "unix:///r", "a", []string{"mem", "person", "recall", "x", "--project", "b"}},
		{[]string{"-p", "a", "mem", "person", "--host=h", "recall", "x", "--project=b"}, "h", "", "a", []string{"mem", "person", "recall", "x", "--project", "b"}},
		// The version, wherever it stands before the command.
		{[]string{"-V"}, "", "", "", []string{"version"}},
		{[]string{"-v"}, "", "", "", []string{"version"}},
		{[]string{"--version"}, "", "", "", []string{"version"}},
		{[]string{"-V", "-p", "demo"}, "", "", "demo", []string{"version"}},
		{[]string{"-p", "demo", "-v"}, "", "", "demo", []string{"version"}},
		{[]string{"request", "--version"}, "", "", "", []string{"request", "--version"}},
		{[]string{"-p", "demo", "-h"}, "", "", "demo", []string{"-h"}},
		{[]string{"--project", "demo"}, "", "", "demo", []string{}},
		{nil, "", "", "", []string{}},
	}
	for _, c := range cases {
		g, err := globalArgs(expandArgs(c.in))
		if err != nil || g.host != c.host || g.url != c.url || g.project != c.project || !slices.Equal(g.args, c.rest) {
			t.Errorf("globalArgs(%q) = %+v, %v, want %+v", c.in, g, err, c)
		}
	}
}

// A global with no value, one given twice with two values, and an unknown
// option before the command are refused by name; no refusal prints a URL.
func TestGlobalArgsRefuses(t *testing.T) {
	const url = "redis://pat:hunter2@h:1"
	for _, c := range []struct {
		in   []string
		says []string
	}{
		{[]string{"-p"}, []string{"--project", "no value"}},
		{[]string{"-p", "", "board"}, []string{"--project", "no value"}},
		{[]string{"-p", "-u", url, "board"}, []string{"--project", "no value"}},
		{[]string{"--host=", "board"}, []string{"--host", "no value"}},
		{[]string{"-u", "--json", "board"}, []string{"--url", "no value"}},
		{[]string{"board", "--project"}, []string{"--project", "no value"}},
		{[]string{"board", "--host", ""}, []string{"--host", "no value"}},
		{[]string{"board", "--url="}, []string{"--url", "no value"}},
		{[]string{"board", "--project", "--json"}, []string{"--project", "no value"}},
		{[]string{"-p", "a", "backup", "--project="}, []string{"--project", "no value"}},
		{[]string{"-p", "a", "-p", "b", "board"}, []string{"--project", "a", "b"}},
		{[]string{"-p", "a", "board", "--project=b"}, []string{"--project", "a", "b"}},
		{[]string{"-H", "h1", "board", "--host", "h2"}, []string{"--host", "h1", "h2"}},
		{[]string{"-u", url, "board", "--url", "redis://h:2"}, []string{"--url"}},
		{[]string{"--bogus", "board"}, []string{"--bogus"}},
		{[]string{"-p", "a", "-Z", "board"}, []string{"-Z"}},
		{[]string{"--ulr=" + url, "board"}, []string{"--ulr"}},
		{[]string{"-u" + url, "board"}, []string{"-uredis"}}, // the value stuck to its option
		{[]string{"--url" + url, "board"}, []string{"--urlredis"}},
		{[]string{"-H", url, "--host", "b", "board"}, []string{"--host"}},
		{[]string{"-p", url, "board"}, []string{"--project"}},
		{[]string{"-vv"}, []string{"-vv"}},
		{[]string{"--", "board"}, []string{"--"}},
	} {
		_, err := globalArgs(expandArgs(c.in))
		if err == nil {
			t.Errorf("%q: taken", c.in)
			continue
		}
		for _, s := range append(c.says, "refused") {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%q: %q does not say %q", c.in, err, s)
			}
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: the password is printed: %v", c.in, err)
		}
	}
}

// A URL where a command is wanted is not printed.
func TestAURLAsTheCommandIsNotPrinted(t *testing.T) {
	var out, errw strings.Builder
	if code := runHelp("redis://pat:hunter2@h:1", &out, &errw); code != 2 || !strings.Contains(errw.String(), "unknown command") || strings.Contains(errw.String()+out.String(), "hunter2") {
		t.Errorf("exit %d: %s%s", code, out.String(), errw.String())
	}
}

// Every command whose trailing words are a message is marked Text, so the
// globals cannot be read out of its message.
func TestMessageCommandsAreText(t *testing.T) {
	for _, n := range []string{"status", "report", "notify", "cmd", "challenge", "reply", "verdict", "request", "pause", "resume", "answer", "health"} {
		if c, ok := cli.Lookup(commands, n); !ok || !c.Text {
			t.Errorf("%s: not marked Text", n)
		}
	}
}

// runOut runs a command and returns its combined output.
func runOut(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// The top-level help, gh's layout: UPPERCASE sections, one line per command.
func TestHelpIndexGolden(t *testing.T) {
	var out, errw strings.Builder
	if code := runHelp("", &out, &errw); code != 0 {
		t.Fatalf("runHelp: %d %s", code, errw.String())
	}
	checkGolden(t, "help-index.golden", out.String())
}

// Nothing in the top-level help is wider than 80 columns, and each command's
// line is "  name: brief" with a brief of 2 to 6 words.
func TestHelpIndexFits80Columns(t *testing.T) {
	var out, errw strings.Builder
	runHelp("", &out, &errw)
	for _, line := range strings.Split(out.String(), "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("%d columns: %q", n, line)
		}
	}
	for _, c := range commands {
		if n := len(strings.Fields(c.Brief)); n < 2 || n > 6 {
			t.Errorf("%s: brief %q has %d words, want 2-6", c.Name, c.Brief, n)
		}
		if !strings.Contains(out.String(), "\n  "+c.Name+": ") {
			t.Errorf("%s: no \"  %s: \" line", c.Name, c.Name)
		}
	}
}

// Every registered command sits in exactly one section, and a section names
// only registered commands.
func TestEveryCommandInOneSection(t *testing.T) {
	seen := map[string]string{}
	for _, s := range helpSections {
		for _, n := range s.Names {
			if prev, ok := seen[n]; ok {
				t.Errorf("%s: in %s and %s", n, prev, s.Title)
			}
			seen[n] = s.Title
			if _, ok := cli.Lookup(commands, n); !ok {
				t.Errorf("%s (%s): not a registered command", n, s.Title)
			}
		}
	}
	for _, c := range commands {
		if _, ok := seen[c.Name]; !ok {
			t.Errorf("%s: in no section", c.Name)
		}
	}
}

// agent-enter's words after -- are the client's argv: a client's own -p or
// --project is never taken as agentbus's (foureyes on resource-limits-4b1).
func TestAgentEnterKeepsTheClientsArgv(t *testing.T) {
	words := []string{"echo", "-p", "x", "--project", "y", "--host=z", "--project", "w", "--url", "", "-u", "v", "--url=", "--project"}
	for _, in := range [][]string{cat([]string{"agent-enter", "--"}, words), cat([]string{"code-intel", "watch", "--"}, words)} {
		g, err := globalArgs(expandArgs(in))
		if err != nil || !slices.Equal(g.args, in) || g.host != "" || g.url != "" || g.project != "" {
			t.Errorf("%+v %v, want %q untouched", g, err, in)
		}
	}
}

// Through the real binary: agentbus agent-enter, outside a scope, says so
// and execs the client with its argv byte for byte (foureyes on
// resource-limits-4b1: the dispatch in main had no test).
func TestAgentEnterBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	args := []string{"--project", "y", "--host", "z", "-p", "x", "--project=w", "a b", "", "--url", ""}
	c := exec.Command(bin, append([]string{"agent-enter", "--", "/bin/sh", "-c", `for a; do printf '[%s]\n' "$a"; done`, "sh"}, args...)...)
	var out, errw bytes.Buffer
	c.Stdout, c.Stderr = &out, &errw
	if err := c.Run(); err != nil {
		t.Fatalf("run: %v %s", err, errw.String())
	}
	var want strings.Builder
	for _, a := range args {
		want.WriteString("[" + a + "]\n")
	}
	if out.String() != want.String() {
		t.Fatalf("the client's argv:\n%s\nwant\n%s", out.String(), want.String())
	}
	if !strings.Contains(errw.String(), "agent-enter:") || !strings.Contains(errw.String(), "the client runs without its cap") {
		t.Errorf("outside a scope, no word: %q", errw.String())
	}
}
