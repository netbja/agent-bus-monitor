package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The broker's reviewer users in setup (reviewer-acl-user spec §5): acl on
// writes one password file per user, broker.reviewers × the projects with a
// template on this host, plus each project's rev:<p>:-, at
// bus.ReviewerPasswordFile; a file that exists is kept; run again on an
// ACL-on broker it adds them live. The rotation walks the ones with a file.

// ReviewerUsers is every reviewer user of this host, sorted: none while
// broker.reviewers names none. A role Connect drops is dropped here too:
// master and the concierge always, an observer or a delivering role by
// isObserver and isDeliverer (nil: none known, the rotation's view, which
// rotates whatever has a file).
func ReviewerUsers(getenv func(string) string, isObserver, isDeliverer func(string) bool) ([]string, error) {
	roles, _ := bus.Reviewers(getenv, isObserver, isDeliverer)
	if len(roles) == 0 {
		return nil, nil
	}
	projects, err := templateProjects(getenv)
	if err != nil {
		return nil, err
	}
	var users []string
	for _, p := range projects {
		users = append(users, bus.ReviewerUser(p, bus.ReviewerAnonymous))
		for r := range roles {
			users = append(users, bus.ReviewerUser(p, r))
		}
	}
	slices.Sort(users)
	return users, nil
}

// templateProjects is the projects with a template on this host
// (rolecfg.ProjectsDir/<p>.toml, p a valid name), sorted.
func templateProjects(getenv func(string) string) ([]string, error) {
	tpls, err := filepath.Glob(filepath.Join(rolecfg.ProjectsDir(getenv), "*.toml"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range tpls {
		if p := strings.TrimSuffix(filepath.Base(t), ".toml"); bus.ValidName(p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out, nil
}

// untemplated is reviewer-acl-template-guard's check for acl on: with
// reviewer roles to make users for (effectiveRoles: observers and
// delivering roles dropped), every project active on the broker (a key of its own
// there, bus.ProjectNames, read as user with pw) that has no template here
// and is not in --without-project; acl on would leave its reviewer users
// out, or revoke them on a rerun. With no such role, only a project one of
// whose reviewer users is live (live: a rerun's) counts, as the rerun
// would revoke it; with none live either, nothing is read. A read that
// fails, or no reader, is an error: a project is never assumed absent.
func (in *Installer) untemplated(ctx context.Context, user, pw string, live []string) ([]string, error) {
	roles, err := in.effectiveRoles()
	if err != nil {
		return nil, fmt.Errorf("which reviewers are made cannot be told: %w", err)
	}
	rev := len(roles) > 0
	held := map[string]bool{} // projects with a live reviewer user
	for _, u := range live {
		if p, _, ok := bus.ParseReviewerUser(u); ok {
			held[p] = true
		}
	}
	if !rev && len(held) == 0 {
		return nil, nil
	}
	if in.BrokerProjects == nil {
		return nil, errors.New("no connection to read them with")
	}
	active, err := in.BrokerProjects(ctx, user, pw)
	if err != nil {
		return nil, err
	}
	have, err := templateProjects(in.Getenv)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, p := range active {
		if !slices.Contains(have, p) && !slices.Contains(in.Opt.Without, p) && (rev || held[p]) {
			missing = append(missing, p)
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing), nil
}

// guardTemplates refuses acl on (true: refused, said) when untemplated
// finds a project or cannot read them; rerun (live: the broker's users)
// names what a rerun would do to their users. --without-project's projects
// are said when it goes on.
func (in *Installer) guardTemplates(ctx context.Context, user, pw string, rerun bool, live []string) bool {
	o := in.O
	missing, err := in.untemplated(ctx, user, pw, live)
	if err != nil {
		o.Fatal("broker ACL: reviewers are named, but the guard cannot tell which projects would lose their reviewer users (" + err.Error() + "): nothing changed; a project's reviewer users are never left out unseen")
		return true
	}
	if len(missing) > 0 {
		dir := rolecfg.ProjectsDir(in.Getenv)
		fate := "left out (none made for them)"
		if rerun {
			fate = "revoked on the broker, their password files removed"
		}
		var ways []string
		for _, p := range missing {
			ways = append(ways, "put "+p+"'s template at "+filepath.Join(dir, p+".toml")+" (its reviewer users are then made), or, if "+p+" is retired, busmon --delete "+p+", or go on without its reviewer users: --without-project "+p)
		}
		o.Fatal("broker ACL: active on the broker with no template here: " + strings.Join(missing, ", ") + ". acl on makes reviewer users only for the projects with a template on this host, so theirs would be " + fate + ": nothing changed. For each: " + strings.Join(ways, "; "))
		return true
	}
	have, _ := templateProjects(in.Getenv)
	var without []string
	for _, p := range in.Opt.Without {
		if slices.Contains(have, p) {
			o.Warn("broker ACL: " + p + " has its template here: --without-project changes nothing for it")
		} else {
			without = append(without, p)
		}
	}
	if len(without) > 0 {
		o.Info("broker ACL: going on without " + strings.Join(without, ", ") + " (--without-project): no reviewer user of theirs is made, and a live one is revoked")
	}
	return false
}

// liveReviewerUsers is the reviewer users live on the broker, read as
// admin, for a rerun's guard when no reviewer role is effective: the
// reconcile revokes them. Not needed otherwise (nil), nor with no dialer
// (the reconcile then revokes nothing). A failed read is an error.
func (in *Installer) liveReviewerUsers(ctx context.Context, adm string, dial UsersDialer) ([]string, error) {
	roles, err := in.effectiveRoles()
	if err != nil {
		return nil, err
	}
	if len(roles) > 0 || dial == nil {
		return nil, nil
	}
	live, closeLive, err := dial(ctx, bus.ACLAdmin, adm)
	if err != nil {
		return nil, fmt.Errorf("admin does not log in (%v)", err)
	}
	defer closeLive()
	all, err := live.Users(ctx)
	if err != nil {
		return nil, fmt.Errorf("the broker's users cannot be listed (%v)", err)
	}
	var out []string
	for _, u := range all {
		if strings.HasPrefix(u, "rev:") {
			out = append(out, u)
		}
	}
	return out, nil
}

// reviewerUsers is the users acl on creates: ReviewerUsers with the roles
// manifest's observers and delivering roles dropped, as Connect drops them
// (reviewer-codex r1: a dropped role's user would still write its outbox).
// The manifest is ROLES_TOML, else the checkout's roles.toml; unreadable
// while reviewers are named, it is an error: no user is made blind.
func (in *Installer) reviewerUsers() ([]string, error) {
	m, err := in.reviewerManifest()
	if err != nil || m == nil {
		return nil, err
	}
	return ReviewerUsers(in.Getenv, m.IsObserver, m.Delivers)
}

// reviewerManifest is the roles manifest reviewerUsers drops roles by: nil
// with no reviewer named; unreadable while one is, an error.
func (in *Installer) reviewerManifest() (*rolecfg.Manifest, error) {
	if roles, _ := bus.Reviewers(in.Getenv, nil, nil); len(roles) == 0 {
		return nil, nil
	}
	path := cmp.Or(in.Getenv("ROLES_TOML"), filepath.Join(in.Repo, "roles.toml"))
	m, err := rolecfg.Load(path)
	if err != nil {
		return nil, fmt.Errorf("broker.reviewers names reviewers, but the roles manifest %s cannot be read (%v): its observers and delivering roles must get no reviewer user", path, err)
	}
	return m, nil
}

// effectiveRoles is the reviewer roles acl on makes users for, with the
// manifest's observers and delivering roles dropped (foureyes r2: the
// guard decides on these, not on the users, which are none too when this
// host has no template at all).
func (in *Installer) effectiveRoles() (map[string]bool, error) {
	m, err := in.reviewerManifest()
	if err != nil || m == nil {
		return nil, err
	}
	roles, _ := bus.Reviewers(in.Getenv, m.IsObserver, m.Delivers)
	return roles, nil
}

func reviewerFile(getenv func(string) string, user string) string {
	p, role, ok := bus.ParseReviewerUser(user)
	if !ok {
		return ""
	}
	return bus.ReviewerPasswordFile(getenv, p, role)
}

// reviewerPasswords is each reviewer user's password: its file's when it
// has one (checked: the person's, 0600 in 0700, no link), else a new one,
// written. Any other failure refuses: a file is never replaced.
func reviewerPasswords(getenv func(string) string, users []string) (map[string]string, error) {
	pw := map[string]string{}
	for _, u := range users {
		path := reviewerFile(getenv, u)
		p, err := bus.ReadReviewerPassword(path)
		if errors.Is(err, fs.ErrNotExist) {
			if p, err = bus.NewPassword(); err == nil {
				err = bus.WriteReviewerPassword(path, p)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s's password file: %w", u, err)
		}
		pw[u] = p
	}
	return pw, nil
}

// reviewersToRotate splits the host's reviewer users into the ones with a
// password file (rotated) and the ones without (the next acl on adds them).
// A file that exists but fails the check is an error.
func reviewersToRotate(getenv func(string) string) (have, missing []string, err error) {
	users, err := ReviewerUsers(getenv, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	for _, u := range users {
		_, err := bus.ReadReviewerPassword(reviewerFile(getenv, u))
		switch {
		case err == nil:
			have = append(have, u)
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, u)
		default:
			return nil, nil, fmt.Errorf("%s's password file: %w", u, err)
		}
	}
	return have, missing, nil
}

// aclReconcileReviewers is acl on run again on a broker whose users are
// live (reviewer-acl-user §5; reviewer-codex r3), rebuilt on Plan
// (acl-sync PR 1): as admin, Want canonicalized on the broker against its
// users; each reviewer user the host no longer makes (its role dropped, or
// no longer named, or its project's template gone, which guardTemplates
// has already refused) is deleted with its password file, and each one to
// add or re-rule is set from its file (an existing password kept, a
// missing one written), then users.acl is saved. A user in sync is left
// alone. A fixed role's drift is said, never acted on here (acl off, then
// on, remakes them). acted is false when no reviewer user is to add,
// re-rule or revoke: the caller's "already on" refusal stands. A failed
// read refuses: a stale credential is never assumed gone.
func (in *Installer) aclReconcileReviewers(ctx context.Context, adm string, dial UsersDialer) (code int, acted bool) {
	o := in.O
	if dial == nil {
		if roles, err := in.effectiveRoles(); err == nil && len(roles) == 0 {
			return 0, false
		}
		o.Fatal("broker ACL: no connection to add the reviewer users with: nothing changed")
		return 1, true
	}
	live, closeLive, err := dial(ctx, bus.ACLAdmin, adm)
	if err != nil {
		o.Fatal("broker ACL: admin does not log in (" + err.Error() + "): the reviewer users are not changed")
		return 1, true
	}
	defer closeLive()
	r, err := in.checkOn(ctx, live, adm)
	if err != nil {
		o.Fatal("broker ACL: " + err.Error() + ": nothing changed, a stale reviewer user may remain; run this again")
		return 1, true
	}
	var stale, set, fixed []string
	for _, l := range r.Lines {
		_, _, rev := bus.ParseReviewerUser(l.User)
		switch {
		case !rev || l.Kind == DriftUnknown:
			if l.Kind != DriftUnknown {
				fixed = append(fixed, l.Kind+" "+ShownUser(l.User))
			}
		case l.Blocked == BlockNoPass || l.Blocked == BlockPasswords:
			// Set from its file (security r1 F1): one password again, the
			// file's, whatever logins it had.
			set = append(set, l.User)
		case l.Blocked != "":
			o.Warn("broker ACL: " + l.Kind + " " + ShownUser(l.User) + " left as it is: " + l.Blocked)
		case l.Kind == DriftRemove:
			stale = append(stale, l.User)
		default:
			set = append(set, l.User)
		}
	}
	// A live reviewer user in sync whose password file is gone (foureyes
	// r1): set again, its file written, as before Plan; the rotation's
	// guard sends the person here for it. Its old password stops logging
	// in; an open connection stays.
	want, err := in.reviewerUsers()
	if err != nil {
		o.Fatal("broker ACL: reviewer users: " + err.Error() + ": nothing changed")
		return 1, true
	}
	all, err := live.Users(ctx)
	if err != nil {
		o.Fatal("broker ACL: the broker's users cannot be listed (" + err.Error() + "): nothing changed; run this again")
		return 1, true
	}
	for _, u := range want {
		if !slices.Contains(all, u) || slices.Contains(set, u) {
			continue
		}
		_, err := os.Lstat(reviewerFile(in.Getenv, u))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			set = append(set, u)
		case err != nil:
			o.Fatal("broker ACL: " + u + "'s password file: " + err.Error() + ": nothing changed")
			return 1, true
		}
	}
	if len(fixed) > 0 {
		o.Warn("broker ACL: the fixed users differ from this build's (" + strings.Join(fixed, ", ") + "): not changed here; ./setup.sh acl off, then acl on, remakes them")
	}
	if len(set) == 0 && len(stale) == 0 {
		return 0, false
	}
	if in.Opt.DryRun {
		o.Info("[dry-run] would revoke " + strconv.Itoa(len(stale)) + " reviewer users (" + strings.Join(stale, ", ") + ") and set " + strconv.Itoa(len(set)) + " (" + strings.Join(set, ", ") + ") on the running broker as admin, each password in its own file (an existing one kept), and save users.acl")
		return 0, true
	}
	pw, err := reviewerPasswords(in.Getenv, set)
	if err != nil {
		o.Fatal("broker ACL: " + err.Error() + ": nothing changed on the broker")
		return 1, true
	}
	for _, u := range stale {
		if err := live.DelUser(ctx, u); err != nil {
			o.Fatal("broker ACL: " + u + " could not be deleted (" + err.Error() + "): nothing saved; run this again")
			return 1, true
		}
		if err := bus.RemoveReviewerPassword(reviewerFile(in.Getenv, u)); err != nil {
			o.Warn("broker ACL: " + u + " is deleted from the broker, but its password file is left (" + err.Error() + "): check it by hand")
		}
	}
	for _, u := range set {
		p, role, _ := bus.ParseReviewerUser(u)
		if err := live.SetUser(ctx, u, pw[u], bus.ReviewerACLRules(p, role)); err != nil {
			o.Fatal("broker ACL: " + u + " refused (" + err.Error() + "; reviewer users need Redis 7 or later for their selectors): the users before it are set but not saved")
			return 1, true
		}
	}
	if err := live.SaveACL(ctx); err != nil {
		o.Fatal("broker ACL: the reviewer users are changed live but ACL SAVE failed (" + err.Error() + "): run ./setup.sh acl on again")
		return 1, true
	}
	if len(stale) > 0 {
		o.OK("broker ACL: revoked " + strings.Join(stale, ", ") + " (no longer a reviewer here), their password files removed")
	}
	if len(set) > 0 {
		o.OK("broker ACL: " + strconv.Itoa(len(set)) + " reviewer users set on the broker and saved (" + strings.Join(set, ", ") + "), each password in its own file under " + filepath.Dir(filepath.Dir(filepath.Dir(reviewerFile(in.Getenv, set[0])))) + " (0600 in 0700)")
	}
	return 0, true
}
