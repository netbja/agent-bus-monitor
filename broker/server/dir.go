package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Names of the broker's own files, beside the projects'.
const (
	socketName = "broker.sock"
	lockName   = "broker.lock"
)

// Dir is where the broker keeps everything, under the person's data directory.
func Dir(dataHome string) string { return filepath.Join(dataHome, "agentbus", "broker") }

// Socket is where the broker of dir listens.
func Socket(dir string) string { return filepath.Join(dir, socketName) }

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
	if n := len(Socket(dir)); n > maxSocket {
		return fmt.Errorf("the socket's path %s has %d bytes and this system takes %d: set XDG_DATA_HOME to a shorter one", Socket(dir), n, maxSocket)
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

// lock takes the directory for this process, until it ends: the kernel frees it
// then, so it is never stale. The file holds the pid, for messages alone.
func lock(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pid, _ := os.ReadFile(f.Name())
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("a broker runs already on %s (pid %s)", dir, strings.TrimSpace(string(pid)))
		}
		return nil, err
	}
	if err = f.Truncate(0); err == nil {
		_, err = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
