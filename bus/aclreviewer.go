package bus

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

// checkReviewerFile refuses a reviewer's password file, or a directory
// above it up to reviewer-auth, that is not the person's own or is a link:
// the file 0600, its role directory 0700, the project's directory and
// reviewer-auth writable by no one else. A credential another user could
// read or swap is never used, written or removed, and no path through a
// link reaches another directory (reviewer-codex r4). A file that does not
// exist is fs.ErrNotExist, its directories checked first.
func checkReviewerFile(path string) error {
	if err := checkReviewerDirs(path); err != nil {
		return err
	}
	return ownedEntry(path, false, func(m os.FileMode) bool { return m == 0o600 }, "0600")
}

// checkReviewerDirs checks the directories of a reviewer's password file:
// reviewer-auth, the project's and the role's (see checkReviewerFile).
func checkReviewerDirs(path string) error {
	if path == "" {
		return errors.New("no reviewer password file (no home, or not a reviewer user)")
	}
	role := filepath.Dir(path)
	proj := filepath.Dir(role)
	auth := filepath.Dir(proj)
	if filepath.Base(auth) != "reviewer-auth" {
		return fmt.Errorf("%s is not a reviewer password file", path)
	}
	private := func(m os.FileMode) bool { return m&0o022 == 0 }
	for _, d := range []string{auth, proj} {
		if err := ownedEntry(d, true, private, "writable by its owner alone"); err != nil {
			return err
		}
	}
	return ownedEntry(role, true, func(m os.FileMode) bool { return m == 0o700 }, "0700")
}

// ownedEntry: p is no link, a directory (dir) or a regular file, its mode
// accepted by ok, and owned by this process's user.
func ownedEntry(p string, dir bool, ok func(os.FileMode) bool, want string) error {
	st, err := os.Lstat(p)
	if err != nil {
		return err
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a link", p)
	case dir != st.IsDir() || !dir && !st.Mode().IsRegular():
		return fmt.Errorf("%s is not a %s", p, map[bool]string{true: "directory", false: "file"}[dir])
	case !ok(st.Mode().Perm()):
		return fmt.Errorf("%s has mode %04o, want %s", p, st.Mode().Perm(), want)
	}
	if sys, isUnix := st.Sys().(*syscall.Stat_t); !isUnix || int(sys.Uid) != os.Geteuid() {
		return fmt.Errorf("%s is not this user's", p)
	}
	return nil
}

// RemoveReviewerPassword removes a revoked reviewer's password file and its
// .prev, once its directories pass checkReviewerDirs: never through a link
// (reviewer-codex r4). A directory or file already gone is no error.
func RemoveReviewerPassword(path string) error {
	if err := checkReviewerDirs(path); err != nil {
		if errors.Is(err, os.ErrNotExist) && path != "" {
			return nil
		}
		return err
	}
	for _, f := range []string{path, path + ".prev"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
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

// aclProbeName is acl sync's canonicalizing probe user: never acted on.
var aclProbeName = regexp.MustCompile(`^aclsync-probe-[0-9a-f]{16}$`)

// IsACLProbe says u is an acl sync probe user's name.
func IsACLProbe(u string) bool { return aclProbeName.MatchString(u) }

// ShownACLUser is a broker user's name as a drift line shows it, on the
// command line and in busmon alike: as is when it is a fixed role, default,
// a probe or a reviewer user of valid names; escaped on one line and marked
// otherwise (a live name is arbitrary text, acl-sync security S5).
func ShownACLUser(u string) string {
	if _, _, ok := ParseReviewerUser(u); ok || u == "default" || slices.Contains(ACLRoles, u) || IsACLProbe(u) {
		return u
	}
	return strconv.Quote(u) + " ? (unknown)"
}
