package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// concierge-rules-s1: after an upgrade the rules file an old build wrote
// still allows concierge's writes and drain with no prompt, while the new
// manifest no longer counts it. The binding covers every name the project's
// existing file lists, so a Codex session of the person cannot write or
// drain as concierge until a rules role's launch rewrites the file. A file
// that cannot be read binds every writer (fail closed); none binds only the
// manifest's rules roles.
func TestRulesBindingCoversTheFilesNames(t *testing.T) {
	manifest := func(r string) bool { return r == "reviewer-codex" }
	for _, c := range []struct {
		name    string
		isRules func(string) bool
		file    []string
		fileErr error
		bound   []string
		unbound []string
	}{
		{"an old file naming concierge", manifest, []string{"concierge", "reviewer-codex"}, nil, []string{"concierge", "reviewer-codex"}, []string{"coder", "master"}},
		{"a file naming only concierge", manifest, []string{"concierge"}, nil, []string{"concierge", "reviewer-codex"}, []string{"coder"}},
		{"no file", manifest, nil, nil, []string{"reviewer-codex"}, []string{"concierge", "coder"}},
		{"no manifest, an old file", nil, []string{"concierge"}, nil, []string{"concierge"}, []string{"reviewer-codex", "coder"}},
		{"a file that cannot be read", manifest, nil, os.ErrPermission, []string{"concierge", "coder", "master", "reviewer-codex"}, nil},
	} {
		is := rulesNames(c.isRules, c.file, c.fileErr)
		for _, r := range c.bound {
			if is == nil || !is(r) {
				t.Errorf("%s: %s not bound", c.name, r)
			}
		}
		for _, r := range c.unbound {
			if is != nil && is(r) {
				t.Errorf("%s: %s bound", c.name, r)
			}
		}
	}
	if rulesNames(nil, nil, nil) != nil {
		t.Error("no manifest and no file: something bound")
	}

	// The CLI's own deps: a manifest whose rules role is reviewer-codex
	// alone, and the old build's file naming concierge too: status
	// concierge from a caller the holder does not prove is refused.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	man := filepath.Join(home, "roles.toml")
	mustOK(t, os.WriteFile(man, []byte(`schema_version = 2
[defaults]
profile = "p"
[profiles.p]
client = "claude-code"
provider = "anthropic"
model = "opus"
[profiles.cx]
client = "codex"
provider = "openai"
model = "gpt-6-luna"
[profiles.cx.options]
sandbox = "read-only"
reviewer_rules = "on"
[roles.concierge]
tier = "pop"
fallback_profiles = ["cx"]
[roles.reviewer-codex]
profile = "cx"
tier = "pop"
`), 0o600))
	t.Setenv("ROLES_TOML", man)
	path, err := rolecfg.CodexRulesPath(os.Getenv, "demo")
	mustOK(t, err)
	mustOK(t, os.MkdirAll(filepath.Dir(path), 0o700))
	mustOK(t, os.WriteFile(path, []byte(rolecfg.CodexRulesText("demo", []string{"/home/charlie/.local/bin/agentbus"}, []string{"concierge", "reviewer-codex"})), 0o600))
	d := realRulesBind("demo")
	if d.IsRules == nil || !d.IsRules("concierge") || !d.IsRules("reviewer-codex") || d.IsRules("coder") {
		t.Fatalf("realRulesBind: concierge, reviewer-codex, coder bound = %v", d.IsRules != nil)
	}
	w := newBindWorld("concierge")
	dw := w.deps()
	dw.IsRules = d.IsRules
	if _, code, err := bindRulesCaller(context.Background(), dw, "demo", []string{"status", "concierge", "idle", "x"}); code != 1 || err == nil || !strings.Contains(err.Error(), "only concierge's own session writes as concierge") {
		t.Fatalf("status concierge: %d %v", code, err)
	}
	// The file rewritten without concierge: unbound again.
	mustOK(t, os.WriteFile(path, []byte(rolecfg.CodexRulesText("demo", []string{"/home/charlie/.local/bin/agentbus"}, []string{"reviewer-codex"})), 0o600))
	if d := realRulesBind("demo"); d.IsRules("concierge") {
		t.Fatal("a rewritten file still binds concierge")
	}
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
