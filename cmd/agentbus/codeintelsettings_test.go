package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/codeintel"
)

func codeIntelEnv(t *testing.T, body string) func(string) string {
	t.Helper()
	home := t.TempDir()
	if body != "" {
		dir := filepath.Join(home, ".config", "agentbus")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
}

// code-intel §9 (step 2): the relay's settings from the person's
// config.toml: the four limits of its backends, and the project's read-only
// roles (no rename). No file, or a value its rule refuses: the defaults.
func TestCodeIntelSettings(t *testing.T) {
	def := codeintel.Limits{IdleStop: 15 * time.Minute, Max: 2, Budget: 2 << 30, SoftOK: false}
	if got := codeIntelLimits(codeIntelEnv(t, "")); got != def {
		t.Errorf("defaults %+v", got)
	}
	if got := codeIntelReadOnly(codeIntelEnv(t, ""), "demo"); !slices.Equal(got, []string{"foureyes", "reviewer-codex"}) {
		t.Errorf("default read-only %v", got)
	}
	env := codeIntelEnv(t, "[code_intel]\nidle_stop = \"5m\"\nmax_backends = 3\nbackend_memory = \"512M\"\nsoft_memory_ok = true\nread_only_roles = [\"foureyes\"]\n\n[project.demo.code_intel]\nread_only_roles = []\n")
	if got := codeIntelLimits(env); got != (codeintel.Limits{IdleStop: 5 * time.Minute, Max: 3, Budget: 512 << 20, SoftOK: true}) {
		t.Errorf("set %+v", got)
	}
	if got := codeIntelReadOnly(env, "other"); !slices.Equal(got, []string{"foureyes"}) {
		t.Errorf("the machine's read-only %v", got)
	}
	if got := codeIntelReadOnly(env, "demo"); len(got) != 0 {
		t.Errorf("demo's empty list %v", got)
	}
	bad := codeIntelEnv(t, "[code_intel]\nidle_stop = \"0\"\nmax_backends = 0\nbackend_memory = \"off\"\nsoft_memory_ok = \"yes\"\n")
	if got := codeIntelLimits(bad); got != def {
		t.Errorf("refused values %+v", got)
	}
}
