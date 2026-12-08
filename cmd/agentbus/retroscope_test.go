package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// §7.1's check: a general row is read as project when its added text names
// something of this project; the why names the kind, never the value. A
// project row is never challenged.
func TestRetroScopeRead(t *testing.T) {
	p := retroPlus(nil, nil, nil)
	p.Project = "shopfront"
	p.OnBase = func(path string) bool { return path == "cmd/agentbus/main.go" || path == "Makefile" }
	p.GrepBase = func(w string) bool {
		return w == "takeSnapshot" || w == "plan_draft" || w == "rolecfg.Load" || w == "TemplateTeam"
	}
	p.People = func() ([]string, error) { return []string{"charlie"}, nil }
	p.ProjectAgents = func(context.Context) ([]string, error) { return []string{"ui-kimi2"}, nil }
	ctx := context.Background()
	if read, why := retroScopeRead(ctx, p, "general", "Read the whole file before you answer."); read != "general" || why != "" {
		t.Fatalf("a neutral general row: %s %q", read, why)
	}
	if read, _ := retroScopeRead(ctx, p, "project", "Call takeSnapshot first."); read != "project" {
		t.Fatalf("a project row: %s", read)
	}
	for _, c := range []struct{ text, value, why string }{
		{"The shopfront build is slow.", "shopfront", "the project's name"},
		{"Call `takeSnapshot` first.", "takeSnapshot", "an identifier of the code"},
		{"Set plan_draft first.", "plan_draft", "an identifier of the code"},
		{"Use rolecfg.Load here.", "rolecfg.Load", "an identifier of the code"},
		{"TemplateTeam writes it.", "TemplateTeam", "an identifier of the code"},
		{"Edit cmd/agentbus/main.go first.", "cmd/agentbus/main.go", "a path of the repository"},
		{"Read the Makefile.", "Makefile", "a path of the repository"},
		{"As in 1796481885544-0, wait.", "1796481885544-0", "a bus id"},
		{"See https://example.com/x for it.", "example.com", "a URL"},
		{"Mail ops@example.org first.", "ops@example.org", "an e-mail"},
		{"The broker on build01.internal is slow.", "build01.internal", "a host name"},
		// Any DNS name, not a closed list of top-level domains (reviewer-codex).
		{"Purge cache.example.xyz first.", "cache.example.xyz", "a host name"},
		{"Ask Charlie first.", "Charlie", "a person's name"},
		{"Wake ui-kimi2 first.", "ui-kimi2", "an agent of this project"},
		{"Keep api" + "_key=placeholder12 out.", "placeholder12", "a sensitive pattern"},
	} {
		read, why := retroScopeRead(ctx, p, "general", c.text)
		if read != "project" || !strings.Contains(why, c.why) || strings.Contains(why, c.value) {
			t.Errorf("%q: read %s why %q, want project naming %q and not the value", c.text, read, why, c.why)
		}
	}
	// More words than the check reads: not proven general (reviewer-codex:
	// an identifier after the cap went unchecked).
	var long strings.Builder
	for i := range retroScopeMaxTokens + 2 {
		fmt.Fprintf(&long, "word%03d ", i)
	}
	if read, why := retroScopeRead(ctx, p, "general", long.String()); read != "project" || !strings.Contains(why, "too many") {
		t.Errorf("more words than the cap: %s %q", read, why)
	}
	// A code-like word the base does not hold stays general.
	if read, why := retroScopeRead(ctx, p, "general", "Never call doTheThing twice."); read != "general" {
		t.Errorf("an identifier not in the code: %s %q", read, why)
	}
	// An agents read that fails is no proof of generality.
	p.ProjectAgents = func(context.Context) ([]string, error) { return nil, fmt.Errorf("broker down") }
	if read, why := retroScopeRead(ctx, p, "general", "Read the whole file before you answer."); read != "project" || !strings.Contains(why, "could not read") {
		t.Errorf("agents unread: %s %q", read, why)
	}
}

// propose (§7.1, §7.2, the propose-time report): the scope column, the
// escalate tag, what the check read stored on the row; in the template
// source a project row aimed at skills/ or roles/ is refused, a general
// one that holds is filed; each row's scope and class printed.
func TestRetroProposeScopeAndReport(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	roughTask(t, b, "t9")
	board, _ := b.Board(ctx)
	ev := board["t9"].Request.ID
	head := "Root cause: the review read 1-0 late -> trigger -> mechanism -> cause.\n\n"
	table := func(cols string, rows ...string) string {
		return head + "| n | lesson | evidence | destination | file | change" + cols + " |\n|---|---|---|---|---|---" + strings.Repeat("|---", strings.Count(cols, "|")) + "|\n" + strings.Join(rows, "\n") + "\n"
	}
	skill := "skills/agent-bus/SKILL.md"
	files := map[string]string{
		"noscope.md":  table("", fmt.Sprintf("| 1 | x | %s | context | AGENTS.md | edit |", ev)) + patchBlock(1, "AGENTS.md", "A rule.", false),
		"badscope.md": table(" | scope", fmt.Sprintf("| 1 | x | %s | context | AGENTS.md | edit | global |", ev)) + patchBlock(1, "AGENTS.md", "A rule.", false),
		"badesc.md":   table(" | scope | escalate", fmt.Sprintf("| 1 | x | %s | context | AGENTS.md | edit | project | maybe |", ev)) + patchBlock(1, "AGENTS.md", "A rule.", false),
		"projskill.md": table(" | scope", fmt.Sprintf("| 1 | x | %s | skill | %s | edit | project |", ev, skill)) +
			patchBlock(1, skill, "Read the whole file before you answer.", false),
		"narrowed.md": table(" | scope", fmt.Sprintf("| 1 | x | %s | skill | %s | edit | general |", ev, skill)) +
			patchBlock(1, skill, "Call takeSnapshot first.", false),
		"ok.md": table(" | scope | escalate",
			fmt.Sprintf("| 1 | a general rule | %s | skill | %s | edit | general | |", ev, skill),
			fmt.Sprintf("| 2 | a project note | %s | context | docs/memory/lessons/x.md | add | project | yes |", ev)) +
			patchBlock(1, skill, "Read the whole file before you answer.", false) +
			patchBlock(2, "docs/memory/lessons/x.md", "Read the plan first.", false),
	}
	base := fakeBase{skill: {Blob: "b1", Lines: 10, Exists: true}, "AGENTS.md": {Blob: "a1", Lines: 10, Exists: true}, "docs/memory/lessons/x.md": {Blob: "l1", Lines: 3, Exists: true}}
	p := retroPlus(base, files, map[string]int{"retro.max_per_day": 9})
	p.GrepBase = func(w string) bool { return w == "takeSnapshot" }
	p.TemplateSource = func() bool { return true }
	run := func(file string) (string, error) {
		var out bytes.Buffer
		err := runRetro(ctx, retroDeps{Bus: b, Self: "coder", Getenv: emptyEnv, Master: "master", Plus: p}, []string{"propose", "t9", "--file", file}, &out)
		return out.String(), err
	}
	for file, want := range map[string]string{
		"noscope.md":   `no "scope" column`,
		"badscope.md":  `scope "global"`,
		"badesc.md":    `escalate "maybe"`,
		"projskill.md": "a project row cannot target skills/ or roles/ here",
		"narrowed.md":  "tagged general, read as project: it names an identifier of the code",
	} {
		if _, err := run(file); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", file, err, want)
		}
	}
	out, err := run("ok.md")
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := b.Retro(ctx, "t9")
	if r := rec.Rows[0]; r.Scope != "general" || r.ScopeRead != "general" || r.Escalate {
		t.Fatalf("row 1 filed %+v", r)
	}
	if r := rec.Rows[1]; r.Scope != "project" || r.ScopeRead != "project" || !r.Escalate {
		t.Fatalf("row 2 filed %+v", r)
	}
	for _, want := range []string{
		"#1 scope general; class: to the person (a protected file (" + skill + "))",
		"#2 scope project; class: to the person (the proposer's tag)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("propose's report lacks %q:\n%s", want, out)
		}
	}
	var show bytes.Buffer
	if err := runRetro(ctx, retroDeps{Bus: b, Self: "docs", Getenv: emptyEnv, Master: "master", Plus: p}, []string{"show", "t9"}, &show); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(show.String(), "   scope general; class: to the person (a protected file") {
		t.Errorf("show lacks the scope and class:\n%s", show.String())
	}
	_ = bus.RetroScopes
}
