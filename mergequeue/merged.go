package mergequeue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The forge's merged PRs (plan-lifecycle §A3, the person's follow-up of ask
// 1795852308652-0): the second source of unplanned work, the PRs merged into
// the delivery base since the plan's load. No git history is parsed.

// MergedPR is a PR the forge lists merged. MergedAt is Unix ms;
// MergeCommit is "" when the forge gives none.
type MergedPR struct {
	Number                   int
	Title, URL, Branch, Head string
	MergeCommit              string
	MergedAt                 int64
}

type ghMergedPR struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
	MergeCommit *struct {
		Oid string `json:"oid"`
	} `json:"mergeCommit"`
	MergedAt string `json:"mergedAt"`
}

// ReadGitHubMerged lists the PRs merged into base since since, as
// ReadGitHub reads the open ones: gh from env's PATH (the caller hardens
// env), its own credentials, bounded by ctx, the free text cleaned. A list
// of exactly the limit is ErrIncomplete; a malformed one an error.
func ReadGitHubMerged(ctx context.Context, dir string, env []string, base string, since time.Time) ([]MergedPR, error) {
	if !validBranchName(base) {
		return nil, fmt.Errorf("invalid base %q", base)
	}
	out, err := run(ctx, dir, env, "gh", "pr", "list", "--state", "merged", "--base", base,
		"--search", "merged:>="+since.UTC().Format("2006-01-02T15:04:05Z"),
		"--json", "number,title,url,headRefName,headRefOid,mergeCommit,mergedAt", "--limit", fmt.Sprint(ghLimit))
	if err != nil {
		return nil, err
	}
	var raw []ghMergedPR
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, errors.New("gh answered something that is not its JSON list")
	}
	if len(raw) >= ghLimit {
		return nil, fmt.Errorf("the merged PRs: %w", ErrIncomplete)
	}
	return parseMerged(raw)
}

// MergedLastMax bounds ReadGitHubMergedLast's n (gh is asked for twice n).
const MergedLastMax = bus.MiningMaxPRs

// ReadGitHubMergedLast is the n newest PRs merged into base (claude-bp §6,
// agentbus mine's window), oldest first. gh lists by creation, not by merge,
// so it is asked for twice n and the n newest by merge time are kept.
func ReadGitHubMergedLast(ctx context.Context, dir string, env []string, base string, n int) ([]MergedPR, error) {
	if !validBranchName(base) {
		return nil, fmt.Errorf("invalid base %q", base)
	}
	if n < 1 || n > MergedLastMax {
		return nil, fmt.Errorf("the number of merged PRs: 1 to %d, not %d", MergedLastMax, n)
	}
	out, err := run(ctx, dir, env, "gh", "pr", "list", "--state", "merged", "--base", base,
		"--json", "number,title,url,headRefName,headRefOid,mergeCommit,mergedAt", "--limit", fmt.Sprint(2*n))
	if err != nil {
		return nil, err
	}
	var raw []ghMergedPR
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, errors.New("gh answered something that is not its JSON list")
	}
	prs, err := parseMerged(raw)
	if err != nil {
		return nil, err
	}
	sort.Slice(prs, func(i, j int) bool { return prs[i].MergedAt > prs[j].MergedAt })
	if len(prs) > n {
		prs = prs[:n]
	}
	sort.Slice(prs, func(i, j int) bool { return prs[i].MergedAt < prs[j].MergedAt })
	return prs, nil
}

// parseMerged checks and cleans gh's merged PRs.
func parseMerged(raw []ghMergedPR) ([]MergedPR, error) {
	prs := make([]MergedPR, 0, len(raw))
	for _, p := range raw {
		at, err := time.Parse(time.RFC3339, p.MergedAt)
		if p.Number <= 0 || !bus.ValidHead(p.HeadRefOid) || err != nil {
			return nil, errors.New("gh listed a merged PR with no valid number, head or merge time")
		}
		commit := ""
		if p.MergeCommit != nil {
			if !bus.ValidHead(p.MergeCommit.Oid) {
				return nil, errors.New("gh listed a merged PR with an invalid merge commit")
			}
			commit = p.MergeCommit.Oid
		}
		prs = append(prs, MergedPR{Number: p.Number, Title: cleanText(p.Title), URL: cleanText(p.URL), Branch: cleanText(p.HeadRefName),
			Head: p.HeadRefOid, MergeCommit: commit, MergedAt: at.UnixMilli()})
	}
	return prs, nil
}
