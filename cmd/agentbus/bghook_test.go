package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// background-work-visible step 1: the turn hook also reports the agent's
// background tasks, from Claude Code's own Stop and SubagentStop payloads
// (recorded: testdata/hooks), and forgets them at SessionStart. Nothing the
// agent typed is reported.

// The test binary never dials a broker from the hook: every turn-hook test
// that does not set turnBg reports nowhere.
func init() { turnBg = func(context.Context, string, string, bgReport) error { return nil } }

type bgHookCall struct {
	project, agent string
	r              bgReport
}

func runBgHook(t *testing.T, args []string, fixture string) ([]flipCall, []bgHookCall) {
	t.Helper()
	raw, err := os.ReadFile("testdata/hooks/" + fixture)
	if err != nil {
		t.Fatal(err)
	}
	var got []bgHookCall
	old := turnBg
	turnBg = func(_ context.Context, project, agent string, r bgReport) error {
		got = append(got, bgHookCall{project, agent, r})
		return nil
	}
	t.Cleanup(func() { turnBg = old })
	calls, _ := runTurnHook(t, args, string(raw), []string{"AGENT_BUS_AGENT=coder", "AGENT_BUS_PROJECT=demo", "AGENT_BUS_CLIENT=claude"})
	return calls, got
}

func TestBgHookStop(t *testing.T) {
	flips, got := runBgHook(t, []string{"end"}, "claude-stop-3-tasks.json")
	if len(flips) != 1 || flips[0].state != "idle" {
		t.Fatalf("the turn end's flip lost: %v", flips)
	}
	if len(got) != 1 || got[0].agent != "coder" || got[0].r.event != "Stop" || got[0].r.drop || len(got[0].r.tasks) != 3 {
		t.Fatalf("reported %+v", got)
	}
	tk := got[0].r.tasks
	if tk[0].Type != "shell" || tk[0].Status != "running" || tk[2].Type != "subagent" || tk[2].AgentType != "Explore" || tk[0].AgentType != "" {
		t.Fatalf("tasks %+v", tk)
	}
	if tk[0].Program != "sleep" || tk[1].Program != "sleep" || tk[2].Program != "" {
		t.Fatalf("programs %+v", tk)
	}
	if tk[0].IDHash != bus.BgIDHash("bfxqkrpvo") {
		t.Fatalf("id hash %q", tk[0].IDHash)
	}
	// holder-drain-auto §3.1 B: the event's own session and the hook's
	// CLOCK_MONOTONIC reading.
	if got[0].r.session != "88df96ff-4c84-4f0a-bcfd-b131cb65fa22" || got[0].r.mono <= 0 {
		t.Fatalf("session %q mono %d", got[0].r.session, got[0].r.mono)
	}
	// Nothing the agent typed but each program's name: no argument, description or raw id.
	all := strings.ToLower(strings.Join([]string{got[0].r.String()}, ""))
	for _, w := range []string{"sleep 120", "sleep 90", " 120", " 90", "bfxqkrpvo", "list current", "seconds"} {
		if strings.Contains(all, w) {
			t.Fatalf("%q reported: %s", w, all)
		}
	}
}

func TestBgHookSubagentStopRefreshesTheParent(t *testing.T) {
	flips, got := runBgHook(t, []string{"end"}, "claude-subagentstop.json")
	if len(flips) != 0 {
		t.Fatalf("a sub-agent's stop flipped the agent: %v", flips)
	}
	// The sub-agent this event says stopped is still listed running in the
	// recorded payload: it is not kept (reviewer-codex), the two shells are.
	if len(got) != 1 || got[0].agent != "coder" || got[0].r.event != "SubagentStop" || len(got[0].r.tasks) != 2 {
		t.Fatalf("reported %+v", got)
	}
	for _, tk := range got[0].r.tasks {
		if tk.IDHash == bus.BgIDHash("a59ba78e330701ca7") || tk.Type == "subagent" {
			t.Fatalf("the stopped sub-agent kept: %+v", got[0].r.tasks)
		}
	}
}

func TestBgHookCronsAndLabels(t *testing.T) {
	_, got := runBgHook(t, []string{"end"}, "claude-stop-cron.json")
	if len(got) != 1 || len(got[0].r.crons) != 1 || got[0].r.crons[0].Schedule != "*/30 * * * *" || !got[0].r.crons[0].Recurring {
		t.Fatalf("crons %+v", got)
	}
	if strings.Contains(got[0].r.String(), "say hi") {
		t.Fatal("a cron's prompt reported")
	}
	// Unknown labels and names fall back; a schedule not of cron shape is dropped.
	r := bgReportOf("Stop", "", []hookTask{{ID: "x", Type: "brand new", Status: "paused", AgentType: "my agent!"}, {ID: "y", Type: "subagent", Status: "running", AgentType: "my agent!"},
		{ID: "z", Type: "shell", Status: "running", AgentType: "Explore"}}, []hookCron{{ID: "c", Schedule: "rm -rf /"}})
	if r.tasks[0].Type != "other" || r.tasks[0].Status != "other" || r.tasks[0].AgentType != "" || r.tasks[1].AgentType != "" || len(r.crons) != 0 {
		t.Fatalf("sanitised %+v", r)
	}
	if r.tasks[2].AgentType != "" { // a name only on a subagent task (spec §4; foureyes G6)
		t.Fatalf("a shell task kept an agent_type: %+v", r.tasks[2])
	}
}

func TestBgHookSessionStartDrops(t *testing.T) {
	_, got := runBgHook(t, []string{"end"}, "claude-subagentstart.json") // SubagentStart: nothing reported
	if len(got) != 0 {
		t.Fatalf("SubagentStart reported %+v", got)
	}
	var calls []bgHookCall
	old := turnBg
	turnBg = func(_ context.Context, project, agent string, r bgReport) error {
		calls = append(calls, bgHookCall{project, agent, r})
		return nil
	}
	defer func() { turnBg = old }()
	runTurnHook(t, []string{"end"}, `{"hook_event_name":"SessionStart","session_id":"s"}`, []string{"AGENT_BUS_AGENT=coder", "AGENT_BUS_PROJECT=demo"})
	if len(calls) != 1 || !calls[0].r.drop {
		t.Fatalf("SessionStart: %+v", calls)
	}
	// A session_id that is not one is never reported (the drain builds a
	// path from it, §3.1 E); a failed clock reports no mono (0: not read).
	calls = nil
	oldMono := hookMono
	defer func() { hookMono = oldMono }()
	for _, clock := range []func() (int64, error){
		func() (int64, error) { return 5, errors.New("no clock") }, // a value beside an error is not a reading
		func() (int64, error) { return -3, nil },
		func() (int64, error) { return 0, nil },
	} {
		calls, hookMono = nil, clock
		runTurnHook(t, []string{"end"}, `{"hook_event_name":"Stop","session_id":"../x","background_tasks":[]}`, []string{"AGENT_BUS_AGENT=coder", "AGENT_BUS_PROJECT=demo"})
		if len(calls) != 1 || calls[0].r.session != "" || calls[0].r.mono != 0 || calls[0].r.event != "Stop" {
			t.Fatalf("an invalid session or a failed clock: %+v", calls)
		}
	}
	// A Stop with no list (Claude's registry unreachable): nothing reported, the flip kept.
	calls = nil
	if flips, _ := runTurnHook(t, []string{"end"}, `{"hook_event_name":"Stop"}`, []string{"AGENT_BUS_AGENT=coder", "AGENT_BUS_PROJECT=demo"}); len(flips) != 1 || len(calls) != 0 {
		t.Fatalf("no list: flips %v reports %+v", flips, calls)
	}
}

// holder-drain-auto §3.1 B: the report goes on the proved process's own key
// (pid and start), with its mono and session; SessionStart drops that key
// only, never a duplicate process's; an unproved process writes and drops
// nothing.
func TestSendBgOnTheProcessKey(t *testing.T) {
	testredis.Configure(t)
	r, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Open(r, "bh"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), r, b.Project()); _ = r.Close() })
	ctx := context.Background()
	me, twin := bus.ProcID{PID: 42, Start: 1797000000000123}, bus.ProcID{PID: 43, Start: 5}
	sess := "88df96ff-4c84-4f0a-bcfd-b131cb65fa22"
	stop := bgReport{event: "Stop", session: sess, mono: 777}
	if err := sendBg(ctx, b, "coder", stop, bus.AgentIdent{PID: twin.PID, PIDStart: twin.Start}); err != nil {
		t.Fatal(err)
	}
	if err := sendBg(ctx, b, "coder", stop, bus.AgentIdent{PID: me.PID, PIDStart: me.Start}); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := b.BgTasks(ctx, "coder", me)
	if err != nil || !ok || rec.PID != 42 || rec.Mono != 777 || rec.Session != sess || rec.Event != "Stop" {
		t.Fatalf("record %+v %v %v", rec, ok, err)
	}
	if err := sendBg(ctx, b, "coder", bgReport{event: "SessionStart", drop: true}, bus.AgentIdent{PID: me.PID, PIDStart: me.Start}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := b.BgTasks(ctx, "coder", me); ok {
		t.Fatal("SessionStart left this process's record")
	}
	if _, ok, _ := b.BgTasks(ctx, "coder", twin); !ok {
		t.Fatal("SessionStart dropped a duplicate process's record")
	}
	for _, who := range []bus.AgentIdent{{}, {PID: 44}, {PIDStart: 9}} {
		for _, rep := range []bgReport{stop, {event: "SessionStart", drop: true}} {
			if err := sendBg(ctx, b, "coder", rep, who); err == nil {
				t.Errorf("unproved %+v: %s sent", who, rep.event)
			}
		}
	}
	keys, _ := b.BgTasksKeys(ctx)
	if len(keys) != 1 {
		t.Fatalf("keys %q", keys)
	}
}

// dispatch-bg-tasks: the report marks each task that runs as a process of the
// client: a shell, and a monitor that no MCP server serves (Claude's Monitor
// runs a command; its Stop entry can come without it, master's 2026-12-15).
// A monitor or an MCP task with a server, a subagent and a workflow run in
// the client. The fixture's shape is the hook reference's (Stop input), the
// monitor entries not recorded.
func TestBgHookMarksProcessTasks(t *testing.T) {
	_, got := runBgHook(t, []string{"end"}, "claude-stop-monitors.json")
	if len(got) != 1 || len(got[0].r.tasks) != 6 {
		t.Fatalf("reports %+v", got)
	}
	var proc []bool
	for _, x := range got[0].r.tasks {
		proc = append(proc, x.Proc)
	}
	if want := []bool{true, true, false, false, false, false}; !slices.Equal(proc, want) {
		t.Fatalf("proc %v, want %v (%+v)", proc, want, got[0].r.tasks)
	}
	if strings.Contains(got[0].r.String(), "logs") || strings.Contains(got[0].r.String(), "codegraph") {
		t.Fatal("a server's name reported")
	}
}
