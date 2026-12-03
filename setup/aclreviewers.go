package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	tpls, err := filepath.Glob(filepath.Join(rolecfg.ProjectsDir(getenv), "*.toml"))
	if err != nil {
		return nil, err
	}
	var users []string
	for _, t := range tpls {
		p := strings.TrimSuffix(filepath.Base(t), ".toml")
		if !bus.ValidName(p) {
			continue
		}
		users = append(users, bus.ReviewerUser(p, bus.ReviewerAnonymous))
		for r := range roles {
			users = append(users, bus.ReviewerUser(p, r))
		}
	}
	slices.Sort(users)
	return users, nil
}

// reviewerUsers is the users acl on creates: ReviewerUsers with the roles
// manifest's observers and delivering roles dropped, as Connect drops them
// (reviewer-codex r1: a dropped role's user would still write its outbox).
// The manifest is ROLES_TOML, else the checkout's roles.toml; unreadable
// while reviewers are named, it is an error: no user is made blind.
func (in *Installer) reviewerUsers() ([]string, error) {
	if roles, _ := bus.Reviewers(in.Getenv, nil, nil); len(roles) == 0 {
		return nil, nil
	}
	path := cmp.Or(in.Getenv("ROLES_TOML"), filepath.Join(in.Repo, "roles.toml"))
	m, err := rolecfg.Load(path)
	if err != nil {
		return nil, fmt.Errorf("broker.reviewers names reviewers, but the roles manifest %s cannot be read (%v): its observers and delivering roles must get no reviewer user", path, err)
	}
	return ReviewerUsers(in.Getenv, m.IsObserver, m.Delivers)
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

// aclAddReviewers is acl on run again on a broker whose users are live:
// the missing reviewer users and files added as admin, the existing files'
// passwords kept (each user set from its file), users.acl saved. The
// default user is off: the caller has just seen it refused.
func (in *Installer) aclAddReviewers(ctx context.Context, users []string, adm string, dial UsersDialer) int {
	o := in.O
	if dial == nil {
		o.Fatal("broker ACL: no connection to add the reviewer users with: nothing changed")
		return 1
	}
	pw, err := reviewerPasswords(in.Getenv, users)
	if err != nil {
		o.Fatal("broker ACL: " + err.Error() + ": nothing changed on the broker")
		return 1
	}
	live, closeLive, err := dial(ctx, bus.ACLAdmin, adm)
	if err != nil {
		o.Fatal("broker ACL: admin does not log in (" + err.Error() + "): the reviewer users are not added")
		return 1
	}
	defer closeLive()
	for _, u := range users {
		p, role, _ := bus.ParseReviewerUser(u)
		if err := live.SetUser(ctx, u, pw[u], bus.ReviewerACLRules(p, role)); err != nil {
			o.Fatal("broker ACL: " + u + " refused (" + err.Error() + "; reviewer users need Redis 7 or later for their selectors): the users before it are added but not saved")
			return 1
		}
	}
	if err := live.SaveACL(ctx); err != nil {
		o.Fatal("broker ACL: the reviewer users are live but ACL SAVE failed (" + err.Error() + "): run ./setup.sh acl on again")
		return 1
	}
	o.OK("broker ACL: " + strconv.Itoa(len(users)) + " reviewer users on the broker and saved, each password in its own file under " + filepath.Dir(filepath.Dir(filepath.Dir(reviewerFile(in.Getenv, users[0])))) + " (0600 in 0700)")
	return 0
}
