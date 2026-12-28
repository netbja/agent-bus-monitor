package main

import (
	"os"
	"os/exec"
	"testing"
)

// Many tests run this binary again as a helper that ends in os.Exit or is
// killed, before TestMain removes its folder: 445 agentbus-test-config-* and
// 1,364 busmon-test-homes-* were in /tmp on 2026-12-28. A helper leaves
// nothing in the temporary folder, its environment inherited or not.
func TestHelperLeavesNoTempFolder(t *testing.T) {
	const child = "AGENTBUS_TEST_LEAVES_CHILD"
	switch os.Getenv(child) {
	case "exit":
		os.Exit(0)
	case "kill":
		p, _ := os.FindProcess(os.Getpid())
		_ = p.Kill()
		select {}
	}
	for _, how := range []string{"exit", "kill"} {
		for name, env := range map[string][]string{"inherited": os.Environ(), "clean": {"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}} {
			tmp := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperLeavesNoTempFolder$")
			cmd.Env = append(env, child+"="+how, "TMPDIR="+tmp)
			if out, err := cmd.CombinedOutput(); (err == nil) != (how == "exit") {
				t.Fatalf("%s, %s: %v\n%s", how, name, err, out)
			}
			left, err := os.ReadDir(tmp)
			if err != nil || len(left) != 0 {
				t.Errorf("%s, %s environment: left %v %v", how, name, left, err)
			}
		}
	}
}
