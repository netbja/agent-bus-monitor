package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A default.rules in the shape Codex saves "don't ask again" answers: one
// rule a line, a multi-line one, alternatives at a position, and the broad
// allows of codex-auto-approve §2 among narrow ones.
const codexRulesFixture = `# saved by codex
prefix_rule(pattern=["agentbus"], decision="allow")
prefix_rule(pattern=["go", "test"], decision="allow")
prefix_rule(pattern=["redis-cli", "-p", "6380"], decision="allow")
prefix_rule(pattern=["git", "push"], decision="allow")
prefix_rule(pattern=["git", "status"], decision="allow")
prefix_rule(
    pattern = ["docker", "compose", "exec"],
    decision = "allow",
)
prefix_rule(pattern=["ssh", "-o", "BatchMode=yes"], decision="allow")
prefix_rule(pattern=["agentbus", "--project", "agent-bus-monitor", "verdict", "--as", "reviewer-codex"], decision="allow")
prefix_rule(pattern=["agentbus", "--project", "demo"], decision="allow")
prefix_rule(pattern=["git", ["add", "commit"]], decision="allow")
prefix_rule(pattern=["git", "push"], decision="prompt")
prefix_rule(pattern=["ls"], decision="allow", justification="a \")\" in a string")
prefix_rule(pattern=["podman", "compose", "exec", "redis"], decision="allow")
prefix_rule(pattern=["git", ["log", "push"]], decision="allow")
prefix_rule(pattern=["git", "merge"])
`

func TestCodexBroadAllows(t *testing.T) {
	rules, err := parseCodexRules(codexRulesFixture)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rules {
		if why := codexDanger(r); why != "" {
			got = append(got, strings.Join(r.flat(), " "))
		}
	}
	want := []string{"agentbus", "redis-cli -p 6380", "git push", "docker compose exec", "ssh -o BatchMode=yes", "agentbus --project demo", "git add|commit", "podman compose exec redis", "git log|push", "git merge"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("broad allows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCodexRulesParseErrors(t *testing.T) {
	// foureyes: a rule with no decision is an allow (codex execpolicy check
	// says so); one whose decision is no string is not judged.
	if rules, err := parseCodexRules(`prefix_rule(pattern=["git", "push"])`); err != nil || len(rules) != 1 || rules[0].decision != "allow" || codexDanger(rules[0]) == "" {
		t.Fatalf("no decision: %+v %v", rules, err)
	}
	for _, bad := range []string{`prefix_rule(pattern=["a"`, `prefix_rule(pattern=["a"], decision="allow"`, `prefix_rule(decision="allow")`, `prefix_rule(pattern=["a"], decision=ALLOW)`} {
		if _, err := parseCodexRules(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	// A rule sharing its line with other text cannot be removed alone.
	rules, err := parseCodexRules(`x = 1; prefix_rule(pattern=["git", "push"], decision="allow")` + "\n")
	if err != nil || len(rules) != 1 || rules[0].wholeLines {
		t.Fatalf("%+v %v", rules, err)
	}
}

type codexAllowsWorld struct {
	home    string
	path    string
	agent   string
	caller  string
	callerE error
	tty     bool
	answer  string
	now     time.Time
}

func newCodexAllowsWorld(t *testing.T) *codexAllowsWorld {
	home := t.TempDir()
	w := &codexAllowsWorld{home: home, path: filepath.Join(home, "rules", "default.rules"), tty: true, answer: "yes\n",
		now: time.Date(2026, 12, 1, 18, 30, 5, 0, time.UTC)}
	os.MkdirAll(filepath.Dir(w.path), 0o700)
	if err := os.WriteFile(w.path, []byte(codexRulesFixture), 0o640); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *codexAllowsWorld) run(args ...string) (int, string, string) {
	d := codexAllowsDeps{
		Getenv: func(k string) string {
			switch k {
			case "CODEX_HOME":
				return w.home
			case "AGENT_BUS_AGENT":
				return w.agent
			}
			return ""
		},
		Ancestor: func(context.Context) (string, error) { return w.caller, w.callerE },
		IsTTY:    func() bool { return w.tty },
		Now:      func() time.Time { return w.now },
	}
	var out, errb bytes.Buffer
	code := runCodexAllows(context.Background(), d, args, strings.NewReader(w.answer), &out, &errb)
	return code, out.String(), errb.String()
}

// Without --prune: the list, read only, from anyone.
func TestCodexAllowsList(t *testing.T) {
	w := newCodexAllowsWorld(t)
	w.agent = "coder"
	code, out, _ := w.run()
	if code != 0 || !strings.Contains(out, "line 2") || !strings.Contains(out, "10 broad") || !strings.Contains(out, "--prune") {
		t.Fatalf("%d\n%s", code, out)
	}
	if b, _ := os.ReadFile(w.path); string(b) != codexRulesFixture {
		t.Fatal("the list wrote the file")
	}
}

// --prune (the person's Q2): the exact diff first, a timestamped backup, then
// the file without the broad allows, on a typed yes only; its mode kept.
func TestCodexAllowsPrune(t *testing.T) {
	w := newCodexAllowsWorld(t)
	code, out, errb := w.run("--prune")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	for _, want := range []string{"--- " + w.path, "-prefix_rule(pattern=[\"agentbus\"], decision=\"allow\")", "-    pattern = [\"docker\", \"compose\", \"exec\"],", "Type yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "--- ") > strings.Index(out, "Type yes") {
		t.Error("the diff is not shown before the question")
	}
	bak := w.path + ".bak-20261201-183005"
	if b, err := os.ReadFile(bak); err != nil || string(b) != codexRulesFixture {
		t.Fatalf("backup %v", err)
	}
	b, _ := os.ReadFile(w.path)
	got := string(b)
	for _, gone := range []string{`["agentbus"]`, `"6380"`, `["git", "push"], decision="allow"`, `"docker"`, `BatchMode`, `"demo"`, `["add", "commit"]`, `"podman"`, `["log", "push"]`, `["git", "merge"])`} {
		if strings.Contains(got, gone) {
			t.Errorf("%s kept:\n%s", gone, got)
		}
	}
	for _, kept := range []string{"# saved by codex", `["go", "test"]`, `["git", "status"]`, `"reviewer-codex"`, `["git", "push"], decision="prompt"`, `a \")\" in a string`} {
		if !strings.Contains(got, kept) {
			t.Errorf("%s removed:\n%s", kept, got)
		}
	}
	if fi, _ := os.Stat(w.path); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	if fi, _ := os.Stat(bak); fi.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v", fi.Mode())
	}
	if code, out, _ := w.run("--prune"); code != 0 || !strings.Contains(out, "no broad allow") {
		t.Fatalf("a second run: %d %s", code, out)
	}
}

// Refused, nothing written: an agent (by its environment or its ancestry,
// an unreadable ancestry too), no terminal, any answer but yes.
func TestCodexAllowsPruneRefusals(t *testing.T) {
	for name, set := range map[string]func(w *codexAllowsWorld){
		"AGENT_BUS_AGENT":     func(w *codexAllowsWorld) { w.agent = "reviewer-codex" },
		"under an agent":      func(w *codexAllowsWorld) { w.caller = "coder" },
		"ancestry unreadable": func(w *codexAllowsWorld) { w.callerE = errors.New("no broker") },
		"no terminal":         func(w *codexAllowsWorld) { w.tty = false },
		"answer no":           func(w *codexAllowsWorld) { w.answer = "no\n" },
		"answer y":            func(w *codexAllowsWorld) { w.answer = "y\n" },
		"no answer":           func(w *codexAllowsWorld) { w.answer = "" },
	} {
		w := newCodexAllowsWorld(t)
		set(w)
		code, _, _ := w.run("--prune")
		if code == 0 {
			t.Errorf("%s: exit 0", name)
		}
		if b, _ := os.ReadFile(w.path); string(b) != codexRulesFixture {
			t.Errorf("%s: the file changed", name)
		}
		if m, _ := filepath.Glob(w.path + ".bak-*"); len(m) != 0 {
			t.Errorf("%s: a backup was written", name)
		}
	}
}

// The file changed between the diff and the yes: nothing written.
func TestCodexAllowsPruneFileChanged(t *testing.T) {
	w := newCodexAllowsWorld(t)
	r, wr, _ := os.Pipe()
	go func() {
		time.Sleep(50 * time.Millisecond)
		os.WriteFile(w.path, []byte(codexRulesFixture+"prefix_rule(pattern=[\"new\"], decision=\"allow\")\n"), 0o640)
		wr.Write([]byte("yes\n"))
		wr.Close()
	}()
	d := codexAllowsDeps{Getenv: func(k string) string {
		if k == "CODEX_HOME" {
			return w.home
		}
		return ""
	}, Ancestor: func(context.Context) (string, error) { return "", nil }, IsTTY: func() bool { return true }, Now: func() time.Time { return w.now }}
	var out, errb bytes.Buffer
	if code := runCodexAllows(context.Background(), d, []string{"--prune"}, r, &out, &errb); code == 0 || !strings.Contains(errb.String(), "changed") {
		t.Fatalf("%d %s", code, errb.String())
	}
	if b, _ := os.ReadFile(w.path); !strings.Contains(string(b), `["agentbus"]`) {
		t.Fatal("pruned after a change")
	}
}

// No CODEX_HOME: ~/.codex; no default.rules: nothing to do.
func TestCodexAllowsNoFile(t *testing.T) {
	home := t.TempDir()
	d := codexAllowsDeps{Getenv: func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}, Ancestor: func(context.Context) (string, error) { return "", nil }, IsTTY: func() bool { return true }, Now: time.Now}
	var out, errb bytes.Buffer
	if code := runCodexAllows(context.Background(), d, []string{"--prune"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), filepath.Join(home, ".codex", "rules", "default.rules")) {
		t.Fatalf("%d %s %s", code, out.String(), errb.String())
	}
}

// A broad allow sharing its line with other text is listed, never removed:
// the rest of its line would go with it.
func TestCodexAllowsPruneKeepsASharedLine(t *testing.T) {
	w := newCodexAllowsWorld(t)
	text := "x = 1; prefix_rule(pattern=[\"git\", \"push\"], decision=\"allow\")\nprefix_rule(pattern=[\"ssh\"], decision=\"allow\")\n"
	os.WriteFile(w.path, []byte(text), 0o600)
	code, out, errb := w.run("--prune")
	if code != 0 || !strings.Contains(out, "edit it by hand") {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	if b, _ := os.ReadFile(w.path); string(b) != "x = 1; prefix_rule(pattern=[\"git\", \"push\"], decision=\"allow\")\n" {
		t.Fatalf("file %q", b)
	}
}

// Codex's saved rules are judged by the table Claude's allows are judged by
// (rolecfg.DangerousCommands, claude-bp §7): the commands it added are
// flagged in Codex's form too, and a neighbour is not.
func TestCodexDangerReadsTheSharedTable(t *testing.T) {
	for text, want := range map[string]string{
		`prefix_rule(pattern=["gh", "pr", "merge"])`: "covers gh pr merge",
		`prefix_rule(pattern=["rm", "-rf"])`:         "covers rm -rf",
		`prefix_rule(pattern=["gh", "pr", "view"])`:  "",
		`prefix_rule(pattern=["rm", "-i"])`:          "",
	} {
		rules, err := parseCodexRules(text)
		if err != nil || len(rules) != 1 {
			t.Fatalf("%s: %v %v", text, rules, err)
		}
		if got := codexDanger(rules[0]); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}
