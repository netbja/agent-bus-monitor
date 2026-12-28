package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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
	agents   map[string]bus.AgentSnapshot
}

func (f fakeEconomyBus) Agents(context.Context) (map[string]bus.AgentSnapshot, error) {
	return f.agents, nil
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
	reads := 0 // history reads: once, twice when a verdict in range finds no challenge in the first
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
	codexRoot := t.TempDir()
	rollout := func(t time.Time, total, input int64) string {
		b, _ := json.Marshal(map[string]any{"timestamp": t.Format(time.RFC3339Nano), "type": "event_msg", "payload": map[string]any{"type": "token_count",
			"info": map[string]any{"total_token_usage": map[string]any{"total_tokens": total}, "last_token_usage": map[string]any{"input_tokens": input, "cached_input_tokens": input - 1}}}})
		return string(b) + "\n"
	}
	if err := os.MkdirAll(filepath.Join(codexRoot, "2026", "12", "14"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexRoot, "2026", "12", "14", "rollout-2026-12-14T10-00-00-33333333-cccc.jsonl"),
		[]byte(rollout(now.Add(-15*time.Minute), 500, 400)+rollout(now.Add(-14*time.Minute), 1200, 650)), 0o600); err != nil {
		t.Fatal(err)
	}
	// resumed: the next file replays the last total first, then one new request
	if err := os.WriteFile(filepath.Join(codexRoot, "2026", "12", "14", "rollout-2026-12-14T11-00-00-33333333-cccc.jsonl"),
		[]byte(rollout(now.Add(-13*time.Minute), 1200, 650)+rollout(now.Add(-12*time.Minute), 1900, 700)), 0o600); err != nil {
		t.Fatal(err)
	}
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
				// --since 30d: challenged 38 days ago, past the lookback but in the archive, its verdict 25 days ago (reviewer-codex r2)
				{Subject: "t9", Reviewer: "foureyes", Author: "coder", Ref: "ref9", Decision: "approve", TS: now.Add(-25 * 24 * time.Hour).UnixMilli()},
				// its challenge pruned from the history: no start to find, counted as such. A ref
				// holds no proven time: --ref lets the caller choose a timestamp-shaped one (reviewer-codex r3, r4)
				{Subject: "t7", Reviewer: "foureyes", Author: "coder", Ref: strconv.FormatInt(now.Add(-100*24*time.Hour).UnixNano(), 36), Decision: "approve", TS: now.Add(-24 * 24 * time.Hour).UnixMilli()},
				{Subject: "t8", Reviewer: "security", Author: "coder", Ref: "ref8", Decision: "approve", TS: now.Add(-20 * 24 * time.Hour).UnixMilli()}}, // ref8 parses in base 36, as a time in 1970
		},
		History: func(_ context.Context, since time.Time) ([]history.Entry, error) {
			reads++
			id := func(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) + "-0" }
			all := []history.Entry{
				{Stream: "cmd", ID: id(now.Add(-38 * 24 * time.Hour)), F: map[string]string{"type": "challenge", "from": "coder", "target": "foureyes", "ref": "ref9", "command": "review t9"}},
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
		CodexRoot:  codexRoot,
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
		if strings.Contains(p, "subagents") || strings.Contains(p, "..") || !strings.HasPrefix(p, root) && !strings.HasPrefix(p, codexRoot) {
			t.Errorf("opened %s", p)
		}
	}
	if len(opened) != 4 {
		t.Errorf("opened %v, want the two recorded Claude sessions' main transcripts and the Codex session's two rollouts", opened)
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
		t.Errorf("history read %d times (want once when every verdict finds its challenge), %d without start", reads, rep.ReviewsWithoutStart)
	}
	// --since 30d: t9's challenge lies past the lookback (read once more); t7's and t8's are gone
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
		if r.Task == "t8" || r.Task == "t7" {
			t.Errorf("a review with no start counted %+v", r)
		}
		if r.Task == "t9" && r.Role == "foureyes" {
			found = r.Hours == 5*24 // from --since (day -30) to the verdict (day -25)
		}
	}
	if !found || reads != 3 || rep30.ReviewsWithoutStart != 2 {
		t.Errorf("t9 past the lookback: found %v, reads %d (want 3: a second read for it), without start %d (want t7's and t8's)", found, reads, rep30.ReviewsWithoutStart)
	}
	out.Reset()
	if code := runEconomy(context.Background(), []string{"--since", "30d"}, d, &out, &errw); code != 0 || !strings.Contains(out.String(), "2 review(s) in range not counted") {
		t.Errorf("the text names what it could not count: %d %s", code, out.String())
	}
	out.Reset()
	if r := row("t2", "coder"); !r.NotProved {
		t.Errorf("t2's claim ../ %+v", r)
	}
	for _, r := range rep.Roles {
		if r.Role == "reviewer-codex" && (r.Requests != 3 || r.Boot != 400 || r.Max != 700) {
			t.Errorf("the Codex session %+v", r)
		}
	}
	out.Reset()
	if code := runEconomy(context.Background(), nil, d, &out, &errw); code != 0 || strings.Contains(out.String(), secret) ||
		!strings.Contains(out.String(), "reviewer-codex") || !strings.Contains(out.String(), "t2") || !strings.Contains(out.String(), "session not proved") {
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

// bus-ease §3: Kimi, Grok and agy have a row that says unknown, never 0,
// whether a session is recorded for them or not (none proves one today), and
// Claude's directory is not searched for them. The pipes print by role.
func TestEconomyUnreadClientsAndPipes(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "-p"), 0o700); err != nil {
		t.Fatal(err)
	}
	bash := func(cmd string) any {
		return map[string]any{"type": "tool_use", "id": "u" + cmd, "name": "Bash", "input": map[string]any{"command": cmd}}
	}
	for id, body := range map[string]string{
		"11111111-aaaa": economyRequest(now.Add(-time.Hour), "a", 1000, bash("agentbus board | grep SECRET"), bash("agentbus run -- go test | tail")),
		"22222222-bbbb": economyRequest(now.Add(-time.Hour), "b", 7777), // a file under a Grok session's id: not Grok's log
	} {
		if err := os.WriteFile(filepath.Join(root, "-p", id+".jsonl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var opened []string
	d := economyDeps{
		Bus: fakeEconomyBus{
			sessions: map[string]bus.SessionRecord{
				"11111111-aaaa": {Agent: "coder", Client: "claude-code", Last: now.UnixMilli()},
				"22222222-bbbb": {Agent: "grokker", Client: "grok", Last: now.UnixMilli()},
				"33333333-cccc": {Agent: "gone", Client: "agy", Last: now.Add(-30 * 24 * time.Hour).UnixMilli()}, // before --since
			},
			agents: map[string]bus.AgentSnapshot{
				"coder": {Client: "claude-code"}, "old": {}, "cx": {Client: "codex"}, "grokker": {Client: "grok"},
				"ui": {Client: "kimi-cli"}, "scout": {Client: "agy"}, "next": {Client: "new\x1b[2J"}, "Bad Name": {Client: "grok"},
			},
			verdicts: []bus.Verdict{{Subject: "t1", Reviewer: "ui", Author: "coder", Ref: "r1", Decision: "approve", TS: now.Add(-time.Hour).UnixMilli()}},
		},
		History: func(context.Context, time.Time) ([]history.Entry, error) {
			return []history.Entry{{Stream: "cmd", ID: strconv.FormatInt(now.Add(-2*time.Hour).UnixMilli(), 10) + "-0",
				F: map[string]string{"type": "challenge", "from": "coder", "target": "ui", "ref": "r1", "command": "review"}}}, nil
		},
		Now:        func() time.Time { return now },
		ClaudeRoot: root,
		CodexRoot:  t.TempDir(),
		Open:       func(p string) (io.ReadCloser, error) { opened = append(opened, p); return os.Open(p) },
	}
	var out, errw strings.Builder
	if code := runEconomy(context.Background(), []string{"--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var rep economy.Report
	if err := json.Unmarshal([]byte(out.String()), &rep); err != nil {
		t.Fatal(err)
	}
	want := []economy.Unread{{Role: "grokker", Client: "grok"}, {Role: "next", Client: "other"}, {Role: "scout", Client: "agy"}, {Role: "ui", Client: "kimi-cli"}}
	if !reflect.DeepEqual(rep.Unread, want) {
		t.Errorf("unread %+v, want %+v", rep.Unread, want)
	}
	if len(opened) != 1 || rep.CacheRead != 999 || len(rep.Roles) != 1 {
		t.Errorf("opened %v, cache read %d, roles %+v: want coder's transcript alone", opened, rep.CacheRead, rep.Roles)
	}
	for _, by := range []string{"", "role"} {
		out.Reset()
		if code := runEconomy(context.Background(), []string{"--by", by}, d, &out, &errw); code != 0 {
			t.Fatal(errw.String())
		}
		text := out.String()
		for _, role := range []string{"grokker", "next", "scout", "ui"} {
			if !regexp.MustCompile(`(?m)^` + role + ` +unknown: this client's log is not read \(`).MatchString(text) {
				t.Errorf("--by %q: no unknown row for %s:\n%s", by, role, text)
			}
		}
		if !regexp.MustCompile(`(?m)^PIPED +bus calls +piped +grep +cut +head +tail +sed +jq +python3 +other +run calls +run piped +calls not read$`).MatchString(text) ||
			!regexp.MustCompile(`(?m)^coder +1 +1 +1 +0 +0 +0 +0 +0 +0 +0 +1 +1 +0$`).MatchString(text) || strings.Contains(text, "SECRET") {
			t.Errorf("--by %q: the pipes:\n%s", by, text)
		}
	}
	out.Reset()
	if runEconomy(context.Background(), []string{"--by", "type"}, d, &out, &errw); strings.Contains(out.String(), "PIPED") {
		t.Errorf("--by type prints one table only:\n%s", out.String())
	}
	if !regexp.MustCompile(`(?m)^cmd, challenge +ui +0 +0 +1 +\d+ +unknown$`).MatchString(out.String()) {
		t.Errorf("what ui read is unknown:\n%s", out.String())
	}
	out.Reset()
	runEconomy(context.Background(), []string{"--by", "task"}, d, &out, &errw)
	if !regexp.MustCompile(`(?m)^t1 +ui +1\.0 +unknown +unknown +unknown +unknown +1$`).MatchString(out.String()) {
		t.Errorf("ui's review is unknown, not 0:\n%s", out.String())
	}
}
