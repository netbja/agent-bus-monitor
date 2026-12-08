package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// retro step 2's CLI (spec §4, §6): propose parses and checks the file
// (rows, evidence, destinations on the base, sensitive fields, owner),
// files it and opens its ask; show prints the outcomes and the base's
// changes; route and withdraw are master's; ask refuses the retro author.

// fakeBase is the delivery base: path -> file; a missing path is absent.
type fakeBase map[string]gitFile

func (f fakeBase) git(file string) (gitFile, error) { return f[file], nil }

func retroPlus(base fakeBase, files map[string]string, sets map[string]int) retroPlusDeps {
	return retroPlusDeps{
		Git:           base.git,
		OnBase:        func(string) bool { return false },
		GrepBase:      func(string) bool { return false },
		ProjectAgents: func(context.Context) ([]string, error) { return nil, nil },
		People:        func() ([]string, error) { return nil, nil },
		ApplyCheck: func(file, patch string) error {
			if _, err := bus.ParseRetroPatch(file, patch); err != nil { // git sees only a parsed patch
				return errors.New("ApplyCheck ran on a patch the parser refuses")
			}
			if strings.Contains(patch, "NOAPPLY") {
				return errors.New("error: patch failed: " + file + ":3")
			}
			return nil
		},
		Archived: func(string) bool { return false },
		Setting:  func(n string) int { return sets[n] },
		Now:      time.Now,
		ReadFile: func(name string) ([]byte, error) {
			if s, ok := files[name]; ok {
				return []byte(s), nil
			}
			return nil, fmt.Errorf("open %s: no such file", name)
		},
	}
}

// retroTable is a retro file with rows; a row of the six step-2 columns is
// given the scope project (retro-peer-3: the scope column is required).
func retroTable(rows ...string) string {
	for i, r := range rows {
		if strings.Count(r, "|") == 7 {
			rows[i] = r + " project |"
		}
	}
	return "Root cause: the review read 1-0 late -> trigger -> mechanism -> cause.\n\n" +
		"| n | lesson | evidence | destination | file | change | scope |\n|---|---|---|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n"
}

// patchBlock is a retro file's patch for row n: a pure addition of line to
// file after its line 1, or a new file's first line when isNew. Its context
// line starts with "| " so that a table reader that does not skip fences
// would read it as a row.
func patchBlock(n int, file, line string, isNew bool) string {
	diff := "--- a/" + file + "\n+++ b/" + file + "\n@@ -1,1 +1,2 @@\n | not a table row |\n+" + line + "\n"
	if isNew {
		diff = "--- /dev/null\n+++ b/" + file + "\n@@ -0,0 +1,1 @@\n+" + line + "\n"
	}
	return fmt.Sprintf("\nPatch %d:\n\n```diff\n%s```\n", n, diff)
}

func TestRetroProposeCLI(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	roughTask(t, b, "t1") // a reject: coder owes a retro of t1
	board, _ := b.Board(ctx)
	ev := board["t1"].Request.ID // an entry of the cmd stream
	base := fakeBase{"skills/agent-bus/SKILL.md": {Blob: "b1", Lines: 420, Exists: true}, "AGENTS.md": {Blob: "a1", Lines: 50, Exists: true},
		"skills/drift/SKILL.md": {Exists: false}}
	row := func(n int, lesson, dest, file string) string {
		return fmt.Sprintf("| %d | %s | %s | %s | %s | edit the rule in 1 sentence |", n, lesson, ev, dest, file)
	}
	agents := patchBlock(1, "AGENTS.md", "A rule.", false)
	files := map[string]string{
		"ok.md": retroTable(row(1, "read both verdicts", "skill", "skills/agent-bus/SKILL.md"), row(2, "a drift skill", "new skill", "skills/drift/SKILL.md")) +
			patchBlock(1, "skills/agent-bus/SKILL.md", "Read both verdicts.", false) + patchBlock(2, "skills/drift/SKILL.md", "# Drift", true),
		"four.md":      retroTable(row(1, "a", "skill", "AGENTS.md"), row(2, "b", "context", "AGENTS.md"), row(3, "c", "context", "AGENTS.md"), row(4, "d", "context", "AGENTS.md")),
		"noev.md":      retroTable("| 1 | a lesson | 9-9 | context | AGENTS.md | edit |") + agents,
		"outside.md":   retroTable(row(1, "a lesson", "context", "README.md")) + patchBlock(1, "README.md", "x", false),
		"sensitive.md": retroTable(row(1, "keep api"+"_key=placeholder12 out", "context", "AGENTS.md")) + agents,
		"exists.md":    retroTable(row(1, "a new skill", "new skill", "skills/agent-bus/SKILL.md")) + patchBlock(1, "skills/agent-bus/SKILL.md", "x", true),
		"absent.md":    retroTable(row(1, "a lesson", "skill", "skills/drift/SKILL.md")) + patchBlock(1, "skills/drift/SKILL.md", "x", false),
		"numbered.md":  retroTable(row(2, "a lesson", "context", "AGENTS.md")) + patchBlock(2, "AGENTS.md", "x", false),
		"sensroot.md":  strings.Replace(retroTable(row(1, "x", "context", "AGENTS.md")), "Root cause: the review", "Root cause: the "+"token=placeholder12 review", 1) + agents,
		"noroot.md":    "| n | lesson | evidence | destination | file | change | scope |\n|---|---|---|---|---|---|---|\n" + row(1, "x", "context", "AGENTS.md") + " project |\n" + agents,
		"nopatch.md":   retroTable(row(1, "x", "context", "AGENTS.md")),
		"strayp.md":    retroTable(row(1, "x", "context", "AGENTS.md")) + agents + patchBlock(2, "AGENTS.md", "y", false),
		"twicep.md":    retroTable(row(1, "x", "context", "AGENTS.md")) + agents + agents,
		"openp.md":     retroTable(row(1, "x", "context", "AGENTS.md")) + "\nPatch 1:\n```diff\n--- a/AGENTS.md\n",
		"otherp.md":    retroTable(row(1, "x", "context", "AGENTS.md")) + patchBlock(1, "CLAUDE.md", "x", false),
		"noapply.md":   retroTable(row(1, "x", "context", "AGENTS.md")) + patchBlock(1, "AGENTS.md", "NOAPPLY", false),
		"senspatch.md": retroTable(row(1, "x", "context", "AGENTS.md")) + patchBlock(1, "AGENTS.md", "api"+"_key=placeholder12", false),
	}
	p := retroPlus(base, files, map[string]int{"retro.max_per_day": 3, "retro.prune_lines": 400})
	run := func(self string, args ...string) (string, error) {
		var out bytes.Buffer
		err := runRetro(ctx, retroDeps{Bus: b, Self: self, Getenv: emptyEnv, Master: "master", Plus: p}, args, &out)
		return out.String(), err
	}
	for _, c := range []struct{ file, want string }{
		{"four.md", "1 to 3 proposals"},
		{"noev.md", "evidence 9-9 is in no stream"},
		{"outside.md", "README.md is not a context destination"},
		{"sensitive.md", "row 1's lesson matches a sensitive pattern"},
		{"exists.md", "exists on the base: a new skill's file must be absent"},
		{"absent.md", "skills/drift/SKILL.md is not on the base"},
		{"numbered.md", "row 1 is numbered 2"},
		{"noroot.md", "no \"Root cause:\" line"},
		{"sensroot.md", "the root cause matches a sensitive pattern"},
		{"missing.md", "no such file"},
		{"nopatch.md", "row 1: no patch"},
		{"strayp.md", "patch 2 has no row"},
		{"twicep.md", "two patches for row 1"},
		{"openp.md", "patch 1 has no closing"},
		{"otherp.md", "names another file than AGENTS.md"},
		{"noapply.md", "row 1: the patch does not apply to AGENTS.md on the base: error: patch failed"},
		{"senspatch.md", "row 1's patch matches a sensitive pattern"},
	} {
		_, err := run("coder", "propose", "t1", "--file", c.file)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.file, err, c.want)
			continue
		}
		if strings.Contains(err.Error(), "placeholder12") {
			t.Errorf("%s: the refusal shows the value: %v", c.file, err)
		}
	}
	if _, err := run("foureyes", "propose", "t1", "--file", "ok.md"); err == nil || !strings.Contains(err.Error(), "coder's, not foureyes's") {
		t.Fatalf("propose by another agent: %v", err)
	}
	out, err := run("coder", "propose", "t1", "--file", "ok.md")
	if err != nil || !strings.Contains(out, "open for the person") || !strings.Contains(out, "agentbus request done retro-t1") {
		t.Fatalf("propose: %q %v", out, err)
	}
	rec, err := b.Retro(ctx, "t1")
	if err != nil || rec.Rows[0].Blob != "b1" || rec.Rows[1].Blob != bus.RetroBlobAbsent || len(rec.Notes) != 1 || !strings.Contains(rec.Notes[0], "420 lines") {
		t.Fatalf("filed %+v, %v", rec, err)
	}
	for _, r := range rec.Rows { // the exact text, its digest over file, blob and patch
		if !strings.HasPrefix(r.Patch, "--- ") || r.Digest != bus.RetroPatchDigest(r.File, r.Blob, r.Patch) {
			t.Fatalf("row %d filed with patch %q digest %q", r.N, r.Patch, r.Digest)
		}
	}
	if !strings.Contains(rec.Rows[0].Patch, "\n | not a table row |\n+Read both verdicts.\n") {
		t.Fatalf("row 1's patch is not the file's block: %q", rec.Rows[0].Patch)
	}
	// route and withdraw are master's
	if _, err := run("coder", "withdraw", "t1"); err == nil || !strings.Contains(err.Error(), "master's act") {
		t.Fatalf("withdraw by coder: %v", err)
	}
	if _, _, err := b.Answer(ctx, rec.AskID, "p1", "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if out, err := run("master", "withdraw", "t1"); err != nil || !strings.Contains(out, "now agentbus retro route t1") {
		t.Fatalf("withdraw: %q %v", out, err)
	}
	if out, err := run("master", "route", "t1"); err != nil || !strings.Contains(out, "routed to docs") {
		t.Fatalf("route: %q %v", out, err)
	}
	// show: p1 accepted with its entry, p2 unanswered; the new skill's file
	// appeared on the base since: a conflict; the skill changed: re-read
	base["skills/drift/SKILL.md"] = gitFile{Blob: "d1", Exists: true}
	base["skills/agent-bus/SKILL.md"] = gitFile{Blob: "b2", Exists: true}
	out, err = run("docs", "show", "t1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"retro t1 · routed", "1. accepted (", "2. unanswered",
		"   digest: " + rec.Rows[0].Digest + "\n   | --- a/skills/agent-bus/SKILL.md\n", "   | +Read both verdicts.\n", "conflict: skills/drift/SKILL.md exists on the base now", "changed since propose (b2 now)", "note: skills/agent-bus/SKILL.md has 420 lines"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	for _, self := range []string{"coder", "master", ""} { // docs alone closes it (reviewer-codex on r1)
		if _, err := run(self, "close", "t1", "--pr", "77"); err == nil || !strings.Contains(err.Error(), "docs's act") {
			t.Fatalf("close by %q: %v", self, err)
		}
	}
	if rec, _ := b.Retro(ctx, "t1"); rec.State != bus.RetroRouted {
		t.Fatalf("a refused close changed it: %s", rec.State)
	}
	if out, err := run("docs", "close", "t1", "--pr", "77"); err != nil || !strings.Contains(out, "closed (PR 77)") {
		t.Fatalf("close: %q %v", out, err)
	}
	if out, err := run("", "rejected"); err != nil || !strings.Contains(out, "no rejected proposal") {
		t.Fatalf("rejected: %q %v", out, err)
	}
}

// agentbus ask refuses the retro author, as it does agentbus's own.
func TestAskRefusesTheRetroAuthor(t *testing.T) {
	var out, errw bytes.Buffer
	if code := runAsk(context.Background(), nil, []string{bus.RetroSender}, strings.NewReader(`{}`), emptyEnv, &out, &errw); code == 0 || !strings.Contains(errw.String(), "reserved") {
		t.Fatalf("exit %d, %q", code, errw.String())
	}
}

// foureyes on r1: with the reply trimmed from the cmd stream, show reads it
// from the archive (Replies, wired into the bus); without one the person's
// yes is unverified, never rejected.
func TestRetroShowReadsTheArchive(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	roughTask(t, b, "t2")
	board, _ := b.Board(ctx)
	ev := board["t2"].Request.ID
	base := fakeBase{"AGENTS.md": {Blob: "a1", Lines: 10, Exists: true}}
	files := map[string]string{"r.md": retroTable(fmt.Sprintf("| 1 | a lesson | %s | context | AGENTS.md | edit it |", ev)) + patchBlock(1, "AGENTS.md", "A rule.", false)}
	p := retroPlus(base, files, nil)
	var out bytes.Buffer
	if err := runRetro(ctx, retroDeps{Bus: b, Self: "coder", Getenv: emptyEnv, Master: "master", Plus: p}, []string{"propose", "t2", "--file", "r.md"}, &out); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.Retro(ctx, "t2")
	if _, _, err := b.Answer(ctx, rec.AskID, "p1", "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	saved, err := b.Thread(ctx, rec.AskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.XTrimMaxLen(ctx, bus.StreamKey(b.Project(), "cmd"), 0).Err(); err != nil {
		t.Fatal(err)
	}
	show := func(p retroPlusDeps) string {
		t.Helper()
		var out bytes.Buffer
		if err := runRetro(ctx, retroDeps{Bus: b, Self: "docs", Getenv: emptyEnv, Master: "master", Plus: p}, []string{"show", "t2"}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := show(p); !strings.Contains(got, "1. unverified") {
		t.Fatalf("no archive:\n%s", got)
	}
	p.Replies = func(context.Context, string) ([]bus.Event, error) { return saved, nil }
	if got := show(p); !strings.Contains(got, "1. accepted (") {
		t.Fatalf("with the archive:\n%s", got)
	}
}

// reviewer-codex on baca405e: once routed, show calls a row accepted only
// while it is the text the person approved; rewritten after route, it reads
// unverified with why, and docs applies only accepted rows.
func TestRetroShowRoutedRowRewritten(t *testing.T) {
	b, rc := dialMain(t)
	ctx := context.Background()
	roughTask(t, b, "t3")
	board, _ := b.Board(ctx)
	ev := board["t3"].Request.ID
	base := fakeBase{"AGENTS.md": {Blob: "a1", Lines: 10, Exists: true}}
	files := map[string]string{"r.md": retroTable(fmt.Sprintf("| 1 | a lesson | %s | context | AGENTS.md | edit it |", ev)) + patchBlock(1, "AGENTS.md", "A rule.", false)}
	p := retroPlus(base, files, nil)
	var out bytes.Buffer
	if err := runRetro(ctx, retroDeps{Bus: b, Self: "coder", Getenv: emptyEnv, Master: "master", Plus: p}, []string{"propose", "t3", "--file", "r.md"}, &out); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.Retro(ctx, "t3")
	if _, _, err := b.Answer(ctx, rec.AskID, "p1", "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RetroRoute(ctx, "t3"); err != nil {
		t.Fatal(err)
	}
	show := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := runRetro(ctx, retroDeps{Bus: b, Self: "docs", Getenv: emptyEnv, Master: "master", Plus: p}, []string{"show", "t3"}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := show(); !strings.Contains(got, "1. accepted (") {
		t.Fatalf("routed:\n%s", got)
	}
	r, _ := b.Retro(ctx, "t3")
	r.Rows[0].Change = "replacement text never shown to the person"
	raw, _ := json.Marshal(r)
	if err := rc.HSet(ctx, bus.RetrosKey(b.Project()), "t3", raw).Err(); err != nil {
		t.Fatal(err)
	}
	got := show()
	if strings.Contains(got, "1. accepted") || !strings.Contains(got, "1. unverified") || !strings.Contains(got, "changed after") {
		t.Fatalf("a row rewritten after route:\n%s", got)
	}
	// The patch itself rewritten (retro-peer-2): with a digest recomputed,
	// the question is no longer the one approved; with the old digest kept,
	// show also says the digest is not the bytes'.
	orig := rec.Rows[0]
	for _, keepDigest := range []bool{false, true} {
		r := rec
		r.Rows = []bus.RetroRow{orig}
		r.Outcomes, r.State = nil, ""
		cur, _ := b.Retro(ctx, "t3")
		r.Outcomes, r.State = cur.Outcomes, cur.State
		r.Rows[0].Patch = strings.Replace(orig.Patch, "+A rule.", "+Another rule, never shown.", 1)
		if !keepDigest {
			r.Rows[0].Digest = bus.RetroPatchDigest(orig.File, orig.Blob, r.Rows[0].Patch)
		}
		raw, _ := json.Marshal(r)
		if err := rc.HSet(ctx, bus.RetrosKey(b.Project()), "t3", raw).Err(); err != nil {
			t.Fatal(err)
		}
		got := show()
		if strings.Contains(got, "1. accepted") || !strings.Contains(got, "changed after") || !strings.Contains(got, "   | +Another rule, never shown.") {
			t.Fatalf("patch rewritten (digest kept %v):\n%s", keepDigest, got)
		}
		if strings.Contains(got, "NOT the digest") != keepDigest {
			t.Fatalf("patch rewritten (digest kept %v): the digest check:\n%s", keepDigest, got)
		}
	}
	// Closed, the rewritten row still reads unverified (security N1' on
	// retro-peer-1: show checks an accepted row whatever the state).
	if err := b.RetroClose(ctx, "t3", 5); err != nil {
		t.Fatal(err)
	}
	if got := show(); !strings.Contains(got, "· closed ·") || strings.Contains(got, "1. accepted") || !strings.Contains(got, "1. unverified") {
		t.Fatalf("a closed retro's rewritten row:\n%s", got)
	}
}
