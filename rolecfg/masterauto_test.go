package rolecfg

import (
	"strings"
	"testing"
)

// The person (master-auto-default, then roles-auto-mode 2026-11-24): every
// Claude Code role starts in Claude Code's auto mode but infra and the
// concierge (concierge-manual, the person's typed answer), which stay manual (least privilege: auto would let the classifier approve a
// command no rule names). Security was manual too, until security-auto (the
// person, bus 1797194747240-0: "oui sécurity en mode auto"). Master keeps its ask rules (Claude Code's auto mode
// still prompts on an explicit ask rule; deny rules block in every mode).
func TestClaudeRolesStartInAutoMode(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	manual := map[string]bool{"infra": true, "concierge": true}
	claude := 0
	for _, role := range m.roleOrder {
		p, err := m.Resolve(role)
		if err != nil {
			t.Fatal(err)
		}
		if p.Client != "claude-code" {
			continue
		}
		claude++
		want := "auto"
		if manual[role] {
			want = "manual"
		}
		if p.Options["permission"] != want {
			t.Errorf("%s: permission %q, want %q", role, p.Options["permission"], want)
		}
	}
	if claude < 10 {
		t.Fatalf("only %d Claude Code roles resolved", claude)
	}
	if p, err := m.ResolveWith("architect", "claude-fable"); err != nil || p.Options["permission"] != "auto" {
		t.Errorf("architect on claude-fable: permission %q (%v), want auto", p.Options["permission"], err)
	}
	r, err := m.LaunchRules("master")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Ask) == 0 {
		t.Fatal("master lost its ask rules (the person's approval of deploy and infra pops)")
	}
	p, _ := m.Resolve("master")
	args, err := build(p, r, "p", "prompt", "/tmp/prompt", "", true, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for i := range args {
		if args[i] == "--permission-mode" && i+1 < len(args) && args[i+1] == "auto" {
			found = true
		}
	}
	if !found {
		t.Fatalf("master's launch: %v", args)
	}
}

// The person (reviewer-codex-stronger, bus 1797965383502-0): reviewer-codex
// runs on openai's frontier model at high effort (Codex's own default for it
// is low). The rest is roles-auto-mode's (2026-11-24): its sandbox read-only,
// its approval requests reviewed by Codex's own automatic review
// (approvals_reviewer, what --approve-for-me sets, without that flag's
// workspace-write sandbox), and its status line shows the tokens used.
func TestReviewerCodexRunsOnTheFrontierModelWithAutoReview(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Resolve("reviewer-codex")
	if err != nil {
		t.Fatal(err)
	}
	if p.Model != "gpt-6.3-astra" || p.Options["sandbox"] != "read-only" || p.Options["approval"] != "on-request" || p.Options["reviewer"] != "auto_review" {
		t.Fatalf("reviewer-codex: model %q, options %v", p.Model, p.Options)
	}
	args, err := build(p, ToolRules{}, "p", "prompt", "/tmp/prompt", "", true, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(args, " ")
	for _, want := range []string{"--model gpt-6.3-astra", `-c model_reasoning_effort="high"`, "--sandbox read-only", `-c approvals_reviewer="auto_review"`, `"used-tokens"`} {
		if !strings.Contains(line, want) {
			t.Errorf("reviewer-codex's launch lacks %q: %s", want, line)
		}
	}
}

// The concierge's fallback stays codex-review, on Luna at Codex's own effort.
func TestConciergeFallsBackToLuna(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.ResolveWith("concierge", "codex-review")
	if err != nil {
		t.Fatal(err)
	}
	if p.Model != "gpt-6-luna" || p.Reasoning != "" || p.Options["sandbox"] != "read-only" || p.Options["approval"] != "on-request" || p.Options["reviewer"] != "auto_review" {
		t.Fatalf("concierge on codex-review: model %q, effort %q, options %v", p.Model, p.Reasoning, p.Options)
	}
}
