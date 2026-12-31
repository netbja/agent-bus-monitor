package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/service"
)

// A developer build has no release to follow: its loop runs, for the services'
// step alone (undelivered-role R3), whatever updates.auto says.
func TestUpdaterOnADeveloperBuild(t *testing.T) {
	dir := t.TempDir()
	bin, cfg := filepath.Join(dir, "agentbus"), filepath.Join(dir, "agentbus.d")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"args: $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfg, "agentbus"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "agentbus", "config.toml"), []byte("[updates]\nauto = \"install\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string { return map[string]string{"HOME": dir, "XDG_CONFIG_HOME": cfg}[k] }
	if updatesAuto(getenv) != "install" {
		t.Fatal("the test's config is not read")
	}
	log, err := os.Create(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	ended := make(chan int, 1)
	go func() { ended <- runUpdater(ctx, updaterDeps{Bin: bin, Getenv: getenv}, log) }()
	read := func() string { b, _ := os.ReadFile(log.Name()); return string(b) }
	for end := time.Now().Add(10 * time.Second); !strings.Contains(read(), "args: update --services"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no step: %q", read())
		}
	}
	select {
	case code := <-ended:
		t.Fatalf("ended with %d: %q", code, read())
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	if code := <-ended; code != 0 {
		t.Errorf("exit %d", code)
	}
	if strings.Contains(read(), "--auto") {
		t.Errorf("an update pass on a developer build: %q", read())
	}
}

// The pass is the installed agentbus as a child, update --auto with --check
// for a check pass, its output in the updater's log.
func TestUpdaterPassRunsTheInstalledBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agentbus")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"args: $*\"\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if code := updaterPass(context.Background(), bin, true, &log); code != 3 {
		t.Fatalf("exit %d, log %q", code, log.String())
	}
	if !strings.Contains(log.String(), "args: update --auto --check") {
		t.Fatalf("log %q", log.String())
	}
	log.Reset()
	updaterPass(context.Background(), bin, false, &log)
	if !strings.Contains(log.String(), "args: update --auto\n") {
		t.Fatalf("log %q", log.String())
	}
}

// Stopping the loop never kills a pass in flight (§4.1): the loop returns,
// the child runs on in its own process group. The pass ends only when the test
// lets it, after the loop returned: no time is measured. Its log is a file, as
// the service's stderr is: the loop and the pass both write to it.
func TestUpdaterPassOutlivesTheLoop(t *testing.T) {
	dir := t.TempDir()
	bin, started, release, mark := filepath.Join(dir, "agentbus"), filepath.Join(dir, "started"), filepath.Join(dir, "release"), filepath.Join(dir, "done")
	script := `#!/bin/sh
cd "$(dirname "$0")" || exit 8
touch started
i=0
while [ ! -e release ]; do i=$((i+1)); [ $i -lt 1200 ] || exit 9; sleep 0.05; done
touch done
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	there := func(path string) bool {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(path); err == nil {
				return true
			}
		}
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { there(started); cancel() }()
	if code := updaterPass(ctx, bin, false, log); code != -1 {
		t.Fatalf("a pass left running: exit %d, want -1", code)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !there(mark) {
		t.Fatal("the pass was killed with the loop")
	}
}

// The pass runs in its own process group (foureyes: Setpgid had no test).
func TestUpdaterCmdOwnProcessGroup(t *testing.T) {
	cmd := updaterCmd("/x/agentbus", true, &bytes.Buffer{})
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("SysProcAttr %+v", cmd.SysProcAttr)
	}
	if strings.Join(cmd.Args, " ") != "/x/agentbus update --auto --check" {
		t.Fatalf("args %q", cmd.Args)
	}
}

// A missing binary is a failed pass, said in the log, never a panic.
func TestUpdaterPassMissingBinary(t *testing.T) {
	var log bytes.Buffer
	if code := updaterPass(context.Background(), filepath.Join(t.TempDir(), "none"), false, &log); code == 0 {
		t.Fatalf("exit 0, log %q", log.String())
	}
}

// service run updater needs no project: the built binary reaches the
// updater (a developer build says so), not the project services' check.
func TestServiceRunUpdaterNeedsNoProject(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	home := t.TempDir()
	log, err := os.Create(filepath.Join(home, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(bin, "service", "run", "updater")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "REDIS_HOST=127.0.0.1", "REDIS_PORT=1"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	read := func() string { b, _ := os.ReadFile(log.Name()); return string(b) }
	for end := time.Now().Add(10 * time.Second); !strings.Contains(read(), "updater: a developer build") && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if err := cmd.Wait(); err != nil || !strings.Contains(read(), "updater: a developer build") {
		t.Fatalf("err %v, output %q", err, read())
	}
	// the unit's --env reaches the loop: a file that cannot be read is refused
	cmd = exec.Command(bin, "service", "run", "updater", "--env", filepath.Join(t.TempDir(), "none.env"))
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "REDIS_HOST=127.0.0.1", "REDIS_PORT=1"}
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "updater: invalid configuration") {
		t.Fatalf("--env: err %v, output %q", err, out)
	}
}

// The unit's --env file goes into the loop's environment, so each pass
// inherits it; a bad form or an unreadable file is refused.
func TestLoadUpdaterEnv(t *testing.T) {
	f := filepath.Join(t.TempDir(), "updater.env")
	if _, err := service.WriteEnvFile(f, map[string]string{"PATH": "/opt/go/bin:/usr/bin", "REDIS_URL": "redis://x"}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	set := func(k, v string) error { got[k] = v; return nil }
	if err := loadUpdaterEnv([]string{"--env", f}, set); err != nil || got["PATH"] != "/opt/go/bin:/usr/bin" || got["REDIS_URL"] != "redis://x" {
		t.Fatalf("%v %v", err, got)
	}
	if err := loadUpdaterEnv(nil, set); err != nil {
		t.Fatalf("no file: %v", err)
	}
	for _, args := range [][]string{{"--env"}, {"--nope", "x"}, {"--env", filepath.Join(t.TempDir(), "none")}} {
		if err := loadUpdaterEnv(args, set); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}
