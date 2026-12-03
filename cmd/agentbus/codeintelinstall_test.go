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
}

func newInstallFix(t *testing.T) *installFix {
	return &installFix{home: t.TempDir(), env: map[string]string{}, tty: true, built: []byte("gopls-bytes")}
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

// An agent, or a process under one, is refused before anything is read;
// so is a run with no terminal (code-intel-3: the agent's ask is step 3b).
func TestCodeIntelInstallRefusals(t *testing.T) {
	for name, set := range map[string]func(*installFix){
		"an agent":       func(f *installFix) { f.env["AGENT_BUS_AGENT"] = "coder" },
		"under an agent": func(f *installFix) { f.anc = "coder" },
		"no terminal":    func(f *installFix) { f.tty = false },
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
// not; per pinned binary, ok, missing or wrong.
func TestDoctorCodeIntelSection(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "agentbus")
	os.MkdirAll(cfg, 0o700)
	os.WriteFile(filepath.Join(cfg, "config.toml"), []byte("[project.demo.code_intel]\nenabled = true\nroles = [\"coder\", \"foureyes\"]\n"), 0o600)
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	m, err := rolecfg.Load("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	pins, _ := codeintel.LoadPins()
	lines := doctorCodeIntelLines(m, getenv, "demo", "linux/amd64", "")
	text := strings.Join(lines, "\n")
	for _, want := range []string{"code-intel (demo):", "coder", "✓ active (claude-code)", "master", "✗ not in code_intel.roles", "✗ gopls " + pins.Find("gopls").Tag + " missing: run agentbus code-intel install"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	// Not enabled: one line says so, the binaries still checked.
	// roles doctor --agent master: that role alone.
	if text := strings.Join(doctorCodeIntelLines(m, getenv, "demo", "linux/amd64", "master"), "\n"); !strings.Contains(text, "master") || strings.Contains(text, "coder") {
		t.Errorf("filtered:\n%s", text)
	}
	lines = doctorCodeIntelLines(m, getenv, "other", "linux/amd64", "")
	if text := strings.Join(lines, "\n"); !strings.Contains(text, "code_intel.enabled is off for other") || !strings.Contains(text, "gopls") {
		t.Errorf("off:\n%s", text)
	}
}
