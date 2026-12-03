package rolecfg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// projectsEnv is an env whose projects directory is a fresh temp dir.
func projectsEnv(t *testing.T) (func(string) string, string) {
	t.Helper()
	dir := t.TempDir()
	return func(k string) string {
		if k == "AGENTBUS_PROJECTS_DIR" {
			return dir
		}
		return ""
	}, dir
}

func writeTemplate(t *testing.T, dir, project, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, project+".toml")
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// delivery-base-ui §3: an unedited template (what regenerate writes) set to a
// base is that regeneration with the base, byte for byte, and unset is the
// regeneration without it; the old base comes back, .prev holds the old bytes,
// and the file keeps its mode.
func TestSetDeliveryBaseUneditedTemplate(t *testing.T) {
	m, manifest := teamManifest(t)
	env, dir := projectsEnv(t)
	gen := func(base string) string {
		return TemplateTeam(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", base, true, false, nil)
	}
	p := writeTemplate(t, dir, "demo", gen(""), 0o640)
	old, err := SetDeliveryBase(env, "demo", "dev")
	if err != nil || old != "" {
		t.Fatalf("set: %q %v", old, err)
	}
	if got := readFile(t, p); got != gen("dev") {
		t.Fatalf("not the regeneration with dev:\n%s", got)
	}
	if readFile(t, p+".prev") != gen("") {
		t.Fatal(".prev is not the old bytes")
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	if old, err = SetDeliveryBase(env, "demo", "develop"); err != nil || old != "dev" || readFile(t, p) != gen("develop") {
		t.Fatalf("replace: %q %v\n%s", old, err, readFile(t, p))
	}
	if readFile(t, p+".prev") != gen("dev") {
		t.Fatal(".prev is not the last write's old bytes")
	}
	if old, err = SetDeliveryBase(env, "demo", ""); err != nil || old != "develop" || readFile(t, p) != gen("") {
		t.Fatalf("unset: %q %v\n%s", old, err, readFile(t, p))
	}
	if b, ok, err := DeliveryBase(env, "demo"); err != nil || ok || b != "" {
		t.Fatalf("read back after unset: %q %v %v", b, ok, err)
	}
}

// A hand-edited template gets a line edit: the base line replaced in place,
// or the table inserted after the top-level keys, before the first table;
// every other byte stays (its comments, its spacing).
func TestSetDeliveryBaseHandEdited(t *testing.T) {
	env, dir := projectsEnv(t)
	body := "# my team\nname = \"demo\"   # mine\nworking_dir = \"/w\"\n\n# tabs below\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"
	p := writeTemplate(t, dir, "demo", body, 0o600)
	if _, err := SetDeliveryBase(env, "demo", "dev"); err != nil {
		t.Fatal(err)
	}
	want := "# my team\nname = \"demo\"   # mine\nworking_dir = \"/w\"\n\n[delivery]\nbase = \"dev\"\n\n# tabs below\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"
	if got := readFile(t, p); got != want {
		t.Fatalf("insert:\n%q\nwant\n%q", got, want)
	}
	// A table the person placed elsewhere, with a comment on its line: only the base line changes.
	body = "name = \"demo\"\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n\n[delivery]\n# chosen 2026\nbase = 'main'  # was\nother = 1\n"
	writeTemplate(t, dir, "demo", body, 0o600)
	if old, err := SetDeliveryBase(env, "demo", "dev"); err != nil || old != "main" {
		t.Fatalf("%q %v", old, err)
	}
	if got := readFile(t, p); got != strings.Replace(body, "base = 'main'  # was", "base = \"dev\"", 1) {
		t.Fatalf("replace:\n%s", got)
	}
	if readFile(t, p+".prev") != body {
		t.Fatal(".prev")
	}
	// Unset keeps a table that holds other keys, and drops one left empty.
	if _, err := SetDeliveryBase(env, "demo", ""); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, p); got != strings.Replace(body, "base = 'main'  # was\n", "", 1) {
		t.Fatalf("unset with another key:\n%s", got)
	}
	// No top-level key at all: the table goes first.
	writeTemplate(t, dir, "demo", "[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n", 0o600)
	if _, err := SetDeliveryBase(env, "demo", "dev"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, p); got != "[delivery]\nbase = \"dev\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n" {
		t.Fatalf("no top-level key:\n%q", got)
	}
}

// Each refusal writes nothing: no template, a name that is not a branch, a
// template that does not decode, a base not held as a [delivery] line, and a
// result that does not read back right.
func TestSetDeliveryBaseRefusals(t *testing.T) {
	env, dir := projectsEnv(t)
	if _, err := SetDeliveryBase(env, "demo", "dev"); err == nil {
		t.Fatal("no template")
	}
	if _, err := os.Stat(filepath.Join(dir, "demo.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a template was created")
	}
	good := "name = \"demo\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"
	for name, c := range map[string]struct{ body, base string }{
		"invalid name":    {good, "a..b"},
		"HEAD":            {good, "HEAD"},
		"undecodable":     {"name = \n", "dev"},
		"dotted key":      {"name = \"demo\"\ndelivery.base = \"main\"\n", "dev"},
		"inline table":    {"name = \"demo\"\ndelivery = { base = \"main\" }\n", "dev"},
		"invalid project": {good, "dev"},
	} {
		project := "demo"
		if name == "invalid project" {
			project = "../demo"
		}
		p := writeTemplate(t, dir, "demo", c.body, 0o600)
		os.Remove(p + ".prev")
		if _, err := SetDeliveryBase(env, project, c.base); err == nil {
			t.Errorf("%s: no refusal", name)
		}
		if readFile(t, p) != c.body {
			t.Errorf("%s: written", name)
		}
		if _, err := os.Stat(p + ".prev"); err == nil {
			t.Errorf("%s: .prev written", name)
		}
	}
	// A read-back mismatch: the edit is forced to touch a tab.
	p := writeTemplate(t, dir, "demo", good, 0o600)
	defer func(f func([]byte, string) ([]byte, error)) { editDeliveryBase = f }(editDeliveryBase)
	editDeliveryBase = func(b []byte, base string) ([]byte, error) {
		return []byte(strings.Replace(string(b), "command = \"x\"", "command = \"y\"", 1) + "\n[delivery]\nbase = \"" + base + "\"\n"), nil
	}
	if _, err := SetDeliveryBase(env, "demo", "dev"); err == nil || !strings.Contains(err.Error(), "read back") {
		t.Fatalf("a tab changed: %v", err)
	}
	editDeliveryBase = func(b []byte, base string) ([]byte, error) { return b, nil }
	if _, err := SetDeliveryBase(env, "demo", "dev"); err == nil || !strings.Contains(err.Error(), "read back") {
		t.Fatalf("the base not set: %v", err)
	}
	if readFile(t, p) != good {
		t.Fatal("written on a read-back mismatch")
	}
}

// PlanDeliveryBase shows the diff before any write; ApplyDeliveryBase writes
// that plan only while the template is still the bytes it was planned on.
func TestPlanAndApplyDeliveryBase(t *testing.T) {
	env, dir := projectsEnv(t)
	body := "name = \"demo\"\nworking_dir = \"/w\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"
	p := writeTemplate(t, dir, "demo", body, 0o600)
	plan, err := PlanDeliveryBase(env, "demo", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Old != "" || plan.New != "dev" || plan.Path != p {
		t.Fatalf("%+v", plan)
	}
	if d := plan.Diff(); !strings.Contains(d, "+[delivery]\n") || !strings.Contains(d, "+base = \"dev\"\n") || strings.Contains(d, "-") && strings.Contains(d, "\n-") {
		t.Fatalf("diff:\n%s", d)
	}
	if readFile(t, p) != body {
		t.Fatal("planning wrote")
	}
	writeTemplate(t, dir, "demo", body+"# touched\n", 0o600)
	if err := ApplyDeliveryBase(plan); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a template changed since the plan: %v", err)
	}
	writeTemplate(t, dir, "demo", body, 0o600)
	if err := ApplyDeliveryBase(plan); err != nil {
		t.Fatal(err)
	}
	if b, ok, _ := DeliveryBase(env, "demo"); !ok || b != "dev" {
		t.Fatalf("applied: %q", b)
	}
	same, err := PlanDeliveryBase(env, "demo", "dev")
	if err != nil || same.Changes() {
		t.Fatalf("the same base again is no change: %+v %v", same, err)
	}
}

// A template that is a symbolic link (a dotfiles checkout): its target is
// written and the link stays a link.
func TestSetDeliveryBaseThroughALink(t *testing.T) {
	env, dir := projectsEnv(t)
	target := filepath.Join(t.TempDir(), "demo.toml")
	body := "name = \"demo\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "demo.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := SetDeliveryBase(env, "demo", "dev"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", fi, err)
	}
	if !strings.Contains(readFile(t, target), "[delivery]\nbase = \"dev\"\n") || readFile(t, target+".prev") != body {
		t.Fatalf("target:\n%s", readFile(t, target))
	}
}
