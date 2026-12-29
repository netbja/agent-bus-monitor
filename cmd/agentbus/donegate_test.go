package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

const doneHead = "0123456789abcdef0123456789abcdef01234567"

// gateDone makes every agent gated (or none) for one test: TestMain turns
// the gate off for the tests that predate it.
func gateDone(t *testing.T, on bool) {
	t.Helper()
	old := doneGated
	t.Cleanup(func() { doneGated = old })
	doneGated = func(string) bool { return on }
}

// doneWorld is a request "task" accepted by dev, and dev's check record
// (none when rec is nil).
func doneWorld(t *testing.T, rec *bus.CheckRecord) (*bus.Bus, context.Context) {
	t.Helper()
	b, ctx := reportTaskWorld(t)
	if _, err := b.Request(ctx, "task", "master", "dev", "", "do it", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "task", "dev"); err != nil {
		t.Fatal(err)
	}
	if rec != nil {
		if ok, err := b.PutCheck(ctx, "dev", bus.NoCheckRecord, *rec); err != nil || !ok {
			t.Fatalf("PutCheck %v %v", ok, err)
		}
	}
	return b, ctx
}

func doneTaskState(t *testing.T, b *bus.Bus, ctx context.Context) (string, *bus.RequestInfo) {
	t.Helper()
	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return board["task"].State, board["task"].Request
}

// lastReply is the reply text recorded on the task's thread.
func doneLastReply(t *testing.T, b *bus.Bus, ctx context.Context, q *bus.RequestInfo) string {
	t.Helper()
	evs, err := b.Thread(ctx, q.Thread)
	if err != nil {
		t.Fatal(err)
	}
	reply := ""
	for _, e := range evs {
		if e.Type == bus.CmdReply {
			reply = e.Message
		}
	}
	return reply
}

// §1.6 item 10: request done --commit X from a gated role needs a pass at X
// on a clean tree.
func TestRequestDoneNeedsAPassAtTheCommit(t *testing.T) {
	gateDone(t, true)
	pass := bus.CheckRecord{Head: doneHead, Clean: true, Result: bus.CheckPass}
	cases := []struct {
		name string
		rec  *bus.CheckRecord
		ok   bool
		why  string
	}{
		{"pass at X", &pass, true, ""},
		{"pass at Y", &bus.CheckRecord{Head: strings.Repeat("f", 40), Clean: true, Result: bus.CheckPass}, false, "not at " + doneHead[:12]},
		{"no record", nil, false, "no check recorded"},
		{"pass, dirty tree", &bus.CheckRecord{Head: doneHead, Clean: false, Result: bus.CheckPass}, false, "uncommitted"},
		{"fail at X", &bus.CheckRecord{Head: doneHead, Clean: true, Result: bus.CheckFail, Tries: 1}, false, "fail"},
		{"stopped at X", &bus.CheckRecord{Head: doneHead, Clean: true, Result: bus.CheckStopped, Tries: 3}, false, "stopped"},
		{"unverified at X", &bus.CheckRecord{Head: doneHead, Clean: true, Result: bus.CheckUnverified}, false, "unverified"},
		{"absent at X", &bus.CheckRecord{Head: doneHead, Clean: true, Result: bus.CheckAbsent}, true, ""},
		{"absent at Y", &bus.CheckRecord{Head: strings.Repeat("f", 40), Result: bus.CheckAbsent}, false, "not at"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, ctx := doneWorld(t, c.rec)
			err := runRequest(ctx, b, "dev", []string{"done", "task", "--commit", doneHead[:12], "built"}, io.Discard)
			state, _ := doneTaskState(t, b, ctx)
			if c.ok {
				if err != nil || state != "done" {
					t.Fatalf("refused: %v (state %s)", err, state)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.why) || !strings.Contains(err.Error(), "agentbus check") {
				t.Fatalf("err %v, want %q and the remedy", err, c.why)
			}
			if state != "accepted" {
				t.Fatalf("a refused done moved the task to %s", state)
			}
		})
	}
}

// §1.6 item 11: without --commit a gated role needs --no-code, and its
// reason is in the reply.
func TestRequestDoneWithoutCommit(t *testing.T) {
	gateDone(t, true)
	b, ctx := doneWorld(t, nil)
	err := runRequest(ctx, b, "dev", []string{"done", "task", "answered"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--no-code") {
		t.Fatalf("no --commit, no --no-code: %v", err)
	}
	if state, _ := doneTaskState(t, b, ctx); state != "accepted" {
		t.Fatalf("state %s", state)
	}
	err = runRequest(ctx, b, "dev", []string{"done", "task", "--commit", doneHead, "--no-code", "a question", "answered"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("--commit with --no-code: %v", err)
	}
	if err := runRequest(ctx, b, "dev", []string{"done", "task", "--no-code", "a question, answered on the bus", "answered"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	state, q := doneTaskState(t, b, ctx)
	if state != "done" {
		t.Fatalf("state %s", state)
	}
	if r := doneLastReply(t, b, ctx, q); r != "answered (no code: a question, answered on the bus)" {
		t.Fatalf("reply %q", r)
	}
}

// §1.6 item 12: report --done is the second path into completion; it is
// judged the same way, before the report is published.
func TestReportDoneNeedsAPass(t *testing.T) {
	gateDone(t, true)
	b, ctx := doneWorld(t, nil)
	if id, err := sendReport(ctx, b, []string{"dev", "--task", "task", "--done", "task done"}, io.Discard); err == nil || id != "" || !strings.Contains(err.Error(), "--no-code") {
		t.Fatalf("id %q err %v", id, err)
	}
	if id, err := sendReport(ctx, b, []string{"dev", "--task", "task", "--done", "--commit", doneHead, "task done"}, io.Discard); err == nil || id != "" || !strings.Contains(err.Error(), "no check recorded") {
		t.Fatalf("id %q err %v", id, err)
	}
	if reps, err := b.Reports(ctx, 100); err != nil || len(reps) != 0 {
		t.Fatalf("a refused done published %d reports (%v)", len(reps), err)
	}
	if state, _ := doneTaskState(t, b, ctx); state != "accepted" {
		t.Fatalf("state %s", state)
	}
	if ok, err := b.PutCheck(ctx, "dev", bus.NoCheckRecord, bus.CheckRecord{Head: doneHead, Clean: true, Result: bus.CheckPass}); err != nil || !ok {
		t.Fatalf("PutCheck %v %v", ok, err)
	}
	if _, err := sendReport(ctx, b, []string{"dev", "--task", "task", "--done", "--commit", doneHead[:7], "task done"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	state, q := doneTaskState(t, b, ctx)
	if state != "done" || q.Commit != doneHead[:7] {
		t.Fatalf("state %s commit %q", state, q.Commit)
	}
}

func TestReportDoneNoCode(t *testing.T) {
	gateDone(t, true)
	b, ctx := doneWorld(t, nil)
	id, err := sendReport(ctx, b, []string{"dev", "--task", "task", "--done", "--no-code", "review only", "task done"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	state, q := doneTaskState(t, b, ctx)
	if want := "task done (report " + id + ") (no code: review only)"; state != "done" || doneLastReply(t, b, ctx, q) != want {
		t.Fatalf("state %s reply %q want %q", state, doneLastReply(t, b, ctx, q), want)
	}
}

// §1.6 item 13: a role without check_gate completes as before, with no
// record and no --no-code.
func TestRequestDoneUngated(t *testing.T) {
	gateDone(t, false)
	b, ctx := doneWorld(t, nil)
	if err := runRequest(ctx, b, "dev", []string{"done", "task", "--commit", doneHead[:7], "built"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	state, q := doneTaskState(t, b, ctx)
	if state != "done" || doneLastReply(t, b, ctx, q) != "built" {
		t.Fatalf("state %s reply %q", state, doneLastReply(t, b, ctx, q))
	}
}

// A check record that cannot be read refuses (fail closed): it is unknown,
// never a pass.
func TestRequestDoneCorruptRecord(t *testing.T) {
	gateDone(t, true)
	b, ctx := doneWorld(t, nil)
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.HSet(ctx, bus.ChecksKey(b.Project()), "dev", "{not json").Err(); err != nil {
		t.Fatal(err)
	}
	err = runRequest(ctx, b, "dev", []string{"done", "task", "--commit", doneHead, "built"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("err %v", err)
	}
	if state, _ := doneTaskState(t, b, ctx); state != "accepted" {
		t.Fatalf("state %s", state)
	}
}

// gatedRole reads roles.toml: coder gated by default, a role set false is
// not, a name that is no role is not; an unreadable manifest gates.
func TestGatedRole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roles.toml")
	if err := os.WriteFile(path, []byte("[roles.coder]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\n[roles.coder2]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\ncheck_gate = false\n[roles.docs]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"ROLES_TOML=" + path}
	for agent, want := range map[string]bool{"coder": true, "coder2": false, "docs": false, "nobody": false} {
		if got := gatedRole(env, agent); got != want {
			t.Errorf("%s: %v, want %v", agent, got, want)
		}
	}
	if !gatedRole([]string{"ROLES_TOML=" + filepath.Join(dir, "missing.toml")}, "docs") {
		t.Errorf("an unreadable manifest does not gate")
	}
}
