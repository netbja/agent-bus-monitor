package mergequeue

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cleaning-up-agents §8.2: a delivery link is judged by its pull request,
// never by the head's ancestry (a squash merge leaves the head out of the
// base): merged only when gh says MERGED with the recorded head and base.
func TestPRMerged(t *testing.T) {
	for _, c := range []struct {
		name, out string
		code      int
		want      bool
		err       bool
	}{
		{"merged", `{"state":"MERGED","headRefOid":"` + hA + `","baseRefName":"dev"}`, 0, true, false},
		{"open", `{"state":"OPEN","headRefOid":"` + hA + `","baseRefName":"dev"}`, 0, false, false},
		{"closed", `{"state":"CLOSED","headRefOid":"` + hA + `","baseRefName":"dev"}`, 0, false, false},
		{"another head", `{"state":"MERGED","headRefOid":"` + hB + `","baseRefName":"dev"}`, 0, false, false},
		{"another base", `{"state":"MERGED","headRefOid":"` + hA + `","baseRefName":"main"}`, 0, false, false},
		{"gh fails", ``, 1, false, true},
		{"not json", `nope`, 0, false, true},
	} {
		dir, env := fakeGH(t, c.out, c.code)
		got, err := PRMerged(context.Background(), dir, env, 7, hA, "dev")
		if got != c.want || (err != nil) != c.err {
			t.Errorf("%s: %v %v", c.name, got, err)
		}
		if c.name == "merged" {
			args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
			if strings.TrimSpace(string(args)) != "pr view 7 --json state,headRefOid,baseRefName" {
				t.Errorf("gh %q", args)
			}
		}
	}
	if _, err := PRMerged(context.Background(), t.TempDir(), nil, 0, hA, "dev"); err == nil {
		t.Error("PR 0 judged")
	}
}
