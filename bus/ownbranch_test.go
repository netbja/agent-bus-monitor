package bus

import "testing"

// code-intel §7: a rename applies only in the agent's own task worktree: its
// branch is the work_branch of a request this agent holds (accepted or
// review), and no other agent's open request (accepted, review, blocked)
// names it, as work_branch or as review's branch.
func TestOwnsWorkBranch(t *testing.T) {
	req := func(target, state, work, branch string) BoardEntry {
		return BoardEntry{State: state, Request: &RequestInfo{Target: target, WorkBranch: work, Branch: branch}}
	}
	mine := map[string]BoardEntry{"t1": req("coder", "accepted", "coder/t1", "")}
	for name, c := range map[string]struct {
		board  map[string]BoardEntry
		branch string
		want   bool
	}{
		"accepted":                 {mine, "coder/t1", true},
		"in review":                {map[string]BoardEntry{"t1": req("coder", "review", "coder/t1", "coder/t1")}, "coder/t1", true},
		"another branch":           {mine, "coder/t2", false},
		"detached":                 {mine, "", false},
		"done":                     {map[string]BoardEntry{"t1": req("coder", "done", "coder/t1", "")}, "coder/t1", false},
		"blocked":                  {map[string]BoardEntry{"t1": req("coder", "blocked", "coder/t1", "")}, "coder/t1", false},
		"another's":                {map[string]BoardEntry{"t1": req("coder2", "accepted", "coder/t1", "")}, "coder/t1", false},
		"only review's":            {map[string]BoardEntry{"t1": req("coder", "review", "", "coder/t1")}, "coder/t1", false},
		"no request":               {map[string]BoardEntry{"t1": {State: "accepted", Branch: "coder/t1"}}, "coder/t1", false},
		"claimed by other":         {map[string]BoardEntry{"t1": req("coder", "accepted", "coder/t1", ""), "t2": req("coder2", "blocked", "coder/t1", "")}, "coder/t1", false},
		"other's review":           {map[string]BoardEntry{"t1": req("coder", "accepted", "coder/t1", ""), "t2": req("coder2", "review", "", "coder/t1")}, "coder/t1", false},
		"other's done":             {map[string]BoardEntry{"t1": req("coder", "accepted", "coder/t1", ""), "t2": req("coder2", "done", "coder/t1", "coder/t1")}, "coder/t1", true},
		"two of mine":              {map[string]BoardEntry{"t1": req("coder", "accepted", "coder/t1", ""), "t2": req("coder", "review", "coder/t1", "")}, "coder/t1", true},
		"detached, no work branch": {map[string]BoardEntry{"t1": req("coder", "accepted", "", "")}, "", false},
		"empty board":              {nil, "coder/t1", false},
	} {
		if got := OwnsWorkBranch(c.board, "coder", c.branch); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
