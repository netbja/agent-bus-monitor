package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
)

// lockName is the file whose holder is the one broker of its directory.
const lockName = "broker.lock"

// ProjectFile is project's file in dir.
func ProjectFile(dir, project string) string { return filepath.Join(dir, project+".db") }

// maxSocket is the longest path the system takes for a socket.
var maxSocket = map[string]int{"darwin": 103}[runtime.GOOS]

func init() {
	if maxSocket == 0 {
		maxSocket = 107
	}
}

// prepare makes dir, or checks the one that is there: this account's alone, on a
// disk of this machine.
func prepare(dir string) error {
	if n := len(wire.Socket(dir)); n > maxSocket {
		return fmt.Errorf("the socket's path %s has %d bytes and this system takes %d: set XDG_DATA_HOME to a shorter one", wire.Socket(dir), n, maxSocket)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	switch err := os.Mkdir(dir, 0o700); {
	case err == nil:
		// For a home that is itself under Git: a project's messages are never committed.
		if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o600); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrExist):
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user (uid %d)", dir, st.Uid)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is open to other users (mode %04o): chmod 700 %s", dir, info.Mode().Perm(), dir)
	}
	var fsys unix.Statfs_t
	if err := unix.Statfs(dir, &fsys); err != nil {
		return err
	}
	if name := remote(&fsys); name != "" {
		return fmt.Errorf("%s is on %s: a project needs a disk of this machine (set XDG_DATA_HOME to one)", dir, name)
	}
	return nil
}

// tidy removes what a broker killed at work left in dir, and gives back its file
// to a project whose restore was cut short. The lock is held.
func tidy(dir string) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), sqlitebroker.TemporaryPrefix) {
			err = os.Remove(filepath.Join(dir, f.Name()))
		} else if project, ok := strings.CutSuffix(f.Name(), sqlitebroker.ReplacedPath(".db")); ok {
			err = sqlitebroker.PutBack(ProjectFile(dir, project))
		}
		if err != nil {
			return err
		}
	}
	for _, f := range files { // each project has its file back by now
		if sqlitebroker.Leftover(dir, f.Name()) {
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// lock takes the directory for this process, until it ends.
func lock(dir string) (*os.File, error) {
	f, err := pidlock.Take(filepath.Join(dir, lockName))
	var held *pidlock.Held
	if errors.As(err, &held) {
		return nil, fmt.Errorf("a broker runs already on %s (pid %d)", dir, held.PID)
	}
	return f, err
}
