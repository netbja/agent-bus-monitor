package holder

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// aboveDir is a run directory of this host with a directory for each project.
func aboveDir(t *testing.T, projects ...string) (func(string) string, string) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "ab") // short: a socket's path is bounded
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	getenv := func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return root
		}
		return ""
	}
	for _, p := range projects {
		if _, err := ProjectDir(getenv, p); err != nil {
			t.Fatal(err)
		}
	}
	return getenv, filepath.Join(root, "agentbus")
}

// Above names the holder among a process's ancestors (dev-review D.8), by the
// peer the kernel gives for its socket: whatever its project, and one that
// answers nothing. A dead holder's file is no holder. A socket that cannot be
// asked is an error, never "none".
func TestAboveFindsAHolderByItsSocketsPeer(t *testing.T) {
	fresh, _ := aboveDir(t) // a host no holder has run on
	if pid, err := Above(fresh, []int{os.Getpid()}); pid != 0 || err != nil {
		t.Fatalf("no run directory: %d %v", pid, err)
	}
	getenv, dir := aboveDir(t, "alpha", "beta")
	self := []int{os.Getppid(), os.Getpid()} // this test listens: to the kernel, it is the holder
	if pid, err := Above(getenv, self); pid != 0 || err != nil {
		t.Fatalf("no socket: %d %v", pid, err)
	}

	dead, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "alpha", "h-0011223344556677.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	dead.SetUnlinkOnClose(false)
	dead.Close()
	if pid, err := Above(getenv, self); pid != 0 || err != nil {
		t.Fatalf("a dead holder's file: %d %v", pid, err)
	}

	silent, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "beta", "h-8899aabbccddeeff.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close() // it never accepts, and no key file names it
	if pid, err := Above(getenv, self); pid != os.Getpid() || err != nil {
		t.Fatalf("a silent holder of another project: %d %v, want %d", pid, err, os.Getpid())
	}
	if pid, err := Above(getenv, []int{os.Getppid()}); pid != 0 || err != nil {
		t.Fatalf("a holder that is no ancestor: %d %v", pid, err)
	}

	if os.Getuid() == 0 {
		t.Skip("root opens every socket")
	}
	if err := os.Chmod(filepath.Join(dir, "beta", "h-8899aabbccddeeff.sock"), 0); err != nil {
		t.Fatal(err)
	}
	if pid, err := Above(getenv, []int{os.Getppid()}); err == nil {
		t.Fatalf("a socket that cannot be asked reads as no holder (%d)", pid)
	}
}
