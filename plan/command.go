package plan

import (
	"strconv"

	"github.com/netbja/agent-bus-monitor/forge"
)

// PersonCommand is what the person runs for a row that waits on them
// (plan-lifecycle §A6), one line each, nil when there is none:
//   - the plan's own command, on a person task;
//   - else one derived from the wait: a merge with a PR, `gh pr merge <n>`
//     on GitHub, the PR's URL on GitLab or Bitbucket, nothing on a forge
//     with no request page; an open ask, busmon's For you and the equivalent
//     `agentbus answer`;
//   - anything else, nothing (no "talk to master" either).
//
// A row that does not wait on the person has none. Pure: the caller resolves
// the forge (delivery.forge, origin).
func PersonCommand(r Row, f forge.Forge) []string {
	if r.State != Waiting {
		return nil
	}
	if r.Task.Owner == Person && r.Task.Command != "" {
		return []string{r.Task.Command}
	}
	if r.Ask != "" {
		return []string{"answer in busmon: For you, ask " + r.Ask,
			"agentbus answer " + r.Ask + " <question> --choice <label>"}
	}
	if r.PR <= 0 {
		return nil
	}
	n := strconv.Itoa(r.PR)
	switch f.Kind {
	case forge.GitHub:
		return []string{"gh pr merge " + n}
	case forge.GitLab:
		if f.Host != "" && f.Owner != "" && f.Repo != "" {
			return []string{"https://" + f.Host + "/" + f.Owner + "/" + f.Repo + "/-/merge_requests/" + n}
		}
	case forge.Bitbucket:
		if f.Owner != "" && f.Repo != "" {
			return []string{"https://bitbucket.org/" + f.Owner + "/" + f.Repo + "/pull-requests/" + n}
		}
	}
	return nil
}
