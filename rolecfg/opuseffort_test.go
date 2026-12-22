package rolecfg

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// The person (opus56-effort-medium, ask 1797946202603-0): every shipped Opus
// profile pins --effort medium at launch, so the level saved in one pane
// (Claude Code's modelSettings, /effort) no longer sets the whole team's.
// The other models keep their client's own level.
func TestShippedOpusProfilesPinMediumEffort(t *testing.T) {
	withLaunchDir(t, t.TempDir())
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"AGENT_LAUNCH_DRYRUN=1", "AGENTBUS_REPO=" + repoPath(t, "."), "HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
	effort := func(role string) string { // its launch's --effort, "" none
		t.Helper()
		var out, errw bytes.Buffer
		if err := Launch(m, role, "demo", env, &out, &errw, nil); err != nil {
			t.Fatalf("%s: %v (%s)", role, err, errw.String())
		}
		f := strings.Fields(out.String())
		if i := slices.Index(f, "--effort"); i >= 0 {
			return f[i+1]
		}
		return ""
	}
	opus := map[string]bool{}
	for _, role := range m.roleOrder {
		p, err := m.Resolve(role)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if p.Model == "opus" {
			want = "medium"
			opus[p.Profile] = true
		}
		if got := effort(role); got != want {
			t.Errorf("%s (%s, %s): --effort %q, want %q", role, p.Profile, p.Model, got, want)
		}
	}
	for _, p := range []string{"claude-opus", "claude-opus-fallback", "claude-opus-manual"} {
		if !opus[p] {
			t.Errorf("no role launched on %s", p)
		}
	}
}
