package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// mqCmdHead is the queued head the merge queue shows (f98091b in its output).
const mqCmdHead = "f98091be429b220f63dc8b4b2dde3ef7d6d832a5"

func mqCmdRecord() bus.MergeQueueRecord {
	return bus.MergeQueueRecord{AttemptedAt: 1793830000000, ItemsAt: 1793830000000, Source: "gh", Forge: "github", Base: "main", Unapproved: 1, Conflicting: []bus.MergeConflict{{Number: 500, Base: "main"}, {Number: 512, Base: "release"}},
		Items: []bus.MergeItem{{Number: 309, Title: "request priority", URL: "https://github.com/o/r/pull/309", Branch: "feat/request-priority",
			Head: mqCmdHead, Subjects: []string{"request-priority"}, ApprovedAt: 1793820000000,
			Approvals: []bus.MergeApproval{{Reviewer: "foureyes"}, {Reviewer: "reviewer-codex"}}}}}
}

func TestMergeQueueIsReadOnly(t *testing.T) {
	pane := func(k string) string {
		if k == "HERDR_PANE_ID" {
			return "p1"
		}
		return ""
	}
	if err := identityGuard(pane, "merge-queue", nil); err != nil {
		t.Fatal(err)
	}
}

// merge-queue drop / undrop: a short SHA resolved against the approved heads
// (undrop: the dropped ones), an ambiguous or unknown one refused; only who
// may deliver drops; the dropped heads are listed with their reasons.
func TestMergeQueueDrop(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	const a1, a2, other = "fa2d796f00000000000000000000000000000000", "fa2d111100000000000000000000000000000000", "9b7106db00000000000000000000000000000000"
	for i, h := range []string{a1, a2, other} {
		if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "s" + string(rune('a'+i)), Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: h}); err != nil {
			t.Fatal(err)
		}
	}
	allow := func(string) error { return nil }
	run := func(self string, may func(string) error, args ...string) (int, string) {
		var out, errw bytes.Buffer
		code := runMergeDrop(ctx, b, self, may, args, &out, &errw)
		return code, out.String() + errw.String()
	}
	if code, msg := run("coder", func(s string) error { return errors.New(s + " may not deliver") }, "drop", "9b7106db", "redundant"); code != 1 || !strings.Contains(msg, "may not deliver") {
		t.Fatalf("a role without delivers: %d %q", code, msg)
	}
	if code, msg := run("master", allow, "drop", "fa2d", "x"); code != 2 || !strings.Contains(msg, "ambiguous") {
		t.Fatalf("ambiguous: %d %q", code, msg)
	}
	if code, msg := run("master", allow, "drop", "deadbeef", "x"); code != 2 || !strings.Contains(msg, "no approved head") {
		t.Fatalf("unknown: %d %q", code, msg)
	}
	if code, msg := run("master", allow, "drop", "9b7106db"); code != 2 || !strings.Contains(msg, "usage") {
		t.Fatalf("no reason: %d %q", code, msg)
	}
	if ds, _ := b.DroppedHeads(ctx); len(ds) != 0 {
		t.Fatalf("a refused drop wrote %+v", ds)
	}
	if code, msg := run("master", allow, "drop", "9b7106db", "redundant after operator-notes-fragments"); code != 0 || !strings.Contains(msg, "dropped 9b7106d") {
		t.Fatalf("drop: %d %q", code, msg)
	}
	if ds, _ := b.DroppedHeads(ctx); ds[other].Reason != "redundant after operator-notes-fragments" || ds[other].By != "master" {
		t.Fatalf("dropped %+v", ds)
	}
	var out bytes.Buffer
	renderMergeQueue(mqView{Dropped: map[string]bus.MergeDrop{other: {Reason: "redundant", By: "master", At: 1793830000000}}, Now: mqNow}, mqOpts{dropped: true}, &out)
	if !strings.Contains(out.String(), "Dropped (1)\n  9b7106d  redundant  master  ") {
		t.Fatalf("listing %q", out.String())
	}
	if code, msg := run("master", allow, "undrop", "fa2d796f"); code != 2 || !strings.Contains(msg, "not dropped") {
		t.Fatalf("undrop of a head not dropped: %d %q", code, msg)
	}
	if code, msg := run("master", allow, "undrop", "9b71"); code != 0 || !strings.Contains(msg, "undropped 9b7106d") {
		t.Fatalf("undrop: %d %q", code, msg)
	}
	if ds, _ := b.DroppedHeads(ctx); len(ds) != 0 {
		t.Fatalf("after undrop %+v", ds)
	}
}

// ACL answer e (the person's yes): dropping a head is master's; docs, though
// it delivers, asks master. Another agent is refused before the deliverers'
// check; master and the person go on to it.
func TestMergeDropMayIsMasters(t *testing.T) {
	calls := 0
	inner := func(string) error { calls++; return nil }
	for _, c := range []struct {
		env  []string
		ok   bool
		next bool
	}{
		{[]string{"AGENT_BUS_AGENT=docs"}, false, false},
		{[]string{"AGENT_BUS_AGENT=coder"}, false, false},
		{[]string{"AGENT_BUS_AGENT=master"}, true, true},
		{nil, true, true}, // the person
	} {
		calls = 0
		err := mergeDropMay(c.env, inner)("x")
		if (err == nil) != c.ok || (calls == 1) != c.next {
			t.Errorf("%v: err %v, deliverers' check called %d", c.env, err, calls)
		}
		if err != nil && !strings.Contains(err.Error(), "master's") {
			t.Errorf("%v: %v", c.env, err)
		}
	}
}

// The guard's production wiring (foureyes): with the repository's manifest,
// where docs delivers, deliver's own check would let docs drop; the built
// binary refuses it as master's.
func TestMergeDropRefusedInMain(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.MergeQueueDroppedKey(b.Project())) })
	manifest, err := filepath.Abs("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	dir := t.TempDir()
	cmd := exec.Command(bin, "-p", b.Project(), "merge-queue", "drop", "fa2d796f", "not ours")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "AGENT_BUS_AGENT=docs",
		"ROLES_TOML=" + manifest, "REDIS_URL=" + os.Getenv("AGENTBUS_TEST_REDIS_URL")}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 || !strings.Contains(stderr.String(), "dropping a head is master's") {
		t.Fatalf("docs' drop: %v, stderr %q", err, stderr.String())
	}
	if n, _ := r.Exists(ctx, bus.MergeQueueDroppedKey(b.Project())).Result(); n != 0 {
		t.Fatal("the refused drop was written")
	}
}

// ci-loop §8 Q8, kept in the sectioned output: a red head names its checks,
// at most 10 then "and N more"; --json carries them as before.
func TestMergeQueueCmdCIRed(t *testing.T) {
	v := mqView{Rec: mqCmdRecord(), Now: mqNow}
	v.Rec.Items[0].CI = "red"
	var many []string
	for i := range 12 {
		many = append(many, fmt.Sprintf("c%02d", i))
	}
	v.Rec.Items[0].CIRed = many
	var out bytes.Buffer
	renderMergeQueue(v, mqOpts{}, &out)
	if !strings.Contains(out.String(), "CI red: `c00`, `c01`, `c02`, `c03`, `c04`, `c05`, `c06`, `c07`, `c08`, `c09`, and 2 more") {
		t.Fatalf("%s", out.String())
	}
	out.Reset()
	if renderMergeQueue(v, mqOpts{json: true}, &out); !strings.Contains(out.String(), `"ci_red":["c00",`) {
		t.Fatalf("json %s", out.String())
	}
}
