package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// code-intel-3 (spec §10): agentbus code-intel install, the person's alone,
// at a terminal, on a typed yes; pins --changed, update's notice.

type installFix struct {
	home  string
	env   map[string]string
	anc   string
	tty   bool
	ran   int
	built []byte
	asker *fakeInstallAsker
	host  string
}

// fakeInstallAsker is the broker as an agent's install sees it: the ACL
// check, the newest answer to the question, the asks opened.
type fakeInstallAsker struct {
	aclErr  error
	id      string
	state   string
	readErr error
	askErr  error
	asked   []bus.AskDef
	readQID string
	readBy  string
	project string
}

func (a *fakeInstallAsker) InstallProvable(context.Context) error { return a.aclErr }
func (a *fakeInstallAsker) InstallAnswer(_ context.Context, agent, qid string) (string, string, error) {
	a.readBy, a.readQID = agent, qid
	return a.id, a.state, a.readErr
}
func (a *fakeInstallAsker) Ask(_ context.Context, def bus.AskDef, _ string) (string, string, error) {
	if a.askErr != nil {
		return "", "", a.askErr
	}
	a.asked = append(a.asked, def)
	return "7-0", "", nil
}

func newInstallFix(t *testing.T) *installFix {
	return &installFix{home: t.TempDir(), env: map[string]string{}, tty: true, built: []byte("gopls-bytes"), asker: &fakeInstallAsker{}, host: "laptop"}
}

func (f *installFix) deps(answer string) codeIntelInstallDeps {
	f.env["HOME"] = f.home
	s := sha256.Sum256([]byte("gopls-bytes"))
	pins := codeintel.Pins{Version: "1", Toolchain: "go1.27.4", Binaries: []codeintel.Pin{{Name: "gopls", Method: "go",
		Module: "golang.org/x/tools/gopls", Tag: "v0.24.0", SHA256: map[string]string{"linux/amd64": hex.EncodeToString(s[:])}}}}
	return codeIntelInstallDeps{
		Getenv:   func(k string) string { return f.env[k] },
		Ancestor: func(context.Context) (string, error) { return f.anc, nil },
		IsTTY:    func() bool { return f.tty },
		In:       strings.NewReader(answer),
		Pins:     func() (codeintel.Pins, error) { return pins, nil },
		Platform: "linux/amd64",
		Go: func(_ context.Context, argv, env []string) ([]byte, error) {
			f.ran++
			for _, e := range env {
				if dir, ok := strings.CutPrefix(e, "GOBIN="); ok {
					return nil, os.WriteFile(filepath.Join(dir, "gopls"), f.built, 0o755)
				}
			}
			return nil, errors.New("no GOBIN")
		},
		Host: func() (string, error) { return f.host, nil },
		Asker: func(_ context.Context, project string) (installAsker, func(), error) {
			f.asker.project = project
			return f.asker, func() {}, nil
		},
	}
}

func (f *installFix) bin() string {
	return filepath.Join(f.home, ".local", "share", "agentbus", "code-intel", "1", "bin", "gopls")
}

func TestCodeIntelInstallOnYes(t *testing.T) {
	f := newInstallFix(t)
	var out, errw bytes.Buffer
	if code := runCodeIntelInstall(context.Background(), f.deps("yes\n"), nil, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errw.String())
	}
	for _, want := range []string{"gopls v0.24.0", "golang.org/x/tools/gopls", "sha256 ", f.bin()[:len(f.bin())-len("/gopls")], "Type yes"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(f.bin()); err != nil || f.ran != 1 {
		t.Errorf("not installed (%v), go ran %d", err, f.ran)
	}
	// Installed already: said, no question, go not run.
	out.Reset()
	if code := runCodeIntelInstall(context.Background(), f.deps(""), nil, &out, &errw); code != 0 || f.ran != 1 || strings.Contains(out.String(), "Type yes") {
		t.Errorf("again: exit %d, ran %d:\n%s", code, f.ran, out.String())
	}
}

// Nothing is installed without yes (step 3's test).
func TestCodeIntelInstallNeedsYes(t *testing.T) {
	for _, answer := range []string{"no\n", "y\n", "YES\n", "", "yes please\n"} {
		f := newInstallFix(t)
		var out, errw bytes.Buffer
		if code := runCodeIntelInstall(context.Background(), f.deps(answer), nil, &out, &errw); code != 1 {
			t.Errorf("%q: exit %d", answer, code)
		}
		if f.ran != 0 {
			t.Errorf("%q: go ran", answer)
		}
		if _, err := os.Lstat(filepath.Dir(f.bin())); err == nil {
			t.Errorf("%q: the directory made", answer)
		}
	}
}

// The person's run with no terminal is refused before anything is read
// (an agent's run is the ask, step 3b: TestCodeIntelInstallAgentAsks).
func TestCodeIntelInstallRefusals(t *testing.T) {
	for name, set := range map[string]func(*installFix){
		"no terminal": func(f *installFix) { f.tty = false },
	} {
		f := newInstallFix(t)
		set(f)
		var out, errw bytes.Buffer
		if code := runCodeIntelInstall(context.Background(), f.deps("yes\n"), nil, &out, &errw); code != 1 || f.ran != 0 {
			t.Errorf("%s: exit %d, ran %d", name, code, f.ran)
		}
		if !strings.Contains(errw.String(), "agentbus code-intel install") {
			t.Errorf("%s: no pointer to the person's shell: %s", name, errw.String())
		}
	}
	f := newInstallFix(t)
	var out, errw bytes.Buffer
	if code := runCodeIntelInstall(context.Background(), f.deps("yes\n"), []string{"--now"}, &out, &errw); code != 2 {
		t.Errorf("an unknown flag: exit %d", code)
	}
}

// A checksum mismatch installs nothing (step 3's test), exit 1.
func TestCodeIntelInstallMismatch(t *testing.T) {
	f := newInstallFix(t)
	f.built = []byte("tampered")
	var out, errw bytes.Buffer
	if code := runCodeIntelInstall(context.Background(), f.deps("yes\n"), nil, &out, &errw); code != 1 || !strings.Contains(errw.String(), "nothing installed") {
		t.Errorf("exit %d: %s", code, errw.String())
	}
	if _, err := os.Lstat(f.bin()); err == nil {
		t.Error("installed")
	}
}

// pins: each binary's state; --changed: update's one line, only when an
// older pins version was installed and this one is not.
func TestCodeIntelPins(t *testing.T) {
	f := newInstallFix(t)
	var out, errw bytes.Buffer
	if code := runCodeIntelPins(f.deps(""), nil, &out, &errw); code != 0 || !strings.Contains(out.String(), "gopls") || !strings.Contains(out.String(), "missing") {
		t.Errorf("exit %d:\n%s", code, out.String())
	}
	out.Reset()
	if runCodeIntelPins(f.deps(""), []string{"--changed"}, &out, &errw); out.Len() != 0 {
		t.Errorf("never installed: %q", out.String())
	}
	os.MkdirAll(filepath.Join(f.home, ".local", "share", "agentbus", "code-intel", "0", "bin"), 0o755)
	if runCodeIntelPins(f.deps(""), []string{"--changed"}, &out, &errw); !strings.Contains(out.String(), "code-intel pins changed: run agentbus code-intel install") {
		t.Errorf("an older version: %q", out.String())
	}
}

// The relay ignores a same-named binary on PATH (step 3's test): its
// servers are the pins directory's, by full path; with no home, none.
func TestCodeIntelPinsRelayIgnoresPath(t *testing.T) {
	home := t.TempDir()
	onPath := t.TempDir()
	os.WriteFile(filepath.Join(onPath, "gopls"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", onPath+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	p, err := realPool()
	if err != nil {
		t.Fatal(err)
	}
	pins, _ := codeintel.LoadPins()
	want := filepath.Join(home, ".local", "share", "agentbus", "code-intel", pins.Version, "bin", "gopls")
	if len(p.Servers) != 1 || p.Servers[0].Argv[0] != want {
		t.Errorf("servers %+v, want %s", p.Servers, want)
	}
	t.Setenv("HOME", "")
	if p, _ := realPool(); len(p.Servers) != 0 {
		t.Errorf("no home: %+v", p.Servers)
	}
}

// roles doctor's code-intel section (§8, step 3): per role, active or why
// not; per pinned binary, ok, missing or wrong. roles-doctor-readable: what
// the person chose (a role left out of code_intel.roles, a client it does
// not serve, code-intel off) is optional, marked –, never ✗; off, the
// section is one line, the binaries marked as needed once it is on; a
// missing binary is an error (✗) only while code-intel is on.
func TestDoctorCodeIntelSection(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "agentbus")
	os.MkdirAll(cfg, 0o700)
	os.WriteFile(filepath.Join(cfg, "config.toml"), []byte("[project.demo.code_intel]\nenabled = true\nroles = [\"coder\", \"foureyes\"]\n[project.listed.code_intel]\nenabled = true\nroles = [\"coder\", \"foureyes\", \"ui-agy\"]\n"), 0o600)
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	m, err := rolecfg.Load("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	pins, _ := codeintel.LoadPins()
	gopls := "gopls " + pins.Find("gopls").Tag + " missing"
	lines, sum := doctorCodeIntelLines(m, getenv, "demo", "linux/amd64", "")
	text := strings.Join(lines, "\n")
	for _, want := range []string{"code-intel (demo):", "coder", "✓ active (claude-code)", "master", "– not in code_intel.roles (optional)",
		"– client agy not supported (Claude Code and Codex only; optional)", "✗ " + gopls + ": run agentbus code-intel install"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "✗ not in") || strings.Contains(text, "✗ client") {
		t.Errorf("an optional item marked ✗:\n%s", text)
	}
	if sum.Off || sum.Errors == 0 || sum.Optional == 0 {
		t.Errorf("on: summary %+v", sum)
	}
	// A role not in code_intel.roles on a client the relay does not serve
	// is optional; one the person listed there is a misconfiguration: ✗,
	// counted as an error (roles-doctor-readable r2).
	agyRow := func(lines []string) string {
		for _, l := range lines {
			if strings.HasPrefix(l, "  ui-agy ") {
				return l
			}
		}
		return ""
	}
	if l := agyRow(lines); !strings.Contains(l, "– client agy not supported") {
		t.Errorf("ui-agy not listed: %q, want –", l)
	}
	listed, lsum := doctorCodeIntelLines(m, getenv, "listed", "linux/amd64", "")
	if l := agyRow(listed); !strings.Contains(l, "✗ client agy not supported (Claude Code and Codex only)") || strings.Contains(l, "optional") {
		t.Errorf("ui-agy listed: %q, want ✗ without optional", l)
	}
	if lsum.Errors != sum.Errors+1 || lsum.Optional != sum.Optional-1 {
		t.Errorf("listed: summary %+v, want one error more and one optional less than %+v", lsum, sum)
	}
	// The roles' names are one column wide: every mark in the same cell.
	marks := map[int]bool{}
	for _, l := range lines[1:] {
		if strings.HasPrefix(l, "  ") && !strings.HasPrefix(l, "  ✗") && !strings.HasPrefix(l, "  ✓") && !strings.HasPrefix(l, "  –") {
			for i, r := range []rune(l) {
				if r == '✓' || r == '✗' || r == '–' {
					marks[i] = true
					break
				}
			}
		}
	}
	if len(marks) != 1 {
		t.Errorf("the role lines' marks in %d columns:\n%s", len(marks), text)
	}
	// roles doctor --agent master: that role alone.
	if lines, _ := doctorCodeIntelLines(m, getenv, "demo", "linux/amd64", "master"); !strings.Contains(strings.Join(lines, "\n"), "master") || strings.Contains(strings.Join(lines, "\n"), "coder") {
		t.Errorf("filtered:\n%s", strings.Join(lines, "\n"))
	}
	// Not enabled: one line says so, no role's, the binaries still checked
	// and marked as needed once it is on.
	lines, sum = doctorCodeIntelLines(m, getenv, "other", "linux/amd64", "")
	text = strings.Join(lines, "\n")
	if lines[0] != "code-intel (other): off, optional (code_intel.enabled is off for other)" {
		t.Errorf("off header %q", lines[0])
	}
	if strings.Contains(text, "coder") || strings.Contains(text, "✗") || !strings.Contains(text, "– "+gopls+" (needed once code-intel is on: agentbus code-intel install)") {
		t.Errorf("off:\n%s", text)
	}
	if !sum.Off || sum.Errors != 0 {
		t.Errorf("off: summary %+v", sum)
	}
}

// code-intel §10, step 3b: an agent's run is an ask in busmon from that agent
// (the verified ancestor first, else AGENT_BUS_AGENT and AGENT_BUS_PROJECT),
// naming each binary, the host and the directory, its question bound to the
// project, the host and what would be installed; it installs nothing until
// the person's proven yes, read at a later run. Never a terminal question.
func TestCodeIntelInstallAgentAsks(t *testing.T) {
	run := func(f *installFix) (int, string) {
		t.Helper()
		var out, errw bytes.Buffer
		code := runCodeIntelInstall(context.Background(), f.deps("yes\n"), nil, &out, &errw)
		return code, out.String() + errw.String()
	}
	for name, set := range map[string]func(*installFix){
		"under an agent": func(f *installFix) { f.anc = "demo/coder"; f.tty = true },
		"an agent's env": func(f *installFix) {
			f.env["AGENT_BUS_AGENT"], f.env["AGENT_BUS_PROJECT"] = "coder", "demo"
			f.tty = false
		},
	} {
		f := newInstallFix(t)
		set(f)
		code, text := run(f)
		if code != 1 || f.ran != 0 || len(f.asker.asked) != 1 || strings.Contains(text, "Type yes") {
			t.Fatalf("%s: exit %d, ran %d, asked %d:\n%s", name, code, f.ran, len(f.asker.asked), text)
		}
		def := f.asker.asked[0]
		ctx := def.Questions[0].Context
		in, _ := f.deps("").install()
		wantQID := bus.InstallQID("demo", "laptop", in.Digest())
		if def.From != "coder" || f.asker.project != "demo" || def.Questions[0].ID != wantQID || f.asker.readQID != wantQID || f.asker.readBy != "coder" {
			t.Errorf("%s: from %q project %q qid %q (read %q by %q), want %q", name, def.From, f.asker.project, def.Questions[0].ID, f.asker.readQID, f.asker.readBy, wantQID)
		}
		for _, want := range []string{"laptop", in.Dir, "gopls v0.24.0", "golang.org/x/tools/gopls@v0.24.0", "go1.27.4", "sha256 " + in.Pins.Binaries[0].SHA256["linux/amd64"]} {
			if !strings.Contains(ctx+def.Questions[0].Question, want) {
				t.Errorf("%s: the ask lacks %q:\n%s", name, want, ctx)
			}
		}
		if tg := def.Questions[0].Install; tg == nil || *tg != (bus.InstallTarget{Host: "laptop", Platform: "linux/amd64", Dir: in.Dir}) {
			t.Errorf("%s: the ask's target %+v, busmon's input to recompute the question", name, tg)
		}
		if !strings.Contains(text, "asked the person in busmon (ask 7-0)") {
			t.Errorf("%s: %s", name, text)
		}
	}
	agent := func() *installFix {
		f := newInstallFix(t)
		f.anc = "demo/coder"
		return f
	}
	// Open: waits, asks nothing more, installs nothing.
	f := agent()
	f.asker.id, f.asker.state = "6-0", bus.InstallOpen
	if code, text := run(f); code != 1 || f.ran != 0 || len(f.asker.asked) != 0 || !strings.Contains(text, "ask 6-0 waits for the person's answer") {
		t.Errorf("open: exit %d ran %d asked %d: %s", code, f.ran, len(f.asker.asked), text)
	}
	// A No stands: nothing installed, nothing asked again.
	f = agent()
	f.asker.id, f.asker.state = "6-0", bus.InstallRefused
	if code, text := run(f); code != 1 || f.ran != 0 || len(f.asker.asked) != 0 || !strings.Contains(text, "answered No") {
		t.Errorf("a No: exit %d ran %d asked %d: %s", code, f.ran, len(f.asker.asked), text)
	}
	// The proven yes: installed, exit 0; again, nothing to ask.
	f = agent()
	f.asker.id, f.asker.state = "6-0", bus.InstallApproved
	if code, text := run(f); code != 0 || f.ran != 1 || len(f.asker.asked) != 0 {
		t.Errorf("a yes: exit %d ran %d asked %d: %s", code, f.ran, len(f.asker.asked), text)
	}
	if _, err := os.Stat(f.bin()); err != nil {
		t.Errorf("not installed: %v", err)
	}
	if code, text := run(f); code != 0 || f.ran != 1 || !strings.Contains(text, "nothing to ask") {
		t.Errorf("installed already: exit %d ran %d: %s", code, f.ran, text)
	}
	// A yes not proven (the read's error), the ACL off, a refused ask:
	// nothing installed.
	for name, set := range map[string]func(*fakeInstallAsker){
		"an unproven yes": func(a *fakeInstallAsker) { a.readErr = errors.New("no proof of the person's yes") },
		"the ACL off":     func(a *fakeInstallAsker) { a.aclErr = bus.ErrInstallACLOff },
		"the ask refused": func(a *fakeInstallAsker) { a.askErr = errors.New("coder has an open ask") },
	} {
		f := agent()
		set(f.asker)
		if code, text := run(f); code != 1 || f.ran != 0 {
			t.Errorf("%s: exit %d ran %d: %s", name, code, f.ran, text)
		}
	}
	f = agent()
	f.asker.aclErr = bus.ErrInstallACLOff
	if _, text := run(f); len(f.asker.asked) != 0 || !strings.Contains(text, "agentbus code-intel install in their own shell") {
		t.Errorf("the ACL off asked, or no pointer to the person's shell: %s", text)
	}
	// Moved pins: another question, so an earlier answer does not carry over.
	f = agent()
	run(f)
	first := f.asker.readQID
	f.built = []byte("gopls-bytes-2")
	d := f.deps("")
	p, _ := d.Pins()
	p.Binaries[0].Tag = "v0.24.1"
	d.Pins = func() (codeintel.Pins, error) { return p, nil }
	var out, errw bytes.Buffer
	runCodeIntelInstall(context.Background(), d, nil, &out, &errw)
	if f.asker.readQID == first {
		t.Error("moved pins read the same question")
	}
	// No agent or project to name: refused, nothing asked.
	f = newInstallFix(t)
	f.env["AGENT_BUS_AGENT"] = "coder"
	if code, _ := run(f); code != 1 || len(f.asker.asked) != 0 || f.ran != 0 {
		t.Errorf("no project: exit %d asked %d", code, len(f.asker.asked))
	}
}
