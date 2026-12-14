package economy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// t0 is the fixtures' clock: every time is t0 plus minutes.
var t0 = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func ts(min int) string { return at(min).Format(time.RFC3339Nano) }

// tx builds a Claude Code transcript line by line.
type tx struct{ lines []string }

func (x *tx) add(v map[string]any) *tx {
	b, _ := json.Marshal(v)
	x.lines = append(x.lines, string(b))
	return x
}

// request is one assistant line of request id, context ctx (all cache
// read but 1 input token) and output out, with optional tool uses.
func (x *tx) request(min int, id string, ctx, out int64, uses ...map[string]any) *tx {
	content := []any{map[string]any{"type": "text", "text": "x"}}
	for _, u := range uses {
		content = append(content, u)
	}
	return x.add(map[string]any{"type": "assistant", "timestamp": ts(min), "requestId": id,
		"message": map[string]any{"id": "m" + id, "content": content,
			"usage": map[string]any{"input_tokens": 1, "cache_creation_input_tokens": 0, "cache_read_input_tokens": ctx - 1, "output_tokens": out}}})
}

func bash(id, cmd string) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": cmd}}
}

func (x *tx) result(min int, use string, body string) *tx {
	return x.add(map[string]any{"type": "user", "timestamp": ts(min),
		"message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": use, "content": body}}}})
}

func (x *tx) text(min int, s string) *tx {
	return x.add(map[string]any{"type": "user", "timestamp": ts(min), "message": map[string]any{"content": s}})
}

func (x *tx) compact(min int) *tx {
	return x.add(map[string]any{"type": "system", "subtype": "compact_boundary", "timestamp": ts(min)})
}

func (x *tx) log(t *testing.T) Log {
	t.Helper()
	lg, err := ReadClaude(strings.NewReader(strings.Join(x.lines, "\n") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return lg
}

func task(rep Report, id, role string) TaskRow {
	for _, r := range rep.Tasks {
		if r.Task == id && r.Role == role {
			return r
		}
	}
	return TaskRow{}
}

func roleRow(rep Report, name string) RoleRow {
	for _, r := range rep.Roles {
		if r.Role == name {
			return r
		}
	}
	return RoleRow{}
}

// A request repeated on its content blocks' lines is counted once; a
// sidechain's request and a truncated last line are not counted.
func TestReadClaudeOneRequestOnce(t *testing.T) {
	x := (&tx{}).request(1, "r1", 1000, 10).request(1, "r1", 1000, 10).request(2, "r2", 1200, 5)
	x.add(map[string]any{"type": "assistant", "isSidechain": true, "timestamp": ts(3), "requestId": "sess-0001",
		"message": map[string]any{"id": "ms1", "usage": map[string]any{"input_tokens": 9}}})
	// The last line is whole JSON with no newline yet: the log is being written, skipped.
	whole := strings.Join(x.lines, "\n") + "\n" + `{"type":"assistant","timestamp":"` + ts(4) + `","requestId":"r3","message":{"id":"m3","usage":{"input_tokens":7}}}`
	lg, err := ReadClaude(strings.NewReader(whole))
	if err != nil {
		t.Fatal(err)
	}
	if len(lg.Requests) != 2 || lg.Requests[0].Context() != 1000 || lg.Requests[1].Out != 5 {
		t.Fatalf("requests %+v", lg.Requests)
	}
}

// A window's edges: a request at From or To is the task's, one a minute
// outside is between tasks.
func TestMeasureWindowEdges(t *testing.T) {
	lg := (&tx{}).request(9, "a", 100, 1).request(10, "b", 200, 1).request(20, "c", 300, 1).request(21, "d", 400, 1).log(t)
	src := Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: lg}},
		Windows:  []Window{{Task: "t1", Agent: "coder", Session: "sess-0001", From: at(10), To: at(20)}},
		Recorded: map[string]string{"sess-0001": "coder"}}
	rep := Measure(src, at(0), at(60), 10)
	if r := task(rep, "t1", "coder"); r.Requests != 2 || r.Context != 500 || r.Hours < 0.16 || r.Hours > 0.17 {
		t.Errorf("t1 %+v", r)
	}
	if r := task(rep, BetweenTasks, "coder"); r.Requests != 2 || r.Context != 500 {
		t.Errorf("between %+v", r)
	}
}

// Two overlapping windows of one session split a request equally and mark
// both rows ~.
func TestMeasureOverlapSplits(t *testing.T) {
	lg := (&tx{}).request(5, "a", 100, 0).request(15, "b", 300, 0).log(t)
	src := Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: lg}},
		Windows: []Window{{Task: "t1", Agent: "coder", Session: "sess-0001", From: at(0), To: at(20)},
			{Task: "t2", Agent: "coder", Session: "sess-0001", From: at(10), To: at(30)}},
		Recorded: map[string]string{"sess-0001": "coder"}}
	rep := Measure(src, at(0), at(60), 10)
	a, b := task(rep, "t1", "coder"), task(rep, "t2", "coder")
	if a.Requests != 1.5 || a.Context != 250 || !a.Shared || b.Requests != 0.5 || b.Context != 150 || !b.Shared {
		t.Errorf("t1 %+v t2 %+v", a, b)
	}
}

// Carry stops at a compaction: a tool result read before it counts once for
// each later request before the compaction only.
func TestMeasureCarryStopsAtCompaction(t *testing.T) {
	lg := (&tx{}).request(1, "a", 100, 0, bash("u1", "sed -n 1,9p x.go")).result(2, "u1", strings.Repeat("y", 400)).
		request(3, "b", 200, 0).request(4, "c", 200, 0).compact(5).request(6, "d", 50, 0).request(7, "e", 60, 0).log(t)
	rep := Measure(Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: lg}}}, at(0), at(60), 10)
	var sed SourceRow
	for _, s := range rep.Top {
		if s.Source == "tool: Bash:sed" {
			sed = s
		}
	}
	if sed.Fresh != 400 || sed.Carried != 100*2 { // 400 bytes = 100 tokens, read by b and c
		t.Errorf("sed %+v (top %+v)", sed, rep.Top)
	}
	if r := roleRow(rep, "coder"); r.Compactions != 1 || r.Boot != 100 || r.Sessions != 1 || r.Requests != 5 {
		t.Errorf("role %+v", r)
	}
	for _, s := range rep.Top {
		if s.Source == "boot floor" && s.Carried != 100*4 { // the boot is read again by each of the 4 later requests
			t.Errorf("boot floor %+v", s)
		}
	}
}

// A session begun before the window: its boot is its first request ever,
// read again by the window's requests; a window begun before the measure's
// counts only its hours inside it (reviewer-codex and foureyes r1).
func TestMeasureBootBeforeWindow(t *testing.T) {
	lg := (&tx{}).request(-120, "a", 1110, 0).request(5, "b", 2220, 0).request(6, "c", 2300, 0).log(t)
	src := Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: lg}},
		Windows:  []Window{{Task: "t1", Agent: "coder", Session: "sess-0001", From: at(-600), To: at(30)}},
		Recorded: map[string]string{"sess-0001": "coder"}}
	rep := Measure(src, at(0), at(60), 10)
	if r := roleRow(rep, "coder"); r.Boot != 1110 || r.Requests != 2 || r.Sessions != 1 {
		t.Errorf("role %+v", r)
	}
	for _, s := range rep.Top {
		if s.Source == "boot floor" && s.Carried != 1110*2 {
			t.Errorf("boot floor %+v", s)
		}
	}
	if r := task(rep, "t1", "coder"); r.Hours != 0.5 || r.Requests != 2 {
		t.Errorf("t1 %+v, want 0.5 h inside the measure", r)
	}
}

// A session's files may come in any order: its boot is its earliest request
// (foureyes r1).
func TestMeasureBootIsEarliest(t *testing.T) {
	later := (&tx{}).request(5, "b", 2220, 0).log(t)
	first := (&tx{}).request(1, "a", 1110, 0).log(t)
	lg := Log{Requests: append(later.Requests, first.Requests...)}
	src := Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: lg}}, Recorded: map[string]string{"sess-0001": "coder"}}
	if r := roleRow(Measure(src, at(0), at(60), 10), "coder"); r.Boot != 1110 {
		t.Errorf("boot %d, want the earliest request's 1110", r.Boot)
	}
}

// An author's window holds the requests of the session it accepted in only:
// the same agent's other session in that time is between tasks.
func TestMeasureAuthorSessionOnly(t *testing.T) {
	a := (&tx{}).request(5, "a", 100, 0).log(t)
	b := (&tx{}).request(6, "b", 700, 0).log(t)
	src := Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: a}, {ID: "sess-0002", Agent: "coder", Client: "claude", Log: b}},
		Windows:  []Window{{Task: "t1", Agent: "coder", Session: "sess-0001", From: at(0), To: at(10)}},
		Recorded: map[string]string{"sess-0001": "coder", "sess-0002": "coder"}}
	rep := Measure(src, at(0), at(60), 10)
	if r := task(rep, "t1", "coder"); r.Requests != 1 || r.Context != 100 {
		t.Errorf("t1 %+v", r)
	}
	if r := task(rep, BetweenTasks, "coder"); r.Requests != 1 || r.Context != 700 {
		t.Errorf("between %+v", r)
	}
}

// A reviewer's window holds the requests of any of its sessions between the
// challenge and its verdict, with its rounds.
func TestMeasureReviewerWindow(t *testing.T) {
	lg := (&tx{}).request(5, "a", 100, 0).request(15, "b", 300, 0).request(40, "c", 999, 0).log(t)
	src := Sources{Sessions: []Session{{ID: "r1", Agent: "foureyes", Client: "claude", Log: lg}},
		Windows: []Window{{Task: "t1", Agent: "foureyes", From: at(0), To: at(10), Reviewer: true, Rounds: 1},
			{Task: "t1", Agent: "foureyes", From: at(12), To: at(20), Reviewer: true, Rounds: 1}}}
	rep := Measure(src, at(0), at(60), 10)
	if r := task(rep, "t1", "foureyes"); r.Requests != 2 || r.Context != 400 || r.Rounds != 2 {
		t.Errorf("reviewer %+v", r)
	}
}

// A role with no task: the unit is the wake, with the types addressed to it
// in each wake's span.
func TestMeasureRoleWithNoTaskPerWake(t *testing.T) {
	lg := (&tx{}).text(1, "[agentbus#ab12] demo: 1 message(s) waiting for master.").request(2, "a", 100, 0).request(3, "b", 100, 0).
		text(10, "[agentbus#cd34] demo: 2 message(s) waiting").request(11, "c", 100, 0).text(12, "the person typed this").log(t)
	src := Sources{Sessions: []Session{{ID: "m1", Agent: "master", Client: "claude", Log: lg}},
		Entries: []Entry{{At: at(1), Type: "cmd, notice", From: "dispatch", To: "master", Bytes: 50},
			{At: at(10), Type: "cmd, verdict", From: "foureyes", To: "master", Bytes: 70}, {At: at(10), Type: "report", From: "coder", To: "master", Bytes: 9}}}
	rep := Measure(src, at(0), at(60), 10)
	r := roleRow(rep, "master")
	if !r.NoTask || r.Wakes != 2 || r.PerWake != 1.5 || r.WokenBy["cmd, notice"] != 1 || r.WokenBy["cmd, verdict"] != 1 || r.WokenBy["report"] != 1 {
		t.Errorf("master %+v", r)
	}
}

// §5.2: a task's session is a claim. An id that is not valid ("../x") and
// one recorded for another agent are not proved: no tokens, the row marked.
func TestMeasureSessionNotProved(t *testing.T) {
	lg := (&tx{}).request(5, "a", 100, 0).log(t)
	for _, c := range []struct{ name, session string }{{"traversal", "../x"}, {"another agent's", "sess-0002"}} {
		src := Sources{Sessions: []Session{{ID: "sess-0002", Agent: "coder2", Client: "claude", Log: lg}},
			Windows:  []Window{{Task: "t1", Agent: "coder", Session: c.session, From: at(0), To: at(10)}},
			Recorded: map[string]string{"sess-0002": "coder2", "../x": "coder"}} // even recorded, an invalid id proves nothing
		rep := Measure(src, at(0), at(60), 10)
		if r := task(rep, "t1", "coder"); !r.NotProved || r.Requests != 0 || r.Hours != 0 {
			t.Errorf("%s: %+v", c.name, r)
		}
		if r := task(rep, BetweenTasks, "coder2"); r.Requests != 1 {
			t.Errorf("%s: coder2's request %+v", c.name, r)
		}
	}
}

// A Codex session is counted as not read before step 1b: no numbers.
func TestMeasureCodexNotReadYet(t *testing.T) {
	rep := Measure(Sources{Sessions: []Session{{ID: "c1", Agent: "reviewer-codex", Client: "codex"}}}, at(0), at(60), 10)
	if r := roleRow(rep, "reviewer-codex"); !r.Codex || r.Requests != 0 || rep.CodexSessions != 1 {
		t.Errorf("codex %+v %d", r, rep.CodexSessions)
	}
}

// The bus's bytes: written and addressed per type and role, and what each
// role's readers returned, by what they read.
func TestMeasureTypesAndBusRead(t *testing.T) {
	lg := (&tx{}).request(1, "a", 100, 0, bash("u1", "agentbus --project demo subscribe --drain coder")).result(2, "u1", strings.Repeat("j", 300)).
		request(3, "b", 100, 0, bash("u2", "agentbus reports 1-0")).result(4, "u2", strings.Repeat("r", 80)).log(t)
	src := Sources{Sessions: []Session{{ID: "sess-0001", Agent: "coder", Client: "claude", Log: lg}},
		Windows:  []Window{{Task: "t1", Agent: "coder", Session: "sess-0001", From: at(0), To: at(3)}},
		Recorded: map[string]string{"sess-0001": "coder"},
		Entries:  []Entry{{At: at(1), Type: "cmd, directive", From: "master", To: "coder", Bytes: 120}}}
	rep := Measure(src, at(0), at(60), 10)
	got := map[string]TypeRow{}
	for _, r := range rep.Types {
		got[r.Type+"|"+r.Role] = r
	}
	if r := got["cmd, directive|master"]; r.Written != 1 || r.WrittenBytes != 120 {
		t.Errorf("written %+v", r)
	}
	if r := got["cmd, directive|coder"]; r.Addressed != 1 || r.AddressedBytes != 120 {
		t.Errorf("addressed %+v", r)
	}
	if got["cmd|coder"].ReadBytes != 300 || got["report|coder"].ReadBytes != 80 {
		t.Errorf("read %+v", got)
	}
	if r := task(rep, "t1", "coder"); r.BusRead != 300 {
		t.Errorf("t1's bus read %+v", r)
	}
	if r := task(rep, BetweenTasks, "coder"); r.BusRead != 80 {
		t.Errorf("between's bus read %+v", r)
	}
}

// Classes come from closed tables: an unknown first word, a secret
// included, is "other"; nothing of the line is kept.
func TestClassClosedTables(t *testing.T) {
	secret := "sk-" + strings.Repeat("A", 40)
	for _, c := range []struct{ tool, cmd, want string }{
		{"Bash", secret + " --flag", "Bash:other"},
		{"Bash", "cd /x && FOO=1 sed -n 1p y", "Bash:sed"},
		{"Bash", "agentbus --project demo subscribe --drain coder", "Bash:agentbus subscribe"},
		{"Bash", "agentbus run --cap -- go test ./...", "Bash:agentbus run go test"},
		{"Bash", "git " + secret, "Bash:git other"},
		{"Bash", "agentbus " + secret, "Bash:agentbus other"},
		{"Read", "", "Read"},
		{"mcp__x__y", "", "mcp"},
		{"Unknown" + secret, "", "other"},
	} {
		if got := Class(c.tool, c.cmd); got != c.want {
			t.Errorf("%q %q: %q, want %q", c.tool, c.cmd, got, c.want)
		}
	}
	lg := (&tx{}).request(1, "a", 100, 0, bash("u1", secret+" x")).result(2, "u1", "out").log(t)
	if s := fmt.Sprintf("%+v", Measure(Sources{Sessions: []Session{{ID: "s", Agent: "coder", Client: "claude", Log: lg}}}, at(0), at(9), 10)); strings.Contains(s, "sk-") {
		t.Errorf("the report holds the secret: %s", s)
	}
}
