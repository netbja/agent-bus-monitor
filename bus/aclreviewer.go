package bus

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The broker's reviewer users (reviewer-acl-user, spec
// 2026-11-30-reviewer-acl-user-design §2, §5): one per project and reviewer
// role, rev:<p>:<role>, reading its project only and writing only its own
// outbox, inbox and receiver keys; rev:<p>:- reads its project and writes
// nothing. Each password lives in one file outside ~/.config/agentbus
// (ReviewerPasswordFile), so a sandbox that reads only it cannot log in as
// anyone else.

// ReviewerAnonymous is the role of rev:<p>:-, the project's anonymous
// reviewer user: an unreadable ancestry's user while reviewers are named.
const ReviewerAnonymous = "-"

const reviewerPrefix = "rev:"

// ReviewerUser is the ACL user of a reviewer role in project: rev:<p>:<role>.
func ReviewerUser(project, role string) string {
	return reviewerPrefix + project + ":" + role
}

// ParseReviewerUser is user's project and role when it is a reviewer user
// with a valid project and a valid role (or "-").
func ParseReviewerUser(user string) (project, role string, ok bool) {
	rest, ok := strings.CutPrefix(user, reviewerPrefix)
	if !ok {
		return "", "", false
	}
	project, role, ok = strings.Cut(rest, ":")
	if !ok || !ValidName(project) || !validReviewerRole(role) {
		return "", "", false
	}
	return project, role, true
}

func validReviewerRole(role string) bool { return role == ReviewerAnonymous || ValidName(role) }

// ReviewerACLRules is rev:<project>:<role>'s ACL SETUSER rules, without its
// password; nil for a project or role that is not a valid name. Every
// command is taken away, then: reads of the project's keys (no SCAN, KEYS
// or RANDOMKEY, whose results a key pattern does not filter: other
// projects' key names, security F1), and for a named role one
// selector per write: XADD to its outbox; its inbox's group commands; SET,
// DEL and expiry on its receiver and armed keys. Selectors need Redis 7.
func ReviewerACLRules(project, role string) []string {
	if !ValidName(project) || !validReviewerRole(role) {
		return nil
	}
	own := func(kind string) string { return project + ":" + kind + ":" + role }
	rules := []string{"-@all", "+@read", "+@connection", "-@dangerous", "-scan", "-keys", "-randomkey", "+time", "%R~" + project + ":*"}
	if role == ReviewerAnonymous {
		return rules
	}
	return append(rules,
		"(+xadd %W~"+own("outbox")+")",
		"(+xreadgroup +xack +xgroup|create +xautoclaim %RW~"+own("inbox")+")",
		"(+set +del +expire +pexpire %RW~"+own("receiver")+" %RW~"+own("armed")+")")
}

// ReviewerPasswordFile is reviewer user rev:<project>:<role>'s password file:
// $XDG_STATE_HOME/agentbus/reviewer-auth/<project>/<role>/redis.env, with
// $HOME/.local/state for an unset or relative XDG_STATE_HOME; role "-" for
// rev:<p>:-. "" without a usable home, or for a project or role that is not
// a valid name. setup's acl on, the rotation and Connect use it; nothing else
// names the path.
func ReviewerPasswordFile(getenv func(string) string, project, role string) string {
	if !ValidName(project) || !validReviewerRole(role) {
		return ""
	}
	base := getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return ""
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "agentbus", "reviewer-auth", project, role, "redis.env")
}

// checkReviewerFile refuses a reviewer's password file, or its directory,
// that is not the person's own with mode 0600 (0700), or is a link: a
// credential another user could read or swap is never used nor written.
// A file that does not exist is fs.ErrNotExist, its directory checked.
func checkReviewerFile(path string) error {
	if path == "" {
		return errors.New("no reviewer password file (no home, or not a reviewer user)")
	}
	own := func(p string, dir bool, perm os.FileMode) error {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case st.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s is a link", p)
		case dir != st.IsDir() || !dir && !st.Mode().IsRegular():
			return fmt.Errorf("%s is not a %s", p, map[bool]string{true: "directory", false: "file"}[dir])
		case st.Mode().Perm() != perm:
			return fmt.Errorf("%s has mode %04o, want %04o", p, st.Mode().Perm(), perm)
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != os.Geteuid() {
			return fmt.Errorf("%s is not this user's", p)
		}
		return nil
	}
	if err := own(filepath.Dir(path), true, 0o700); err != nil {
		return err
	}
	return own(path, false, 0o600)
}

// ReadReviewerPassword reads a reviewer's password file, refused unless it
// and its directory are the person's own, 0600 in 0700, and no link.
func ReadReviewerPassword(path string) (string, error) {
	if err := checkReviewerFile(path); err != nil {
		return "", err
	}
	return ReadPassword(path)
}

// WriteReviewerPassword writes a reviewer's password file: its directory
// made 0700 when missing, an existing directory or file refused unless it
// is the person's own with the right mode and no link (never repaired).
func WriteReviewerPassword(path, pw string) error {
	err := checkReviewerFile(path)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		dir := filepath.Dir(path)
		if _, derr := os.Lstat(dir); errors.Is(derr, os.ErrNotExist) {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
		if err := checkReviewerFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	default:
		return err
	}
	return WritePassword(path, pw)
}
