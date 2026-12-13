package dispatch

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// handoff-clear spec (r2): a declared hand-off is cleared, not voided by the
// reviews it waits for. Each test runs the clear pass on a disposable broker.

// logLines are the loop's JSON log lines whose action is action.
func logLines(t *testing.T, buf *syncBuf, action string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(buf.String(), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["action"] == action {
			out = append(out, m)
		}
	}
	return out
}

// withLog gives the world's loop a captured log and a decisions record.
func (w *clearWorld) withLog() *syncBuf {
	buf := &syncBuf{}
	w.l.cfg.Log = buf
	w.l.cfg.Clear.Decisions = NewClearDecisions()
	return buf
}

// prove gives coder a new proved session: the clear in flight is proved on
// the next pass.
func (w *clearWorld) prove() {
	w.t.Helper()
	if err := w.b.ProveSession(context.Background(), "coder", testPID, testStart, "session-0002", time.Now().UnixNano()); err != nil {
		w.t.Fatal(err)
	}
}

// D1, the incident: the hand-off waits on three gates coder opened, and a
// verdict addressed to coder arrives. /clear is typed in the first pass,
// kept from the wake of that round, and the resume directive names the
// gates still open.
func TestClearPassClearsDespiteGatesItOpened(t *testing.T) {
	w := newClearWorld(t, true)
	ctx := context.Background()
	for _, g := range []struct{ gated, ref string }{{"security", "r3"}, {"foureyes", "r1"}, {"reviewer-codex", "r2"}} {
		if err := w.b.OpenChallenge(ctx, g.gated, g.ref, "coder|review handoff-clear at abc1234"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.b.Cmd(ctx, "foureyes", "coder", bus.CmdVerdict, "r0", "approve: r0 at abc1234"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	if w.clears() != 1 || !w.l.cleared["coder"] || len(w.cmds()) != 0 {
		t.Fatalf("clears %d, kept from the wake %v, cmds %q", w.clears(), w.l.cleared["coder"], w.cmds())
	}
	w.prove()
	w.pass()
	got := w.cmds()
	want := "You wait on: challenge r1 on foureyes; challenge r2 on reviewer-codex; challenge r3 on security. Their answers wake you."
	if len(got) != 1 || !strings.HasPrefix(got[0], "coder||context cleared:") || !strings.HasSuffix(got[0], want) {
		t.Fatalf("resume: %q", got)
	}
}

// D2: an open ask by the agent no longer holds its clear; the resume names it.
func TestClearPassClearsDespiteAnOpenAsk(t *testing.T) {
	w := newClearWorld(t, true)
	ctx := context.Background()
	t.Cleanup(func() { w.r.Del(ctx, bus.AsksKey(w.b.Project())) })
	id, _, err := w.b.Ask(ctx, bus.AskDef{From: "coder", Title: "T", Questions: []bus.AskQuestion{
		{ID: "d", Header: "Date", Question: "When?", Options: []bus.AskOption{{Label: "Mon"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := w.b.Ask(ctx, bus.AskDef{From: "foureyes", Title: "U", Questions: []bus.AskQuestion{
		{ID: "d", Header: "Date", Question: "When?", Options: []bus.AskOption{{Label: "Tue"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	w.pass()
	if w.clears() != 1 {
		t.Fatalf("an open ask held the clear: %d", w.clears())
	}
	w.prove()
	w.pass()
	if got := w.cmds(); len(got) != 1 || !strings.Contains(got[0], "You wait on: ask "+id+". Their answers wake you.") || strings.Contains(got[0], other) {
		t.Fatalf("resume (foureyes' ask %s is not coder's): %q", other, got)
	}
}

// D3: a gate on the agent opened after its clear is read when the resume
// directive is sent, and named from the agent's side.
func TestClearPassResumeNamesAGateOnIt(t *testing.T) {
	w := newClearWorld(t, true)
	ctx := context.Background()
	w.pass()
	if w.clears() != 1 {
		t.Fatalf("clears %d", w.clears())
	}
	if err := w.b.OpenChallenge(ctx, "coder", "r7", "foureyes|review r7"); err != nil {
		t.Fatal(err)
	}
	w.prove()
	w.pass()
	if got := w.cmds(); len(got) != 1 || !strings.HasSuffix(got[0], "You wait on: challenge r7 from foureyes. Their answers wake you.") {
		t.Fatalf("resume: %q", got)
	}
}

// D3's clause is informational: a failed read of the gates (a non-hash gate
// key, which an agent user can write) still sends the resume directive,
// without the clause, and logs the error; it never leaves a cleared agent
// untold.
func TestClearPassResumeWithoutTheClauseOnAReadError(t *testing.T) {
	w := newClearWorld(t, true)
	buf := w.withLog()
	ctx := context.Background()
	w.pass()
	if w.clears() != 1 {
		t.Fatalf("clears %d", w.clears())
	}
	bad := w.b.Project() + ":gate:zz"
	t.Cleanup(func() { w.r.Del(ctx, bad) })
	if err := w.r.Set(ctx, bad, "x", 0).Err(); err != nil {
		t.Fatal(err)
	}
	w.prove()
	w.pass()
	got := w.cmds()
	if len(got) != 1 || !strings.Contains(got[0], "then read your hand-off: agentbus reports "+w.rep) || strings.Contains(got[0], "You wait on") {
		t.Fatalf("resume: %q", got)
	}
	var logged bool
	for _, l := range strings.Split(buf.String(), "\n") {
		logged = logged || strings.Contains(l, `"op":"clear-waits"`) && strings.Contains(l, "WRONGTYPE")
	}
	if !logged {
		t.Fatalf("the read error was not logged: %s", buf.String())
	}
}

// D1: a gate on the agent still holds, and the notice names it with its
// challenger.
func TestClearPassAGateOnTheAgentStillHolds(t *testing.T) {
	w := newClearWorld(t, true)
	if err := w.b.OpenChallenge(context.Background(), "coder", "ref-9", "foureyes|review x"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	got := w.cmds()
	if w.clears() != 0 || len(got) != 1 || !strings.Contains(got[0], "challenge ref-9 from foureyes") {
		t.Fatalf("clears %d, cmds %q", w.clears(), got)
	}
}

// D5: two records in one session, deferred for the same reason: each logs
// its clear-deferred line and sends its notice.
func TestClearPassTwoRecordsOneSessionSayItTwice(t *testing.T) {
	w := newClearWorld(t, true)
	buf := w.withLog()
	ctx := context.Background()
	if err := w.b.OpenChallenge(ctx, "coder", "ref-9", "foureyes|review x"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	w.pass()
	if n, d := len(w.cmds()), len(logLines(t, buf, "clear-deferred")); n != 1 || d != 1 {
		t.Fatalf("first record: %d notices, %d deferred lines", n, d)
	}
	who := bus.AgentIdent{Pane: coderPane, PID: testPID, PIDStart: testStart, Session: "session-0001", Client: "claude-code", Provider: "anthropic"}
	rep, err := w.b.Report(ctx, "coder", bus.ReportNote, "hand-off again")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.DeclareHandoff(ctx, "coder", rep, who); err != nil {
		t.Fatal(err)
	}
	w.pass()
	w.pass()
	d := logLines(t, buf, "clear-deferred")
	if n := len(w.cmds()); n != 2 || len(d) != 2 || d[1]["reason"] != "a review gate is open" {
		t.Fatalf("second record: %d notices, deferred %v", n, d)
	}
}

// D5: a failed read of the wake record is "unknown", never "no wake".
func TestHandoffVoidWakeReadError(t *testing.T) {
	w := newClearWorld(t, true)
	buf := w.withLog()
	ctx := context.Background()
	if err := w.r.Set(ctx, bus.WakeKey(w.b.Project(), "coder"), "x", 0).Err(); err != nil { // WRONGTYPE on HGETALL
		t.Fatal(err)
	}
	w.prove()
	snaps, _ := w.b.Agents(ctx)
	if err := w.l.handoffPass(ctx, snaps); err != nil {
		t.Fatal(err)
	}
	v := logLines(t, buf, "handoff-void")
	if len(v) != 1 {
		t.Fatalf("handoff-void lines: %v", v)
	}
	if s, _ := v[0]["woken"].(string); !strings.HasPrefix(s, "unknown: ") || !strings.Contains(s, "WRONGTYPE") {
		t.Fatalf("woken: %v", v[0])
	}
}

// D5: a void after the dispatcher woke the agent names the record and the wake;
// with no wake after the record, no woken.
func TestHandoffVoidNamesTheRecordAndTheWake(t *testing.T) {
	w := newClearWorld(t, true)
	buf := w.withLog()
	ctx := context.Background()
	recs, _ := w.b.Handoffs(ctx)
	rec := recs["coder"]
	w.l.deferClear("coder", rec, "a review gate is open")
	if err := w.r.HSet(ctx, bus.WakeKey(w.b.Project(), "coder"), "state", "prompted", "at", strconv.FormatInt(rec.At+5, 10), "high_id", "1797173515297-0").Err(); err != nil {
		t.Fatal(err)
	}
	w.prove() // the record no longer stands for the snapshot (a working status would delete it in the bus itself)
	snaps, _ := w.b.Agents(ctx)
	if err := w.l.handoffPass(ctx, snaps); err != nil {
		t.Fatal(err)
	}
	v := logLines(t, buf, "handoff-void")
	if len(v) != 1 || v[0]["reason"] != "another session" || v[0]["record"] != rec.Report || v[0]["woken"] != "1797173515297-0" {
		t.Fatalf("handoff-void: %v", v)
	}
	if last := w.l.cfg.Clear.Decisions.Last("coder"); last != "" {
		t.Fatalf("the void kept the record's reason %q", last)
	}
}

// D3: a forged gate's text never reaches the resume directive or the notice:
// a ref with a space, a newline or 65 characters, a challenger that is no
// name; each is counted as unlisted.
func TestClearPassPrintsOnlyTokens(t *testing.T) {
	w := newClearWorld(t, true)
	ctx := context.Background()
	gate := func(gated string) string { return w.b.Project() + ":gate:" + gated }
	for _, ref := range []string{"bad ref", "x\ny", strings.Repeat("a", 65)} {
		if err := w.r.HSet(ctx, gate("foureyes"), ref, "coder|forged").Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.b.OpenChallenge(ctx, "reviewer-codex", "ok1", "coder|review"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	w.prove()
	w.pass()
	got := w.cmds()
	if len(got) != 1 || !strings.HasSuffix(got[0], "You wait on: challenge ok1 on reviewer-codex; and 3 unlisted: agentbus gate coder. Their answers wake you.") {
		t.Fatalf("resume: %q", got)
	}
	for _, bad := range []string{"bad ref", "x\ny", strings.Repeat("a", 65)} {
		if strings.Contains(got[0], bad) {
			t.Fatalf("a forged ref reached the directive: %q", got[0])
		}
	}

	// The notice: a gate on the agent whose challenger is no name.
	w2 := newClearWorld(t, true)
	if err := w2.r.HSet(ctx, w2.b.Project()+":gate:coder", "r9", "Not A Name|forged").Err(); err != nil {
		t.Fatal(err)
	}
	w2.pass()
	n := w2.cmds()
	if len(n) != 1 || strings.Contains(n[0], "Not A Name") || !strings.Contains(n[0], "1 unlisted: agentbus gate coder") {
		t.Fatalf("notice: %q", n)
	}
}

// D6: a record whose report is missing, another agent's, or dated after
// TIME is never cleared, and says so once.
func TestClearPassRefusesARecordWhoseReportIsNotItsOwn(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		report func(w *clearWorld) (string, int64)
	}{
		{"missing", func(w *clearWorld) (string, int64) { return "1-0", 0 }},
		{"past uint64", func(w *clearWorld) (string, int64) { return "18446744073709551616-0", 0 }},
		{"another agent's", func(w *clearWorld) (string, int64) {
			r, err := w.b.Report(ctx, "foureyes", bus.ReportNote, "mine")
			if err != nil {
				t.Fatal(err)
			}
			return r, 0
		}},
		{"dated after TIME", func(w *clearWorld) (string, int64) { return w.rep, time.Now().Add(time.Hour).UnixMilli() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newClearWorld(t, true)
			buf := w.withLog()
			recs, _ := w.b.Handoffs(ctx)
			rec := recs["coder"]
			rec.Report, rec.At = c.report(w)
			if rec.At == 0 {
				rec.At = recs["coder"].At
			}
			raw, _ := json.Marshal(rec)
			if err := w.r.HSet(ctx, bus.HandoffKey(w.b.Project()), "coder", raw).Err(); err != nil { // as an agent user can
				t.Fatal(err)
			}
			if rec.At > time.Now().UnixMilli() { // the idle status must stand after the record
				who := bus.AgentIdent{Pane: coderPane, PID: testPID, PIDStart: testStart, Session: "session-0001", Client: "claude-code", Provider: "anthropic"}
				if err := w.r.HSet(ctx, bus.AgentsKey(w.b.Project()), "coder", mustSnap(t, w, who, rec.At+1)).Err(); err != nil {
					t.Fatal(err)
				}
			}
			w.pass()
			w.pass()
			d := logLines(t, buf, "clear-deferred")
			if w.clears() != 0 || len(d) != 1 || d[0]["reason"] != "hand-off report is not its own" {
				t.Fatalf("clears %d, deferred %v", w.clears(), d)
			}
		})
	}
}

// mustSnap is coder's stored snapshot with its TS moved to ts.
func mustSnap(t *testing.T, w *clearWorld, who bus.AgentIdent, ts int64) string {
	t.Helper()
	raw, err := w.r.HGet(context.Background(), bus.AgentsKey(w.b.Project()), "coder").Result()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	m["ts"] = ts
	out, _ := json.Marshal(m)
	return string(out)
}

// D5: a wake older than the record is not named.
func TestHandoffVoidWithoutAWakeAfterTheRecord(t *testing.T) {
	w := newClearWorld(t, true)
	buf := w.withLog()
	ctx := context.Background()
	recs, _ := w.b.Handoffs(ctx)
	if err := w.r.HSet(ctx, bus.WakeKey(w.b.Project(), "coder"), "state", "prompted", "at", strconv.FormatInt(recs["coder"].At-5, 10), "high_id", "1-0").Err(); err != nil {
		t.Fatal(err)
	}
	w.prove()
	snaps, _ := w.b.Agents(ctx)
	if err := w.l.handoffPass(ctx, snaps); err != nil {
		t.Fatal(err)
	}
	v := logLines(t, buf, "handoff-void")
	if len(v) != 1 {
		t.Fatalf("handoff-void lines: %v", v)
	}
	if _, named := v[0]["woken"]; named || v[0]["record"] != recs["coder"].Report {
		t.Fatalf("handoff-void: %v", v)
	}
}

// D1 leaves ReviewsOf's callers alone: a client update's reload still waits
// on a gate the agent opened (its reload resumes the same session, so no
// clear's loss arises there).
func TestReloadStillWaitsOnAGateTheAgentOpened(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	l := &loop{b: b, rt: newFakeRT(alwaysReady), token: "t", last: map[string]string{}, cfg: Config{Log: &syncBuf{}}}
	rr := &reloadReader{l: l, snaps: map[string]bus.AgentSnapshot{"coder": {State: "idle"}}, obs: map[string]Observation{}}
	if !rr.ready(ctx, "coder") {
		t.Fatal("not ready with nothing open")
	}
	if err := b.OpenChallenge(ctx, "foureyes", "r1", "coder|review x"); err != nil {
		t.Fatal(err)
	}
	rr = &reloadReader{l: l, snaps: map[string]bus.AgentSnapshot{"coder": {State: "idle"}}, obs: map[string]Observation{}}
	if rr.ready(ctx, "coder") {
		t.Fatal("a gate coder opened no longer holds its reload")
	}
}

// D3: an ask id that is no stream id is counted, never printed, and past
// waitItemsMax items the rest are counted too.
func TestWaitListTokensAndBound(t *testing.T) {
	if got := waitList("coder", nil, []string{"1-0", "1-1 x", "2-0\nrm", "18446744073709551616-0"}); got != "ask 1-0; and 3 unlisted: agentbus gate coder" {
		t.Fatalf("asks: %q", got)
	}
	var gates []bus.GateRef
	for i := 0; i < 12; i++ {
		gates = append(gates, bus.GateRef{Ref: "r" + strconv.Itoa(i), Gated: "foureyes", Challenger: "coder"})
	}
	got := waitList("coder", gates, nil)
	if n := strings.Count(got, "challenge "); n != waitItemsMax || !strings.HasSuffix(got, "; and 2 unlisted: agentbus gate coder") {
		t.Fatalf("bound: %d items, %q", n, got)
	}
	if waitList("coder", nil, nil) != "" {
		t.Fatal("nothing to wait on gave a list")
	}
}
