package codeintel

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// The /proc row's RSS is in bytes: this process's, against the kernel's
// VmRSS (KiB) read beside it, within a factor of two either way.
func TestProcTableBytes(t *testing.T) {
	rows, err := procTable()
	if err != nil {
		t.Fatal(err)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	var vm int64
	for _, l := range strings.Split(string(status), "\n") {
		if v, ok := strings.CutPrefix(l, "VmRSS:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			vm = kb * 1024
		}
	}
	for _, r := range rows {
		if r.pid == os.Getpid() {
			if vm <= 0 || r.rss < vm/2 || r.rss > vm*2 {
				t.Errorf("rss %d, VmRSS %d", r.rss, vm)
			}
			return
		}
	}
	t.Fatal("this process not listed")
}
