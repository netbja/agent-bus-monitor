package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/redis/go-redis/v9"
)

// The rotation with the broker's ACL users on (broker-hardening spec, step
// 4b part 3): each user's password replaced with ACL SETUSER <user>
// resetpass ><new>, its file through RotatePassword (the previous one kept
// as .prev, put back on a refusal or a failed proof), admin last, since the
// connection that rotates them is admin's and stays logged in; ACL SAVE
// after each user writes users.acl, so a restart keeps them.

// ACLUsers changes the live broker's users.
type ACLUsers interface {
	SetUserPassword(ctx context.Context, user, pw string) error
	// SetUser makes user, on with pw and rules, from scratch (ACL SETUSER
	// user reset on >pw rules...): a reviewer user added by acl on.
	SetUser(ctx context.Context, user, pw string, rules []string) error
	// Users is the broker's users (ACL USERS); DelUser deletes one (ACL
	// DELUSER): acl on revokes a reviewer user no longer made.
	Users(ctx context.Context) ([]string, error)
	DelUser(ctx context.Context, user string) error
	SaveACL(ctx context.Context) error
	// Rules is user's canonical form (ACL GETUSER); ok false when the
	// broker has no such user (acl-sync §3).
	Rules(ctx context.Context, user string) (c Canon, ok bool, err error)
	// ReRule sets user's rules afresh keeping its password, by the hash
	// GETUSER showed (ACL SETUSER user reset on #hash rules...: acl-sync
	// §6 ~, security S3); no password file is read.
	ReRule(ctx context.Context, user, hash string, rules []string) error
	// Audit appends e to project's audit stream (acl-sync §6), on this
	// admin connection.
	Audit(ctx context.Context, project string, e bus.AuditEntry) error
	// Probe is rules' canonical form: a probe user, off and without a
	// password, set, read and deleted in one MULTI (acl-sync §3).
	Probe(ctx context.Context, rules []string) (Canon, error)
}

// RedisUsers changes them on an admin connection.
type RedisUsers struct{ C *redis.Client }

func (r RedisUsers) SetUserPassword(ctx context.Context, user, pw string) error {
	return r.C.Do(ctx, "ACL", "SETUSER", user, "resetpass", ">"+pw).Err()
}

func (r RedisUsers) SetUser(ctx context.Context, user, pw string, rules []string) error {
	args := []any{"ACL", "SETUSER", user, "reset", "on", ">" + pw}
	for _, x := range rules {
		args = append(args, x)
	}
	return r.C.Do(ctx, args...).Err()
}

func (r RedisUsers) ReRule(ctx context.Context, user, hash string, rules []string) error {
	if hash == "" {
		return errors.New("no password hash to keep")
	}
	args := []any{"ACL", "SETUSER", user, "reset", "on", "#" + hash}
	for _, x := range rules {
		args = append(args, x)
	}
	return r.C.Do(ctx, args...).Err()
}

func (r RedisUsers) Audit(ctx context.Context, project string, e bus.AuditEntry) error {
	b, err := bus.Open(bus.OnRedis(r.C), project)
	if err != nil {
		return err
	}
	_, err = b.Audit(ctx, e)
	return err
}

func (r RedisUsers) Users(ctx context.Context) ([]string, error) {
	return r.C.Do(ctx, "ACL", "USERS").StringSlice()
}

func (r RedisUsers) DelUser(ctx context.Context, user string) error {
	return r.C.Do(ctx, "ACL", "DELUSER", user).Err()
}

func (r RedisUsers) SaveACL(ctx context.Context) error { return r.C.Do(ctx, "ACL", "SAVE").Err() }

// userSetter is one user of ACLUsers as RotatePassword's PasswordSetter.
type userSetter struct {
	b    ACLUsers
	user string
}

func (s userSetter) SetPassword(ctx context.Context, pw string) error {
	return s.b.SetUserPassword(ctx, s.user, pw)
}

// RotateUsers rotates every user of bus.ACLRoles and every reviewer user
// with a password file (reviewersToRotate; reviewer-acl-user §5), admin
// last, with ACL SAVE
// after each. Every file is read before anything changes. A user that fails
// stops the rotation: it and the users after it keep their passwords, the
// ones before stay rotated and are saved; a failed save stops it too. login proves a fresh login as user; after
// receives ping's new password (the healthcheck's copy in the broker's
// data volume) once the broker holds it.
func RotateUsers(ctx context.Context, b ACLUsers, getenv func(string) string, login func(ctx context.Context, user, pw string) error, after func(user, pw string) error) error {
	order := make([]string, 0, len(bus.ACLRoles))
	for _, u := range bus.ACLRoles {
		if u != bus.ACLAdmin {
			order = append(order, u)
		}
	}
	rev, _, err := reviewersToRotate(getenv)
	if err != nil {
		return fmt.Errorf("%v (nothing changed)", err)
	}
	order = append(append(order, rev...), bus.ACLAdmin)
	// One file per user: a reviewer's at ReviewerPasswordFile, read checked.
	file := func(u string) string {
		if p := reviewerFile(getenv, u); p != "" {
			return p
		}
		return bus.UserPasswordFile(getenv, u)
	}
	read := func(u string) (string, error) {
		if slices.Contains(rev, u) {
			return bus.ReadReviewerPassword(file(u))
		}
		return bus.ReadPassword(file(u))
	}
	old := map[string]string{}
	for _, u := range order {
		pw, err := read(u)
		if err != nil {
			return fmt.Errorf("%s's password file: %v (nothing changed; ./setup.sh acl off, then on, remakes them)", u, err)
		}
		old[u] = pw
	}
	var afterErr error
	for i, u := range order {
		pw, err := bus.NewPassword()
		if err == nil {
			err = RotatePassword(ctx, userSetter{b, u}, file(u), old[u], pw,
				func(ctx context.Context, p string) error { return login(ctx, u, p) })
		}
		if err != nil {
			saved := "the users before it are rotated and saved"
			if i == 0 {
				saved = "no user was rotated"
			}
			return fmt.Errorf("%s: %v; %s, it and the ones after keep their passwords", u, err, saved)
		}
		// Saved after each user (spec §3 step 4; reviewer-codex): an
		// interruption leaves no rotated file that users.acl does not hold.
		if err := b.SaveACL(ctx); err != nil {
			return fmt.Errorf("ACL SAVE after %s failed (%v): %s holds its new password on the broker and in its file, but users.acl its old one, so a restart would bring that back; the users before it are saved, the ones after untouched. Run the rotation again now", u, err, u)
		}
		if u == bus.ACLPing {
			afterErr = after(u, pw)
		}
	}
	if afterErr != nil {
		return fmt.Errorf("ping is rotated, but the healthcheck's copy could not be written (%v): the broker shows unhealthy until it is", afterErr)
	}
	return nil
}

// UsersDialer opens a connection to the local broker as user with pw; the
// caller closes it.
type UsersDialer func(ctx context.Context, user, pw string) (ACLUsers, func(), error)

// rotateACLUsers is rotate-redis-password with broker.acl on: admin's file
// logs in (nothing changes otherwise), the person confirms, RotateUsers runs
// on that connection with a fresh login as each user for its proof, ping's
// new password goes into the data volume for the healthcheck, then the
// running project services are restarted. The default user is left alone:
// it is off.
func (in *Installer) rotateACLUsers(ctx context.Context, p *Prompter, users UsersDialer) int {
	o := in.O
	unlock, err := lockACL(in.Getenv, aclLockWait)
	if err != nil {
		o.Fatal("broker ACL users: " + err.Error() + ": nothing changed")
		return 1
	}
	defer unlock()
	adm, err := bus.ReadPassword(bus.UserPasswordFile(in.Getenv, bus.ACLAdmin))
	if err != nil {
		o.Fatal("broker.acl is on, but admin's password file cannot be read (" + err.Error() + "): nothing changed. ./setup.sh status shows whether the broker holds its users")
		return 1
	}
	live, closeLive, err := users(ctx, bus.ACLAdmin, adm)
	if err != nil {
		o.Fatal("broker.acl is on, but admin's password does not log in to the broker (" + err.Error() + "): nothing changed. ./setup.sh status shows whether the broker holds its users")
		return 1
	}
	defer closeLive()
	if in.guardRotation(ctx, live) {
		return 1
	}
	if in.Opt.DryRun {
		o.Info("[dry-run] would write a new random password for each broker user beside " + bus.PasswordFile(in.Getenv) + " (0600, the previous one kept as .prev), set it on the running broker as admin (admin last), prove each, save users.acl, put ping's in the broker's data volume for the healthcheck, then restart the running project services")
		return 0
	}
	if !p.Yes {
		yes, err := Ask(o, p, "replace the passwords of the Redis broker's ACL users? (busmon and any client on another machine must reload them)", false)
		if err != nil || !yes {
			o.Info("broker ACL users: passwords left as they are")
			return 0
		}
	}
	// Named only the users acl on would make (foureyes r3: not a dropped role's).
	if want, err := in.reviewerUsers(); err == nil {
		var missing []string
		for _, u := range want {
			if _, err := os.Lstat(reviewerFile(in.Getenv, u)); errors.Is(err, fs.ErrNotExist) {
				missing = append(missing, u)
			}
		}
		if len(missing) > 0 {
			o.Info("reviewer users without a password file, not rotated (./setup.sh acl on adds them): " + strings.Join(missing, ", "))
		}
	}
	login := func(ctx context.Context, user, pw string) error {
		_, closeNew, err := users(ctx, user, pw)
		if err == nil {
			closeNew()
		}
		return err
	}
	ping := func(_, pw string) error { return in.toVolume(ctx, "ping.pass", []byte(pw)) }
	if err := RotateUsers(ctx, live, in.Getenv, login, ping); err != nil {
		o.Fatal("broker ACL users: " + err.Error())
		return 1
	}
	o.OK("broker ACL users: each password replaced on the running broker and in its file beside " + bus.PasswordFile(in.Getenv) + " (0600, the previous ones kept as .prev), and saved to users.acl")
	code := in.restartRunningServices(ctx)
	o.Info("reopen busmon; a client on another machine (SSH tunnel) needs its user's new password file")
	return code
}

// guardRotation (reviewer-acl-template-guard) refuses the rotation (true:
// refused, said) when a reviewer user live on the broker would keep its old
// password: RotateUsers walks only the ones acl on makes here that have a
// file (reviewersToRotate). One whose project has no template here is
// named with --without-project, which leaves that project's users
// unrotated, said; any other (its role no longer made, or its file gone)
// points at acl on, which revokes or rewrites it. A failed listing refuses.
func (in *Installer) guardRotation(ctx context.Context, live ACLUsers) bool {
	o := in.O
	all, err := live.Users(ctx)
	if err != nil {
		o.Fatal("broker ACL users: the broker's users cannot be listed (" + err.Error() + "): nothing changed; a reviewer user is never left on its old password unseen")
		return true
	}
	have, _, err := reviewersToRotate(in.Getenv)
	if err != nil {
		o.Fatal("broker ACL users: " + err.Error() + ": nothing changed")
		return true
	}
	tpl, err := templateProjects(in.Getenv)
	if err != nil {
		o.Fatal("broker ACL users: the project templates cannot be read (" + err.Error() + "): nothing changed")
		return true
	}
	var untemplated, stale, without, projects []string
	for _, u := range all {
		p, _, ok := bus.ParseReviewerUser(u)
		if !ok || slices.Contains(have, u) {
			continue
		}
		switch {
		case slices.Contains(tpl, p):
			stale = append(stale, u)
		case slices.Contains(in.Opt.Without, p):
			without = append(without, u)
		default:
			untemplated = append(untemplated, u)
			if !slices.Contains(projects, p) {
				projects = append(projects, p)
			}
		}
	}
	if len(untemplated)+len(stale) > 0 {
		var ways []string
		if len(untemplated) > 0 {
			dir := rolecfg.ProjectsDir(in.Getenv)
			for _, p := range projects {
				ways = append(ways, p+" has no template here: put it at "+filepath.Join(dir, p+".toml")+" and run ./setup.sh acl on, or leave its users on their old password deliberately: --without-project "+p)
			}
		}
		if len(stale) > 0 {
			ways = append(ways, strings.Join(stale, ", ")+": run ./setup.sh acl on first (it revokes a user no longer made and writes a missing file)")
		}
		o.Fatal("broker ACL users: the rotation would leave these reviewer users on the broker with their old password: " + strings.Join(append(untemplated, stale...), ", ") + "; nothing changed. " + strings.Join(ways, "; "))
		return true
	}
	if len(without) > 0 {
		o.Info("broker ACL users: not rotated (--without-project): " + strings.Join(without, ", "))
	}
	return false
}
