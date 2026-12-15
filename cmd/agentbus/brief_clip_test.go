package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
)

// context-economy §8.1: a brief line clips its body at bus.read_clip bytes,
// raw, on a rune boundary, then escapes it, and ends with the bytes left and
// the command that prints the entry whole. A person's entry is never clipped.
func TestBriefLineClipsTheBody(t *testing.T) {
	ev := func(body string, human bool) subEvent {
		return subEvent{Event: "cmd", ID: "1-0", From: "master", Type: "directive", Body: body, Human: human}
	}
	long := strings.Repeat("a", 2080)
	if got, want := briefLineClip(ev(long, false), 600), "1-0 master [directive]: "+strings.Repeat("a", 600)+"… (+1,480 bytes: agentbus show 1-0)"; got != want {
		t.Errorf("clipped line = %q, want %q", got, want)
	}
	if got := briefLineClip(ev(strings.Repeat("a", 600), false), 600); strings.Contains(got, "agentbus show") {
		t.Errorf("a body at the clip is cut: %q", got)
	}
	// a rune boundary: 1 + 400 two-byte runes is 801 bytes; 600 falls inside a rune
	got := briefLineClip(ev("a"+strings.Repeat("é", 400), false), 600)
	if !utf8.ValidString(got) || !strings.Contains(got, "a"+strings.Repeat("é", 299)+"… (+202 bytes: agentbus show 1-0)") {
		t.Errorf("rune boundary: %q", got)
	}
	// clipped raw, then escaped: an escape is never split
	got = briefLineClip(ev(strings.Repeat("\n", 700), false), 600)
	if !strings.HasSuffix(got, ": "+strings.Repeat(`\n`, 600)+"… (+100 bytes: agentbus show 1-0)") {
		t.Errorf("escapes: %q", got)
	}
	// the person's words are whole (§8.2)
	if got := briefLineClip(ev(long, true), 600); !strings.HasSuffix(got, long) {
		t.Errorf("a person's entry was clipped: %q", got[len(got)-80:])
	}
	// 0 clips nothing: briefLine is unchanged
	if briefLineClip(ev(long, false), 0) != briefLine(ev(long, false)) {
		t.Error("clip 0 changed the line")
	}
}

// The drain's brief writer reads bus.read_clip: 600 by default, the
// environment's value when set.
func TestBriefWriterReadsTheClip(t *testing.T) {
	t.Setenv("AGENT_BUS_READ_CLIP", "")
	if c := readClip(); c != 600 {
		t.Fatalf("default clip %d, want 600", c)
	}
	t.Setenv("AGENT_BUS_READ_CLIP", "50")
	var out bytes.Buffer
	if err := briefWriter(readClip())(&out, subEvent{Event: "cmd", ID: "2-0", From: "x", Type: "report", Body: strings.Repeat("b", 80)}); err != nil {
		t.Fatal(err)
	}
	if want := "2-0 x [report]: " + strings.Repeat("b", 50) + "… (+30 bytes: agentbus show 2-0)\n"; out.String() != want {
		t.Fatalf("drain line %q, want %q", out.String(), want)
	}
}

// foureyes r1: the clip in the command the wake line names. On the test
// broker, subscribe --drain --brief (runDrain, brief) clips an agent's
// 700-byte directive at the default 600 and prints a person's 700-byte
// directive whole.
func TestBriefDrainClips(t *testing.T) {
	t.Setenv("AGENT_BUS_READ_CLIP", "")
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(context.Background(), bus.ReceiverKey(b.Project(), "dev")) })
	agentBody, personBody := strings.Repeat("a", 700), strings.Repeat("p", 700)
	a, err := b.Cmd(ctx, "master", "dev", "directive", "", agentBody)
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.HumanCmd(ctx, "charlie", "dev", personBody)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := runDrain(ctx, b, "dev", "host-1", &out, true); code != 0 {
		t.Fatalf("drain exit %d: %s", code, out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d lines: %q", len(lines), out.String())
	}
	if want := a + " master [directive]: " + strings.Repeat("a", 600) + "… (+100 bytes: agentbus show " + a + ")"; lines[0] != want {
		t.Errorf("the agent's line %q, want %q", lines[0], want)
	}
	if !strings.HasPrefix(lines[1], p+" ") || !strings.HasSuffix(lines[1], personBody) || strings.Contains(lines[1], "agentbus show") {
		t.Errorf("the person's line is not whole: %q", lines[1])
	}
}
