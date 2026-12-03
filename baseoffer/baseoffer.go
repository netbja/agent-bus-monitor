// Package baseoffer computes the offer of a project's delivery base
// (delivery-base-ui §4): a project whose template names no base, while its
// open PRs all target another branch (a), or a development branch is ahead of
// its base (b). It reads local git and the bus record it is given, no network,
// and writes nothing: busmon's For you, agentbus init and start show it, and
// only the person's yes writes the base (rolecfg.SetDeliveryBase).
package baseoffer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// Candidates are the development branches signal (b) may offer, in the
// order they are named (the person's Q1 = B).
var Candidates = []string{"dev", "develop", "development"}

// Ahead is a candidate and how many commits origin/<base> lacks of it.
type Ahead struct {
	Branch string
	Count  int
}

// Offer is one project's offer. Base and Source are the effective base and
// where it comes from; PRBranch and PRCount signal (a), Ahead signal (b).
type Offer struct {
	Project, Base, Source string
	PRBranch              string
	PRCount               int
	Ahead                 []Ahead
}

// Branches are the branches the offer names: (a)'s alone when it holds,
// else every candidate ahead, in candidate order.
func (o Offer) Branches() []string {
	if o.PRBranch != "" {
		return []string{o.PRBranch}
	}
	var out []string
	for _, a := range o.Ahead {
		out = append(out, a.Branch)
	}
	return out
}

// Key is the offer's dismissal key: the project and the sorted set of
// branches it names, the set as a JSON array (a branch name may hold a
// comma: reviewer-codex on r2), so a dismissed row comes back when the set
// changes: demo:["dev","develop"].
func (o Offer) Key() string {
	b := slices.Clone(o.Branches())
	slices.Sort(b)
	if b == nil {
		b = []string{}
	}
	js, _ := json.Marshal(b) // a []string always marshals
	return o.Project + ":" + string(js)
}

// Text is the For-you row.
func (o Offer) Text() string {
	head := fmt.Sprintf("%s delivers to %s (%s), but ", o.Project, o.Base, o.Source)
	if o.PRBranch != "" {
		prs := "open PRs target"
		if o.PRCount == 1 {
			prs = "open PR targets"
		}
		return head + fmt.Sprintf("%d %s %s: deliver to %s?", o.PRCount, prs, o.PRBranch, o.PRBranch)
	}
	if len(o.Ahead) == 1 {
		return head + fmt.Sprintf("%s: deliver to %s?", o.AheadText(), o.Ahead[0].Branch)
	}
	return head + o.AheadText() + ": deliver to which?"
}

// AheadText names signal (b)'s branches with their counts:
// "origin/dev is 38 commits ahead of main, origin/develop 4".
func (o Offer) AheadText() string {
	var parts []string
	for i, a := range o.Ahead {
		if i == 0 {
			unit := "commits"
			if a.Count == 1 {
				unit = "commit"
			}
			parts = append(parts, fmt.Sprintf("origin/%s is %d %s ahead of %s", a.Branch, a.Count, unit, o.Base))
			continue
		}
		parts = append(parts, fmt.Sprintf("origin/%s %d", a.Branch, a.Count))
	}
	return strings.Join(parts, ", ")
}

// PRSignal is signal (a): the branch every open non-draft PR targets and
// how many there are, from a fresh record only (bus.MergeQueueRecord.Fresh,
// now the broker's time); "" when they are split, none is open, they target
// base, or the record is absent, failed, stale or carries no pr_bases.
func PRSignal(rec *bus.MergeQueueRecord, now time.Time, base string) (string, int) {
	if rec == nil || !rec.Fresh(now) || len(rec.PRBases) != 1 {
		return "", 0
	}
	for b, n := range rec.PRBases {
		if n > 0 && b != base && config.ValidBranchName(b) {
			return b, n
		}
	}
	return "", 0
}

// AheadIn is signal (b) in the repository dir: each candidate whose
// refs/remotes/origin/<c> exists, is not base, and has commits that
// origin/<base> lacks, with their count, in candidate order. Local refs only,
// no fetch. No origin/<base>: no signal.
func AheadIn(ctx context.Context, dir, base string) ([]Ahead, error) {
	if !config.ValidBranchName(base) {
		return nil, fmt.Errorf("%q is not a branch name", base)
	}
	if ok, err := hasRef(ctx, dir, "refs/remotes/origin/"+base); err != nil || !ok {
		return nil, err
	}
	var out []Ahead
	for _, c := range Candidates {
		if c == base {
			continue
		}
		ok, err := hasRef(ctx, dir, "refs/remotes/origin/"+c)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		s, err := git(ctx, dir, "rev-list", "--count", "refs/remotes/origin/"+base+"..refs/remotes/origin/"+c, "--")
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("git rev-list --count: %q", s)
		}
		if n > 0 {
			out = append(out, Ahead{c, n})
		}
	}
	return out, nil
}

// Compute is project's offer: none (false) when it has no template, its
// template names a base, or neither signal holds. rec is the merge queue's
// record as read (nil: not read), now the broker's time.
func Compute(ctx context.Context, getenv func(string) string, project string, rec *bus.MergeQueueRecord, now time.Time) (Offer, bool, error) {
	path := rolecfg.TemplatePath(getenv, project)
	var tpl struct {
		WorkingDir string `toml:"working_dir"`
	}
	if _, err := toml.DecodeFile(path, &tpl); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Offer{}, false, nil
		}
		return Offer{}, false, fmt.Errorf("%s: %w", path, err)
	}
	if _, has, err := rolecfg.DeliveryBase(getenv, project); err != nil || has {
		return Offer{}, false, err
	}
	base, source, err := forge.ProjectDeliveryBase(getenv, project)
	if err != nil {
		return Offer{}, false, err
	}
	o := Offer{Project: project, Base: base, Source: source}
	o.PRBranch, o.PRCount = PRSignal(rec, now, base)
	if dir := expand(tpl.WorkingDir, getenv); dir != "" {
		if o.Ahead, err = AheadIn(ctx, dir, base); err != nil && o.PRBranch == "" {
			return Offer{}, false, err
		}
	}
	return o, len(o.Branches()) > 0, nil
}

// expand is working_dir as agentbus up expands it: ~ then $VARS.
func expand(dir string, getenv func(string) string) string {
	return os.Expand(strings.Replace(dir, "~", getenv("HOME"), 1), getenv)
}

// git runs git in dir with no prompt and no pager; its trimmed output.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s in %s: %w", strings.Join(args, " "), dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// hasRef: ref exists in dir.
func hasRef(ctx context.Context, dir, ref string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "-c", "core.fsmonitor=false", "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}
