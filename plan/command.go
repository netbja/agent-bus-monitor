package plan

import (
	"regexp"
	"strconv"
	"strings"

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
// A row that does not wait on the person has none. Every line returned is
// one printable line (validCheck), and a URL is built only from plain origin
// parts: anything else returns none. Pure: the caller resolves the forge
// (delivery.forge, origin).
func PersonCommand(r Row, f forge.Forge) []string {
	var out []string
	for _, l := range personCommand(r, f) {
		if !validCheck(l) { // one printable line, never an escape or a second line (security F1)
			return nil
		}
		out = append(out, l)
	}
	return out
}

// plainPart is a URL part built from the checkout's origin: host and repo
// one segment, owner segments joined by / (a GitLab group path), each of
// [A-Za-z0-9._-] and none . or .. (security F1 on plan-lifecycle-5).
var plainPart = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func plainURLParts(host, owner, repo string) bool {
	segs := append([]string{host, repo}, strings.Split(owner, "/")...)
	for _, s := range segs {
		if !plainPart.MatchString(s) || s == "." || s == ".." {
			return false
		}
	}
	return true
}

func personCommand(r Row, f forge.Forge) []string {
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
		if plainURLParts(f.Host, f.Owner, f.Repo) {
			return []string{"https://" + f.Host + "/" + f.Owner + "/" + f.Repo + "/-/merge_requests/" + n}
		}
	case forge.Bitbucket:
		if plainURLParts("bitbucket.org", f.Owner, f.Repo) {
			return []string{"https://bitbucket.org/" + f.Owner + "/" + f.Repo + "/pull-requests/" + n}
		}
	}
	return nil
}
