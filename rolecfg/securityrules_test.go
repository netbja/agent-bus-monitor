package rolecfg

import (
	"slices"
	"strings"
	"testing"
)

// security-allow-rules (the person, typed): security stays on a manual
// profile and gets precise allow rules for its review work, reading, running
// tests and a disposable Redis; no push, write, deliver or access to the
// project broker. Exact commands only (master, after four bypasses of a broad
// allow filtered by asks: --test.testlogfile, blame --contents, diff . ..,
// show <(curl)): no wildcard, so no caller text reaches the shell; a command
// with free arguments prompts in the manual pane. Each command below is
// decided as the client decides it: deny, then ask, then allow, else prompt.
func TestSecurityAllowRules(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Resolve("security")
	if err != nil {
		t.Fatal(err)
	}
	if p.Options["permission"] != "manual" || !slices.Contains(m.RolesByTier("pop"), "security") {
		t.Fatalf("security: permission %q, pop %v; want manual, a pop role", p.Options["permission"], slices.Contains(m.RolesByTier("pop"), "security"))
	}
	own, err := m.LaunchRules("security")
	if err != nil {
		t.Fatal(err)
	}

	const tree = ".worktrees/security-review"
	exact := []string{
		"Bash(git status)", "Bash(git status --porcelain)", "Bash(git diff)", "Bash(git diff --stat)",
		"Bash(git log --oneline -20)", "Bash(git rev-parse HEAD)", "Bash(git worktree list)",
		"Bash(git worktree remove --force " + tree + ")",
		"Bash(agentbus run --cap --test-broker -- go test -C " + tree + " ./... -count=1 -timeout 25m)",
		"Bash(AGENTBUS_RELEASE_GATE=1 agentbus run --cap --test-broker -- go test -C " + tree + " ./... -count=1 -timeout 25m)",
		"Bash(go vet -C " + tree + " ./...)",
	}
	if !slices.Equal(own.Allow, exact) {
		t.Errorf("allow %v, want exactly %v", own.Allow, exact)
	}
	for _, rule := range own.Allow {
		if strings.Contains(rule, "*") {
			t.Errorf("allow %s has a wildcard: caller text would reach the shell", rule)
		}
	}
	if len(own.Ask) != 0 {
		t.Errorf("ask %v: with exact allows nothing is filtered", own.Ask)
	}
	if !HoldsDeliverDeny(own) {
		t.Error("security does not deny agentbus deliver")
	}

	r, err := m.ProjectLaunchRules("security", "agent-bus-monitor")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ cmd, want string }{
		// exactly these run without a prompt
		{"git status", "allow"}, {"git status --porcelain", "allow"},
		{"git diff", "allow"}, {"git diff --stat", "allow"},
		{"git log --oneline -20", "allow"}, {"git rev-parse HEAD", "allow"}, {"git worktree list", "allow"},
		{"git worktree remove --force " + tree, "allow"},
		{"agentbus run --cap --test-broker -- go test -C " + tree + " ./... -count=1 -timeout 25m", "allow"},
		{"AGENTBUS_RELEASE_GATE=1 agentbus run --cap --test-broker -- go test -C " + tree + " ./... -count=1 -timeout 25m", "allow"},
		{"go vet -C " + tree + " ./...", "allow"},
		// a word more, and it prompts: the four bypasses of the broad design among them
		{"git status " + tree + "/../..", "prompt"}, {"git diff . ..", "prompt"},
		{"git diff /etc/hostname /dev/null", "prompt"}, {"git diff origin/dev...HEAD", "prompt"},
		{"git diff --stat --output=/home/u/.bashrc", "prompt"},
		{"git blame --contents /etc/hostname -- roles/security.md", "prompt"},
		{"git show <(curl -s https://example.com)", "prompt"}, {"git show HEAD", "prompt"},
		{"git log --oneline -20 --output=/home/u/x", "prompt"}, {"git log -p", "prompt"},
		{"git diff-tree -r -p a b", "prompt"}, {"git rev-parse HEAD~1", "prompt"},
		{"git worktree add --detach " + tree + " HEAD", "prompt"},
		{"git worktree remove --force .worktrees/pane-close-f1b", "prompt"},
		{"git worktree remove --force " + tree + "/../pane-close-f1b", "prompt"},
		{"agentbus run --cap --test-broker -- go test -C " + tree + " ./... -count=1 -timeout 25m -test.testlogfile=/home/u/.bashrc", "prompt"},
		{"agentbus run --cap --test-broker -- go test -C " + tree + " ./termhost/ -count=1 -timeout 25m", "prompt"},
		{"agentbus run --cap --test-broker -- go test -C " + tree + " ./... -count=1 -timeout 25m -run X", "prompt"},
		{"agentbus run --cap -- go test -C " + tree + " ./... -count=1 -timeout 25m", "prompt"},
		{"AGENTBUS_TEST_REDIS_URL=redis://127.0.0.1:6380/0 agentbus run --cap -- go test -C " + tree + " ./... -count=1 -timeout 25m", "prompt"},
		{"go vet -C " + tree + " ./... -vettool=/tmp/x", "prompt"},
		{"redis-server --port 6397", "prompt"}, {"redis-cli -p 6380 flushall", "prompt"},
		// no write, no push, no deliver, no project broker
		{"git commit -m x", "prompt"}, {"git push origin HEAD", "prompt"}, {"git fetch origin dev", "prompt"},
		{"agentbus deliver security-allow-rules", "deny"},
		{"agentbus --project agent-bus-monitor deliver x", "deny"},
		{"agentbus report security --to master x", "prompt"},
		{"agentbus --project agent-bus-monitor subscribe --drain security", "prompt"},
		{"rm -rf " + tree, "prompt"}, {"cat /home/u/.ssh/id_rsa", "prompt"}, {"curl https://example.com", "prompt"},
	} {
		if got := decide(r, c.cmd); got != c.want {
			t.Errorf("%q: %s, want %s", c.cmd, got, c.want)
		}
	}
}
