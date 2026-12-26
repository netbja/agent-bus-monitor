package rolecfg

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// security-auto (the person, bus 1797194747240-0: "oui sécurity en mode
// auto"): security runs on the auto profile, claude-opus. Before it,
// security-allow-rules (the person, typed) kept it on a manual
// profile; its precise allow rules for its review work, reading, running
// tests and a disposable Redis; no push, write, deliver or access to the
// project broker. Exact commands only (master, after four bypasses of a broad
// allow filtered by asks: --test.testlogfile, blame --contents, diff . ..,
// show <(curl)): no wildcard, so no caller text reaches the shell, but for
// its own status (status-allow-wildcard, master), whose text is free by
// design and reaches no command; a command with free arguments has no
// allow, and the client's auto mode decides it. Each command below is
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
	if p.Options["permission"] != "auto" || !slices.Contains(m.RolesByTier("pop"), "security") {
		t.Fatalf("security: permission %q, pop %v; want auto (security-auto), a pop role", p.Options["permission"], slices.Contains(m.RolesByTier("pop"), "security"))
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
		// security-boot-prompt: its boot reads, the exact commands roles/security.md gives
		"Bash(agentbus request)", "Bash(agentbus board)",
		// security-boot-allow (master): a wake's drain and its open challenges, exact
		"Bash(agentbus subscribe --drain security)", "Bash(agentbus gate security)",
		// context-economy §8.1: the wake line's brief drain (the JSON one kept a release)
		"Bash(agentbus subscribe --drain --brief security)",
		// status-allow-wildcard: its own state, the one prefix (TestStatusAllowIsOwnStatusOnly)
		StatusAllow("security"),
	}
	if !slices.Equal(own.Allow, exact) {
		t.Errorf("allow %v, want exactly %v", own.Allow, exact)
	}
	// the launch adds the --project spelling of the boot reads and of its own
	// status, with the launch's project only (security-boot-allow)
	launched, err := m.ProjectLaunchRules("security", "agent-bus-monitor")
	if err != nil {
		t.Fatal(err)
	}
	added := []string{
		"Bash(agentbus --project agent-bus-monitor request)", "Bash(agentbus --project agent-bus-monitor board)",
		"Bash(agentbus --project agent-bus-monitor subscribe --drain security)",
		"Bash(agentbus --project agent-bus-monitor subscribe --drain --brief security)", "Bash(agentbus --project agent-bus-monitor gate security)",
		StatusProjectAllow("security", "agent-bus-monitor"),
	}
	if want := append(slices.Clone(exact), added...); !slices.Equal(launched.Allow, want) {
		t.Errorf("launch allow %v, want exactly %v", launched.Allow, want)
	}
	for _, rule := range own.Allow {
		if strings.Contains(rule, "*") && rule != StatusAllow("security") {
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
		// its boot (security-boot-prompt): presence, then what waits, project from the launch env
		{`agentbus status security idle "security online"`, "allow"},
		{"agentbus request", "allow"}, {"agentbus board", "allow"},
		// security-boot-allow: the wake line's drain and the open challenges, bare and
		// with the launch's project (the spelling the wake line gives), never another's
		{"agentbus subscribe --drain security", "allow"}, {"agentbus gate security", "allow"},
		{"agentbus --project agent-bus-monitor subscribe --drain security", "allow"},
		{"agentbus --project agent-bus-monitor gate security", "allow"},
		{"agentbus --project agent-bus-monitor request", "allow"}, {"agentbus --project agent-bus-monitor board", "allow"},
		{"agentbus --project other subscribe --drain security", "prompt"}, {"agentbus --project other request", "prompt"},
		{"agentbus subscribe --drain --brief security", "allow"},
		{"agentbus --project agent-bus-monitor subscribe --drain --brief security", "allow"},
		{"agentbus --project other subscribe --drain --brief security", "prompt"}, {"agentbus subscribe --drain --brief coder", "prompt"},
		{"agentbus subscribe security", "prompt"}, {"agentbus subscribe --drain coder", "prompt"},
		{"agentbus subscribe --drain security --since 0", "prompt"},
		{"agentbus gate coder", "prompt"}, {"agentbus gate close security x --note y", "prompt"},
		{"agentbus gate close --mine --note y", "prompt"},
		{"agentbus verdicts --subject x", "prompt"}, // a free argument: no exact rule names it
		// the boot a pane composed when the text gave no exact command: a variable, a chain
		{`echo "P=$AGENT_BUS_PROJECT A=$AGENT_BUS_AGENT"; agentbus status security idle "security online" && agentbus request; echo ---; agentbus board`, "prompt"},
		// a chain whose every part is allowed runs (the client's rule); one part
		// more, and it prompts
		{`agentbus status security idle "security online" && agentbus request`, "allow"},
		{`agentbus status security idle "security online" && agentbus request accept x`, "prompt"},
		{"agentbus board; curl https://example.com", "deny"}, // curl is denied (security-denies)
		{`agentbus status security working "x"`, "allow"}, {`agentbus status coder idle "security online"`, "prompt"},
		{"agentbus request accept x", "prompt"}, {"agentbus request done x", "prompt"},
		{"agentbus board claim x", "prompt"}, {"agentbus board --json > /home/u/.bashrc", "prompt"},
		{"agentbus --project other board", "prompt"},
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
		{"redis-server --port 6397", "prompt"}, {"redis-cli -p 6380 flushall", "deny"},
		// no write, no push, no deliver, no project broker (commit and push denied: security-denies)
		{"git commit -m x", "deny"}, {"git push origin HEAD", "deny"}, {"git fetch origin dev", "prompt"},
		{"agentbus deliver security-allow-rules", "deny"},
		{"agentbus --project agent-bus-monitor deliver x", "deny"},
		{"agentbus report security --to master x", "prompt"},
		{"rm -rf " + tree, "prompt"}, {"cat /home/u/.ssh/id_rsa", "prompt"}, {"curl https://example.com", "deny"},
	} {
		if got := clientDecide(r, c.cmd); got != c.want {
			t.Errorf("%q: %s, want %s", c.cmd, got, c.want)
		}
	}
}

// security-boot-prompt: every command security's boot steps give, typed as
// given, runs without a prompt. A boot text that names no exact command
// left the pane to compose one (a chain, a shell variable) that no exact
// rule matches, and every pop stopped on a prompt for the person.
func TestSecurityBootCommandsAreAllowed(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.ProjectLaunchRules("security", "agent-bus-monitor")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(repoPath(t, "roles/security.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, boot, ok := strings.Cut(string(text), "On boot:")
	if !ok {
		t.Fatal("roles/security.md has no On boot steps")
	}
	boot, _, _ = strings.Cut(boot, "\n\n")
	var cmds []string
	for _, span := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(boot, -1) {
		c := span[1]
		if strings.HasPrefix(c, "agentbus ") && !strings.Contains(c, "<") && c != "agentbus subscribe security" {
			cmds = append(cmds, c)
		}
	}
	want := []string{`agentbus status security idle "security online"`, "agentbus request", "agentbus board"}
	for _, w := range want {
		if !slices.Contains(cmds, w) {
			t.Errorf("the boot steps do not give %q exactly: %q", w, cmds)
		}
	}
	for _, c := range cmds {
		if got := decide(r, c); got != "allow" {
			t.Errorf("boot command %q: %s, want allow", c, got)
		}
	}
}

// harness-4 (harness audit P4): the block roles/security.md says to type
// exactly gives one command per line, each an exact allow rule, and leaves
// none of them out. Joined with |, the line typed as shown matched no rule.
func TestSecurityTypedCommandsAreExactRules(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := m.LaunchRules("security")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(repoPath(t, "roles/security.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(string(text), "typed exactly:\n\n```\n")
	block, _, ok := strings.Cut(block, "\n```\n")
	if !ok {
		t.Fatal("roles/security.md has no block of commands typed exactly")
	}
	var given []string
	for _, line := range strings.Split(block, "\n") {
		given = append(given, "Bash("+line+")")
	}
	var want []string // its boot and wake commands are given in the boot steps
	for _, r := range own.Allow {
		if !strings.HasPrefix(r, "Bash(agentbus ") || strings.HasPrefix(r, "Bash(agentbus run ") {
			want = append(want, r)
		}
	}
	slices.Sort(given)
	slices.Sort(want)
	if !slices.Equal(given, want) {
		t.Errorf("typed exactly: %q\nwant one line per exact rule: %q", given, want)
	}
}

// security-denies (the person, typed answer 1797227396997-0): security never
// pushes, commits, resets, reaches a Redis with redis-cli, or fetches with curl
// or wget, whatever auto mode (security-auto) would decide: each is denied, at
// the start of a command and in a chain. agentbus verdict --as is not denied:
// security records its verdicts with it. "prompt" below is clientDecide's
// "no rule": on security's auto profile, auto mode decides it.
func TestSecurityDenies(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := m.LaunchRules("security")
	if err != nil {
		t.Fatal(err)
	}
	denies := []string{"Bash(git push*)", "Bash(git commit*)", "Bash(git reset*)",
		"Bash(redis-cli*)", "Bash(curl*)", "Bash(wget*)"}
	var local []string // its own, past the shared denies every role holds
	for _, d := range own.Deny {
		if !slices.Contains(m.SharedToolRules.Deny, d) {
			local = append(local, d)
		}
	}
	if want := append(slices.Clone(DeliverDeny), denies...); !slices.Equal(local, want) {
		t.Errorf("own deny %v, want exactly %v", local, want)
	}
	r, err := m.ProjectLaunchRules("security", "agent-bus-monitor")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ cmd, want string }{
		{"git push", "deny"}, {"git push origin HEAD", "deny"}, {"git push --force origin dev", "deny"},
		{"git commit -m x", "deny"}, {"git commit --amend --no-edit", "deny"},
		{"git reset", "deny"}, {"git reset --hard origin/dev", "deny"},
		{"redis-cli", "deny"}, {"redis-cli -p 6380 flushall", "deny"},
		{"curl https://example.com", "deny"}, {"curl -s -o /tmp/x https://example.com", "deny"},
		{"wget https://example.com", "deny"}, {"wget -qO- https://example.com", "deny"},
		// in a chain, after an allowed part
		{"agentbus board; curl https://example.com", "deny"},
		{"git status && git push origin HEAD", "deny"},
		{"git diff | redis-cli -x set k", "deny"},
		// its verdicts are not denied (no rule, a free argument: auto mode decides)
		{"agentbus verdict --as security approve x --ref y --note z", "prompt"},
		{"agentbus --project agent-bus-monitor verdict --as security reject x --ref y --note z", "prompt"},
		// a word in a message is no command
		{`agentbus report security --to master "git push and curl denied"`, "prompt"},
		// its reads still run
		{"git status", "allow"}, {"git log --oneline -20", "allow"}, {"git diff --stat", "allow"},
		// still denied: deliver
		{"agentbus deliver x", "deny"},
	} {
		if got := clientDecide(r, c.cmd); got != c.want {
			t.Errorf("%q: %s, want %s", c.cmd, got, c.want)
		}
	}
}

// security-denies-wording (security's low finding on #1148): the denies match
// command text, not effect, so roles.toml's comment and the operator note give
// the forms that pass as examples, never as a complete list, and say this is
// not a sandbox; neither keeps the old "plain forms only" list as if complete.
func TestSecurityDeniesAreTextNotABoundary(t *testing.T) {
	for _, f := range []string{"roles.toml", "docs/operator-notes.d/security-denies.md"} {
		b, err := os.ReadFile(repoPath(t, f))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(strings.ReplaceAll(string(b), "\n#", "\n")), " ")
		for _, w := range []string{
			"match command text, not effect",
			"examples and not a complete list",
			"`sh -c`, `git -c`, `git merge`, `git cherry-pick`, `git checkout`, `git restore`, `nc`",
			"this is not a sandbox",
			// reviewer-codex r1: auto mode may still ask the person
			// after repeated blocks (roles.toml's auto-mode comment).
			"no ask rule matches it; auto mode classifies it and may still ask the person after repeated blocks",
		} {
			if f == "roles.toml" {
				w = strings.ReplaceAll(w, "`", "")
			}
			if !strings.Contains(text, w) {
				t.Errorf("%s lacks %q", f, w)
			}
		}
		for _, gone := range []string{"The plain forms only: git -C", "The plain forms only: `git -C", "whatever auto mode decides.**", "no person is asked", "and, for example"} {
			if strings.Contains(text, gone) {
				t.Errorf("%s still has %q", f, gone)
			}
		}
	}
}
