package bus

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

const patchFile = "skills/agent-bus/SKILL.md"

// withPatch gives row a pure addition of its lesson to its file, and the
// patch's digest.
func withPatch(row *RetroRow) {
	row.Patch = filePatch(row.File, row.Lesson)
	row.Digest = RetroPatchDigest(row.File, row.Blob, row.Patch)
}

// retroPatchOf is a pure addition to patchFile after its line 2.
func retroPatchOf(added ...string) string { return filePatch(patchFile, added...) }

// filePatch is a pure addition to file after its line 2.
func filePatch(file string, added ...string) string {
	p := "--- a/" + file + "\n+++ b/" + file + "\n" +
		"@@ -2,1 +2," + strconv.Itoa(1+len(added)) + " @@\n context line\n"
	for _, a := range added {
		p += "+" + a + "\n"
	}
	return p
}

// ParseRetroPatch is the one parser of a retro row's patch (retro-peer
// §4.1, §5): one file section for the row's own file, unified hunks whose
// counts match their lines, and nothing git would read as anything but a
// text change. Every refusal names why.
func TestParseRetroPatch(t *testing.T) {
	mod := "diff --git a/" + patchFile + " b/" + patchFile + "\n--- a/" + patchFile + "\n+++ b/" + patchFile + "\n" +
		"@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n@@ -9,0 +10,1 @@\n+tail\n"
	p, err := ParseRetroPatch(patchFile, mod)
	if err != nil {
		t.Fatalf("a modifying patch: %v", err)
	}
	if p.New || p.Hunks != 2 || strings.Join(p.Added, "|") != "TWO|tail" || strings.Join(p.Removed, "|") != "two" {
		t.Fatalf("parsed %+v", p)
	}
	add, err := ParseRetroPatch(patchFile, retroPatchOf("a new rule."))
	if err != nil || len(add.Removed) != 0 || len(add.Added) != 1 {
		t.Fatalf("a pure addition: %+v, %v", add, err)
	}
	newSkill := "skills/fresh/SKILL.md"
	nw, err := ParseRetroPatch(newSkill, "--- /dev/null\n+++ b/"+newSkill+"\n@@ -0,0 +1,2 @@\n+# Fresh\n+body\n")
	if err != nil || !nw.New || len(nw.Added) != 2 {
		t.Fatalf("a new file from /dev/null: %+v, %v", nw, err)
	}

	head := "--- a/" + patchFile + "\n+++ b/" + patchFile + "\n"
	hunk := "@@ -1,1 +1,2 @@\n one\n+two\n"
	for _, c := range []struct{ name, file, patch, why string }{
		{"empty", patchFile, "", "empty"},
		{"no trailing newline", patchFile, strings.TrimSuffix(head+hunk, "\n"), "end with a newline"},
		{"no hunk", patchFile, head, "no hunk"},
		{"second file section", patchFile, head + hunk + "--- a/AGENTS.md\n+++ b/AGENTS.md\n" + hunk, "second file"},
		{"second diff --git", patchFile, head + hunk + "diff --git a/AGENTS.md b/AGENTS.md\n", "second file"},
		{"another path in ---", patchFile, "--- a/AGENTS.md\n+++ b/" + patchFile + "\n" + hunk, "AGENTS.md"},
		{"another path in +++", patchFile, "--- a/" + patchFile + "\n+++ b/AGENTS.md\n" + hunk, "AGENTS.md"},
		{"another path in diff --git", patchFile, "diff --git a/AGENTS.md b/AGENTS.md\n" + head + hunk, "AGENTS.md"},
		{"a path without a/", patchFile, "--- " + patchFile + "\n+++ b/" + patchFile + "\n" + hunk, patchFile},
		{"rename", patchFile, "diff --git a/" + patchFile + " b/" + patchFile + "\nrename from x\nrename to y\n" + head + hunk, "rename"},
		{"copy", patchFile, "copy from x\n" + head + hunk, "copy"},
		{"mode", patchFile, "old mode 100644\nnew mode 100755\n" + head + hunk, "mode"},
		{"new file mode", newSkill, "new file mode 100644\n--- /dev/null\n+++ b/" + newSkill + "\n@@ -0,0 +1,1 @@\n+x\n", "mode"},
		{"index", patchFile, "index 1234567..89abcde 100644\n" + head + hunk, "index"},
		{"similarity", patchFile, "similarity index 90%\n" + head + hunk, "similarity"},
		{"binary", patchFile, "Binary files a/x and b/x differ\n", "binary"},
		{"git binary", patchFile, "GIT binary patch\n", "binary"},
		{"no newline marker", patchFile, head + hunk + "\\ No newline at end of file\n", "No newline"},
		{"a CR", patchFile, head + "@@ -1,1 +1,2 @@\n one\r\n+two\n", "CR"},
		{"a CR on an added line", patchFile, head + "@@ -1,1 +1,2 @@\n one\n+two\r\n", "CR"},
		{"deletes the file", patchFile, "--- a/" + patchFile + "\n+++ /dev/null\n@@ -1,1 +0,0 @@\n-one\n", "deletes"},
		{"counts too short", patchFile, head + "@@ -1,2 +1,3 @@\n one\n+two\n", "count"},
		{"counts too long", patchFile, head + "@@ -1,1 +1,1 @@\n one\n+two\n", "outside a hunk"},
		{"a bare line in a hunk", patchFile, head + "@@ -1,2 +1,3 @@\n one\n\n+two\n", "bare"},
		{"a junk line", patchFile, head + hunk + "junk\n", "outside a hunk"},
		{"a bad header", patchFile, head + "@@ -x +1 @@\n+two\n", "hunk header"},
		{"a count past int", patchFile, head + "@@ -1,99999999999999999999 +1,2 @@\n one\n+two\n", "hunk header"},
		{"a new file's hunk not at 0", newSkill, "--- /dev/null\n+++ b/" + newSkill + "\n@@ -1,0 +1,1 @@\n+x\n", "new file"},
		{"only context", patchFile, head + "@@ -1,1 +1,1 @@\n one\n", "changes nothing"},
		{"new file with old lines", newSkill, "--- /dev/null\n+++ b/" + newSkill + "\n@@ -0,0 +1,2 @@\n one\n+x\n", "new file"},
		{"unclean ./", "./" + patchFile, head + hunk, "clean"},
		{"unclean ..", "skills/../AGENTS.md", head + hunk, "clean"},
		{"unclean /", "/" + patchFile, head + hunk, "clean"},
		{"unclean //", "skills//agent-bus/SKILL.md", head + hunk, "clean"},
		{"no file", "", head + hunk, "clean"},
		// git apply ends a header's name at a tab: the file written would be
		// the part before it (foureyes on 1be2fc94).
		{"a tab in an existing file's path", patchFile + "\tdocs/x.md",
			"--- a/" + patchFile + "\tdocs/x.md\n+++ b/" + patchFile + "\tdocs/x.md\n" + hunk, "clean"},
		{"a tab in a new file's path", "skills/new.md\tskills/agent-bus/x.md",
			"--- /dev/null\n+++ b/skills/new.md\tskills/agent-bus/x.md\n@@ -0,0 +1,1 @@\n+x\n", "clean"},
		{"another control character", "skills/a\x01b.md", "--- a/skills/a\x01b.md\n+++ b/skills/a\x01b.md\n" + hunk, "clean"},
		{"a DEL", "skills/a\x7fb.md", "--- a/skills/a\x7fb.md\n+++ b/skills/a\x7fb.md\n" + hunk, "clean"},
		{"a leading quote", `"skills/a.md`, "--- a/\"skills/a.md\n+++ b/\"skills/a.md\n" + hunk, "clean"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseRetroPatch(c.file, c.patch)
			if err == nil || !strings.Contains(err.Error(), c.why) {
				t.Fatalf("ParseRetroPatch = %v, want a refusal naming %q", err, c.why)
			}
		})
	}
}

// The row's digest binds file, blob and patch, each field kept apart: no
// byte moved from one field to its neighbour gives the same digest.
func TestRetroPatchDigest(t *testing.T) {
	d := RetroPatchDigest("a", "b", "c")
	if len(d) != 64 || d != RetroPatchDigest("a", "b", "c") {
		t.Fatalf("digest %q not a stable hex sha256", d)
	}
	for _, other := range [][3]string{{"a\nb", "", "c"}, {"a", "b\nc", ""}, {"a", "b", "c\n"}, {"A", "b", "c"}, {"a", "B", "c"}, {"a", "b", "C"}} {
		if RetroPatchDigest(other[0], other[1], other[2]) == d {
			t.Fatalf("%q gives the same digest as a,b,c", other)
		}
	}
}

// A retro row carries its exact patch and that patch's digest (§10 step 2):
// ValidateRetro refuses a row without one, a patch the parser refuses, a
// digest that is not the patch's, a patch from /dev/null on an existing file
// or one against a file for a new skill; and the ask shows the patch and its
// digest, so the person's yes (its question digest, step 1) binds the text.
func TestValidateRetroNeedsTheExactPatch(t *testing.T) {
	ok := retroRec("vp", "a lesson")
	if err := ValidateRetro(ok); err != nil {
		t.Fatalf("a row with its patch: %v", err)
	}
	for _, c := range []struct {
		name string
		edit func(*RetroRow)
		why  string
	}{
		{"no patch", func(r *RetroRow) { r.Patch, r.Digest = "", "" }, "no patch"},
		{"a refused patch", func(r *RetroRow) {
			r.Patch = "rename from x\n" + r.Patch
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "rename"},
		{"a wrong digest", func(r *RetroRow) { r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch+"+x\n") }, "digest"},
		{"no digest", func(r *RetroRow) { r.Digest = "" }, "digest"},
		{"a new file on an existing one", func(r *RetroRow) {
			r.Patch = "--- /dev/null\n+++ b/" + r.File + "\n@@ -0,0 +1,1 @@\n+x\n"
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "absent"},
		{"an edit of an absent file", func(r *RetroRow) {
			r.Blob = RetroBlobAbsent
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "absent"},
		{"a file that is not its destination's", func(r *RetroRow) { moveRow(r, "skill", "scripts/check.sh") }, "not a skill destination"},
		{"a blob with a newline", func(r *RetroRow) {
			r.Blob = "abc\n123"
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "line break"},
		{"too long", func(r *RetroRow) {
			r.Patch = retroPatchOf(strings.Repeat("x", RetroMaxPatch))
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "bytes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := retroRec("vp", "a lesson")
			c.edit(&r.Rows[0])
			if err := ValidateRetro(r); err == nil || !strings.Contains(err.Error(), c.why) {
				t.Fatalf("ValidateRetro = %v, want a refusal naming %q", err, c.why)
			}
		})
	}

	q := retroAskDef(ok, 1).Questions[0]
	if !strings.Contains(q.Context, "Patch:\n"+ok.Rows[0].Patch) || !strings.Contains(q.Context, "Digest: "+ok.Rows[0].Digest) {
		t.Fatalf("the ask's context does not show the patch and its digest:\n%s", q.Context)
	}
	other := ok
	other.Rows = []RetroRow{ok.Rows[0]}
	other.Rows[0].Patch = retroPatchOf("another rule.")
	other.Rows[0].Digest = RetroPatchDigest(other.Rows[0].File, other.Rows[0].Blob, other.Rows[0].Patch)
	if RetroQuestionDigest(retroAskDef(other, 1).Questions[0]) == RetroQuestionDigest(q) {
		t.Fatal("another patch gives the same question digest: the person's yes would not bind the text")
	}
}

// RetroApplicable is what retro apply asks of each row (§6.1, §10 step 2):
// accepted and bound to the text approved (RetroAccepted), with a patch the
// parser still reads as a change of the row's own file and whose digest is
// its bytes'. With the ACL off (Q1) an agent can rewrite a row and its
// outcome's digest together: the parser then still keeps git off any other
// file, and a stale row digest is still refused.
func TestRetroApplicable(t *testing.T) {
	b, ctx := retroWorld(t)
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	a := propose(t, b, ctx, retroRec("ta", "one", "two"))
	answer(t, b, ctx, a.AskID, 1, "yes")
	answer(t, b, ctx, a.AskID, 2, "later")
	if _, err := b.RetroRoute(ctx, "ta"); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.Retro(ctx, "ta")
	row, err := b.RetroApplicable(ctx, rec, 1)
	if err != nil || row.N != 1 || row.Patch != rec.Rows[0].Patch {
		t.Fatalf("the approved row: %+v, %v", row, err)
	}
	if _, err := b.RetroApplicable(ctx, rec, 2); err == nil || !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("a row answered later: %v", err)
	}
	if _, err := b.RetroApplicable(ctx, rec, 3); err == nil {
		t.Fatal("a row the retro does not hold")
	}
	// forged rewrites row 1 with f, and its outcome's digest to match the
	// question it now gives, as an agent can with the ACL off.
	forged := func(f func(*RetroRow)) RetroRecord {
		r := rec
		r.Rows = append([]RetroRow(nil), rec.Rows...)
		r.Outcomes = append([]RetroOutcome(nil), rec.Outcomes...)
		f(&r.Rows[0])
		q, _ := retroQuestionNow(r, 1)
		r.Outcomes[0].Digest = RetroQuestionDigest(q)
		return r
	}
	for _, c := range []struct {
		name string
		f    func(*RetroRow)
		why  string
	}{
		{"a patch for another file", func(r *RetroRow) {
			r.Patch = filePatch("AGENTS.md", "x")
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "another file"},
		{"a stale digest", func(r *RetroRow) { r.Patch = filePatch(r.File, "never reviewed") }, "digest"},
		{"no patch", func(r *RetroRow) { r.Patch, r.Digest = "", "" }, "before exact patches"},
		// The destination allowlist, re-checked on the bytes (security R2-1):
		// a clean path is not a retro's destination.
		{"code", func(r *RetroRow) { moveRow(r, "skill", "cmd/agentbus/main.go") }, "not a skill destination"},
		{"a workflow", func(r *RetroRow) { moveRow(r, "context", ".github/workflows/x.yml") }, "not a context destination"},
		{"a check script", func(r *RetroRow) { moveRow(r, "skill", "scripts/check.sh") }, "not a skill destination"},
		{"a lesson called a skill", func(r *RetroRow) { moveRow(r, "skill", "docs/memory/lessons/x.md") }, "not a skill destination"},
		{"an unknown destination", func(r *RetroRow) { moveRow(r, "code", "AGENTS.md") }, "not a code destination"},
		{"over the size cap", func(r *RetroRow) {
			r.Patch = filePatch(r.File, strings.Repeat("x", RetroMaxPatch))
			r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
		}, "bytes"},
	} {
		if _, err := b.RetroApplicable(ctx, forged(c.f), 1); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v, want a refusal naming %q", c.name, err, c.why)
		}
	}
	// The approving entry goes into docs' commit as a trailer (security
	// R2-2): one that is not a bus id is refused, so no line is added.
	bad := forged(func(*RetroRow) {})
	bad.Outcomes[0].Entry = "1-0\nApproved-By: the person"
	if _, err := b.RetroApplicable(ctx, bad, 1); err == nil || !strings.Contains(err.Error(), "not a bus id") {
		t.Errorf("a forged entry: %v", err)
	}
	if _, err := b.RetroApplicable(ctx, forged(func(*RetroRow) {}), 1); err != nil {
		t.Fatalf("the forge helper alone refuses: %v", err)
	}
}

// moveRow points a row at another destination and file, its patch and
// digest rewritten to match, as a writer of {p}:retros can.
func moveRow(r *RetroRow, dest, file string) {
	r.Destination, r.File = dest, file
	r.Patch = filePatch(file, "x")
	r.Digest = RetroPatchDigest(r.File, r.Blob, r.Patch)
}
