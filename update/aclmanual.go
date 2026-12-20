package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/netbja/agent-bus-monitor/setup"
)

// The manual update and the broker ACL (acl-sync §7, PR 3b). With
// broker.acl on, agentbus update stages the new build before its plan, and
// shows that build's acl check (canonical, against the live broker, run as
// the person: it reads the admin password) and its digest; the person's one
// yes covers exactly those lines. After the swap and before any restart, the
// new build's acl sync --all --expect <digest> applies them; a digest
// changed since the plan applies nothing and rolls the update back. A
// rollback after a sync that ran re-syncs with the restored build.

// newUpdater is s's update, not yet staged.
func (d Deps) newUpdater(s installSpec) *updater {
	return &updater{d: d, rel: s.rel, tree: s.tree, id: s.id, dir: filepath.Join(d.updates(), s.id), mine: s.mine, recheck: s.recheck}
}

// releaseHas: the tag carries docs/releases/<tag><ext>. A tag that cannot
// be read is an error, never "no".
func releaseHas(ctx context.Context, rel Release, ext string) (bool, error) {
	path := "docs/releases/" + rel.Tag + ext
	out, err := git(ctx, "--git-dir", rel.GitDir, "ls-tree", "--name-only", rel.Tag+"^{commit}", "--", path)
	if err != nil {
		return false, err
	}
	return out == path, nil
}

// aclPrepare is the manual update's ACL step before its plan: refused for a
// release that carries its .acl file (a remake: not made by agentbus update
// yet), then the release staged and its own acl check read. A blocked drift
// is refused: its sync would be. The caller removes u.tmp.
func (d Deps) aclPrepare(ctx context.Context, s installSpec) (*updater, setup.CheckResult, error) {
	tag := s.rel.Tag
	remake, err := releaseHas(ctx, s.rel, ".acl")
	switch {
	case err != nil:
		return nil, setup.CheckResult{}, fmt.Errorf("whether %s carries docs/releases/%s.acl cannot be read: %w", tag, tag, err)
	case remake:
		return nil, setup.CheckResult{}, fmt.Errorf("%s carries docs/releases/%s.acl: its broker ACL must be remade, which agentbus update does not do yet: ./setup.sh acl off, agentbus update, then ./setup.sh acl on", tag, tag)
	}
	u := d.newUpdater(s)
	if err := u.stage(ctx); err != nil {
		return u, setup.CheckResult{}, fmt.Errorf("%s (nothing outside %s changed)", err.Error(), s.tree)
	}
	r, err := aclCheckBy(ctx, d, filepath.Join(u.tmp, "agentbus"))
	if err != nil {
		return u, r, fmt.Errorf("the broker ACL cannot be checked by %s (%v)", tag, err)
	}
	if len(r.Blocked) > 0 {
		return u, r, fmt.Errorf("%s's broker ACL sync is blocked: %s (agentbus acl check says why)", tag, strings.Join(r.Blocked, "; "))
	}
	if r.State == setup.CheckDrift {
		u.aclDigest = r.Digest
	}
	return u, r, nil
}

// aclCheckBy is bin's acl check --json, read strictly: a state, and a
// drift with a digest. Anything else is an error, never "in sync".
func aclCheckBy(ctx context.Context, d Deps, bin string) (setup.CheckResult, error) {
	var r setup.CheckResult
	out, err := d.R.Run(ctx, setup.Cmd{Name: bin, Args: []string{"acl", "check", "--json"}, Stdout: true})
	if err != nil {
		return r, fmt.Errorf("acl check: %v: %s", err, firstLine(out))
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return r, fmt.Errorf("acl check printed no JSON: %s", firstLine(out))
	}
	switch {
	case r.State == "":
		return r, errors.New("acl check printed no state")
	case r.State == setup.CheckDrift && r.Digest == "":
		return r, errors.New("acl check printed a drift without its digest")
	}
	return r, nil
}

// planACL is the plan's ACL lines: r, when the update read it, else (a
// --check, which builds nothing) when they come.
func (d Deps) planACL(tag string, r *setup.CheckResult) {
	if r == nil {
		d.say("  broker ACL   broker.acl is on: agentbus update builds %s and shows its ACL lines before your yes", tag)
		return
	}
	if r.State != setup.CheckDrift {
		d.say("  broker ACL   %s", r.Summary)
		return
	}
	d.say("  broker ACL   %s (digest %s)", r.Summary, r.Digest)
	for _, l := range r.Text() {
		d.say("    %s", l)
	}
	d.say("  broker ACL   %s runs acl sync --all --expect %s after the swap, before any restart", tag, r.Digest)
}

// exitCode is a command's exit status, -1 when it has none.
func exitCode(err error) int {
	var e interface{ ExitCode() int }
	if errors.As(err, &e) {
		return e.ExitCode()
	}
	return -1
}

// driftChanged is acl sync --all's exit when the fresh digest is not the
// confirmed one: nothing applied (cmd/agentbus exitDriftChanged).
const driftChanged = 3

// aclSync is the new build's sync, run from the bin dir after the swap.
// A changed digest applied nothing; any other failure may have applied part
// of it, so the rollback re-syncs.
func (u *updater) aclSync(ctx context.Context) error {
	u.aclTried = true
	bin := filepath.Join(u.d.BinDir, "agentbus")
	out, err := u.d.R.Run(ctx, setup.Cmd{Name: bin, Args: []string{"acl", "sync", "--all", "--expect", u.aclDigest}})
	switch {
	case err == nil:
		return nil
	case exitCode(err) == driftChanged:
		u.aclTried = false
		return fmt.Errorf("the broker ACL changed since the plan (digest %s): nothing synced; agentbus update shows the new lines", u.aclDigest)
	}
	return fmt.Errorf("acl sync: %v: %s", err, firstLine(out))
}

// aclResync is a rollback's sync (acl-sync §7): the restored build's own
// drift, read and applied at once, within the rollback's yes (the update's,
// or agentbus update --rollback's). In sync, off or another host's broker:
// nothing to do.
func aclResync(ctx context.Context, d Deps, bin string) error {
	r, err := aclCheckBy(ctx, d, bin)
	switch {
	case err != nil:
		return err
	case r.State != setup.CheckDrift:
		return nil
	case len(r.Blocked) > 0:
		return fmt.Errorf("the sync is blocked: %s", strings.Join(r.Blocked, "; "))
	}
	if out, err := d.R.Run(ctx, setup.Cmd{Name: bin, Args: []string{"acl", "sync", "--all", "--expect", r.Digest}}); err != nil {
		return fmt.Errorf("acl sync: %v: %s", err, firstLine(out))
	}
	return nil
}
