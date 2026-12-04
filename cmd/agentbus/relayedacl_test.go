package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// reviewer-acl-user §3, PR 3a, end to end: the built binary, run as
// reviewer-codex with broker.acl on, connects as rev:demo:reviewer-codex
// (a disposable redis-server loaded with ACLFile's users), and its verdict
// reaches the ledger through the outbox and the relay; the same write made
// directly is NOPERM.
func TestReviewerVerdictThroughTheRelay(t *testing.T) {
	if os.Getenv("AGENTBUS_TEST_REDIS_URL") == "" {
		t.Skip("Redis integration test: set AGENTBUS_TEST_REDIS_URL (this one starts its own disposable redis-server)")
	}
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("no redis-server on PATH")
	}
	rev := bus.ReviewerUser("demo", "reviewer-codex")
	pw := map[string]string{rev: "pw-of-rev"}
	for _, r := range bus.ACLRoles {
		pw[r] = "pw-of-" + r
	}
	data, err := bus.ACLFile(pw)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	aclfile := filepath.Join(dir, "users.acl")
	if err := os.WriteFile(aclfile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "r.sock")
	srv := exec.Command(server, "--port", "0", "--unixsocket", sock, "--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--aclfile", aclfile)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Process.Kill(); _ = srv.Wait() })
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	as := func(user string) *bus.Bus {
		c := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: user, Password: pw[user]})
		t.Cleanup(func() { c.Close() })
		b, err := bus.Open(c, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	m := as(bus.ACLMaster)
	ref, err := m.Cmd(ctx, "coder", "reviewer-codex", bus.CmdChallenge, "", "review s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.OpenChallenge(ctx, "reviewer-codex", ref, bus.FormatGateMeta("coder", "s1", "review s1")); err != nil {
		t.Fatal(err)
	}
	// The relay, as the dispatcher.
	d := as(bus.ACLDispatcher)
	if ok, err := d.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	go func() {
		cur := "0-0"
		for ctx.Err() == nil {
			if es, next, err := d.OutboxAfter(ctx, "reviewer-codex", cur, 10); err == nil {
				for _, e := range es {
					_, _ = d.Relay(ctx, "tok", e, nil)
				}
				cur = next
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	// The reviewer's process: its config, its own password file.
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "agentbus")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.toml"), []byte("[broker]\nacl = \"on\"\nreviewers = [\"reviewer-codex\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	if err := bus.WriteReviewerPassword(bus.ReviewerPasswordFile(getenv, "demo", "reviewer-codex"), pw[rev]); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	run := func(args ...string) (string, error) {
		c := exec.Command(bin, append([]string{"-p", "demo"}, args...)...)
		c.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "AGENT_BUS_AGENT=reviewer-codex", "REDIS_URL=unix://" + sock}
		out, err := c.CombinedOutput()
		return string(out), err
	}
	out, err := run("verdict", "--subject", "s1", "--ref", ref, "coder", "reject", "a finding")
	if err != nil || !strings.Contains(out, "verdict recorded: reject s1 on coder") {
		t.Fatalf("relayed verdict: %v %s", err, out)
	}
	vs, err := m.Verdicts(ctx, "s1")
	if err != nil || len(vs) != 1 || vs[0].Reviewer != "reviewer-codex" || vs[0].Author != "coder" {
		t.Fatalf("ledger %+v %v", vs, err)
	}
	// A write that is not relayed (yet) is the broker's NOPERM, never applied.
	if out, err := run("notify", "hello"); err == nil || !strings.Contains(out, "NOPERM") {
		t.Fatalf("a direct write: %v %s", err, out)
	}
}
