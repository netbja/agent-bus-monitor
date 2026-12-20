package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// code-intel-busmon-toggle: code_intel.enabled and code_intel.roles are the
// person's to set from busmon's Shift+C (PersonEdit, board.wip_limit's rule),
// for the machine and per project; agentbus config set and unset (Set,
// Unset) still refuse them. read_only_roles stays the person's file alone.
func TestCodeIntelKeysArePersonEdit(t *testing.T) {
	for _, name := range []string{"code_intel.enabled", "code_intel.roles"} {
		k, ok := Lookup(name)
		if !ok || !k.PersonEdit || k.PersonOnly || !k.Project || !k.MachineOnly {
			t.Fatalf("%s: %+v", name, k)
		}
	}
	if k, _ := Lookup("code_intel.read_only_roles"); !k.PersonOnly || k.PersonEdit {
		t.Fatalf("code_intel.read_only_roles changed: %+v", k)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	for name, v := range map[string]any{"code_intel.enabled": true, "code_intel.roles": []string{"coder", "master"}} {
		want := name + ": the person's own setting: set it in busmon (Shift+C) or config.toml"
		if err := Set(path, name, v); err == nil || err.Error() != want {
			t.Errorf("Set %s: %v", name, err)
		}
		if err := Unset(path, name); err == nil || err.Error() != want {
			t.Errorf("Unset %s: %v", name, err)
		}
		if err := SetAsPerson(path, name, v); err != nil {
			t.Fatalf("SetAsPerson %s: %v", name, err)
		}
	}
	f := Load(path, "config.toml")
	if got := ProjectValue(f, nil, "demo", "code_intel.enabled").Value; got != true {
		t.Errorf("enabled read back: %v", got)
	}
	if got := ProjectValue(f, nil, "demo", "code_intel.roles").Value; got != "coder,master" {
		t.Errorf("roles read back: %v", got)
	}
}

// SetProjectAsPerson writes a Project key's [project.<p>] value, the one
// ProjectValue reads for that project alone; UnsetProjectAsPerson removes
// it, the machine's value applying again. Every other byte is kept.
func TestSetProjectAsPerson(t *testing.T) {
	path := writeConfig(t, "# mine\n[code_intel]\nenabled = false\n")
	if err := SetProjectAsPerson(path, "demo", "code_intel.enabled", true); err != nil {
		t.Fatal(err)
	}
	if err := SetProjectAsPerson(path, "demo", "code_intel.roles", []string{"coder"}); err != nil {
		t.Fatal(err)
	}
	f := Load(path, "config.toml")
	if len(f.Warnings) != 0 {
		t.Fatalf("warnings: %+v", f.Warnings)
	}
	for project, want := range map[string]bool{"demo": true, "other": false} {
		if got := ProjectValue(f, nil, project, "code_intel.enabled").Value; got != want {
			t.Errorf("%s enabled: %v, want %v", project, got, want)
		}
	}
	if r := ProjectValue(f, nil, "demo", "code_intel.roles"); r.Value != "coder" || !strings.Contains(r.Source, "[project.demo]") {
		t.Errorf("demo roles: %+v", r)
	}
	if r := ProjectValue(f, nil, "other", "code_intel.roles"); r.Source != "default" {
		t.Errorf("other roles: %+v", r)
	}
	text, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(text), "# mine\n[code_intel]\nenabled = false\n") {
		t.Fatalf("the machine's lines moved:\n%s", text)
	}
	// A second write replaces the project's line, never adds one.
	if err := SetProjectAsPerson(path, "demo", "code_intel.enabled", false); err != nil {
		t.Fatal(err)
	}
	text, _ = os.ReadFile(path)
	if n := strings.Count(string(text), "enabled = "); n != 2 {
		t.Fatalf("%d enabled lines, want 2:\n%s", n, text)
	}
	if got := ProjectValue(Load(path, "config.toml"), nil, "demo", "code_intel.enabled").Value; got != false {
		t.Fatalf("rewritten: %v", got)
	}
	if err := UnsetProjectAsPerson(path, "demo", "code_intel.enabled"); err != nil {
		t.Fatal(err)
	}
	f = Load(path, "config.toml")
	if r := ProjectValue(f, nil, "demo", "code_intel.enabled"); r.Source != "config.toml" || r.Value != false {
		t.Fatalf("after unset, the machine's applies: %+v", r)
	}
	if r := ProjectValue(f, nil, "demo", "code_intel.roles"); r.Value != "coder" {
		t.Fatalf("unset removed another key: %+v", r)
	}
	// A line the person wrote as a dotted key under [project.<p>] is the one
	// replaced.
	path = writeConfig(t, "[project.demo]\ncode_intel.enabled = false # mine\n")
	if err := SetProjectAsPerson(path, "demo", "code_intel.enabled", true); err != nil {
		t.Fatal(err)
	}
	text, _ = os.ReadFile(path)
	if string(text) != "[project.demo]\ncode_intel.enabled = true # mine\n" {
		t.Fatalf("dotted line not replaced in place:\n%s", text)
	}
}

// What SetProjectAsPerson and UnsetProjectAsPerson refuse, writing nothing:
// a key with no per-project value, a PersonOnly key, an unknown key, a bad
// project name, a value the key's rule refuses.
func TestSetProjectAsPersonRefuses(t *testing.T) {
	path := writeConfig(t, "# mine\n")
	for _, c := range []struct {
		project, name string
		v             any
		why           string
	}{
		{"demo", "display.theme", "dark", "has no per-project value"},
		{"demo", "code_intel.read_only_roles", []string{"coder"}, "edit config.toml yourself"},
		{"demo", "code_intel.enable", true, "not a setting"},
		{"Bad Name", "code_intel.enabled", true, "not a project name"},
		{"", "code_intel.enabled", true, "not a project name"},
		{"demo", "board.wip_limit", -1, "board.wip_limit"},
	} {
		if err := SetProjectAsPerson(path, c.project, c.name, c.v); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("SetProjectAsPerson(%q, %q): %v, want %q", c.project, c.name, err, c.why)
		}
		if c.why == c.name {
			continue // a value refusal: Unset takes no value
		}
		if err := UnsetProjectAsPerson(path, c.project, c.name); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("UnsetProjectAsPerson(%q, %q): %v, want %q", c.project, c.name, err, c.why)
		}
	}
	if text, _ := os.ReadFile(path); string(text) != "# mine\n" {
		t.Fatalf("a refusal wrote:\n%s", text)
	}
}

// An unknown key in a [project.<p>] table is said as unknown (the person's
// code_intel.enable, 2026-12-20), a known key with no per-project value as
// that.
func TestProjectTableWarnings(t *testing.T) {
	path := writeConfig(t, "[project.demo]\ncode_intel.enable = true\ndisplay.theme = \"dark\"\n")
	f := Load(path, "config.toml")
	got := map[string]string{}
	for _, w := range f.Warnings {
		got[w.Key] = w.Msg
	}
	if got["project.demo.code_intel.enable"] != "unknown key" {
		t.Errorf("unknown: %q", got["project.demo.code_intel.enable"])
	}
	if !strings.HasPrefix(got["project.demo.display.theme"], "has no per-project value") {
		t.Errorf("not per project: %q", got["project.demo.display.theme"])
	}
	if len(got) != 2 {
		t.Errorf("warnings: %+v", f.Warnings)
	}
}
