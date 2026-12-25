package main

import (
	"path/filepath"
	"slices"
	"testing"
)

// stranger-test: up tells bootstrap it runs it, so bootstrap does not tell the person to run
// agentbus up, which they just did.
func TestUpTellsBootstrapItRunsIt(t *testing.T) {
	cmd := bootstrapCommand("/r", []string{"recall", "demo"})
	if cmd.Path != filepath.Join("/r", "scripts", "bootstrap") || !slices.Equal(cmd.Args[1:], []string{"recall", "demo"}) {
		t.Fatalf("command %s %v", cmd.Path, cmd.Args)
	}
	if !slices.Contains(cmd.Env, upCallerEnv) {
		t.Fatalf("bootstrap's environment lacks %s", upCallerEnv)
	}
	if len(cmd.Env) < 2 {
		t.Fatalf("bootstrap's environment is only %v: the rest of up's was dropped", cmd.Env)
	}
}

// bootstrap's verbs are project names too: the project goes under an option, so
// that a project named new, recall or broker is no verb. A verb after it, start's
// new, is still one.
func TestBootstrapWordsNameTheProject(t *testing.T) {
	for _, c := range []struct{ args, want []string }{
		{[]string{"new", "/w", "--yes"}, []string{"--project", "new", "/w", "--yes"}},
		{[]string{"demo", "/w", "new", "--roles", "master"}, []string{"--project", "demo", "/w", "new", "--roles", "master"}},
	} {
		if got := bootstrapWords(c.args); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.args, got, c.want)
		}
	}
}
