package setup

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// The host's one ACL writer at a time (acl-sync §6): acl sync, acl on and
// off and the rotation take <state>/agentbus/acl.lock; a second one waits
// ACLLockWait, then refuses.

// ACLLockWait is how long a second ACL writer waits.
const ACLLockWait = 10 * time.Second

// ErrACLBusy is the refusal after the wait.
var ErrACLBusy = errors.New("another ACL change is running on this host (acl.lock held): try again once it ends")

// aclLockPath is <state>/agentbus/acl.lock: $XDG_STATE_HOME, else
// ~/.local/state; "" without an absolute one.
func aclLockPath(getenv func(string) string) string {
	if d := getenv("XDG_STATE_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "agentbus", "acl.lock")
	}
	if h := getenv("HOME"); filepath.IsAbs(h) {
		return filepath.Join(h, ".local", "state", "agentbus", "acl.lock")
	}
	return ""
}

// lockACL takes the host's ACL lock, waiting up to wait; the caller runs
// the returned unlock. No state folder, or a lock that cannot be opened,
// is an error: an ACL change never runs unlocked.
func lockACL(getenv func(string) string, wait time.Duration) (func(), error) {
	path := aclLockPath(getenv)
	if path == "" {
		return nil, errors.New("no state folder for the ACL lock (HOME or XDG_STATE_HOME)")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, ErrACLBusy
		}
		time.Sleep(50 * time.Millisecond)
	}
}
