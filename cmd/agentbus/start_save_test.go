package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// agentbus start <project> --folder <dir> --roles ... --auto on|off --save
// (onboarding-hardening §3.1): the template written, and nothing else: no
// up, no start.team, no name recorded, no console. A pop role may be in the
// team; [start] auto holds the answer.
func TestStartSaveWritesOnlyTheTemplate(t *testing.T) {
	w := newStartWorld(t)
	consoled := false
	d := w.deps()
	d.Console = func(string, io.ReadWriter) int { consoled = true; return 0 }
	before := w.snapshot()
	code := runStart([]string{"shop", "--folder", w.folder, "--as", "charlie", "--roles", "master,coder,docs", "--auto", "off", "--save"}, d)
	if code != 0 {
		t.Fatalf("save = %d: %s", code, w.err.String())
	}
	if len(w.ups) != 0 || consoled {
		t.Fatalf("save started something: up %q, console %v", w.ups, consoled)
	}
	path := filepath.Join(w.projects, "shop.toml")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	off := false
	team := []rolecfg.TeamRole{{Role: "master"}, {Role: "coder"}, {Role: "docs"}}
	want := rolecfg.TemplateStart(w.m, w.manifest, "shop", w.folder, "/r/scripts", "/r", "charlie", "", false, false, team, rolecfg.StartTable{Auto: &off})
	if string(got) != want {
		t.Fatalf("template:\n%s\nwant\n%s", got, want)
	}
	// Nothing else written: the config is as it was (no start.team, no name).
	if after := w.snapshot(); strings.Replace(after, path+"\n"+string(got)+"\n", "", 1) != before {
		t.Fatalf("save wrote more than the template:\n%s", after)
	}
	if !strings.Contains(w.out.String(), "agentbus up shop") {
		t.Fatalf("save does not say how to start it: %s", w.out.String())
	}

	// A later start on the project reads the saved template as its own
	// (regenerate keeps [start]): a team change is no "edited by hand".
	if code := w.start(w.folder, "--yes", "--roles", "master,coder"); code != 0 {
		t.Fatalf("start after save = %d: %s", code, w.err.String())
	}

	// Saved again on the existing template: the team and the answer
	// change, its [delivery] base is kept.
	withBase := strings.Replace(want, "working_dir = \""+w.folder+"\"\n", "working_dir = \""+w.folder+"\"\n\n[delivery]\nbase = \"dev\"\n", 1)
	write(t, path, withBase)
	if code := runStart([]string{"shop", "--folder", w.folder, "--as", "charlie", "--roles", "master,foureyes:review", "--auto", "on", "--save"}, w.deps()); code != 0 {
		t.Fatalf("save on an existing template = %d: %s", code, w.err.String())
	}
	on := true
	want = rolecfg.TemplateStart(w.m, w.manifest, "shop", w.folder, "/r/scripts", "/r", "charlie", "dev", false, false,
		[]rolecfg.TeamRole{{Role: "master"}, {Role: "foureyes", Profile: "review"}}, rolecfg.StartTable{Auto: &on})
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatalf("existing template saved:\n%s\nwant\n%s", got, want)
	}

	// A template edited by hand is refused, unchanged.
	edited := want + "\n# my note\n"
	write(t, path, edited)
	if code := runStart([]string{"shop", "--folder", w.folder, "--as", "charlie", "--roles", "master", "--auto", "on", "--save"}, w.deps()); code == 0 || !strings.Contains(w.err.String(), "edited by hand") {
		t.Fatalf("an edited template = %d %q", code, w.err.String())
	}
	if got, _ := os.ReadFile(path); string(got) != edited {
		t.Fatal("a refused save changed the template")
	}
	// The same team, only the answer changed: no team change to check, and
	// save's own check still refuses a template edited by hand.
	if code := runStart([]string{"shop", "--folder", w.folder, "--as", "charlie", "--roles", "master,foureyes:review", "--auto", "off", "--save"}, w.deps()); code == 0 || !strings.Contains(w.err.String(), "edited by hand") {
		t.Fatalf("an edited template, same team = %d %q", code, w.err.String())
	}
	if got, _ := os.ReadFile(path); string(got) != edited {
		t.Fatal("a refused save changed the template")
	}
}

// --save's checks, each refusing with nothing written: the arguments, the
// folder, the answer, the team (a role needing the person's approval, a
// profile the role may not run on), a client confirmed missing.
func TestStartSaveRefusals(t *testing.T) {
	w := newStartWorld(t)
	file := filepath.Join(t.TempDir(), "plain")
	write(t, file, "x")
	ok := []string{"--folder", w.folder, "--as", "charlie", "--roles", "master,coder", "--auto", "on", "--save"}
	with := func(edit func([]string) []string) []string { return edit(append([]string{"shop"}, ok...)) }
	set := func(flag, v string) func([]string) []string {
		return func(a []string) []string {
			for i := range a {
				if a[i] == flag {
					a[i+1] = v
				}
			}
			return a
		}
	}
	drop := func(flag string) func([]string) []string {
		return func(a []string) []string {
			for i := range a {
				if a[i] == flag {
					return append(a[:i:i], a[i+2:]...)
				}
			}
			return a
		}
	}
	for _, c := range []struct {
		name string
		args []string
		look func(string) (string, error)
		want string
	}{
		{"no project", ok, nil, "usage"},
		{"no folder", with(drop("--folder")), nil, "--folder"},
		{"a folder that is a file", with(set("--folder", file)), nil, "not an existing directory"},
		{"a folder that is not there", with(set("--folder", filepath.Join(w.folder, "nope"))), nil, "not an existing directory"},
		{"no answer", with(drop("--auto")), nil, "--auto on or off"},
		{"another answer", with(set("--auto", "yes")), nil, "--auto on or off"},
		{"a person-approved role", with(set("--roles", "master,deploy")), nil, "deploy needs the person's approval"},
		{"a profile the role may not run on", with(set("--roles", "master,coder:review")), nil, "review is not a profile coder may run on"},
		{"--name beside the project", append(with(func(a []string) []string { return a }), "--name", "other"), nil, "--name"},
		{"a client missing", with(set("--roles", "master,foureyes:review")), func(exe string) (string, error) {
			if exe == "codex" {
				return "", errCLIAbsent
			}
			return "/bin/" + exe, nil
		}, "foureyes's client codex is not installed"},
		{"--trust is step 3's", append(with(func(a []string) []string { return a }), "--trust", "codex"), nil, "usage"},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := w.snapshot()
			d := w.deps()
			d.Look = c.look
			w.out.Reset()
			w.err.Reset()
			if code := runStart(c.args, d); code == 0 || !strings.Contains(w.err.String(), c.want) {
				t.Fatalf("%v = %d %q, want a refusal naming %q", c.args, code, w.err.String(), c.want)
			}
			if w.snapshot() != before || len(w.ups) != 0 {
				t.Fatal("a refused save wrote or started something")
			}
		})
	}
	// --folder and --auto belong to --save.
	for _, flag := range [][]string{{"--folder", w.folder}, {"--auto", "on"}} {
		if code := w.start(append([]string{w.folder, "--yes"}, flag...)...); code == 0 || !strings.Contains(w.err.String(), "--save") {
			t.Fatalf("%v without --save = %d %q", flag, code, w.err.String())
		}
	}
}

// No agent may call a non-interactive start (security N1): --save and
// --yes refuse a caller with AGENT_BUS_AGENT set or a registered agent
// among its ancestors, and one whose ancestry cannot be read; a host with
// no ancestry to read falls to the environment rule alone.
func TestStartNonInteractiveRefusesAgents(t *testing.T) {
	for _, c := range []struct {
		name     string
		env      string
		ancestor func(context.Context) (string, error)
		want     string // "" = allowed
	}{
		{"an agent's environment", "coder", nil, "not coder's"},
		{"an agent among the ancestors", "", func(context.Context) (string, error) { return "shop/coder", nil }, "runs under the agent shop/coder"},
		{"an ancestry not read", "", func(context.Context) (string, error) { return "", errors.New("broker down") }, "cannot check"},
		{"no ancestry on this host", "", func(context.Context) (string, error) { return "", agentcaller.ErrNoAncestry }, ""},
		{"the person", "", func(context.Context) (string, error) { return "", nil }, ""},
	} {
		for _, args := range [][]string{
			{"shop", "--folder", "", "--as", "charlie", "--roles", "master", "--auto", "on", "--save"},
			{"", "--yes"},
		} {
			t.Run(c.name+" "+args[len(args)-1], func(t *testing.T) {
				w := newStartWorld(t)
				if args[0] == "" {
					args[0] = w.folder
				} else {
					args[2] = w.folder
				}
				w.env["AGENT_BUS_AGENT"] = c.env
				d := w.deps()
				d.Ancestor = c.ancestor
				before := w.snapshot()
				code := runStart(args, d)
				if c.want == "" {
					if code != 0 {
						t.Fatalf("refused: %d %s", code, w.err.String())
					}
					return
				}
				if code == 0 || !strings.Contains(w.err.String(), c.want) || w.snapshot() != before || len(w.ups) != 0 {
					t.Fatalf("= %d %q, want a refusal naming %q, nothing written", code, w.err.String(), c.want)
				}
			})
		}
	}
}
