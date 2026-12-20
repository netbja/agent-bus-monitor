package termhost

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// MonoMillis is the host's CLOCK_MONOTONIC: it never goes back, and it
// agrees across processes (the holder and an agent's hook are two:
// holder-drain-auto §3.1 B, §10 step 1). A child in another time namespace
// would fail the agreement.
func TestMonoMillisAgreesAcrossProcesses(t *testing.T) {
	if os.Getenv("TERMHOST_MONO_CHILD") == "1" {
		m, err := MonoMillis()
		if err != nil {
			os.Exit(3)
		}
		os.Stdout.WriteString("MONO " + strconv.FormatInt(m, 10) + "\n")
		os.Exit(0)
	}
	a, err := MonoMillis()
	if err != nil || a <= 0 {
		t.Fatalf("%d %v", a, err)
	}
	if wall := time.Now().UnixMilli(); a >= wall/2 { // the host's uptime, never the wall clock (which steps)
		t.Fatalf("MonoMillis %d reads like the wall clock %d", a, wall)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestMonoMillisAgreesAcrossProcesses$")
	cmd.Env = append(os.Environ(), "TERMHOST_MONO_CHILD=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child: %v %s", err, out)
	}
	b, err := MonoMillis()
	if err != nil {
		t.Fatal(err)
	}
	var child int64 = -1
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(l, "MONO "); ok {
			child, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if child < a || child > b {
		t.Fatalf("the child's reading %d is not between the parent's %d and %d", child, a, b)
	}
	time.Sleep(5 * time.Millisecond)
	if c, _ := MonoMillis(); c < b {
		t.Fatalf("the clock went back: %d after %d", c, b)
	}
}
