package rolecfg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// delivery-base-ui §3: TemplateTeam renders the project's base as the person
// wrote it by hand (after working_dir, a blank line, [delivery], base), and
// "" renders no table: every template writer keeps the base.
func TestTemplateTeamKeepsTheBase(t *testing.T) {
	m, manifest := teamManifest(t)
	none := TemplateTeam(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", "", true, false, nil)
	if strings.Contains(none, "[delivery]") {
		t.Fatalf("no base, a table:\n%s", none)
	}
	got := TemplateTeam(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", "dev", true, false, nil)
	head := "name = \"demo\"\ndescription = \"Agent Bus team for demo\"\nworking_dir = \"/work\"\n\n[delivery]\nbase = \"dev\"\n\n[[tabs]]\n"
	if !strings.HasPrefix(got, head) {
		t.Fatalf("the person's layout:\n%s", got)
	}
	if strings.Replace(got, "\n[delivery]\nbase = \"dev\"\n", "", 1) != none {
		t.Fatalf("the base changed more than its table:\n%s\n---\n%s", got, none)
	}
	if Template(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", "dev", true, false) != got {
		t.Fatal("Template differs from TemplateTeam with no team")
	}
	path := filepath.Join(t.TempDir(), "demo.toml")
	if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := DeliveryBaseFile(path); err != nil || !ok || b != "dev" {
		t.Fatalf("read back %q %v %v", b, ok, err)
	}
}

// DeliveryBaseFile is DeliveryBase on a file: none for a missing file or no
// table, an error for one that does not decode or a base not a branch name.
func TestDeliveryBaseFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if b, ok, err := DeliveryBaseFile(filepath.Join(dir, "absent.toml")); err != nil || ok || b != "" {
		t.Fatalf("absent %q %v %v", b, ok, err)
	}
	if b, ok, err := DeliveryBaseFile(write("none.toml", "name = \"x\"\n")); err != nil || ok || b != "" {
		t.Fatalf("no table %q %v %v", b, ok, err)
	}
	if _, _, err := DeliveryBaseFile(write("bad.toml", "name = \n")); err == nil || !strings.Contains(err.Error(), "bad.toml") {
		t.Fatalf("undecodable: %v", err)
	}
	if _, _, err := DeliveryBaseFile(write("inv.toml", "[delivery]\nbase = \"a..b\"\n")); err == nil {
		t.Fatal("an invalid branch name")
	}
}

// [start] (onboarding-hardening §3.1) comes after [delivery] and before the
// tabs, auto as written; none without an answer, the template as before.
func TestTemplateStartTable(t *testing.T) {
	m, manifest := teamManifest(t)
	plain := TemplateTeam(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", "dev", true, false, nil)
	if got := TemplateStart(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", "dev", true, false, nil, StartTable{}); got != plain {
		t.Fatalf("no answer changed the template:\n%s", got)
	}
	for _, auto := range []bool{true, false} {
		got := TemplateStart(m, manifest, "demo", "/work", "/repo/scripts", "/repo", "charlie", "dev", true, false, nil, StartTable{Auto: &auto})
		want := strings.Replace(plain, "\n[[tabs]]", fmt.Sprintf("\n[start]\nauto = %t\n\n[[tabs]]", auto), 1)
		if got != want || !containsInOrder(got, "[delivery]", "[start]", "[[tabs]]") {
			t.Fatalf("auto %v:\n%s", auto, got)
		}
		path := filepath.Join(t.TempDir(), "demo.toml")
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		if st, err := StartFile(path); err != nil || st.Auto == nil || *st.Auto != auto {
			t.Fatalf("read back: %+v %v", st, err)
		}
	}
}
