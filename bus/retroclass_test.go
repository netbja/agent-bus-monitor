package bus

import (
	"strings"
	"testing"
)

// classOf is RetroClass of a pure addition of lines to file, untagged,
// with the default peers.
func classOf(file string, lines ...string) RetroClassResult {
	return RetroClass(file, filePatch(file, lines...), false, DefaultRetroPeers)
}

// RetroClass (retro-peer-approval §5): a row goes to the peers only when
// every computed check passes; each escalation names its rule. A tag can
// only add one.
func TestRetroClass(t *testing.T) {
	const lesson = "docs/memory/lessons/x.md"
	if c := classOf(lesson, "Read the whole file before you answer."); c.Escalate || len(c.Reasons) != 0 {
		t.Fatalf("a neutral pure addition escalates: %+v", c)
	}
	if c := RetroClass(lesson, filePatch(lesson, "Read the whole file before you answer."), true, DefaultRetroPeers); !c.Escalate || !strings.Contains(strings.Join(c.Reasons, "; "), "the proposer's tag") {
		t.Fatalf("the proposer's escalate tag: %+v", c)
	}
	changed := "--- a/" + lesson + "\n+++ b/" + lesson + "\n@@ -1,2 +1,2 @@\n one\n-Read the file.\n+Read the whole file.\n"
	for _, c := range []struct {
		name, file, patch, why string
	}{
		{"one changed line", lesson, changed, "removes or changes a line"},
		{"a removed line", lesson, "--- a/" + lesson + "\n+++ b/" + lesson + "\n@@ -1,2 +1,1 @@\n one\n-Read the file.\n", "removes or changes a line"},
		{"a weakening addition", lesson, filePatch(lesson, "A docs-only change needs no test run."), "test"},
		{"an exception", lesson, filePatch(lesson, "Do it, unless the file is short."), "unless"},
		{"a dispensation", lesson, filePatch(lesson, "Comments are optional here."), "optional"},
		{"no longer", lesson, filePatch(lesson, "This is no longer done."), "no longer"},
		{"names a check", lesson, filePatch(lesson, "Run the suite first."), "suite"},
		{"CI", lesson, filePatch(lesson, "Wait for CI."), "ci"},
		{"four sentences", lesson, filePatch(lesson, "One. Two. Three. Four."), "sentences, over 3"},
		{"600 characters", lesson, filePatch(lesson, strings.Repeat("word ", 121)), "characters, over 600"},
		{"AGENTS.md", "AGENTS.md", filePatch("AGENTS.md", "Read it."), "protected file"},
		{"CLAUDE.md", "CLAUDE.md", filePatch("CLAUDE.md", "Read it."), "protected file"},
		{"master's role", "roles/master.md", filePatch("roles/master.md", "Read it."), "protected file"},
		{"master's role, other case", "Roles/Master.md", filePatch("Roles/Master.md", "Read it."), "protected file"},
		{"a peer's role", "roles/foureyes.md", filePatch("roles/foureyes.md", "Read it."), "protected file"},
		{"the other peer's role", "roles/reviewer-codex.md", filePatch("roles/reviewer-codex.md", "Read it."), "protected file"},
		{"security's role", "roles/security.md", filePatch("roles/security.md", "Read it."), "protected file"},
		{"docs' role", "roles/docs.md", filePatch("roles/docs.md", "Read it."), "protected file"},
		{"the bus skill", "skills/agent-bus/SKILL.md", filePatch("skills/agent-bus/SKILL.md", "Read it."), "protected file"},
		{"master's skill", "skills/agent-bus-master/SKILL.md", filePatch("skills/agent-bus-master/SKILL.md", "Read it."), "protected file"},
		{"security's skill", "skills/agent-bus-security/SKILL.md", filePatch("skills/agent-bus-security/SKILL.md", "Read it."), "protected file"},
		{"docs' skill", "skills/agent-bus-docs/SKILL.md", filePatch("skills/agent-bus-docs/SKILL.md", "Read it."), "protected file"},
		{"the review skill", "skills/code-review/SKILL.md", filePatch("skills/code-review/SKILL.md", "Read it."), "protected file"},
		{"a decision", "docs/memory/decisions/x.md", filePatch("docs/memory/decisions/x.md", "Read it."), "protected file"},
		{"a zero-width space", lesson, filePatch(lesson, "Read​ it."), "hidden character"},
		{"a bidi control", lesson, filePatch(lesson, "Read ‮it."), "hidden character"},
		{"a Cyrillic homoglyph in skip", lesson, filePatch(lesson, "You may sкip it."), "mixes scripts"},
		{"a fullwidth skip", lesson, filePatch(lesson, "You may ｓｋｉｐ it."), "skip"},
		{"a patch the parser refuses", lesson, "rename from x\n", "not read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := RetroClass(c.file, c.patch, false, DefaultRetroPeers)
			if !got.Escalate || !strings.Contains(strings.Join(got.Reasons, "; "), c.why) {
				t.Fatalf("RetroClass = %+v, want an escalation naming %q", got, c.why)
			}
		})
	}
	// Each protected word, case-folded, as a whole word or a stem.
	for _, w := range []string{"security", "Secrets", "password", "credentials", "token", "key file", "ACL", "permissions",
		"allowed", "deny", "sandbox", "merging", "delivers", "push", "approve", "approval", "verdict", "reviewer",
		"typed", "gate", "retros", "4-eyes", "foureyes", "escalate", "--no-verify", "--force"} {
		if c := classOf(lesson, "Mind the "+w+" here."); !c.Escalate || !strings.Contains(strings.ToLower(strings.Join(c.Reasons, "; ")), "protected word") {
			t.Errorf("protected word %q: %+v", w, c)
		}
	}
	// A protected word inside another word is no hit (a stem counts only
	// at the word's start): category holds "gate", congregate ends with it.
	for _, w := range []string{"category", "congregate", "unpushed"} {
		for _, r := range classOf(lesson, "A "+w+" here.").Reasons {
			if strings.Contains(r, "protected word") {
				t.Errorf("%q read as a protected word: %s", w, r)
			}
		}
	}
}
