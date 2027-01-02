package servermode

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func namespaces(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWPID | syscall.CLONE_NEWCGROUP, Pdeathsig: syscall.SIGKILL}
}

// mounts gives this process, which has a mount namespace of its own, empty folders in
// the place of the machine's, and the /proc of its own processes.
func mounts(t *testing.T) {
	t.Helper()
	mount := func(from, at, kind string, flags uintptr, opts string) {
		t.Helper()
		if err := syscall.Mount(from, at, kind, flags, opts); err != nil {
			t.Fatalf("mount %s: %v", at, err)
		}
		if at != "/" {
			t.Cleanup(func() { _ = syscall.Unmount(at, syscall.MNT_DETACH) })
		}
	}
	mount("none", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, "")
	// Of the machine's /etc, what programs need to start and nothing else: a test that is
	// killed leaves its copy behind, which must hold no password's hash and no key (/etc/ssl has some).
	copied := filepath.Join(t.TempDir(), "etc")
	if err := os.Mkdir(copied, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ld.so.cache", "localtime", "nsswitch.conf"} {
		if _, err := os.Lstat("/etc/" + f); err != nil {
			continue
		}
		if out, err := exec.Command("cp", "-aL", "/etc/"+f, copied).CombinedOutput(); err != nil {
			t.Fatalf("cp /etc/%s: %v\n%s", f, err, out)
		}
	}
	mount(copied, "/etc", "", syscall.MS_BIND, "")
	for _, d := range []string{"/run", "/var/lib", "/home", "/usr/local/bin"} {
		mount("tmpfs", d, "tmpfs", 0, "mode=755")
	}
	mount("proc", "/proc", "proc", 0, "")
}

// hidePIDs makes /proc show a process to its own account only.
func hidePIDs(t *testing.T) {
	t.Helper()
	if err := syscall.Mount("proc", "/proc", "proc", syscall.MS_REMOUNT, "hidepid=2"); err != nil {
		t.Fatalf("hidepid: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Mount("proc", "/proc", "proc", syscall.MS_REMOUNT, "hidepid=0") })
}
