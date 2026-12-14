package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// §7.1: the command prints one line on stderr per type it sends past a cap:
// a verdict's ledger text and its cmd are one verdict, one line.
func TestCapWarnPrintsOneLinePerType(t *testing.T) {
	var errb bytes.Buffer
	warn := capWarnSink(&errb)
	warn("verdict: 3,000 bytes, over the 2,048 cap (bus.cap_verdict). Put lists and logs in a report or a file and name it.")
	warn("verdict: 3,009 bytes, over the 2,048 cap (bus.cap_verdict). Put lists and logs in a report or a file and name it.")
	warn("report: 3,000 bytes, over the 2,048 cap (bus.cap_report). Put lists and logs in a report or a file and name it.")
	lines := strings.Split(strings.TrimSpace(errb.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "verdict: 3,000 bytes") || !strings.HasPrefix(lines[1], "report: ") {
		t.Fatalf("stderr:\n%s", errb.String())
	}
}

// A reviewer's verdict, reply and report go through its outbox: its own
// command warns before writing, since the relay runs in the dispatcher.
func TestRelayedSendsAreCapped(t *testing.T) {
	var got []string
	var w lineWriter = func(l string) { got = append(got, l) }
	long := strings.Repeat("x", 2049)
	for verb, want := range map[string]string{"verdict": "verdict: 2,058 bytes", "reply": "reply: 2,049 bytes", "report": "report: 2,049 bytes", "gate-close": ""} {
		got = nil
		args := map[string]string{"message": long, "decision": "approve"}
		relayedCapCheck(context.Background(), verb, args, w)
		if want == "" {
			if len(got) != 0 {
				t.Errorf("%s warned: %q", verb, got)
			}
			continue
		}
		if len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("%s: %q, want %q", verb, got, want)
		}
	}
	got = nil
	relayedCapCheck(context.Background(), "verdict", map[string]string{"decision": "approve", "message": ""}, w)
	if len(got) != 0 {
		t.Errorf("a bare verdict warned: %q", got)
	}
}

// foureyes r1: the command itself prints the line. The built agentbus, run
// as an agent on a test broker, prints exactly one line on stderr for a
// report past its cap, and still writes it; none at the cap.
func TestAgentbusPrintsTheCapLine(t *testing.T) {
	b, _ := bustest.Open(t)
	var aclEnv string
	for _, k := range config.Keys {
		if k.Name == "broker.acl" {
			aclEnv = k.Env
		}
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if o, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, o)
	}
	dir := t.TempDir()
	run := func(msg string) (string, string) {
		cmd := exec.Command(bin, "-p", b.Project(), "report", "coder", msg)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_STATE_HOME=" + dir,
			"REDIS_URL=" + os.Getenv("AGENTBUS_TEST_REDIS_URL"), aclEnv + "=off", "AGENT_BUS_AGENT=coder"}
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			t.Fatalf("report: %v\n%s%s", err, out.String(), errb.String())
		}
		return out.String(), errb.String()
	}
	_, errs := run(strings.Repeat("x", 2049))
	var caps []string
	for _, l := range strings.Split(errs, "\n") {
		if strings.Contains(l, "over the") {
			caps = append(caps, l)
		}
	}
	if len(caps) != 1 || !strings.HasPrefix(caps[0], "report: 2,049 bytes, over the 2,048 cap (bus.cap_report).") {
		t.Fatalf("stderr: %q", errs)
	}
	if _, errs := run(strings.Repeat("x", 2048)); strings.Contains(errs, "over the") {
		t.Fatalf("at the cap: %q", errs)
	}
	rs, err := b.Reports(context.Background(), 10)
	if err != nil || len(rs) != 2 {
		t.Fatalf("both reports written: %d %v", len(rs), err)
	}
}

// foureyes r1: a reviewer's relayed report prints its line in its own
// command's stderr, and the relay still applies it.
func TestRelayedReportPrintsTheCapLine(t *testing.T) {
	old := relayWait
	relayWait = 5 * time.Second
	t.Cleanup(func() { relayWait = old })
	oldWarn := bus.CapWarn
	bus.CapWarn = nil // the command's own errw, whatever main set
	t.Cleanup(func() { bus.CapWarn = oldWarn })
	b, _ := relayedWorld(t, true)
	code, _, errw := runRelayedT(t, b, "reviewer-codex", "report", "reviewer-codex", strings.Repeat("x", 2049))
	if code != 0 || strings.Count(errw, "over the") != 1 || !strings.Contains(errw, "report: 2,049 bytes, over the 2,048 cap (bus.cap_report).") {
		t.Fatalf("code %d, errw %q", code, errw)
	}
	rs, err := b.Reports(context.Background(), 10)
	if err != nil || len(rs) != 1 {
		t.Fatalf("the report applied: %d %v", len(rs), err)
	}
}

// lineWriter collects each line written.
type lineWriter func(string)

func (f lineWriter) Write(p []byte) (int, error) {
	for _, l := range strings.Split(strings.TrimSuffix(string(p), "\n"), "\n") {
		f(l)
	}
	return len(p), nil
}
