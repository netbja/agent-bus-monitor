// Package guardrail is the list of a managed repository's guardrail paths
// (claude-bp-guardrails-plan §2.1): the files whose change weakens the
// project's own checks. The list is .agentbus/guardrails, one gitignore-style
// glob per line, read from the base only (never from a worktree or a PR's
// head), plus a floor in Go the file cannot remove. The merge queue flags a PR
// that changes one (mergequeue), deliver never calls it small, and the launch
// denies a gated role's Edit and Write on them (rolecfg).
package guardrail

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/filepick"
)

// Path is the list's place in the repository, read at the base's tip.
const Path = ".agentbus/guardrails"

// Floor are the paths always guarded, whatever the file says: the file adds
// paths and cannot drop these, so it cannot drop itself (the same rule as
// delivery.never_small, which only narrows).
var Floor = []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md"}

// Default is doctor setup's content for the file, before the dependency
// manifests BUILD.md's Verify block names a tool for.
var Default = []string{
	".agentbus/**", ".claude/**", "scripts/check.sh", "tests/acceptance/**", "REVIEW.md", "BUILD.md",
	".github/**", ".gitlab-ci.yml", "bitbucket-pipelines.yml",
}

// ShownMax bounds the paths a merge row keeps (Cap).
const ShownMax = 20

// List is the floor, then each glob of content (the file's bytes; nil when
// the base has none) not already listed, in order. A blank line and a #
// comment are skipped; a negation is kept and never matches (MatchGlob), so
// it cannot lift a floor path.
func List(content []byte) []string {
	out := append([]string{}, Floor...)
	seen := map[string]bool{}
	for _, g := range Floor {
		seen[g] = true
	}
	for _, l := range strings.Split(string(content), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	return out
}

// Match are the paths (slash-separated, relative to the root) that any glob
// matches, sorted, each once.
func Match(globs, paths []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		for _, g := range globs {
			if filepick.MatchGlob(g, p) {
				seen[p] = true
				out = append(out, p)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// Cap is paths cut to ShownMax, then "+N" for the rest.
func Cap(paths []string) []string {
	if len(paths) <= ShownMax {
		return paths
	}
	return append(append([]string{}, paths[:ShownMax]...), "+"+strconv.Itoa(len(paths)-ShownMax))
}

// DefaultFile is doctor setup's .agentbus/guardrails: Default, then each of
// extra (the manifests BUILD.md's tools name) not already in it.
func DefaultFile(extra []string) []byte {
	var w strings.Builder
	w.WriteString("# .agentbus/guardrails: the paths whose change needs the person's typed word\n")
	w.WriteString("# 'guardrail' to merge (claude-bp §2). One gitignore-style glob per line, read\n")
	w.WriteString("# from the base branch only. agentbus always adds .agentbus/**, .claude/**,\n")
	w.WriteString("# scripts/check.sh and REVIEW.md: this file can add paths, never remove those.\n")
	seen := map[string]bool{}
	for _, g := range append(append([]string{}, Default...), extra...) {
		if g = strings.TrimSpace(g); g == "" || seen[g] {
			continue
		}
		seen[g] = true
		w.WriteString(g + "\n")
	}
	return []byte(w.String())
}

// Read is the list at rev (guardrail.List of the file there; the floor alone
// when rev has no file), through run, a git call in the repository that
// returns its standard output and an error when git failed or exited
// non-zero. An entry that is not a regular file (a directory, a link) or any
// failed read is an error: the caller treats the change as guarded, never as
// unguarded.
func Read(run func(args ...string) (string, error), rev string) ([]string, error) {
	entry, err := run("ls-tree", rev, "--", Path)
	if err != nil {
		return nil, fmt.Errorf("%s at %s: %w", Path, rev, err)
	}
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return List(nil), nil
	}
	meta, _, _ := strings.Cut(entry, "\t")
	f := strings.Fields(meta)
	if len(f) != 3 || (f[0] != "100644" && f[0] != "100755") || f[1] != "blob" || !isObjectID(f[2]) {
		return nil, fmt.Errorf("%s at %s is not a regular file", Path, rev)
	}
	body, err := run("cat-file", "blob", f[2])
	if err != nil {
		return nil, fmt.Errorf("%s at %s: %w", Path, rev, err)
	}
	return List([]byte(body)), nil
}

// isObjectID: a full SHA-1 or SHA-256 object id, lower hex.
func isObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
