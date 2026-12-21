package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// claude-bp §6: the mining wake's merge count, the forge's merged PRs into
// the project's base since the window's start; anything else is an error
// (an unknown count), never 0.

func TestMiningMergedCountsTheForgesMergedPRs(t *testing.T) {
	c, _ := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	var calls []string
	c.githubMerged = func(_ context.Context, _ string, _ []string, base string, since time.Time) ([]mergequeue.MergedPR, error) {
		calls = append(calls, base+"@"+since.UTC().Format(time.RFC3339))
		return make([]mergequeue.MergedPR, 7), nil
	}
	since := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	n, err := c.mergedSince(context.Background(), since)
	if err != nil || n != 7 {
		t.Fatalf("mergedSince = %d, %v; want 7", n, err)
	}
	if len(calls) != 1 || calls[0] != "main@2026-12-06T00:00:00Z" {
		t.Fatalf("forge calls = %q, want one read of the base since the window", calls)
	}
}

func TestMiningMergedPastTheForgeLimitIsDue(t *testing.T) {
	c, _ := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.githubMerged = func(context.Context, string, []string, string, time.Time) ([]mergequeue.MergedPR, error) {
		return nil, fmt.Errorf("the merged PRs: %w", mergequeue.ErrIncomplete)
	}
	if n, err := c.mergedSince(context.Background(), time.Now()); err != nil || n != math.MaxInt32 {
		t.Fatalf("a cut list = %d, %v; want more than any setting", n, err)
	}
}

func TestMiningMergedUnknownWithoutAReader(t *testing.T) {
	read := func(context.Context, string, []string, string, time.Time) ([]mergequeue.MergedPR, error) {
		t.Fatal("the forge was read")
		return nil, nil
	}
	// No gh.
	c, _ := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.hasGH = func([]string) bool { return false }
	c.githubMerged = read
	if _, err := c.mergedSince(context.Background(), time.Now()); err == nil || !strings.Contains(err.Error(), "no forge reader") {
		t.Fatalf("no gh = %v", err)
	}
	// A local forge.
	c2, _ := mqChore(t, "/srv/git/r.git")
	c2.githubMerged = read
	if _, err := c2.mergedSince(context.Background(), time.Now()); err == nil || !strings.Contains(err.Error(), "no forge reader") {
		t.Fatalf("local = %v", err)
	}
	// A failed origin read, and a failed forge read.
	c3, _ := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c3.origin = func(context.Context, string, []string) (string, bool, error) {
		return "", false, errors.New("git broke")
	}
	c3.githubMerged = read
	if _, err := c3.mergedSince(context.Background(), time.Now()); err == nil {
		t.Fatal("a failed origin read gave a count")
	}
	c4, _ := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c4.githubMerged = func(context.Context, string, []string, string, time.Time) ([]mergequeue.MergedPR, error) {
		return nil, errors.New("gh: HTTP 502")
	}
	if _, err := c4.mergedSince(context.Background(), time.Now()); err == nil {
		t.Fatal("a failed forge read gave a count")
	}
}

func TestMiningSettingsAreRead(t *testing.T) {
	env := map[string]string{"AGENT_BUS_MINING_EVERY_DAYS": "3", "AGENT_BUS_MINING_EVERY_PRS": "0"}
	days, prs := miningSettings(func(k string) string { return env[k] })()
	if days != 3 || prs != 0 {
		t.Fatalf("settings = %d, %d", days, prs)
	}
	days, prs = miningSettings(func(string) string { return "" })()
	if days != 14 || prs != 50 {
		t.Fatalf("defaults = %d, %d", days, prs)
	}
}
