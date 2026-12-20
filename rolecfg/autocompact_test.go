package rolecfg

import (
	"os"
	"strings"
	"testing"
)

func TestParseAutoCompact(t *testing.T) {
	for _, c := range []struct {
		in     string
		tokens int
		auto   bool
		ok     bool
	}{
		{"auto", 0, true, true},
		{"AUTO", 0, true, true},
		{"1m", 1_000_000, false, true},
		{"1M", 1_000_000, false, true},
		{"400k", 400_000, false, true},
		{"100000", 100_000, false, true},
		{"250000", 250_000, false, true},
		{"2m", 2_000_000, false, true},
		{"99999", 0, false, false}, // under Claude Code's minimum
		{"99k", 0, false, false},
		{"0", 0, false, false},
		{"", 0, false, false},
		{"k", 0, false, false},
		{"-1m", 0, false, false},
		{"1.5m", 0, false, false},
		{"1g", 0, false, false},
		{"1m ; rm -rf", 0, false, false},
		{"200m", 0, false, false},                 // over the typo bound
		{"99999999999999999999", 0, false, false}, // no overflow
	} {
		n, auto, err := parseAutoCompact(c.in)
		if (err == nil) != c.ok || n != c.tokens || auto != c.auto {
			t.Errorf("parseAutoCompact(%q) = %d, %v, %v; want %d, %v, ok=%v", c.in, n, auto, err, c.tokens, c.auto, c.ok)
		}
	}
}

// A size sets Claude Code's window variable, in tokens, after the shell's;
// the command line is unchanged (no --autocompact: no flag to require of an
// older claude).
func TestLaunchSetsAutoCompactWindow(t *testing.T) {
	f := newLaunchFixture(t)
	for in, want := range map[string]string{"1m": "1000000", "400k": "400000", "250000": "250000"} {
		m := f.config("claude-code", "", "", "[profiles.main.options]\nautocompact = \""+in+"\"")
		if _, e, err := f.launch(m, "coder", autoCompactEnv+"=123456"); err != nil {
			t.Fatalf("%s: %v %s", in, err, e)
		}
		if v, _ := envOf(f.execEnv, autoCompactEnv); v != want {
			t.Fatalf("%s: %s=%q, want %q", in, autoCompactEnv, v, want)
		}
		if strings.Contains(strings.Join(f.execed, " "), "autocompact") {
			t.Fatalf("%s: the window went on the command line: %q", in, f.execed)
		}
	}
}

// "auto" hands the window back to Claude Code: an inherited variable would
// otherwise outrank its tuned window and a saved /autocompact.
func TestLaunchAutoCompactAutoClearsInherited(t *testing.T) {
	f := newLaunchFixture(t)
	m := f.config("claude-code", "", "", "[profiles.main.options]\nautocompact = \"auto\"")
	if _, e, err := f.launch(m, "coder", autoCompactEnv+"=1000000"); err != nil {
		t.Fatalf("%v %s", err, e)
	}
	if v, ok := envOf(f.execEnv, autoCompactEnv); ok {
		t.Fatalf("auto kept the inherited window: %q", v)
	}
}

// Without the option agent-bus decides nothing: the person's own variable
// passes, and none is invented.
func TestLaunchWithoutAutoCompactLeavesEnv(t *testing.T) {
	f := newLaunchFixture(t)
	m := f.config("claude-code", "", "", "")
	if _, e, err := f.launch(m, "coder"); err != nil {
		t.Fatalf("%v %s", err, e)
	}
	if v, ok := envOf(f.execEnv, autoCompactEnv); ok {
		t.Fatalf("no option, yet %s=%q", autoCompactEnv, v)
	}
	if _, e, err := f.launch(m, "coder", autoCompactEnv+"=300000"); err != nil {
		t.Fatalf("%v %s", err, e)
	}
	if v, _ := envOf(f.execEnv, autoCompactEnv); v != "300000" {
		t.Fatalf("the person's own window was not passed: %q", v)
	}
}

func TestAutoCompactManifestRefusals(t *testing.T) {
	head := "schema_version = 2\n[defaults]\nprofile = \"p\"\n[profiles.p]\n"
	role := "\n[roles.alpha]\ntier = \"boot\"\n"
	for _, c := range []struct{ name, profile, want string }{
		{"bad size", "client = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"opus\"\n[profiles.p.options]\npermission = \"auto\"\nautocompact = \"50k\"", "at least 100000"},
		{"not a string", "client = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"opus\"\n[profiles.p.options]\npermission = \"auto\"\nautocompact = 1000000", "autocompact"},
		{"twice", "client = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"opus\"\nenv_refs = { " + autoCompactEnv + " = \"MY_WINDOW\" }\n[profiles.p.options]\npermission = \"auto\"\nautocompact = \"1m\"", "twice"},
		// Claude Code's alone: another client's options refuse it.
		{"codex", "client = \"codex\"\nprovider = \"openai\"\nmodel = \"m\"\n[profiles.p.options]\nautocompact = \"1m\"", "unknown fields in Codex options: autocompact"},
		{"grok", "client = \"grok\"\nprovider = \"xai\"\nmodel = \"m\"\n[profiles.p.options]\nautocompact = \"1m\"", "unknown fields in Grok options: autocompact"},
		{"kimi", "client = \"kimi-cli\"\nprovider = \"moonshot\"\nmodel = \"m\"\n[profiles.p.options]\nautocompact = \"1m\"", "unknown fields in Kimi options: autocompact"},
		{"agy", "client = \"agy\"\nprovider = \"google\"\nmodel = \"m\"\n[profiles.p.options]\nautocompact = \"1m\"", "unknown fields in agy options: autocompact"},
	} {
		path := t.TempDir() + "/roles.toml"
		must(t, os.WriteFile(path, []byte(head+c.profile+role), 0o644))
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Load error %v, want one containing %q", c.name, err, c.want)
		}
	}
	// env_refs alone may still carry the person's window.
	path := t.TempDir() + "/roles.toml"
	must(t, os.WriteFile(path, []byte(head+"client = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"opus\"\nenv_refs = { "+autoCompactEnv+" = \"MY_WINDOW\" }\n[profiles.p.options]\npermission = \"auto\""+role), 0o644))
	if _, err := Load(path); err != nil {
		t.Fatalf("env_refs alone: %v", err)
	}
}
