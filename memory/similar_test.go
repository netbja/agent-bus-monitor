package memory

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// mem new's duplicate check (the person's brief, §6, borrowed from Engram):
// an existing note whose title shares words with the new one is listed, so
// the agent updates or supersedes it instead of adding a duplicate. Shared
// words only, no index: case and punctuation do not matter, short words and
// common ones do not count.
func TestSimilarNotes(t *testing.T) {
	root := t.TempDir()
	note := func(rel, body string) {
		p := filepath.Join(root, "docs", "memory", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	front := "---\nid: x\nproject: demo\n---\n"
	note("lessons/2026-09-19-worktrees-in-tmp.md", front+"# A worktree in /tmp holds work that nothing else holds\n")
	note("decisions/2026-11-16-dev-branch-flow.md", front+"# PRs merge into dev; main takes only promotions\n")
	note("open-questions/2026-11-14-hot-files.md", front+"# Hot files: what every PR edits\n")
	note("journal/2026-10-01-day.md", front+"# Worktrees cleaned up on the test host\n")
	note("lessons/2026-09-20-no-heading.md", front+"Body without a heading.\n")
	note("PROTOCOL.md", "# Worktree protocol for tmp work\n") // not a note
	got, unread := SimilarNotes(root, "Worktrees in /tmp: work nothing else keeps")
	var rels []string
	for _, s := range got {
		rels = append(rels, s.Path)
	}
	if !slices.Equal(rels, []string{"docs/memory/lessons/2026-09-19-worktrees-in-tmp.md"}) || len(unread) != 0 {
		t.Fatalf("similar %v, unread %v", got, unread)
	}
	if got[0].Title != "A worktree in /tmp holds work that nothing else holds" {
		t.Fatalf("title %q", got[0].Title)
	}
	// One shared word is not enough when both titles have more.
	if got, _ := SimilarNotes(root, "Hot reload of the dispatcher"); len(got) != 0 {
		t.Fatalf("one word: %v", got)
	}
	// Common words are not shared words.
	if got, _ := SimilarNotes(root, "What every dispatcher wakes"); len(got) != 0 {
		t.Fatalf("stop words: %v", got)
	}
	// A title of one significant word (a plural s does not matter): that word is enough.
	if got, _ := SimilarNotes(root, "Promotion"); len(got) != 1 || got[0].Path != "docs/memory/decisions/2026-11-16-dev-branch-flow.md" {
		t.Fatalf("one-word title: %v", got)
	}
	// A note without a heading is compared by its file name.
	if got, _ := SimilarNotes(root, "No heading notes"); len(got) != 1 || got[0].Path != "docs/memory/lessons/2026-09-20-no-heading.md" {
		t.Fatalf("by file name: %v", got)
	}
	// Nothing alike: nothing.
	if got, unread := SimilarNotes(root, "Redis stream trimming"); len(got) != 0 || len(unread) != 0 {
		t.Fatalf("unrelated: %v %v", got, unread)
	}
	// A note that cannot be read is named, never taken as unlike.
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-0 file")
	}
	bad := filepath.Join(root, "docs", "memory", "lessons", "2026-09-21-unreadable.md")
	if err := os.WriteFile(bad, []byte("# Redis stream trimming\n"), 0); err != nil {
		t.Fatal(err)
	}
	if _, unread := SimilarNotes(root, "Redis stream trimming"); !slices.Equal(unread, []string{"docs/memory/lessons/2026-09-21-unreadable.md"}) {
		t.Fatalf("unread %v", unread)
	}
	// A title with no significant word is alike nothing, and still names it
	// (reviewer-codex).
	if got, unread := SimilarNotes(root, "and 42"); len(got) != 0 || !slices.Equal(unread, []string{"docs/memory/lessons/2026-09-21-unreadable.md"}) {
		t.Fatalf("no significant word: %v %v", got, unread)
	}
}
