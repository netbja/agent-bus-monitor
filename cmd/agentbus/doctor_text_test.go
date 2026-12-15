package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/modelcheck"
)

// roles-doctor-readable (the person, 2026-12-15): the table's columns are as
// wide as their widest cell, so a long agent or profile name never pushes a
// row's columns out (reviewer-codex, claude-sonnet-auto on the screenshot);
// the notes (why, risk, pops) go under the table, each named by its agent,
// never between the rows.
func TestDoctorTableAligned(t *testing.T) {
	rows := []modelcheck.DoctorRow{
		{Agent: "coder", Required: true, Profile: "claude-opus", Configured: "opus", Launched: "opus", Used: "claude-opus-5-5", Verdict: "ok"},
		{Agent: "master", Required: true, Profile: "claude-sonnet-auto", Configured: "sonnet", Launched: "sonnet", Used: "claude-sonnet-5-5", Verdict: "ok",
			Pops: &modelcheck.DoctorPops{Allow: []string{"coder"}, Ask: []string{"deploy"}}},
		{Agent: "reviewer-codex", Profile: "codex-review", Configured: "gpt-6-luna", Launched: "gpt-6-luna", Verdict: "ok", Risk: "elevated sandbox=false"},
		{Agent: "sentinel", Required: true, Profile: "claude-haiku", Configured: "haiku", Launched: "haiku", Used: "claude-haiku-5-5", Verdict: "unknown", Why: "no model table"},
	}
	lines := doctorTable(rows)
	head := lines[0]
	col := func(l, word string) int { return utf8.RuneCountInString(l[:strings.Index(l, word)]) }
	want := col(head, "VERDICT")
	for i, r := range rows {
		l := lines[1+i]
		if !strings.HasPrefix(l, r.Agent+" ") {
			t.Fatalf("row %d is not %s's: %q", i, r.Agent, l)
		}
		if got := utf8.RuneCountInString(strings.TrimRight(l, " ")) - utf8.RuneCountInString(r.Verdict); got != want {
			t.Errorf("%s: VERDICT at %d, header at %d:\n%s\n%s", r.Agent, got, want, head, l)
		}
		if c := col(l, r.Profile); c != col(head, "PROFILE") {
			t.Errorf("%s: PROFILE at %d, header at %d", r.Agent, c, col(head, "PROFILE"))
		}
	}
	text := strings.Join(lines, "\n")
	table := strings.Join(lines[:1+len(rows)], "\n")
	for _, w := range []string{"pops:", "risk:", "no model table"} {
		if strings.Contains(table, w) {
			t.Errorf("%q between the table's rows:\n%s", w, text)
		}
	}
	notes := lines[1+len(rows):]
	if len(notes) != 4 || notes[0] != "notes:" {
		t.Fatalf("notes:\n%s", text)
	}
	for _, w := range []string{
		"master          pops: allow coder; ask deploy (the person approves); any other role is not covered",
		"reviewer-codex  risk: elevated sandbox=false",
		"sentinel        unknown: no model table",
	} {
		if !strings.Contains(text, "\n  "+w) {
			t.Errorf("no note %q:\n%s", w, text)
		}
	}
	if got := doctorTable(rows[:1]); len(got) != 2 { // no note, no notes header
		t.Errorf("one row without notes: %q", got)
	}
}

// The last line says what to conclude: the agents whose verdict fails (a
// problem) or is not ok without failing (to check), the code-intel errors;
// what is optional and off, apart.
func TestDoctorConclusion(t *testing.T) {
	ok := modelcheck.DoctorRow{Agent: "coder", Verdict: "ok"}
	for _, c := range []struct {
		name string
		rows []modelcheck.DoctorRow
		ci   codeIntelSummary
		want string
	}{
		{"all ok, code-intel off", []modelcheck.DoctorRow{ok, {Agent: "master", Verdict: "ok"}}, codeIntelSummary{Off: true},
			"conclusion: all 2 agents ok; optional and off: code-intel (code_intel.enabled)"},
		{"all ok, some roles without", []modelcheck.DoctorRow{ok}, codeIntelSummary{Optional: 3},
			"conclusion: all 1 agents ok; optional and off: code-intel for 3 roles"},
		{"all ok, code-intel on everywhere", []modelcheck.DoctorRow{ok}, codeIntelSummary{}, "conclusion: all 1 agents ok"},
		{"a problem and one to check", []modelcheck.DoctorRow{ok, {Agent: "master", Verdict: "drift"}, {Agent: "sentinel", Verdict: "unknown"}}, codeIntelSummary{Off: true},
			"conclusion: 1 problem (master: drift); 1 to check (sentinel: unknown); optional and off: code-intel (code_intel.enabled)"},
		{"a code-intel error", []modelcheck.DoctorRow{ok}, codeIntelSummary{Errors: 2},
			"conclusion: 2 problems (code-intel: 2 errors)"},
		{"no agent", nil, codeIntelSummary{Off: true}, "conclusion: no agent to judge; optional and off: code-intel (code_intel.enabled)"},
	} {
		if got := doctorConclusion(c.rows, c.ci); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
