package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// code-intel §9 (step 2): the person's settings for code intelligence. No
// agent can raise any of them: each is PersonOnly (config.toml only, no env
// variable, Set and Unset refuse it). enabled, roles and read_only_roles
// have a value per project. There is no code_intel.servers: the server
// table is code, changed by a reviewed PR.
func TestCodeIntelKeys(t *testing.T) {
	for _, c := range []struct {
		name    string
		kind    Kind
		def     any
		project bool
		applies Applies
		good    []any
		bad     []any
	}{
		{"code_intel.enabled", Bool, false, true, AppliesAgent, []any{true, false}, []any{"yes", int64(1)}},
		{"code_intel.roles", String, "coder,coder2,foureyes,reviewer-codex", true, AppliesAgent,
			[]any{[]any{"coder"}, []any{}}, []any{"coder", []any{"Coder"}, []any{"coder", "coder"}, []any{int64(1)}}},
		{"code_intel.read_only_roles", String, "foureyes,reviewer-codex", true, AppliesAgent,
			[]any{[]any{"foureyes"}, []any{}}, []any{"foureyes", []any{"a b"}}},
		{"code_intel.idle_stop", Duration, 15 * time.Minute, false, AppliesLive, []any{"5m", "1h"}, []any{"0", "-1m", "soon", int64(5)}},
		{"code_intel.max_backends", Int, 2, false, AppliesLive, []any{int64(1), int64(4)}, []any{int64(0), int64(-1), "2"}},
		{"code_intel.backend_memory", String, "2G", false, AppliesLive, []any{"2G", "512M", "1.5G"}, []any{"off", "2GB", "10%", int64(2)}},
		{"code_intel.soft_memory_ok", Bool, false, false, AppliesLive, []any{true}, []any{"true"}},
	} {
		// The person sets these two from busmon (code-intel-busmon-toggle);
		// the rest stay the person's file alone.
		personEdit := map[string]bool{"code_intel.enabled": true, "code_intel.roles": true}
		k, ok := Lookup(c.name)
		if !ok {
			t.Errorf("%s is not a key", c.name)
			continue
		}
		if k.Kind != c.kind || k.Default != c.def || k.Project != c.project || k.PersonOnly == personEdit[c.name] || k.PersonEdit != personEdit[c.name] || !k.MachineOnly || k.Env != "" || k.ProjectOnly {
			t.Errorf("%s: %+v", c.name, k)
		}
		if a := k.Applies(); a != c.applies {
			t.Errorf("%s applies %v, want %v", c.name, a, c.applies)
		}
		if g := k.Group(); g != GroupServices {
			t.Errorf("%s group %v", c.name, g)
		}
		for _, v := range c.good {
			if _, why := k.file(v); why != "" {
				t.Errorf("%s: %v refused: %s", c.name, v, why)
			}
		}
		for _, v := range c.bad {
			if _, why := k.file(v); why == "" {
				t.Errorf("%s: %v accepted", c.name, v)
			}
		}
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := Set(path, c.name, c.good[0]); err == nil {
			t.Errorf("%s: Set wrote it", c.name)
		}
	}
	if _, ok := Lookup("code_intel.servers"); ok {
		t.Error("code_intel.servers is a setting: the server table is code, changed by a reviewed PR")
	}
}

// A project's value wins over the machine's; a value the rule refuses is
// skipped, never used.
func TestCodeIntelProjectValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[code_intel]\nenabled = true\nroles = [\"coder\"]\n\n[project.demo.code_intel]\nenabled = false\n\n[project.other.code_intel]\nroles = [\"Bad Name\"]\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	f := Load(path, "config.toml")
	if v := ProjectValue(f, nil, "demo", "code_intel.enabled").Value; v != false {
		t.Errorf("demo enabled %v", v)
	}
	if v := ProjectValue(f, nil, "x", "code_intel.enabled").Value; v != true {
		t.Errorf("machine enabled %v", v)
	}
	if v := ProjectValue(f, nil, "other", "code_intel.roles").Value; v != "coder" {
		t.Errorf("a refused project value: %v", v)
	}
}
