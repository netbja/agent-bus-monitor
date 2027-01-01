package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/service"
)

// verdict-inconclusive §7.4, step 2: agentbus run --cap --test-broker gives
// the command a disposable Redis of its own, gone with the command.

func needRedisServer(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("run --test-broker: redis-server is not on PATH")
	}
	return p
}

func tbDeps(t *testing.T, wd string, env map[string]string) (testBrokerDeps, *bytes.Buffer) {
	var errb bytes.Buffer
	return testBrokerDeps{
		Getenv:       func(k string) string { return env[k] },
		LookPath:     exec.LookPath,
		Getwd:        func() (string, error) { return wd, nil },
		Pid:          4242,
		Stderr:       &errb,
		StartTimeout: 5 * time.Second,
		GoEnv:        func(string) (string, error) { return "", errors.New("no go here") },
	}, &errb
}

func pingURL(t *testing.T, url string) error {
	t.Helper()
	opt, err := redis.ParseURL(url)
	if err != nil {
		return err
	}
	c := redis.NewClient(opt)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.Ping(ctx).Err()
}

// A fresh 0700 folder under the working directory, a unix socket there, a
// broker that answers; Stop kills it and removes the folder.
func TestTestBrokerStartsAndStops(t *testing.T) {
	needRedisServer(t)
	wd, data := t.TempDir(), t.TempDir()
	d, _ := tbDeps(t, wd, map[string]string{"XDG_DATA_HOME": data})
	tb, err := startTestBroker(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tb.url, "unix://"+filepath.Join(wd, ".tb-4242")) {
		t.Fatalf("url %s", tb.url)
	}
	if fi, err := os.Stat(tb.dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir %v %v", fi, err)
	}
	if err := pingURL(t, tb.url); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if v := tb.env["AGENTBUS_TEST_REDIS_URL"]; v != tb.url {
		t.Fatalf("env %v", tb.env)
	}
	// The mark itself: on Linux the processes above say it too, and would hide its loss.
	var live []string
	dir := service.Paths{DataHome: data}.BrokerDir()
	if err := json.Unmarshal([]byte(tb.env[livebroker.Env]), &live); err != nil || !slices.Contains(live, dir) {
		t.Fatalf("the live folder %s is not in the mark: %q %v", dir, tb.env[livebroker.Env], err)
	}
	began := time.Now()
	tb.Stop()
	if d := time.Since(began); d > 1500*time.Millisecond { // TERM ends redis at once; KILL only after 2 s
		t.Fatalf("Stop took %s: the broker was not asked to stop", d)
	}
	if _, err := os.Stat(tb.dir); !os.IsNotExist(err) {
		t.Fatalf("dir left: %v", err)
	}
	if err := pingURL(t, tb.url); err == nil {
		t.Fatal("the broker still answers after Stop")
	}
	tb.Stop() // twice is harmless
}

// The socket path does not fit (104 bytes): a TCP broker on 127.0.0.1, a
// free port (the person's "random port if TCP").
func TestTestBrokerLongPathTakesTCP(t *testing.T) {
	needRedisServer(t)
	wd := filepath.Join(t.TempDir(), strings.Repeat("d", 100))
	if err := os.MkdirAll(wd, 0o700); err != nil {
		t.Fatal(err)
	}
	d, errb := tbDeps(t, wd, map[string]string{})
	tb, err := startTestBroker(d)
	if err != nil {
		t.Fatal(err)
	}
	defer tb.Stop()
	if !strings.HasPrefix(tb.url, "redis://127.0.0.1:") || strings.HasSuffix(tb.url, ":6380") {
		t.Fatalf("url %s", tb.url)
	}
	if err := pingURL(t, tb.url); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if !strings.Contains(errb.String(), "TCP") {
		t.Fatalf("stderr %q", errb.String())
	}
}

// Refused, nothing started: a preset test URL (one source of the test
// broker), no redis-server, a broker that never answers PING.
func TestTestBrokerRefusals(t *testing.T) {
	wd := t.TempDir()
	d, _ := tbDeps(t, wd, map[string]string{"AGENTBUS_TEST_REDIS_URL": "unix:///x.sock"})
	if _, err := startTestBroker(d); err == nil || !strings.Contains(err.Error(), "AGENTBUS_TEST_REDIS_URL") {
		t.Fatalf("preset: %v", err)
	}
	d, _ = tbDeps(t, wd, map[string]string{})
	d.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if _, err := startTestBroker(d); err == nil || !strings.Contains(err.Error(), "redis-server") {
		t.Fatalf("no redis-server: %v", err)
	}
	bin := t.TempDir()
	fake := filepath.Join(bin, "redis-server")
	os.WriteFile(fake, []byte("#!/bin/sh\nsleep 30\n"), 0o755)
	d, _ = tbDeps(t, wd, map[string]string{})
	d.LookPath = func(string) (string, error) { return fake, nil }
	d.StartTimeout = 500 * time.Millisecond
	began := time.Now()
	if _, err := startTestBroker(d); err == nil || !strings.Contains(err.Error(), "did not answer PING within") || time.Since(began) > 5*time.Second {
		t.Fatalf("silent broker: %v after %s", err, time.Since(began))
	}
	// The production broker as target: REDIS_URL names the very socket this
	// run would use.
	d, _ = tbDeps(t, wd, map[string]string{"REDIS_URL": "unix://" + filepath.Join(wd, ".tb-4242", "r.sock")})
	d.LookPath = func(string) (string, error) { return fake, nil } // refused before anything starts
	if _, err := startTestBroker(d); err == nil || !strings.Contains(err.Error(), "the broker agentbus uses") {
		t.Fatalf("production target: %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(wd, ".tb-*")); len(m) != 0 {
		t.Fatalf("a refusal left %v", m)
	}
}

// Never the production broker: a target equal to the one agentbus reaches
// (REDIS_URL, else REDIS_HOST/PORT) is refused.
func TestTestBrokerNeverTheProductionBroker(t *testing.T) {
	for name, c := range map[string]struct {
		url  string
		env  map[string]string
		same bool
	}{
		"unix, same socket":   {"unix:///run/b.sock", map[string]string{"REDIS_URL": "unix:///run/b.sock"}, true},
		"tcp, default broker": {"redis://127.0.0.1:6380", map[string]string{}, true}, // localhost:6380, the default
		"tcp, same addr":      {"redis://localhost:6380", map[string]string{}, true},
		"tcp, other port":     {"redis://127.0.0.1:41234", map[string]string{"REDIS_URL": "redis://127.0.0.1:41235"}, false},
		"tcp, REDIS_PORT":     {"redis://localhost:7000", map[string]string{"REDIS_PORT": "7000"}, true},
	} {
		got := isProductionBroker(c.url, func(k string) string { return c.env[k] })
		if got != c.same {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Go's writable paths: one the command cannot write is moved into the run's
// folder and named on stderr; a writable one is kept.
func TestTestBrokerGoPaths(t *testing.T) {
	needRedisServer(t)
	wd := t.TempDir()
	ro := filepath.Join(t.TempDir(), "ro")
	os.Mkdir(ro, 0o500)
	defer os.Chmod(ro, 0o700)
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	ok := t.TempDir()
	d, errb := tbDeps(t, wd, map[string]string{"GOCACHE": ro, "TMPDIR": ok, "GOTMPDIR": ro})
	tb, err := startTestBroker(d)
	if err != nil {
		t.Fatal(err)
	}
	defer tb.Stop()
	if tb.env["GOCACHE"] != filepath.Join(tb.dir, "gocache") || tb.env["GOTMPDIR"] != filepath.Join(tb.dir, "tmp") {
		t.Fatalf("env %v", tb.env)
	}
	if _, moved := tb.env["TMPDIR"]; moved {
		t.Fatalf("a writable TMPDIR moved: %v", tb.env)
	}
	if !strings.Contains(errb.String(), "GOCACHE not writable here") || !strings.Contains(errb.String(), "GOTMPDIR not writable here") {
		t.Fatalf("stderr %q", errb.String())
	}
	// Go's default cache (no GOCACHE set) is read from go env.
	d, errb = tbDeps(t, wd, map[string]string{})
	d.Pid = 4243
	d.GoEnv = func(k string) (string, error) { return ro, nil }
	tb2, err := startTestBroker(d)
	if err != nil {
		t.Fatal(err)
	}
	defer tb2.Stop()
	if tb2.env["GOCACHE"] != filepath.Join(tb2.dir, "gocache") {
		t.Fatalf("default cache: %v", tb2.env)
	}
}

// Through the binary: the command reaches its broker; the broker and the
// folder are gone after exit 0, after exit 1 and after the time cap; the
// exit code is the command's, 2 for a refusal.
func TestRunCapTestBrokerEndToEnd(t *testing.T) {
	needRedisServer(t)
	if _, err := exec.LookPath("redis-cli"); err != nil {
		t.Skip("redis-cli is not on PATH")
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	wd := t.TempDir()
	run := func(env []string, args ...string) (string, int) {
		cmd := exec.Command(bin, append([]string{"run", "--cap"}, args...)...)
		cmd.Dir = wd
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GOCACHE=" + t.TempDir()}, env...)
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	left := func() []string { m, _ := filepath.Glob(filepath.Join(wd, ".tb-*")); return m }
	if out, code := run(nil, "--test-broker", "--", "sh", "-c", `redis-cli -s "${AGENTBUS_TEST_REDIS_URL#unix://}" ping`); code != 0 || !strings.Contains(out, "PONG") || len(left()) != 0 {
		t.Fatalf("exit 0: %d %q left %v", code, out, left())
	}
	if out, code := run(nil, "--test-broker", "--", "sh", "-c", `echo "$AGENTBUS_TEST_REDIS_URL" > url; exit 1`); code != 1 || len(left()) != 0 {
		t.Fatalf("exit 1: %d %q left %v", code, out, left())
	}
	url, _ := os.ReadFile(filepath.Join(wd, "url"))
	if err := pingURL(t, strings.TrimSpace(string(url))); err == nil {
		t.Fatal("the broker outlived its command")
	}
	if out, code := run(nil, "--time", "2s", "--test-broker", "--", "sleep", "30"); code == 0 || len(left()) != 0 {
		t.Fatalf("time cap: %d %q left %v", code, out, left())
	}
	if out, code := run([]string{"AGENTBUS_TEST_REDIS_URL=unix:///x"}, "--test-broker", "--", "true"); code != 2 || !strings.Contains(out, "AGENTBUS_TEST_REDIS_URL") {
		t.Fatalf("preset: %d %q", code, out)
	}
}

// What runs under --test-broker never reaches this host's native broker: neither the
// folder that the caller's environment names, nor with an environment of its own.
func TestRunCapTestBrokerKeepsOffTheLiveBroker(t *testing.T) {
	needRedisServer(t)
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	home := t.TempDir()
	dir := service.Paths{DataHome: filepath.Join(home, "data")}.BrokerDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		cmd := exec.Command(bin, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_DATA_HOME=" + filepath.Join(home, "data"), "GOCACHE=" + home, "BIN=" + bin}
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	const board = `REDIS_URL="$AGENTBUS_TEST_REDIS_URL" "$BIN" --project demo board`
	if out := run("run", "--cap", "--test-broker", "--", "sh", "-c", board); !strings.Contains(out, livebroker.ErrLive.Error()) {
		t.Errorf("under --test-broker: %q", out)
	}
	// Only Linux says which program started another.
	const bare = `exec env -i PATH="$PATH" HOME="$HOME" XDG_DATA_HOME="$XDG_DATA_HOME" REDIS_URL="$AGENTBUS_TEST_REDIS_URL" "$BIN" --project demo board`
	if out := run("run", "--cap", "--test-broker", "--", "sh", "-c", bare); runtime.GOOS == "linux" && !strings.Contains(out, livebroker.ErrLive.Error()) {
		t.Errorf("under --test-broker, the shell replaced: %q", out)
	}
	if out := run("--project", "demo", "board"); strings.Contains(out, livebroker.ErrLive.Error()) { // no test run: the folder is used
		t.Errorf("without it: %q", out)
	}
}

// reviewer-codex: on TCP the port is free only when it is picked, so the
// runner takes only its own child (INFO server's process_id): another Redis,
// answering at an address, is never it.
func TestTestBrokerTCPIsItsOwn(t *testing.T) {
	server := needRedisServer(t)
	wd := filepath.Join(t.TempDir(), strings.Repeat("d", 100))
	os.MkdirAll(wd, 0o700)
	d, _ := tbDeps(t, wd, map[string]string{})
	tb, err := startTestBroker(d)
	if err != nil {
		t.Fatal(err)
	}
	defer tb.Stop()
	if !ourBroker(tb.url, tb.cmd.Process.Pid) || ourBroker(tb.url, tb.cmd.Process.Pid+1) {
		t.Fatal("ourBroker does not tell its own child from another process")
	}
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	intruder := exec.Command(server, "--port", fmt.Sprint(port), "--bind", "127.0.0.1", "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := intruder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { intruder.Process.Kill(); intruder.Wait() }()
	url := fmt.Sprintf("redis://127.0.0.1:%d", port)
	for i := 0; i < 50 && !brokerAnswers(url); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !brokerAnswers(url) || ourBroker(url, tb.cmd.Process.Pid) {
		t.Fatal("an answering intruder passes for the run's broker")
	}
}

// The race itself: another Redis already holds the picked port. The child
// cannot bind it, and the intruder, which answers there, is never taken for
// the run's broker: refused, nothing left.
func TestTestBrokerRefusesAnIntruderOnItsPort(t *testing.T) {
	server := needRedisServer(t)
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	intruder := exec.Command(server, "--port", fmt.Sprint(port), "--bind", "127.0.0.1", "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := intruder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { intruder.Process.Kill(); intruder.Wait() }()
	for i := 0; i < 50 && !brokerAnswers(fmt.Sprintf("redis://127.0.0.1:%d", port)); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	wd := filepath.Join(t.TempDir(), strings.Repeat("d", 100))
	os.MkdirAll(wd, 0o700)
	d, _ := tbDeps(t, wd, map[string]string{})
	d.FreePort = func() (int, error) { return port, nil }
	d.StartTimeout = 2 * time.Second
	if tb, err := startTestBroker(d); err == nil {
		tb.Stop()
		t.Fatalf("the intruder on %d was taken for the run's broker", port)
	}
	if m, _ := filepath.Glob(filepath.Join(wd, ".tb-*")); len(m) != 0 {
		t.Fatalf("a refusal left %v", m)
	}
}
