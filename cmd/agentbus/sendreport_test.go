package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// busmon-reply-target: `report --to` names its addressees on the report
// itself (busmon shows them, not "broadcast"), and still tells each one.
func TestReportToNamesItsAddressees(t *testing.T) {
	testredis.Configure(t)
	client, err := bus.Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	project := "r" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), client, project); client.Close() })
	b, err := bus.Open(client, project)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := sendReport(ctx, b, []string{"master", "--to", "charlie", "--to", "coder", "Review ready"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := b.ReportByID(ctx, id); err != nil || e.To != "charlie,coder" {
		t.Fatalf("the report reads %+v, %v", e, err)
	}
	evs, err := b.Thread(ctx, id) // the notices carry the report's id as ref
	if err != nil {
		t.Fatal(err)
	}
	told := false
	for _, e := range evs {
		told = told || e.Kind == "cmd" && e.Target == "coder" && e.From == "master"
	}
	if !told {
		t.Fatalf("coder was not told: %+v", evs)
	}
	if _, err := sendReport(ctx, b, []string{"master", "--to", "Bad Name", "x"}, io.Discard); err == nil {
		t.Fatal("an invalid addressee was accepted")
	}
}

// triage-dedupe step 1: report --needs answer|read writes needs on the
// report and on each notice, the subscribe JSON and history say it; any
// other value is refused before anything is written.
func TestReportNeedsFlag(t *testing.T) {
	testredis.Configure(t)
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	project := "r" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(client), project); client.Close() })
	b, err := bus.Open(bus.OnRedis(client), project)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := sendReport(ctx, b, []string{"master", "--needs", "answer", "--to", "charlie", "Merge order for 694-696?"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := b.ReportByID(ctx, id); err != nil || e.Needs != bus.NeedsAnswer {
		t.Fatalf("report %+v %v", e, err)
	}
	evs, _ := b.Thread(ctx, id)
	var notice bus.Event
	for _, e := range evs {
		if e.Kind == "cmd" && e.Target == "charlie" {
			notice = e
		}
	}
	if notice.Needs != bus.NeedsAnswer {
		t.Fatalf("notice %+v", notice)
	}
	if j := cmdEvent(notice, nil); j.Needs != bus.NeedsAnswer {
		t.Fatalf("subscribe JSON %+v", j)
	}
	if line := historyLine(history.Entry{Stream: "report", ID: id, F: map[string]string{"agent": "master", "message": "Merge order?", "needs": "answer"}}, time.UTC); !strings.Contains(line, "needs answer") {
		t.Fatalf("history line %q", line)
	}
	if line := historyLine(history.Entry{Stream: "report", ID: id, F: map[string]string{"agent": "master", "message": "status"}}, time.UTC); strings.Contains(line, "needs") {
		t.Fatalf("history line without needs %q", line)
	}
	n0, _ := client.XLen(ctx, bus.StreamKey(project, "report")).Result()
	if _, err := sendReport(ctx, b, []string{"master", "--needs", "maybe", "--to", "charlie", "x"}, io.Discard); err == nil || !strings.Contains(err.Error(), "answer or read") {
		t.Fatalf("--needs maybe: %v", err)
	}
	if n1, _ := client.XLen(ctx, bus.StreamKey(project, "report")).Result(); n1 != n0 {
		t.Fatal("a refused --needs was written")
	}
	// reviewer-codex: a --needs with no value (last on the line) or a second
	// --needs is refused, never left in the message as a report needing nothing.
	for _, args := range [][]string{
		{"master", "--to", "charlie", "Please choose", "--needs"},
		{"master", "--needs", "answer", "--to", "charlie", "Please choose", "--needs"},
		{"master", "--needs", "answer", "--needs", "read", "x"},
	} {
		if _, err := sendReport(ctx, b, args, io.Discard); err == nil || !strings.Contains(err.Error(), "--needs") {
			t.Errorf("%q: %v", args, err)
		}
	}
	if n1, _ := client.XLen(ctx, bus.StreamKey(project, "report")).Result(); n1 != n0 {
		t.Fatal("a refused trailing --needs was written")
	}
	id, _ = sendReport(ctx, b, []string{"master", "--needs", "read", "Release notes are ready"}, io.Discard)
	if e, _ := b.ReportByID(ctx, id); e.Needs != bus.NeedsRead {
		t.Fatalf("--needs read without --to: %+v", e)
	}
}

// status-summary §5.4: report --action <kind>:<arg>, up to three, writes the
// report's actions in their order; a bad one, a fourth, or --action with no
// value is refused before anything is written.
func TestReportActionFlag(t *testing.T) {
	testredis.Configure(t)
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	project := "r" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(client), project); client.Close() })
	b, err := bus.Open(bus.OnRedis(client), project)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Setenv("AGENT_BUS_AGENT", "master") // a reply action is master's own, from master's own launch
	if _, err := sendReport(ctx, b, []string{"master", "--action", "reply:yes", "x"}, io.Discard); err == nil || !strings.Contains(err.Error(), "master has no verified process") {
		t.Fatalf("no master snapshot: %v", err)
	}
	// master's verified client: this test's parent, an ancestor of this process.
	verifiedMaster(t, b, os.Getppid())
	id, err := sendReport(ctx, b, []string{"master", "--to", "charlie", "--action", "open:#841", "--action", "reply:yes, merge #841",
		"--action", "open:status-summary-5b", "#841 is ready"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	e, err := b.ReportByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if a := e.Actions(); len(a) != 3 || a[0].Arg != "#841" || a[1].Kind != bus.ActionReply || a[1].Arg != "yes, merge #841" ||
		a[2].Arg != "status-summary-5b" || e.Message != "#841 is ready" {
		t.Fatalf("report %+v, actions %+v", e, a)
	}
	n0, _ := client.XLen(ctx, bus.StreamKey(project, "report")).Result()
	for _, args := range [][]string{
		{"master", "--action", "run:rm -rf", "x"},
		{"master", "--action", "open:#1", "--action", "open:#2", "--action", "open:#3", "--action", "open:#4", "x"},
		{"master", "x", "--action"},
	} {
		if _, err := sendReport(ctx, b, args, io.Discard); err == nil || !strings.Contains(err.Error(), "--action") {
			t.Errorf("%q: %v", args, err)
		}
	}
	// reviewer-codex: a reply action only on master's report sent by master
	// itself (its launch's AGENT_BUS_AGENT), never under another's name.
	for _, c := range []struct {
		env  string
		args []string
	}{
		{"coder", []string{"master", "--action", "reply:yes", "x"}},
		{"", []string{"master", "--action", "reply:yes", "x"}},
		{"coder", []string{"coder", "--action", "reply:yes", "x"}},
		{"master", []string{"coder", "--action", "reply:yes", "x"}}, // master's launch, another's name
	} {
		t.Setenv("AGENT_BUS_AGENT", c.env)
		if _, err := sendReport(ctx, b, c.args, io.Discard); err == nil || !strings.Contains(err.Error(), "reply") {
			t.Errorf("AGENT_BUS_AGENT=%q %q: %v", c.env, c.args, err)
		}
	}
	// reviewer-codex r2: AGENT_BUS_AGENT=master set by hand does not pass
	// when this process does not run under master's verified client.
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() })
	verifiedMaster(t, b, sleeper.Process.Pid)
	t.Setenv("AGENT_BUS_AGENT", "master")
	if _, err := sendReport(ctx, b, []string{"master", "--action", "reply:yes", "x"}, io.Discard); err == nil || !strings.Contains(err.Error(), "does not run under master's verified client") {
		t.Errorf("another process tree: %v", err)
	}
	// Another host (reviewer-codex r3): the same pid and start, another boot id,
	// or none recorded.
	start, _ := dispatch.ProcStart(os.Getppid())
	for _, boot := range []string{"another-host-boot-id", ""} {
		verifiedMasterOn(t, b, os.Getppid(), start, boot)
		if _, err := sendReport(ctx, b, []string{"master", "--action", "reply:yes", "x"}, io.Discard); err == nil || !strings.Contains(err.Error(), "not on this host") {
			t.Errorf("boot id %q: %v", boot, err)
		}
	}
	// A recycled pid: master's recorded start is not that process's.
	verifiedMaster(t, b, os.Getppid())
	here, _ := dispatch.BootID()
	verifiedMasterOn(t, b, os.Getppid(), start+1, here)
	if _, err := sendReport(ctx, b, []string{"master", "--action", "reply:yes", "x"}, io.Discard); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("a recycled pid: %v", err)
	}
	t.Setenv("AGENT_BUS_AGENT", "coder") // open actions are anyone's
	if _, err := sendReport(ctx, b, []string{"coder", "--action", "open:#841", "x"}, io.Discard); err != nil {
		t.Errorf("coder's open action: %v", err)
	}
	n0++
	if n1, _ := client.XLen(ctx, bus.StreamKey(project, "report")).Result(); n1 != n0 {
		t.Fatalf("refused reports were written: %d, want %d", n1, n0)
	}
}

// verifiedMaster records pid, with its start time, as master's verified
// process in {p}:agents, as the holder's proof does.
func verifiedMaster(t *testing.T, b *bus.Bus, pid int) {
	t.Helper()
	start, err := dispatch.ProcStart(pid)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := dispatch.BootID()
	if err != nil {
		t.Fatal(err)
	}
	verifiedMasterOn(t, b, pid, start, boot)
}

func verifiedMasterOn(t *testing.T, b *bus.Bus, pid int, start uint64, boot string) {
	t.Helper()
	if _, err := b.Status(context.Background(), "master", "working", "x", bus.AgentIdent{Pane: "p-master", PID: pid, PIDStart: start, BootID: boot}); err != nil {
		t.Fatal(err)
	}
}
