package openproc

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

const dropNice = "OPENPROC_TEST_DROP_NICE"

func TestMain(m *testing.M) {
	if os.Getenv(dropNice) != "" {
		runtime.LockOSThread()
		derr := drop(unix.CAP_SYS_NICE)
		b, err := os.ReadFile("/proc/thread-self/status")
		fmt.Printf("%s%v%v", b, derr, err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// The capability goes from every set, and no other does. It is not tried with
// CAP_WAKE_ALARM: this program's own init gave that one up, so its children never have it.
func TestDrop(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root gives a child a capability")
	}
	for _, tt := range []struct {
		caps []uintptr
		want string
	}{
		{[]uintptr{unix.CAP_SYS_NICE}, "0000000000000000"},
		{[]uintptr{unix.CAP_SYS_NICE, unix.CAP_NET_RAW}, "0000000000002000"},
		{nil, "0000000000000000"},
	} {
		c := exec.Command("/proc/self/exe") // another account may not go through the test's folder
		c.Env = []string{dropNice + "=1"}
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}, AmbientCaps: tt.caps}
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		for _, set := range []string{"CapPrm", "CapEff", "CapInh", "CapAmb"} {
			if got := regexp.MustCompile(set + `:\s*(\w+)`).FindStringSubmatch(string(out)); len(got) != 2 || got[1] != tt.want {
				t.Errorf("%v: %s %v", tt.caps, set, got)
			}
		}
	}
}
