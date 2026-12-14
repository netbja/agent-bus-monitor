package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/economy"
	"github.com/netbja/agent-bus-monitor/history"
)

type fakeEconomyBus struct {
	sessions map[string]bus.SessionRecord
	board    map[string]bus.BoardEntry
	verdicts []bus.Verdict
}

func (f fakeEconomyBus) Sessions(context.Context) (map[string]bus.SessionRecord, error) {
	return f.sessions, nil
}
func (f fakeEconomyBus) Board(context.Context) (map[string]bus.BoardEntry, error) {
	return f.board, nil
}
func (f fakeEconomyBus) VerdictsSince(_ context.Context, ms int64, _ int64) ([]bus.Verdict, error) {
	var out []bus.Verdict // as the ledger reads: from ms on
	for _, v := range f.verdicts {
		if v.TS >= ms {
			out = append(out, v)
		}
	}
	return out, nil
}

// economyLine is one transcript line at t.
func economyLine(t time.Time, v map[string]any) string {
	v["timestamp"] = t.Format(time.RFC3339Nano)
	b, _ := json.Marshal(v)
	return string(b) + "\n"
}

func economyRequest(t time.Time, id string, ctx int64, uses ...any) string {
	return economyLine(t, map[string]any{"type": "assistant", "requestId": id, "message": map[string]any{"id": "m" + id, "content": uses,
		"usage": map[string]any{"input_tokens": 1, "cache_read_input_tokens": ctx - 1, "output_tokens": 3}}})
}

// The command reads the sessions {p}:sessions records under the client's
// directory (main transcripts only, never a subagent's, never a path built
// from a task's claim), the board's windows and the reviewers' windows from
// the ledger and the challenges, and prints no body, result or command.
func TestEconomyCommand(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	const coderS, reviewS = "11111111-aaaa", "22222222-bbbb"
	reads := 0 // history reads: one per run
	secret := "sk-" + strings.Repeat("Q", 30)
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("-proj/"+coderS+".jsonl", economyRequest(now.Add(-50*time.Minute), "a", 1000,
		map[string]any{"type": "tool_use", "id": "u1", "name": "Bash", "input": map[string]any{"command": secret + " --x"}})+
		economyLine(now.Add(-49*time.Minute), map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "u1", "content": "BODY-" + secret}}}})+
		economyRequest(now.Add(-48*time.Minute), "b", 2000))
	write("-proj/"+coderS+"/subagents/agent-1.jsonl", economyRequest(now.Add(-48*time.Minute), "s", 999999))
	write("-proj/"+reviewS+".jsonl", economyRequest(now.Add(-20*time.Minute), "r", 3000))
	var opened []string
	d := economyDeps{
		Bus: fakeEconomyBus{
			sessions: map[string]bus.SessionRecord{
				coderS:                  {Agent: "coder", Client: "claude", Last: now.UnixMilli()},
				reviewS:                 {Agent: "foureyes", Client: "claude", Last: now.UnixMilli()},
				"33333333-cccc":         {Agent: "reviewer-codex", Client: "codex", Last: now.UnixMilli()},
				"../../etc/passwd-abcd": {Agent: "coder", Client: "claude", Last: now.UnixMilli()},
			},
			board: map[string]bus.BoardEntry{
				"t1": {Owner: "coder", Request: &bus.RequestInfo{Target: "coder", AcceptedAt: now.Add(-55 * time.Minute).UnixMilli(),
					RespondedAt: now.Add(-30 * time.Minute).UnixMilli(), AcceptedBy: &bus.AcceptedBy{Session: coderS}}},
				"t2": {Owner: "coder", Request: &bus.RequestInfo{Target: "coder", AcceptedAt: now.Add(-55 * time.Minute).UnixMilli(),
					AcceptedBy: &bus.AcceptedBy{Session: "../" + coderS}}},
			},
			verdicts: []bus.Verdict{{Subject: "t1", Reviewer: "foureyes", Author: "coder", Ref: "ref1", Decision: "approve", TS: now.Add(-10 * time.Minute).UnixMilli()},
				// challenged 8 days ago, before --since, its verdict inside it (reviewer-codex r1)
				{Subject: "t0", Reviewer: "foureyes", Author: "coder", Ref: "ref0", Decision: "approve", TS: now.Add(-6 * 24 * time.Hour).UnixMilli()},
				// --since 30d: challenged 100 days ago, its entry pruned from the history, its
				// verdict 25 days ago; the ref is the challenge's own (genRef: its time, base 36) (reviewer-codex r2, r3)
				{Subject: "t9", Reviewer: "foureyes", Author: "coder", Ref: strconv.FormatInt(now.Add(-100*24*time.Hour).UnixNano(), 36), Decision: "approve", TS: now.Add(-25 * 24 * time.Hour).UnixMilli()},
				// a ref the caller chose, its challenge pruned: no start to find, counted as such
				{Subject: "t8", Reviewer: "security", Author: "coder", Ref: "ref8", Decision: "approve", TS: now.Add(-20 * 24 * time.Hour).UnixMilli()}}, // ref8 parses in base 36, as a time in 1970
		},
		History: func(_ context.Context, since time.Time) ([]history.Entry, error) {
			reads++
			id := func(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) + "-0" }
			all := []history.Entry{
				{Stream: "cmd", ID: id(now.Add(-8 * 24 * time.Hour)), F: map[string]string{"type": "challenge", "from": "coder", "target": "foureyes", "ref": "ref0", "command": "review t0"}},
				{Stream: "cmd", ID: id(now.Add(-25 * time.Minute)), F: map[string]string{"type": "challenge", "from": "coder", "target": "foureyes", "ref": "ref1", "command": "review t1 " + secret}},
				{Stream: "report", ID: id(now.Add(-29 * time.Minute)), F: map[string]string{"agent": "coder", "to": "master", "message": "t1 done"}},
			}
			var out []history.Entry // as the archive reads: from since on
			for _, e := range all {
				if !history.At(e).Before(since) {
					out = append(out, e)
				}
			}
			return out, nil
		},
		Now:        func() time.Time { return now },
		ClaudeRoot: root,
		Open: func(p string) (io.ReadCloser, error) {
			opened = append(opened, p)
			return os.Open(p)
		},
	}
	var out, errw strings.Builder
	if code := runEconomy(context.Background(), []string{"--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if strings.Contains(out.String(), secret) || strings.Contains(out.String(), "BODY") {
		t.Fatalf("the output holds a body or a command: %s", out.String())
	}
	for _, p := range opened {
		if strings.Contains(p, "subagents") || strings.Contains(p, "..") || !strings.HasPrefix(p, root) {
			t.Errorf("opened %s", p)
		}
	}
	if len(opened) != 2 {
		t.Errorf("opened %v, want the two recorded Claude sessions' main transcripts", opened)
	}
	var rep economy.Report
	if err := json.Unmarshal([]byte(out.String()), &rep); err != nil {
		t.Fatal(err)
	}
	row := func(task, role string) economy.TaskRow {
		for _, r := range rep.Tasks {
			if r.Task == task && r.Role == role {
				return r
			}
		}
		t.Fatalf("no row %s %s in %+v", task, role, rep.Tasks)
		return economy.TaskRow{}
	}
	if r := row("t1", "coder"); r.Requests != 2 || r.Context != 3000 || r.Rounds != 1 {
		t.Errorf("t1 coder %+v", r)
	}
	if r := row("t1", "foureyes"); r.Requests != 1 || r.Context != 3000 || r.Rounds != 1 {
		t.Errorf("t1 foureyes %+v", r)
	}
	if r := row("t0", "foureyes"); r.Rounds != 1 || r.Hours != 24 { // the review's day inside the 7-day measure
		t.Errorf("t0's review challenged before --since %+v", r)
	}
	if reads != 1 || rep.ReviewsWithoutStart != 0 {
		t.Errorf("history read %d times (want once), %d without start", reads, rep.ReviewsWithoutStart)
	}
	// --since 30d: t9's challenge is gone from the history; its start is its ref's
	var rep30 economy.Report
	out.Reset()
	if code := runEconomy(context.Background(), []string{"--since", "30d", "--json"}, d, &out, &errw); code != 0 || json.Unmarshal([]byte(out.String()), &rep30) != nil {
		t.Fatalf("--since 30d: %d %s", code, errw.String())
	}
	found := false
	for _, r := range rep30.Tasks {
		if r.Task == "t0" && r.Role == "foureyes" && r.Hours != 2*24 {
			t.Errorf("t0 in the 30-day measure %+v", r)
		}
		if r.Task == "t8" {
			t.Errorf("a review with no start counted %+v", r)
		}
		if r.Task == "t9" && r.Role == "foureyes" {
			found = r.Hours == 5*24 // from --since (day -30) to the verdict (day -25)
		}
	}
	if !found || reads != 2 || rep30.ReviewsWithoutStart != 1 {
		t.Errorf("t9's pruned challenge: found %v, reads %d (want one per run), without start %d (want t8's)", found, reads, rep30.ReviewsWithoutStart)
	}
	out.Reset()
	if code := runEconomy(context.Background(), []string{"--since", "30d"}, d, &out, &errw); code != 0 || !strings.Contains(out.String(), "1 review(s) in range not counted") {
		t.Errorf("the text names what it could not count: %d %s", code, out.String())
	}
	out.Reset()
	if r := row("t2", "coder"); !r.NotProved {
		t.Errorf("t2's claim ../ %+v", r)
	}
	if rep.CodexSessions != 1 {
		t.Errorf("codex sessions %d", rep.CodexSessions)
	}
	out.Reset()
	if code := runEconomy(context.Background(), nil, d, &out, &errw); code != 0 || strings.Contains(out.String(), secret) ||
		!strings.Contains(out.String(), "1 Codex session(s) not read") || !strings.Contains(out.String(), "t2") || !strings.Contains(out.String(), "session not proved") {
		t.Errorf("text: %d %s", code, out.String())
	}
	// §5.4: a task id carries text an agent chose; it prints escaped, one line.
	d.Bus.(fakeEconomyBus).board["t3\nFAKE  row"] = bus.BoardEntry{Owner: "coder", Request: &bus.RequestInfo{Target: "coder",
		AcceptedAt: now.Add(-5 * time.Minute).UnixMilli(), AcceptedBy: &bus.AcceptedBy{Session: coderS}}}
	out.Reset()
	if code := runEconomy(context.Background(), []string{"--by", "task"}, d, &out, &errw); code != 0 || !strings.Contains(out.String(), `t3\nFAKE  row`) ||
		strings.Contains(out.String(), "\nFAKE") {
		t.Errorf("an escaped task id: %d %q", code, out.String())
	}
	// security S1: a verdict subject is free text; its terminal escapes (OSC,
	// CSI, BEL) never reach the text output raw.
	fb := d.Bus.(fakeEconomyBus)
	fb.verdicts[0].Subject = "t1\x1b]0;owned\x07\x1b[2J\u202e"
	d.Bus = fb
	out.Reset()
	if code := runEconomy(context.Background(), []string{"--by", "task"}, d, &out, &errw); code != 0 || strings.ContainsAny(out.String(), "\x1b\x07\u202e") ||
		!strings.Contains(out.String(), `t1\x1b]0;owned\x07\x1b[2J`) {
		t.Errorf("a subject's escapes: %d %q", code, out.String())
	}
	for _, bad := range [][]string{{"--by", "x"}, {"--since", "0d"}, {"--top", "-1"}, {"extra"}} {
		if code := runEconomy(context.Background(), bad, d, &out, &errw); code != 64 {
			t.Errorf("%v: exit %d", bad, code)
		}
	}
}

// refTime dates only a ref genRef made: within the year before its verdict.
func TestRefTime(t *testing.T) {
	v := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	ref := func(at time.Time) string { return strconv.FormatInt(at.UnixNano(), 36) }
	for _, c := range []struct {
		ref  string
		want bool
	}{
		{ref(v.Add(-time.Hour)), true}, {ref(v), true}, {ref(v.Add(-364 * 24 * time.Hour)), true},
		{ref(v.Add(time.Minute)), false}, {ref(v.Add(-366 * 24 * time.Hour)), false}, {"ref8", false}, {"my-ref", false}, {"", false},
	} {
		if at, ok := refTime(c.ref, v); ok != c.want || ok && at.UnixNano() == 0 {
			t.Errorf("refTime(%q) = %v %v, want %v", c.ref, at, ok, c.want)
		}
	}
}
