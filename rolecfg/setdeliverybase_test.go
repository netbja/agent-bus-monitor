package rolecfg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// reviewer-codex on r1: every template writer takes the projects directory's
// lock. WriteTemplate renders with the base the file holds under that lock,
// so a base set before it is kept; a plan made before it is refused at its
// apply (the bytes changed), never written over the new tabs; and it waits
// while the lock is held.
func TestWriteTemplateUnderTheLock(t *testing.T) {
	env, dir := projectsEnv(t)
	path := filepath.Join(dir, "demo.toml")
	render := func(tab string) func(TemplateKept) (string, error) {
		return func(k TemplateKept) (string, error) {
			s := "name = \"demo\"\nworking_dir = \"/w\"\n"
			if k.Base != "" {
				s += "\n[delivery]\nbase = \"" + k.Base + "\"\n"
			}
			return s + k.Start.text() + "\n[[tabs]]\nname = \"" + tab + "\"\ncommand = \"x\"\n", nil
		}
	}
	if err := WriteTemplate(path, render("coder")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	if _, err := SetDeliveryBase(env, "demo", "dev"); err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplate(path, render("foureyes")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); !strings.Contains(got, "base = \"dev\"") || !strings.Contains(got, "\"foureyes\"") {
		t.Fatalf("a team change after the base:\n%s", got)
	}
	// [start] is kept as the base is (onboarding-hardening §3.1): a rewrite
	// of the team never drops the person's auto answer.
	off := false
	if err := WriteTemplate(path, func(k TemplateKept) (string, error) {
		k.Start = StartTable{Auto: &off}
		return render("foureyes")(k)
	}); err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplate(path, render("coder")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); !strings.Contains(got, "\n[start]\nauto = false\n") || !strings.Contains(got, "base = \"dev\"") {
		t.Fatalf("a team change after [start]:\n%s", got)
	}
	plan, err := PlanDeliveryBase(env, "demo", "develop")
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplate(path, render("security")); err != nil {
		t.Fatal(err)
	}
	if err := ApplyDeliveryBase(plan); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a plan older than the team change: %v", err)
	}
	if got := readFile(t, path); !strings.Contains(got, "\"security\"") || !strings.Contains(got, "base = \"dev\"") {
		t.Fatalf("lost:\n%s", got)
	}
	unlock, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- WriteTemplate(path, render("docs")) }()
	select {
	case err := <-done:
		t.Fatalf("wrote while the lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil || !strings.Contains(readFile(t, path), "\"docs\"") {
		t.Fatalf("after the unlock: %v", err)
	}
	// A render that fails writes nothing; a base that does not decode is never dropped.
	before := readFile(t, path)
	if err := WriteTemplate(path, func(TemplateKept) (string, error) { return "", errors.New("no") }); err == nil || readFile(t, path) != before {
		t.Fatal("a failed render wrote")
	}
	if err := os.WriteFile(path, []byte("[delivery]\nbase = \"a..b\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplate(path, render("x")); err == nil || readFile(t, path) != "[delivery]\nbase = \"a..b\"\n" {
		t.Fatalf("an unreadable base dropped: %v", err)
	}
}

// ApplyDeliveryBase waits for the projects dir's lock too, its link's
// directory aside: the check and the rename happen with no other writer in
// between.
func TestApplyDeliveryBaseWaitsForTheLock(t *testing.T) {
	env, dir := projectsEnv(t)
	target := filepath.Join(t.TempDir(), "demo.toml")
	if err := os.WriteFile(target, []byte("name = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "demo.toml")); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanDeliveryBase(env, "demo", "dev")
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- ApplyDeliveryBase(plan) }()
	select {
	case err := <-done:
		t.Fatalf("applied while the lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil || !strings.Contains(readFile(t, target), "base = \"dev\"") {
		t.Fatalf("after the unlock: %v", err)
	}
}

// CreateTemplate never replaces: a file that is there, or that an editor saves
// after every check, just before the publication, stays as it is, and a link is
// not followed. No temporary file is left.
func TestCreateTemplateNeverReplaces(t *testing.T) {
	const theirs = "# theirs\n"
	ours := func() (string, error) { return "name = \"shop\"\n", nil }
	for name, c := range map[string]struct {
		before func(path string) // before CreateTemplate
		render func(path string) // during it, its last step before the publication
	}{
		"there before":      {before: func(p string) { must(t, os.WriteFile(p, []byte(theirs), 0o644)) }},
		"saved at the end":  {render: func(p string) { must(t, os.WriteFile(p, []byte(theirs), 0o644)) }},
		"a link to nothing": {before: func(p string) { must(t, os.Symlink(p+".target", p)) }},
		"a link at the end": {render: func(p string) { must(t, os.Symlink(p+".target", p)) }},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "shop.toml")
		if c.before != nil {
			c.before(path)
		}
		err := CreateTemplate(path, func() (string, error) {
			if c.render != nil {
				c.render(path)
			}
			return ours()
		})
		if !errors.Is(err, os.ErrExist) {
			t.Errorf("%s: %v, want ErrExist", name, err)
		}
		if strings.HasPrefix(name, "a link") {
			if _, err := os.Lstat(path + ".target"); !os.IsNotExist(err) {
				t.Errorf("%s: written through the link: %v", name, err)
			}
		} else if got := readFile(t, path); got != theirs {
			t.Errorf("%s: became %q", name, got)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, ".shop.toml.*")); len(left) != 0 {
			t.Errorf("%s: left %q", name, left)
		}
	}

	dir := filepath.Join(t.TempDir(), "projects") // made when missing
	path := filepath.Join(dir, "shop.toml")
	if err := CreateTemplate(path, func() (string, error) { return "", errors.New("no") }); err == nil {
		t.Error("a render that fails: no error")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("a render that fails left a file: %v", err)
	}
	must(t, CreateTemplate(path, ours))
	st, err := os.Stat(path)
	must(t, err)
	if got := readFile(t, path); got != "name = \"shop\"\n" || st.Mode().Perm() != 0o644 {
		t.Errorf("wrote %q, mode %v", got, st.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".shop.toml.*")); len(left) != 0 {
		t.Errorf("left %q", left)
	}
}
