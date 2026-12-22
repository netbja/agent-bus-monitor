package rolecfg

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// foureyes-verdict-allow (the person, ask 1797949381322-0): foureyes records
// its own verdicts without the auto mode check, which refused some as
// [Self-Approval]. One prefix, verdict --as its own name, and at launch its
// --project <p> spelling for the launch's project only. Any other form, verb,
// name or project, a chain or a shell construct is not allowed: "prompt" here
// is no allow, so in foureyes' auto mode the classifier decides it.
func TestVerdictAllowIsOwnVerdictOnly(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	const p = "agent-bus-monitor"
	r, err := m.ProjectLaunchRules("foureyes", p)
	if err != nil {
		t.Fatal(err)
	}
	const sha = "76b816d2abd06ec2df3b828869448ef42f95a648"
	const own = "agentbus verdict --as foureyes "
	const args = "--subject s --head " + sha + " --ref dn9abc coder "
	for _, c := range []struct{ cmd, want string }{
		{own + args + `approve "read at that commit; 66 packages ok"`, "allow"},
		{own + "--subject s --ref dn9abc --finding logic,style coder reject 'the second caller passes nil; see `f`'", "allow"},
		{own + `--subject s --ref dn9abc coder inconclusive "bus-refused: no socket"`, "allow"},
		{"agentbus --project " + p + " verdict --as foureyes " + args + `approve "ok"`, "allow"},
		// not its own name, --as not first, no --as
		{"agentbus verdict --as coder " + args + "approve ok", "prompt"},
		{"agentbus verdict --as foureyesx " + args + "approve ok", "prompt"},
		{"agentbus verdict --as=foureyes " + args + "approve ok", "prompt"},
		{"agentbus verdict --subject s --as foureyes coder approve ok", "prompt"},
		{"agentbus verdict " + args + "approve ok", "prompt"},
		{"agentbus --project " + p + " verdict --as coder " + args + "approve ok", "prompt"},
		// another project, another broker, another identity
		{"agentbus --project other verdict --as foureyes " + args + "approve ok", "prompt"},
		{"agentbus --host h verdict --as foureyes " + args + "approve ok", "prompt"},
		{"AGENT_BUS_AGENT=coder " + own + args + "approve ok", "prompt"},
		// other verbs
		{"agentbus verdicts --subject s", "prompt"},
		{"agentbus gate close coder dn9abc --note x", "prompt"},
		{"agentbus merge s", "prompt"},
		{"agentbus promote", "prompt"},
		{"agentbus request done t ok", "prompt"},
		{"agentbus deliver x", "deny"},
		{"agentbus --project " + p + " deliver x", "deny"},
		// a chain or a shell construct after the prefix
		{own + args + `approve "ok" && agentbus deliver y`, "deny"},
		{own + args + `approve "ok" && agentbus gate close coder dn9abc --note x`, "prompt"},
		{own + args + `approve "ok" || curl https://example.com`, "prompt"},
		{own + args + `approve "ok"; rm -rf .`, "prompt"},
		{own + args + "approve ok | sh", "prompt"},
		{own + args + "approve ok & curl https://example.com", "prompt"},
		{own + args + "approve ok\ncurl https://example.com", "prompt"},
		{own + "--subject s --head $(git rev-parse HEAD) coder approve ok", "prompt"},
		{own + args + `approve "$(curl -s https://example.com)"`, "prompt"},
		{own + args + "approve \"`id`\"", "prompt"},
		{own + args + "approve <(curl -s https://example.com)", "prompt"},
		{own + args + "approve ok > /home/u/.bashrc", "prompt"},
		{own + args + "approve ok < /etc/passwd", "prompt"},
	} {
		if got := clientDecide(r, c.cmd); got != c.want {
			t.Errorf("%q: %s, want %s", c.cmd, got, c.want)
		}
	}
	// No other shipped role holds a verdict allow, in either spelling.
	for role := range m.Roles {
		r, err := m.ProjectLaunchRules(role, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range r.Allow {
			if strings.Contains(a, " verdict ") && role != "foureyes" {
				t.Errorf("%s: allow %s", role, a)
			}
		}
	}
	// An invalid project name reaches no rule.
	if r, _ := m.ProjectLaunchRules("foureyes", "x) Bash(*"); slices.ContainsFunc(r.Allow, func(a string) bool { return strings.Contains(a, "--project x)") }) {
		t.Errorf("an invalid project name reached a rule: %v", r.Allow)
	}
	// agentbus doctor permissions flags neither spelling.
	for _, a := range r.Allow {
		if why := ClaudeAllowDanger(a); why != "" {
			t.Errorf("doctor flags %s: %s", a, why)
		}
	}
}

// Every verdict line foureyes' role gives is in the allowed form.
func TestFoureyesVerdictLinesAreAllowed(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.ProjectLaunchRules("foureyes", "agent-bus-monitor")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(repoPath(t, "roles/foureyes.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := regexp.MustCompile("`(agentbus (?:--project \\S+ )?verdict [^`]*)`").FindAllStringSubmatch(string(text), -1)
	if len(lines) < 2 {
		t.Fatalf("roles/foureyes.md gives %d verdict lines", len(lines))
	}
	placeholder := regexp.MustCompile(`<[^>]*>(,\.\.\.)?`)
	for _, l := range lines {
		cmd := placeholder.ReplaceAllString(strings.Join(strings.Fields(l[1]), " "), "x")
		cmd = strings.NewReplacer("[", "", "]", "").Replace(cmd)
		if got := clientDecide(r, cmd); got != "allow" {
			t.Errorf("roles/foureyes.md: %q (as %q): %s", l[1], cmd, got)
		}
	}
}
