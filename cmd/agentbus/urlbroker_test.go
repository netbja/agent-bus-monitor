package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// A command given --url runs on that broker, or refuses: it never reaches the
// one the environment names, here a listener that counts who calls (foureyes:
// check wrote its pass there, projects read its agents there).
func TestAURLNeverLeavesTheEnvironmentsBrokerInUse(t *testing.T) {
	b, r := bustest.Open(t)
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var calls atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			calls.Add(1)
			c.Close()
		}
	}()
	var aclEnv string
	for _, k := range config.Keys {
		if k.Name == "broker.acl" {
			aclEnv = k.Env
		}
	}
	home := t.TempDir()
	repo := filepath.Join(home, "repo")
	bin := filepath.Join(home, "agentbus-under-test")
	for _, argv := range [][]string{
		{"go", "build", "-o", bin, "."}, {"git", "init", "-q", repo},
		{"git", "-C", repo, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "--allow-empty", "-m", "x"},
	} {
		if o, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%q: %v %s", argv, err, o)
		}
	}
	tpl := filepath.Join(home, "agentbus", "projects", b.Project()+".toml")
	if err := os.MkdirAll(filepath.Dir(tpl), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tpl, []byte("name = \""+b.Project()+"\"\nworking_dir = \""+repo+"\"\n[[tabs]]\nname = \"coder\"\ncommand = \"/r/scripts/agent-launch coder "+b.Project()+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "coder", "working", "here", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		code int    // -1: any
		says string // in its output
	}{
		{[]string{"-p", b.Project(), "board"}, 0, ""},
		{[]string{"projects"}, 0, b.Project()},
		{[]string{"-p", b.Project(), "past"}, 0, "no past life"},
		{[]string{"-p", b.Project(), "check"}, -1, "check"},
		{[]string{"-p", b.Project(), "code-intel", "install"}, 2, "--url"},
	} {
		calls.Store(0)
		cmd := exec.Command(bin, append([]string{"--url", os.Getenv("AGENTBUS_TEST_REDIS_URL")}, c.args...)...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home, "XDG_STATE_HOME=" + home, "XDG_CACHE_HOME=" + home,
			"REDIS_URL=redis://" + ln.Addr().String(), aclEnv + "=off", "AGENT_BUS_AGENT=coder", "AGENTBUS_SERVICE_MANAGER=none"}
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		_ = cmd.Run()
		if code := cmd.ProcessState.ExitCode(); c.code >= 0 && code != c.code || !strings.Contains(out.String(), c.says) {
			t.Errorf("%q: exit %d, want %d and %q\n%s", c.args, code, c.code, c.says, out.String())
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("%q: the environment's broker was called %d times\n%s", c.args, n, out.String())
		}
	}
	if n := r.Exists(ctx, b.Project()+":checks").Val(); n != 1 {
		t.Error("check left no record on the broker of --url")
	}
}

// The commands that read the environment's broker, or none, refuse --url;
// the others take it.
func TestWhichCommandsRefuseAURL(t *testing.T) {
	for _, c := range []struct {
		line   string
		refuse bool
	}{
		{"setup", true}, {"peer --check", true}, {"code-intel install", true}, {"statusline", true},
		{"acl check", true}, {"acl sync --adds", true}, {"roles launch coder demo", true}, {"roles turn stop", true}, {"roles prove-session", true},
		{"check holder-restart", true},
		{"check", false}, {"check --task t", false}, {"roles doctor", false}, {"roles adopt coder", false}, {"projects", false},
		{"board", false}, {"retro propose t", false}, {"backup", false}, {"suspend", false}, {"resume", false}, {"past", false}, {"past close 01234567", false}, {"nosuch", false},
	} {
		if got := environmentBrokerOnly(strings.Fields(c.line)); got != c.refuse {
			t.Errorf("%s: refused %v, want %v", c.line, got, c.refuse)
		}
	}
}

// notifications status is checked as any command; the six that refuse the
// options themselves, exit 1, are left to do so.
func TestNotificationsBrokerOptions(t *testing.T) {
	for line, own := range map[string]bool{
		"notifications setup": true, "notifications add desktop": true, "notifications remove a": true, "notifications rename a b": true,
		"notifications show-topic a": true, "notifications test": true, "notifications status": false, "notifications": false, "board": false,
	} {
		if got := refusesOptionsItself(strings.Fields(line)); got != own {
			t.Errorf("%s: %v, want %v", line, got, own)
		}
	}
	bin := filepath.Join(t.TempDir(), "agentbus-under-test")
	if o, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, o)
	}
	for _, args := range [][]string{
		{"--host", "h", "--url", "redis://:hunter2@h:1", "notifications", "status"},
		{"notifications", "status", "--url", "redis:hunter2"},
	} {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "REDIS_HOST=127.0.0.1", "REDIS_PORT=1"}
		o, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != 2 || !strings.Contains(string(o), "--url") || strings.Contains(string(o), "hunter2") {
			t.Errorf("%q: exit %d, want 2 and a refusal with no URL\n%s", args, code, o)
		}
	}
}
