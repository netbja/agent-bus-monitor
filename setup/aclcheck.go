package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// acl check and the reviewer additions (acl-sync §5, §6; PR 1): one check
// loads Want, logs in as admin, canonicalizes Want on the broker, reads
// Live and plans; it writes acl-synced alone. SyncAdds applies the
// automatic reviewer additions only, under the host's ACL lock.

// Check states.
const (
	CheckOff       = "off"       // broker.acl off: nothing to sync
	CheckElsewhere = "elsewhere" // another checkout owns the broker
	CheckRemote    = "remote"    // no broker on this host: checked on the broker's host only (Q4)
	CheckInSync    = "in-sync"
	CheckDrift     = "drift"
)

// CheckResult is acl check's answer.
type CheckResult struct {
	State   string `json:"state"`
	Note    string `json:"note,omitempty"`
	Summary string `json:"summary"`
	Drift
}

// aclLockWait is the second writer's wait (a variable for the lock's test).
var aclLockWait = ACLLockWait

// ACLCheck is acl check (spec §5): what drifted between this host's Want
// and the live broker, its blocks and digest. The caller has run the agent
// refusal: this reads the admin password file. Every failed read is an
// error, never "in sync".
func (in *Installer) ACLCheck(ctx context.Context, dial UsersDialer) (CheckResult, error) {
	r, live, adm, done, err := in.openCheck(ctx, dial)
	if err != nil || live == nil {
		return r, err
	}
	defer done()
	r, want, _, err := in.planOn(ctx, live, adm)
	if err == nil {
		in.keepSynced(r, want)
	}
	return r, err
}

// openCheck is the check's preconditions and its admin connection; live is
// nil when the answer is already known (off, elsewhere).
func (in *Installer) openCheck(ctx context.Context, dial UsersDialer) (CheckResult, ACLUsers, string, func(), error) {
	if config.Machine(in.Getenv).String("broker.acl") != "on" {
		return CheckResult{State: CheckOff, Note: "broker ACL off: nothing to sync", Summary: "broker ACL off: nothing to sync"}, nil, "", nil, nil
	}
	ow, err := in.BrokerOwner(ctx)
	switch {
	case err != nil:
		return CheckResult{}, nil, "", nil, fmt.Errorf("who owns the broker cannot be read (%v)", err)
	case !ow.Exists: // a busmon over a tunnel: never a Want from this host's templates (Q4)
		note := "checked on the broker's host only"
		return CheckResult{State: CheckRemote, Note: note, Summary: note}, nil, "", nil, nil
	case !ow.Ours:
		dir := ow.Dir
		if dir == "" {
			dir = "no checkout (no compose label)"
		}
		note := "managed from " + dir
		return CheckResult{State: CheckElsewhere, Note: note, Summary: note}, nil, "", nil, nil
	}
	if st := in.RedisState(ctx); st != "running" {
		return CheckResult{}, nil, "", nil, errors.New("the Redis broker is " + st)
	}
	if dial == nil {
		return CheckResult{}, nil, "", nil, errors.New("no connection to the broker")
	}
	adm, err := bus.ReadPassword(bus.UserPasswordFile(in.Getenv, bus.ACLAdmin))
	if err != nil {
		return CheckResult{}, nil, "", nil, fmt.Errorf("admin's password file cannot be read (%v)", err)
	}
	live, done, err := dial(ctx, bus.ACLAdmin, adm)
	if err != nil {
		return CheckResult{}, nil, "", nil, fmt.Errorf("admin does not log in (%v)", err)
	}
	return CheckResult{}, live, adm, done, nil
}

// ACLWant is acl want's answer (acl-sync §7): Want from the owner
// checkout's roles manifest (in.Repo, or ROLES_TOML), with no broker read
// and no password file opened. With reviewers named and no manifest known,
// an error: never the working directory's roles.toml.
func (in *Installer) ACLWant() (ACLWant, error) {
	if roles, _ := bus.Reviewers(in.Getenv, nil, nil); len(roles) > 0 && in.Repo == "" && in.Getenv("ROLES_TOML") == "" {
		return ACLWant{}, errors.New("broker.reviewers names reviewers, but the broker's owner checkout is unknown (no compose label): pass --repo <its checkout>")
	}
	m, err := in.reviewerManifest()
	if err != nil {
		return ACLWant{}, err
	}
	return Want(in.Getenv, m)
}

// checkOn plans on an admin connection.
func (in *Installer) checkOn(ctx context.Context, live ACLUsers, adm string) (CheckResult, error) {
	r, _, _, err := in.planOn(ctx, live, adm)
	return r, err
}

// planOn is checkOn with the Want and the live users it planned from: a
// sync applies exactly these (the rules set, the hashes kept).
func (in *Installer) planOn(ctx context.Context, live ACLUsers, adm string) (CheckResult, ACLWant, []LiveUser, error) {
	m, err := in.reviewerManifest()
	if err != nil {
		return CheckResult{}, ACLWant{}, nil, err
	}
	want, err := Want(in.Getenv, m)
	if err != nil {
		return CheckResult{}, ACLWant{}, nil, err
	}
	if err := Canonicalize(ctx, live, &want); err != nil {
		return CheckResult{}, ACLWant{}, nil, err
	}
	users, err := ReadLive(ctx, live)
	if err != nil {
		return CheckResult{}, ACLWant{}, nil, err
	}
	var rev []string
	for _, u := range users {
		if strings.HasPrefix(u.Name, "rev:") {
			rev = append(rev, u.Name)
		}
	}
	var active ActiveProjects
	active.Untemplated, active.Err = in.untemplated(ctx, bus.ACLAdmin, adm, rev)
	d := Plan(want, users, active, in.BuildID)
	st := CheckInSync
	if len(d.Lines) > 0 || len(d.Blocked) > 0 {
		st = CheckDrift
	}
	return CheckResult{State: st, Summary: d.Summary(), Drift: d}, want, users, nil
}

// SyncAdds is acl sync --adds (spec §6): under the host's ACL lock, a fresh
// plan, then each automatic reviewer addition not blocked: its password
// file written when missing (an existing one kept), ACL SETUSER with its
// rules, one ACL SAVE. Nothing else is touched; nothing when a global
// block stands. applied is the users added.
func (in *Installer) SyncAdds(ctx context.Context, dial UsersDialer) (r CheckResult, applied []string, err error) {
	unlock, err := lockACL(in.Getenv, aclLockWait)
	if err != nil {
		return CheckResult{}, nil, err
	}
	defer unlock()
	r, live, adm, done, err := in.openCheck(ctx, dial)
	if err != nil || live == nil {
		return r, nil, err
	}
	defer done()
	r, want, _, err := in.planOn(ctx, live, adm)
	if err != nil {
		return r, nil, err
	}
	in.keepSynced(r, want)
	if len(r.Blocked) > 0 {
		return r, nil, nil
	}
	var adds []string
	for _, l := range r.Lines {
		if l.Kind == DriftAdd && l.Auto && l.Blocked == "" {
			adds = append(adds, l.User)
		}
	}
	if len(adds) == 0 {
		return r, nil, nil
	}
	pw, err := reviewerPasswords(in.Getenv, adds)
	if err != nil {
		return r, nil, err
	}
	a := auditor{in: in, live: live, adm: adm, actor: "auto", ref: r.Digest}
	var added []DriftLine
	for _, u := range adds {
		p, role, _ := bus.ParseReviewerUser(u)
		line := DriftLine{Kind: DriftAdd, User: u}
		if err := live.SetUser(ctx, u, pw[u], bus.ReviewerACLRules(p, role)); err != nil {
			err = fmt.Errorf("%s refused (%v): the users before it are set live, not saved", u, err)
			return r, applied, a.failed(ctx, append(added, line), err)
		}
		applied, added = append(applied, u), append(added, line)
	}
	if err := live.SaveACL(ctx); err != nil {
		err = fmt.Errorf("the users are added live but ACL SAVE failed (%v): a restart would drop them", err)
		return r, applied, a.failed(ctx, added, err)
	}
	in.recheckSynced(ctx, live, adm)
	if err := a.lines(ctx, added, bus.AuditOK, ""); err != nil {
		return r, applied, fmt.Errorf("the users are added and saved, but the audit cannot be written (%v)", err)
	}
	return r, applied, nil
}

// driftLine is ./setup.sh status's drift (spec §2): the summary, then the
// exact lines; checked only from the person's shell.
func (in *Installer) driftLine(ctx context.Context) {
	o := in.O
	if in.Refuse == nil || in.Users == nil {
		return
	}
	if why := in.Refuse(ctx); why != "" {
		o.Info("broker ACL drift: checked from the person's shell only")
		return
	}
	r, err := in.ACLCheck(ctx, in.Users)
	switch {
	case err != nil:
		o.Warn("broker ACL drift: cannot be checked (" + err.Error() + ")")
		return
	case r.State == CheckInSync:
		o.OK("broker ACL drift: " + r.Summary)
		return
	case r.State != CheckDrift:
		o.Info("broker ACL drift: " + r.Summary)
		return
	}
	o.Warn("broker ACL drift: " + r.Summary + " (digest " + r.Digest + ")")
	for _, l := range r.Text() {
		o.Info("  " + l)
	}
}

// SyncAddsLines is the end of agentbus init (spec §2, §6): the reviewer
// additions applied, then the drift left, as lines to print. A failure is
// said, never fatal to the caller: the person's command has done its work.
func (in *Installer) SyncAddsLines(ctx context.Context, dial UsersDialer) []string {
	r, applied, err := in.SyncAdds(ctx, dial)
	var out []string
	if len(applied) > 0 {
		out = append(out, "broker ACL: added "+strings.Join(applied, ", ")+" (reviewer users, each password in its own file)")
	}
	if err != nil {
		return append(out, "broker ACL: "+err.Error())
	}
	switch r.State {
	case CheckOff:
		return out
	case CheckElsewhere, CheckRemote:
		return append(out, "broker ACL: "+r.Summary)
	}
	if len(applied) > 0 {
		if r, err = in.ACLCheck(ctx, dial); err != nil {
			return append(out, "broker ACL: cannot be checked again ("+err.Error()+")")
		}
	}
	out = append(out, "broker ACL: "+r.Summary)
	if r.State == CheckDrift {
		for _, l := range r.Text() {
			out = append(out, "  "+l)
		}
		out = append(out, "  (busmon's Health page shows it; ./setup.sh acl on run again applies the reviewer users' part)")
	}
	return out
}
