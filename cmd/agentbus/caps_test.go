package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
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
	old := bus.CapWarn
	bus.CapWarn = func(l string) { got = append(got, l) }
	t.Cleanup(func() { bus.CapWarn = old })
	long := strings.Repeat("x", 2049)
	for verb, want := range map[string]string{"verdict": "verdict: 2,058 bytes", "reply": "reply: 2,049 bytes", "report": "report: 2,049 bytes", "gate-close": ""} {
		got = nil
		args := map[string]string{"message": long, "decision": "approve"}
		relayedCapCheck(context.Background(), verb, args)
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
	relayedCapCheck(context.Background(), "verdict", map[string]string{"decision": "approve", "message": ""})
	if len(got) != 0 {
		t.Errorf("a bare verdict warned: %q", got)
	}
}
