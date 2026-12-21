package rolecfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// claude-bp §7: a Claude profile's sandbox = true (off by default) renders,
// in the launch's --settings, sandbox.enabled, failIfUnavailable true,
// allowUnsandboxedCommands false, autoAllowBashIfSandboxed false, and no excludedCommands.

func settingsArg(t *testing.T, argv []string) map[string]any {
	t.Helper()
	i := slices.Index(argv, "--settings")
	if i < 0 || i+1 >= len(argv) {
		t.Fatalf("no --settings in %q", argv)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(argv[i+1]), &v); err != nil {
		t.Fatalf("--settings is not JSON: %v", err)
	}
	return v
}

func TestClaudeSandboxOptionRendersSettings(t *testing.T) {
	f := newLaunchFixture(t)
	m := f.config("claude-code", "", "", "[profiles.main.options]\npermission = \"auto\"\nsandbox = true")
	if _, _, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err)
	}
	s := settingsArg(t, f.execed)
	sb, ok := s["sandbox"].(map[string]any)
	if !ok {
		t.Fatalf("no sandbox object: %v", s)
	}
	// autoAllowBashIfSandboxed written false: its default was true before
	// Claude Code 2.1.324 (foureyes r1 nit).
	if len(sb) != 4 || sb["enabled"] != true || sb["failIfUnavailable"] != true || sb["allowUnsandboxedCommands"] != false || sb["autoAllowBashIfSandboxed"] != false {
		t.Fatalf("sandbox = %v, want exactly enabled, failIfUnavailable true, allowUnsandboxedCommands false, autoAllowBashIfSandboxed false", sb)
	}
	if _, has := sb["excludedCommands"]; has {
		t.Fatalf("excludedCommands set: %v", sb)
	}

	// Off: false, or absent (the default), renders no sandbox key.
	for _, opt := range []string{"sandbox = false", ""} {
		m = f.config("claude-code", "", "", "[profiles.main.options]\npermission = \"auto\"\n"+opt)
		if _, _, err := f.launch(m, "coder"); err != nil {
			t.Fatal(err)
		}
		if _, has := settingsArg(t, f.execed)["sandbox"]; has {
			t.Fatalf("%q rendered a sandbox", opt)
		}
	}
}

func TestClaudeSandboxOptionMustBeABool(t *testing.T) {
	f := newLaunchFixture(t)
	body := "schema_version = 2\n[defaults]\nprofile = \"main\"\n[profiles.main]\nclient = \"claude-code\"\nprovider = \"p\"\nmodel = \"m\"\n" +
		"[profiles.main.options]\npermission = \"auto\"\nsandbox = \"yes\"\n[roles.coder]\ntier = \"boot\"\nskills = [\"test-skill\"]\n"
	must(t, os.WriteFile(f.manifest, []byte(body), 0o644))
	m, err := Load(f.manifest)
	if err == nil {
		_, err = m.Resolve("coder")
	}
	if err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatalf("sandbox = \"yes\": %v, want a refusal naming sandbox", err)
	}
}

// The golden of the settings JSON with and without the option.
func TestClaudeSandboxSettingsGolden(t *testing.T) {
	hooks := claudeHooks{Resume: "resume", TurnEnd: "end", TurnStart: "start", Stop: "stop"} // fixed: no host path in a golden
	for name, sandbox := range map[string]bool{"settings-sandbox.golden": true, "settings-nosandbox.golden": false} {
		s, err := settingsJSON(ToolRules{Allow: []string{"Bash(go test *)"}}, hooks, sandbox)
		must(t, err)
		path := filepath.Join("testdata", "launch", name)
		if os.Getenv("UPDATE_SANDBOX_GOLDEN") == "1" {
			must(t, os.WriteFile(path, []byte(s+"\n"), 0o644))
		}
		want := strings.TrimSuffix(string(mustRead(t, path)), "\n")
		if s != want {
			t.Fatalf("%s:\ngot  %s\nwant %s", name, s, want)
		}
	}
}
