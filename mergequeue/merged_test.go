package mergequeue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mergedJSON(n int, head, commit string) string {
	return fmt.Sprintf(`{"number":%d,"title":"t%d","url":"https://github.com/o/r/pull/%d","headRefName":"b%d","headRefOid":%q,"mergeCommit":{"oid":%q},"mergedAt":"2026-11-30T08:00:00Z"}`, n, n, n, n, head, commit)
}

// plan-lifecycle §A3: the PRs merged into the base since the plan's load,
// read the way ReadGitHub reads: gh from env's PATH, the free text cleaned,
// a list of exactly the limit incomplete, a malformed one an error.
func TestReadGitHubMerged(t *testing.T) {
	since := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	dir, env := fakeGH(t, "["+mergedJSON(901, hA, hB)+`,{"number":902,"title":"x \u001b[31m","url":"u","headRefName":"b","headRefOid":"`+hB+`","mergeCommit":null,"mergedAt":"2026-11-30T09:00:00Z"}]`, 0)
	prs, err := ReadGitHubMerged(context.Background(), dir, env, "dev", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 || prs[0].Number != 901 || prs[0].Head != hA || prs[0].MergeCommit != hB || prs[0].Branch != "b901" ||
		prs[0].MergedAt != time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC).UnixMilli() || prs[1].MergeCommit != "" || strings.ContainsRune(prs[1].Title, 0x1b) {
		t.Fatalf("%+v", prs)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
	if want := "pr list --state merged --base dev --search merged:>=2026-11-28T10:00:00Z --json number,title,url,headRefName,headRefOid,mergeCommit,mergedAt --limit 1000"; strings.TrimSpace(string(args)) != want {
		t.Fatalf("args %q", args)
	}
	// Exactly the limit: incomplete, never a partial list read as whole.
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < ghLimit; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(mergedJSON(i+1, hA, hB))
	}
	b.WriteString("]")
	dir, env = fakeGH(t, b.String(), 0)
	if _, err := ReadGitHubMerged(context.Background(), dir, env, "dev", since); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("the limit: %v", err)
	}
	for name, c := range map[string]struct {
		out  string
		code int
	}{
		"gh fails":      {"", 1},
		"not JSON":      {"nope", 0},
		"no number":     {"[" + mergedJSON(0, hA, hB) + "]", 0},
		"a bad head":    {"[" + mergedJSON(5, "xyz", hB) + "]", 0},
		"a bad commit":  {"[" + mergedJSON(5, hA, "xyz") + "]", 0},
		"no merge time": {`[{"number":5,"headRefOid":"` + hA + `","mergedAt":""}]`, 0},
	} {
		dir, env := fakeGH(t, c.out, c.code)
		if _, err := ReadGitHubMerged(context.Background(), dir, env, "dev", since); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// A base that is no branch name is refused before gh runs.
	dir, env = fakeGH(t, "[]", 0)
	if _, err := ReadGitHubMerged(context.Background(), dir, env, "--help", since); err == nil {
		t.Fatal("a flag as the base")
	}
	if _, err := os.Stat(filepath.Join(dir, "args.txt")); err == nil {
		t.Fatal("gh ran on a bad base")
	}
}

// claude-bp §6: agentbus mine's window, the n newest merged PRs: gh asked
// for twice n (it lists by creation), the n newest by merge time kept,
// oldest first; n out of 1..500 refused.
func TestReadGitHubMergedLast(t *testing.T) {
	at := func(n int, ts string) string {
		return fmt.Sprintf(`{"number":%d,"title":"t","url":"u","headRefName":"b%d","headRefOid":%q,"mergeCommit":null,"mergedAt":%q}`, n, n, hA, ts)
	}
	dir, env := fakeGH(t, "["+at(10, "2026-12-01T00:00:00Z")+","+at(12, "2026-12-03T00:00:00Z")+","+at(11, "2026-12-02T00:00:00Z")+"]", 0)
	prs, err := ReadGitHubMergedLast(context.Background(), dir, env, "dev", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 || prs[0].Number != 11 || prs[1].Number != 12 {
		t.Fatalf("%+v, want #11 then #12", prs)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
	if want := "pr list --state merged --base dev --json number,title,url,headRefName,headRefOid,mergeCommit,mergedAt --limit 4"; strings.TrimSpace(string(args)) != want {
		t.Fatalf("args %q", args)
	}
	for _, n := range []int{0, -1, 501} {
		if _, err := ReadGitHubMergedLast(context.Background(), dir, env, "dev", n); err == nil {
			t.Fatalf("n=%d accepted", n)
		}
	}
	dir, env = fakeGH(t, "nope", 0)
	if _, err := ReadGitHubMergedLast(context.Background(), dir, env, "dev", 2); err == nil {
		t.Fatal("not JSON accepted")
	}
}
