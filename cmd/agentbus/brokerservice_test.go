package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
	"github.com/netbja/agent-bus-monitor/service"
)

// brokerWorld is a machine whose fake manager serves for real, in this process.
func brokerWorld(t *testing.T) (brokerDeps, *cmdtest.Manager) {
	t.Helper()
	home, err := os.MkdirTemp("", "ab") // a socket's path is short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	m := newFakeManager()
	d := brokerDeps{Manager: m, Paths: service.Paths{Home: home, ConfigHome: home + "/c", StateHome: home + "/s", DataHome: home},
		Exe: func() (string, error) { return "/opt/ab/agentbus", nil }, Build: "v2", Getenv: func(string) string { return "" }, Wait: 5 * time.Second}
	var stop func()
	halt := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	t.Cleanup(halt)
	m.OnCall = func(call string) {
		switch call {
		case "stop broker":
			halt()
		case "start broker":
			s, err := server.Listen(server.Config{Dir: d.Paths.BrokerDir(), Build: "v1", ValidProject: func(string) bool { return true },
				ProcStart: func(int) (uint64, error) { return 1, nil }, Log: t.Logf})
			if err != nil {
				t.Error(err)
				return
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); _ = s.Serve(ctx) }()
			stop = func() { cancel(); <-done }
		}
	}
	return d, m
}

func nativeProject(t *testing.T, d brokerDeps) {
	t.Helper()
	if err := os.MkdirAll(d.Paths.BrokerDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := sqlitebroker.Create(server.ProjectFile(d.Paths.BrokerDir(), "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
}

func TestBrokerVerbs(t *testing.T) {
	d, m := brokerWorld(t)
	run := func(want int, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if code := runBroker(args, func() brokerDeps { return d }, &out, &out); code != want {
			t.Fatalf("broker %v = %d, want %d: %s", args, code, want, out.String())
		}
		return out.String()
	}
	has := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q lacks %q", got, w)
			}
		}
	}
	has(run(0, "status"), "not needed", "service: not installed (fake)")
	nativeProject(t, d)
	has(run(1, "status"), "does not answer", "agentbus broker start", "projects: demo")
	has(run(0, "start"), "running, build v1")
	if m.Broker == nil || m.Broker.Exe != "/opt/ab/agentbus" {
		t.Errorf("spec %+v", m.Broker)
	}
	has(run(0, "status"), "running, build v1", "projects: demo (0.", " MiB)")
	m.Calls = nil
	run(0, "start")
	if len(m.Calls) != 0 {
		t.Errorf("a running one was started: %v", m.Calls)
	}
	run(0, "restart")
	if strings.Join(m.Calls, ",") != "stop broker,start broker" {
		t.Errorf("restart: %v", m.Calls)
	}
	has(run(0, "stop"), "stopped")
	run(0, "start")
	has(run(0, "remove"), "files are kept")
	if _, err := os.Stat(server.ProjectFile(d.Paths.BrokerDir(), "demo")); err != nil || m.Broker != nil {
		t.Errorf("remove: %v, service %v", err, m.Broker)
	}
	// One run by hand is said, not taken for the service.
	serve := m.OnCall
	serve("start broker")
	m.OnCall = nil
	has(run(1, "stop"), "did not start still answers")
	m.Calls = nil
	has(run(1, "restart"), "did not start still answers", "build v1")
	if strings.Join(m.Calls, ",") != "stop broker" {
		t.Errorf("restart over a broker that is not the service's: %v", m.Calls)
	}
	serve("stop broker")

	d.Wait = 50 * time.Millisecond
	has(run(1, "start"), "does not answer after 50ms", d.Paths.BrokerLog())
	run(2)
	run(2, "start", "now")
	run(2, "stop", "--dir", "/x")
	run(1, "run", "--dir", "relative")

	m.Calls = nil
	d.Getenv = func(k string) string {
		if k == "AGENT_BUS_AGENT" {
			return "coder1"
		}
		return ""
	}
	for _, v := range []string{"start", "stop", "restart", "remove"} {
		run(1, v)
	}
	if len(m.Calls) != 0 {
		t.Errorf("an agent reached the service: %v", m.Calls)
	}
}

// up leaves a machine without a native project as it was, and starts the broker
// of one that has some, once.
func TestUpStartsTheNativeBrokerOnlyWhenNeeded(t *testing.T) {
	d, m := brokerWorld(t)
	var out bytes.Buffer
	if err := ensureNativeBroker(d, "demo", &out); err != nil || len(m.Calls) != 0 || out.Len() != 0 {
		t.Fatalf("no native project: %v, calls %v, says %q", err, m.Calls, out.String())
	}
	if _, err := os.Stat(d.Paths.BrokerDir()); !os.IsNotExist(err) {
		t.Errorf("its directory was made: %v", err)
	}
	nativeProject(t, d)
	for range 2 {
		if err := ensureNativeBroker(d, "demo", &out); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.Calls) != 1 || strings.Count(out.String(), "started") != 1 {
		t.Errorf("calls %v, says %q", m.Calls, out.String())
	}
	d.Manager, d.Why = nil, "systemd is absent"
	if err := ensureNativeBroker(d, "demo", &out); err == nil || !strings.Contains(err.Error(), "systemd is absent") {
		t.Errorf("no manager: %v", err)
	}
	out.Reset()
	if err := ensureNativeBroker(d, "on-redis", &out); err != nil || !strings.Contains(out.String(), "systemd is absent") {
		t.Errorf("a project that is not on it: %v, says %q", err, out.String())
	}
}

// Through up itself: before the project's own services.
func TestUpBrokerComesBeforeTheServices(t *testing.T) {
	work, _, _, _, deps := upFixture(t)
	u := withServices(t, &deps)
	d, m := brokerWorld(t)
	nativeProject(t, d)
	deps.Paths = d.Paths
	u.m.OnCall = m.OnCall
	var out, errw bytes.Buffer
	if code := runUp([]string{"demo", work}, deps, &out, &errw); code != 0 {
		t.Fatalf("up = %d: %s", code, errw.String())
	}
	if len(u.m.Calls) == 0 || u.m.Calls[0] != "start broker" {
		t.Errorf("calls %v", u.m.Calls)
	}
}

// The real commands with no service manager: the supervisor starts a killed
// broker again, and stop ends both.
func TestBrokerSupervised(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	home, err := os.MkdirTemp("", "ab")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	run := func(verb string) (string, error) {
		c := exec.Command(bin, "broker", verb)
		c.Env = []string{"HOME=" + home, "XDG_DATA_HOME=" + home, "XDG_STATE_HOME=" + home + "/s", "XDG_CONFIG_HOME=" + home + "/c",
			"PATH=" + os.Getenv("PATH"), config.EnvName("services.manager") + "=none"}
		out, err := c.CombinedOutput()
		return string(out), err
	}
	pid := func(says string) string {
		if m := regexp.MustCompile(`pid (\d+)`).FindStringSubmatch(says); m != nil {
			return m[1]
		}
		return ""
	}
	defer run("stop")
	out, err := run("start")
	first := pid(out)
	if err != nil || first == "" {
		t.Fatalf("start: %v %s", err, out)
	}
	var n int
	for _, c := range first {
		n = n*10 + int(c-'0')
	}
	if err := syscall.Kill(n, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if out, _ = run("status"); pid(out) != "" && pid(out) != first && strings.Contains(out, "running, build") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("not started again: %s", out)
		}
	}
	second := pid(out)
	if out, err = run("restart"); err != nil || pid(out) == second {
		t.Fatalf("restart: %v %s", err, out)
	}
	if out, err = run("stop"); err != nil || !strings.Contains(out, "stopped") {
		t.Fatalf("stop: %v %s", err, out)
	}
	if out, _ = run("status"); !strings.Contains(out, "not running") {
		t.Errorf("after stop: %s", out)
	}
}
