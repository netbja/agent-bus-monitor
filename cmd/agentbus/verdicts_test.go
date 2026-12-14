package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

func TestResolveSubject(t *testing.T) {
	if s, err := resolveSubject("25", ""); err != nil || s != "pr:25" {
		t.Fatalf("resolveSubject(pr=25) = (%q,%v), want pr:25", s, err)
	}
	if s, err := resolveSubject("", "commit:abc"); err != nil || s != "commit:abc" {
		t.Fatalf("resolveSubject(subject) = (%q,%v), want commit:abc", s, err)
	}
	if _, err := resolveSubject("25", "commit:abc"); err == nil {
		t.Error("resolveSubject with both --pr and --subject should error")
	}
	if _, err := resolveSubject("", ""); err == nil {
		t.Error("resolveSubject with neither should error")
	}
}

func TestVerdictsOverview(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	ts := func(secAgo int) int64 { return now.Add(-time.Duration(secAgo) * time.Second).UnixMilli() }
	vs := []bus.Verdict{
		{Subject: "pr:10", Reviewer: "claude2", Author: "claude1", Decision: "approve", Message: "looks good", TextComplete: "yes", TS: ts(120)},
		{Subject: "pr:11", Reviewer: "claude3", Author: "claude1", Decision: "reject", TS: ts(60)},
	}
	out := verdictsOverview(vs, now)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %q", len(lines), out)
	}
	// Line with message must contain the quoted message.
	if !strings.Contains(lines[0], `"looks good"`) {
		t.Errorf("with-message line missing quoted message: %q", lines[0])
	}
	// Line without message must NOT contain empty-string literal.
	if strings.Contains(lines[1], `""`) {
		t.Errorf("no-message line contains unwanted %q literal: %q", `""`, lines[1])
	}
}

func TestVerdictsReport(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	ts := func(secAgo int) int64 { return now.Add(-time.Duration(secAgo) * time.Second).UnixMilli() }
	vs := []bus.Verdict{
		{Subject: "pr:25", Reviewer: "claude3", Author: "claude1", Decision: "reject", Message: "typo", TS: ts(120)},
		{Subject: "pr:25", Reviewer: "claude2", Author: "claude1", Decision: "approve", Message: "LGTM", TS: ts(60)},
	}
	out, code := verdictsReport("pr:25", vs, now, true)
	if code != 0 {
		t.Fatalf("APPROVED should exit 0, got %d", code)
	}
	if !strings.Contains(out, "APPROVED") || !strings.Contains(out, "claude2") {
		t.Fatalf("report missing approved header: %q", out)
	}
	if !strings.Contains(out, "(superseded)") {
		t.Fatalf("older reject should be marked superseded: %q", out)
	}
	selfVs := []bus.Verdict{
		{Subject: "pr:26", Reviewer: "claude1", Author: "claude1", Decision: "approve", TS: ts(10)},
	}
	out2, code2 := verdictsReport("pr:26", selfVs, now, true)
	if code2 != 2 {
		t.Fatalf("PENDING should exit 2, got %d", code2)
	}
	if !strings.Contains(out2, "ignored") {
		t.Fatalf("self-approval should be annotated ignored: %q", out2)
	}
}

// verdict-inconclusive §5: the header ignores an inconclusive entry; its line
// reads inconclusive, with the reviewer's standing approve named.
func TestVerdictsReportInconclusive(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	ts := func(secAgo int) int64 { return now.Add(-time.Duration(secAgo) * time.Second).UnixMilli() }
	h := "0123456789abcdef0123456789abcdef01234567"
	v := func(reviewer, decision, head string, ago int) bus.Verdict {
		return bus.Verdict{Subject: "s", Reviewer: reviewer, Author: "coder", Decision: decision, Head: head, Message: decision + " text", TS: ts(ago), TextComplete: "yes"}
	}
	vs := []bus.Verdict{v("foureyes", "approve", h, 300), v("reviewer-codex", "approve", h, 200), v("reviewer-codex", "inconclusive", h, 100)}
	without, wantCode := verdictsReport("s", vs[:2], now, true)
	out, code := verdictsReport("s", vs, now, true)
	if code != wantCode || code != 0 {
		t.Fatalf("exit %d, want %d", code, wantCode)
	}
	header := func(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }
	if header(out) != header(without) {
		t.Fatalf("header %q, want %q", header(out), header(without))
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(last, "inconclusive") || !strings.Contains(last, "(counts for nothing: reviewer-codex's approve at 0123456789ab stands)") ||
		strings.Contains(last, "superseded") {
		t.Fatalf("the inconclusive line %q", last)
	}
	// A reject standing: the state is unchanged, the line counts for nothing.
	rs := []bus.Verdict{v("foureyes", "reject", h, 300), v("foureyes", "inconclusive", "", 100)}
	out, code = verdictsReport("s", rs, now, true)
	lines = strings.Split(strings.TrimSpace(out), "\n")
	if code != 3 || !strings.HasPrefix(out, "s: REJECTED") || !strings.HasSuffix(lines[len(lines)-1], "(counts for nothing)") {
		t.Fatalf("after a reject: %d %q", code, out)
	}
	// Only an inconclusive: PENDING.
	if out, code := verdictsReport("s", rs[1:], now, true); code != 2 || !strings.HasPrefix(out, "s: PENDING\n") {
		t.Fatalf("inconclusive alone: %d %q", code, out)
	}
	// An inconclusive older than the decider is not "superseded": it never counted.
	older := []bus.Verdict{v("reviewer-codex", "inconclusive", h, 300), v("foureyes", "approve", h, 100)}
	out, _ = verdictsReport("s", older, now, true)
	if lines := strings.Split(out, "\n"); strings.Contains(lines[1], "superseded") || !strings.Contains(lines[1], "(counts for nothing)") {
		t.Fatalf("an older inconclusive: %q", out)
	}
}

// The default subject report (context-economy §9.1): one line per verdict,
// the text only on each reviewer's newest; --full keeps every text. The
// roll-up, the head, the notes and the exit code never change.
func TestVerdictsReportCompact(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	ts := func(m int) int64 { return now.Add(time.Duration(-m) * time.Minute).UnixMilli() }
	vs := []bus.Verdict{
		{Subject: "s", Author: "coder", Reviewer: "foureyes", Decision: "reject", Message: "OLD-FOUREYES-TEXT", Findings: []string{"F1", "F2"}, Head: "aaaaaaaaaaaaaaaa", TS: ts(30)},
		{Subject: "s", Author: "coder", Reviewer: "security", Decision: "approve", Message: "SECURITY-TEXT", Head: "aaaaaaaaaaaaaaaa", TS: ts(20)},
		{Subject: "s", Author: "coder", Reviewer: "foureyes", Decision: "approve", Message: "NEW-FOUREYES-TEXT", Head: "bbbbbbbbbbbbbbbb", TS: ts(10)},
	}
	full, code := verdictsReport("s", vs, now, true)
	compact, code2 := verdictsReport("s", vs, now, false)
	if code != code2 || strings.Split(full, "\n")[0] != strings.Split(compact, "\n")[0] {
		t.Errorf("roll-up or exit differ: %d %d\n%s\n%s", code, code2, full, compact)
	}
	if !strings.Contains(full, "OLD-FOUREYES-TEXT") {
		t.Errorf("--full lost a text:\n%s", full)
	}
	if strings.Contains(compact, "OLD-FOUREYES-TEXT") || !strings.Contains(compact, "NEW-FOUREYES-TEXT") || !strings.Contains(compact, "SECURITY-TEXT") {
		t.Errorf("the default keeps only each reviewer's newest text:\n%s", compact)
	}
	lines := strings.Split(strings.TrimRight(compact, "\n"), "\n")
	if len(lines) != 4 || !strings.Contains(lines[1], "findings=2") || !strings.Contains(lines[1], "head=aaaaaaaaaaaa") || !strings.Contains(lines[1], "(superseded)") {
		t.Errorf("the older line keeps its head, findings and note:\n%s", compact)
	}
}
