package rolecfg

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// CodexRulesRoles reads the roles an existing rules file allows, whatever
// build wrote it (concierge-rules-s1): an upgrade leaves the old build's file
// in place until a rules role relaunches, so the CLI binds the names it
// lists, not only the manifest's rules roles. No file: none. A file that
// cannot be read or parsed: an error, never "none" (fail closed).
func TestCodexRulesRoles(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	path, err := CodexRulesPath(getenv, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := CodexRulesRoles(getenv, "demo"); err != nil || len(got) != 0 {
		t.Fatalf("no file: %v %v", got, err)
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	// The file an old build wrote while concierge counted (fallbacks).
	must(t, os.WriteFile(path, []byte(CodexRulesText("demo", demoBins, []string{"concierge", "reviewer-codex"})), 0o600))
	if got, err := CodexRulesRoles(getenv, "demo"); err != nil || !slices.Equal(got, []string{"concierge", "reviewer-codex"}) {
		t.Fatalf("old file: %v %v", got, err)
	}
	// The checked-in golden file too.
	golden, err := os.ReadFile("testdata/codex-rules-demo.rules")
	must(t, err)
	must(t, os.WriteFile(path, golden, 0o600))
	if got, err := CodexRulesRoles(getenv, "demo"); err != nil || !slices.Equal(got, []string{"reviewer-codex"}) {
		t.Fatalf("golden: %v %v", got, err)
	}
	// Another project's file is not this project's.
	if got, err := CodexRulesRoles(getenv, "other"); err != nil || len(got) != 0 {
		t.Fatalf("other project: %v %v", got, err)
	}
	for name, body := range map[string]string{
		"a pattern that is no list": "prefix_rule(\n    pattern = agentbus,\n)\n",
		"a role that is no name":    "prefix_rule(\n    pattern = [\"agentbus\", \"--project\", \"demo\", \"status\", \"A B\"],\n)\n",
		"no pattern at all":         "# emptied by hand\n",
		"another project's pattern": "prefix_rule(\n    pattern = [\"agentbus\", \"--project\", \"other\", \"status\", \"concierge\"],\n)\n",
	} {
		must(t, os.WriteFile(path, []byte(body), 0o600))
		if got, err := CodexRulesRoles(getenv, "demo"); err == nil {
			t.Errorf("%s: %v, no error", name, got)
		}
	}
	// A path that cannot be read (a folder in its place): an error.
	must(t, os.Remove(path))
	must(t, os.Mkdir(path, 0o700))
	if _, err := CodexRulesRoles(getenv, "demo"); err == nil {
		t.Error("unreadable: no error")
	}
	// No HOME and no CODEX_HOME: Codex has no rules folder either: none.
	if got, err := CodexRulesRoles(func(string) string { return "" }, "demo"); err != nil || len(got) != 0 {
		t.Fatalf("no home: %v %v", got, err)
	}
}
