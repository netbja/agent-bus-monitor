package bus

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// capLines collects what CheckBody warns, for one test; caps on file are none.
func capLines(t *testing.T, env map[string]string) *[]string {
	t.Helper()
	var got []string
	old, oldFiles := CapWarn, capFiles
	CapWarn = func(l string) { got = append(got, l) }
	capFiles = func() []*config.File { return nil }
	t.Cleanup(func() { CapWarn, capFiles = old, oldFiles })
	for k, v := range env {
		t.Setenv(k, v)
	}
	return &got
}

// context-economy §7.1: one cap per type, in UTF-8 bytes, warned past it
// (bus.caps = warn, the default): the message goes on, one line says so.
func TestCheckBodyWarnsPastEachCap(t *testing.T) {
	got := capLines(t, nil)
	ctx := context.Background()
	for _, c := range []struct {
		kind  CapKind
		label string
		cap   int
	}{{CapChallenge, "challenge", 4096}, {CapVerdict, "verdict", 2048}, {CapReport, "report", 2048}, {CapDirective, "reply", 2048}} {
		*got = nil
		if err := CheckBody(ctx, c.kind, c.label, strings.Repeat("a", c.cap), false); err != nil || len(*got) != 0 {
			t.Fatalf("%s at its cap: %v %q", c.kind, err, *got)
		}
		if err := CheckBody(ctx, c.kind, c.label, strings.Repeat("a", c.cap+1), false); err != nil {
			t.Fatalf("%s past its cap is refused under warn: %v", c.kind, err)
		}
		if len(*got) != 1 {
			t.Fatalf("%s: %d lines, want 1: %q", c.kind, len(*got), *got)
		}
	}
	*got = nil
	CheckBody(ctx, CapChallenge, "challenge", strings.Repeat("a", 5120), false)
	if want := "challenge: 5,120 bytes, over the 4,096 cap (bus.cap_challenge). Put lists and logs in a report or a file and name it."; len(*got) != 1 || (*got)[0] != want {
		t.Fatalf("the line: %q\nwant %q", *got, want)
	}
	// Bytes, not runes: 1,025 é are 2,050 bytes.
	*got = nil
	CheckBody(ctx, CapDirective, "request", strings.Repeat("é", 1025), false)
	if len(*got) != 1 || !strings.HasPrefix((*got)[0], "request: 2,050 bytes, over the 2,048 cap (bus.cap_directive)") {
		t.Fatalf("bytes: %q", *got)
	}
}

// Never capped: the person's entry, agentbus's own composition; off checks
// nothing; a cap is read from the registry.
func TestCheckBodyExemptionsAndSettings(t *testing.T) {
	got := capLines(t, nil)
	long := strings.Repeat("a", 9000)
	ctx := context.Background()
	CheckBody(ctx, CapDirective, "directive", long, true)
	CheckBody(Composed(ctx), CapDirective, "directive", long, false)
	if len(*got) != 0 {
		t.Fatalf("an exempt body warned: %q", *got)
	}
	t.Setenv("AGENT_BUS_CAPS", "off")
	CheckBody(ctx, CapDirective, "directive", long, false)
	if len(*got) != 0 {
		t.Fatalf("off warned: %q", *got)
	}
	t.Setenv("AGENT_BUS_CAPS", "warn")
	t.Setenv("AGENT_BUS_CAP_REPORT", "10")
	CheckBody(ctx, CapReport, "report", strings.Repeat("a", 11), false)
	if len(*got) != 1 || !strings.Contains((*got)[0], "11 bytes, over the 10 cap (bus.cap_report)") {
		t.Fatalf("a cap from the env: %q", *got)
	}
	// No sink: nothing printed, nothing refused.
	CapWarn = nil
	if err := CheckBody(ctx, CapReport, "report", long, false); err != nil {
		t.Fatal(err)
	}
}

func TestCapSettingsAreRegistered(t *testing.T) {
	r := config.Resolver{Getenv: func(string) string { return "" }}
	for name, want := range map[string]int{"bus.cap_challenge": 4096, "bus.cap_verdict": 2048, "bus.cap_report": 2048, "bus.cap_directive": 2048} {
		if got := r.Int(name); got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
	if got := r.String("bus.caps"); got != "warn" {
		t.Errorf("bus.caps = %q, want warn", got)
	}
	k, ok := config.Lookup("bus.caps")
	if !ok || k.Options == nil {
		t.Fatal("bus.caps has no options")
	}
	var opts []string
	for _, o := range k.Options() {
		opts = append(opts, o.Value)
	}
	if strings.Join(opts, ",") != "off,warn" {
		t.Errorf("bus.caps options %v: enforce comes with step 8", opts)
	}
}

// The relay's report is measured where the relay plans it, as a report.
func TestRelayedReportIsCapped(t *testing.T) {
	got := capLines(t, nil)
	b := &Bus{project: "capt"}
	p := b.planReport(OutboxEntry{ID: "1-0", Owner: "reviewer-codex", Verb: "report", Args: map[string]string{"message": strings.Repeat("x", 2049), "kind": "note"}})
	if p.Refuse != "" || len(*got) != 1 || !strings.HasPrefix((*got)[0], "report: 2,049 bytes") {
		t.Fatalf("refuse %q, lines %q", p.Refuse, *got)
	}
}
