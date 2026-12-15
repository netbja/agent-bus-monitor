package economy

import (
	"encoding/json"
	"strings"
	"testing"
)

// rx builds a Codex rollout line by line, in the shapes a recorded rollout
// has (context-economy §5.1, step 1b): session_meta, event_msg token_count
// with info.total_token_usage and last_token_usage, response_item
// custom_tool_call (name exec, its input JavaScript calling tools.*),
// custom_tool_call_output (output: input_text items), function_call and its
// output (a string), compacted, and a user message of input_text items.
type rx struct{ lines []string }

func (x *rx) add(typ string, min int, payload map[string]any) *rx {
	b, _ := json.Marshal(map[string]any{"timestamp": ts(min), "type": typ, "payload": payload})
	x.lines = append(x.lines, string(b))
	return x
}

// tokens adds a token_count whose running total is total and whose last
// request read input (cached of it) and wrote out.
func (x *rx) tokens(min int, total, input, cached, out int64) *rx {
	return x.add("event_msg", min, map[string]any{"type": "token_count", "info": map[string]any{
		"total_token_usage": map[string]any{"total_tokens": total},
		"last_token_usage":  map[string]any{"input_tokens": input, "cached_input_tokens": cached, "output_tokens": out, "total_tokens": input + out}}})
}

func (x *rx) exec(min int, id, js string) *rx {
	return x.add("response_item", min, map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": id, "input": js})
}

func (x *rx) execOut(min int, id string, texts ...string) *rx {
	var out []any
	for _, t := range texts {
		out = append(out, map[string]any{"type": "input_text", "text": t})
	}
	return x.add("response_item", min, map[string]any{"type": "custom_tool_call_output", "call_id": id, "output": out})
}

func (x *rx) log(t *testing.T, tail string) Log {
	t.Helper()
	lg, err := ReadCodex(strings.NewReader(strings.Join(x.lines, "\n") + "\n" + tail))
	if err != nil {
		t.Fatal(err)
	}
	return lg
}

// Each new running total is one request (a repeated total is the same
// one); its context is the input it read, cached included.
func TestReadCodexRequests(t *testing.T) {
	x := (&rx{}).add("session_meta", 0, map[string]any{"id": "019b-aaaa"}).
		tokens(1, 1000, 900, 800, 100).tokens(1, 1000, 900, 800, 100).tokens(2, 2500, 1400, 1300, 100)
	partial := `{"timestamp":"` + ts(3) + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":9000},"last_token_usage":{"input_tokens":5}}}}`
	lg := x.log(t, partial)
	if len(lg.Requests) != 2 {
		t.Fatalf("requests %+v", lg.Requests)
	}
	if r := lg.Requests[0]; r.Context() != 900 || r.Read != 800 || r.Out != 100 || !r.At.Equal(at(1)) {
		t.Errorf("first %+v", r)
	}
}

// A tool call is classed by its first tools.* call: exec_command's cmd
// through the shell's closed tables, an MCP tool as mcp, a known function by
// name, anything else other; the output's size is its text.
func TestReadCodexTools(t *testing.T) {
	secret := "sk-" + strings.Repeat("Z", 30)
	x := (&rx{}).
		exec(1, "c1", `const r = await tools.exec_command({cmd: "cd /x && sed -n 1,9p a.go", yield_time_ms: 1000}); text(r);`).execOut(2, "c1", strings.Repeat("a", 300), strings.Repeat("b", 20)).
		exec(3, "c2", `const r = await tools.exec_command({"cmd":"`+secret+` --x"});`).execOut(4, "c2", "x").
		exec(5, "c3", `const r = await tools.mcp__codebase_memory_mcp__search_graph({q: 1});`).execOut(6, "c3", "yy").
		exec(7, "c4", `const r = await tools.write_stdin({session_id: 1, chars: ""});`).execOut(8, "c4", "zzz").
		exec(9, "c5", `const r = await tools.`+secret+`({});`).execOut(10, "c5", "w").
		add("response_item", 11, map[string]any{"type": "function_call", "name": "wait", "call_id": "f1", "arguments": `{"cell_id":"1"}`}).
		add("response_item", 12, map[string]any{"type": "function_call_output", "call_id": "f1", "output": "done!"}).
		// a function outside the closed set, and an output whose call was never seen
		add("response_item", 13, map[string]any{"type": "function_call", "name": secret, "call_id": "f2", "arguments": "{}"}).
		add("response_item", 14, map[string]any{"type": "function_call_output", "call_id": "f2", "output": "ab"}).
		add("response_item", 15, map[string]any{"type": "function_call_output", "call_id": "never", "output": "abc"})
	lg := x.log(t, "")
	want := []ToolResult{{at(2), "Bash:sed", 320}, {at(4), "Bash:other", 1}, {at(6), "mcp", 2}, {at(8), "Codex:write_stdin", 3}, {at(10), "other", 1}, {at(12), "Codex:wait", 5},
		{at(14), "other", 2}, {at(15), "other", 3}}
	if len(lg.Tools) != len(want) {
		t.Fatalf("tools %+v", lg.Tools)
	}
	for i, w := range want {
		if g := lg.Tools[i]; g.Class != w.Class || g.Bytes != w.Bytes || !g.At.Equal(w.At) {
			t.Errorf("%d: %+v, want %+v", i, g, w)
		}
	}
	for _, r := range lg.Tools {
		if strings.Contains(r.Class, "sk-") {
			t.Errorf("a class holds the secret: %q", r.Class)
		}
	}
}

// A resumed session's next file replays its last total first: one reader
// per session follows the total across files, so no request counts twice.
func TestCodexSessionAcrossFiles(t *testing.T) {
	var c CodexSession
	a, err := c.Read(strings.NewReader(strings.Join((&rx{}).tokens(1, 1000, 900, 800, 10).tokens(2, 2000, 950, 900, 10).lines, "\n") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Read(strings.NewReader(strings.Join((&rx{}).tokens(30, 2000, 950, 900, 10).tokens(31, 2600, 600, 500, 10).lines, "\n") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Requests) != 2 || len(b.Requests) != 1 || !b.Requests[0].At.Equal(at(31)) {
		t.Errorf("first file %d, second %+v", len(a.Requests), b.Requests)
	}
}

// A compacted line is a compaction; a user message holding the wake line is
// a wake.
func TestReadCodexCompactionAndWake(t *testing.T) {
	x := (&rx{}).add("response_item", 1, map[string]any{"type": "message", "role": "user", "content": []any{
		map[string]any{"type": "input_text", "text": "[agentbus#ab12] demo: 1 message(s) waiting for reviewer-codex."}}}).
		add("response_item", 2, map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "the person"}}}).
		add("compacted", 3, map[string]any{"message": "summary"})
	lg := x.log(t, "")
	if len(lg.Wakes) != 1 || !lg.Wakes[0].Equal(at(1)) || len(lg.Compactions) != 1 || !lg.Compactions[0].Equal(at(3)) {
		t.Errorf("wakes %v compactions %v", lg.Wakes, lg.Compactions)
	}
}

// A Codex session is measured as a Claude one: its requests in its task's
// window, its tool table.
func TestMeasureCodexSession(t *testing.T) {
	lg := (&rx{}).tokens(5, 1000, 900, 800, 10).exec(6, "c1", `await tools.exec_command({cmd: "git diff"})`).execOut(7, "c1", strings.Repeat("d", 40)).
		tokens(8, 2000, 950, 900, 10).log(t, "")
	src := Sources{Sessions: []Session{{ID: "019b-aaaa", Agent: "reviewer-codex", Client: "codex", Log: lg}},
		Windows: []Window{{Task: "t1", Agent: "reviewer-codex", From: at(0), To: at(10), Reviewer: true, Rounds: 1}}}
	rep := Measure(src, at(0), at(60), 10)
	if r := task(rep, "t1", "reviewer-codex"); r.Requests != 2 || r.Context != 1850 {
		t.Errorf("t1 %+v", r)
	}
	if r := roleRow(rep, "reviewer-codex"); r.Requests != 2 || r.ToolBytes != 40 || r.Boot != 900 {
		t.Errorf("role %+v", r)
	}
}

// exec_command's cmd is found at any position among the call's properties,
// never inside another property's value (reviewer-codex r1).
func TestCodexClassCmdAnywhere(t *testing.T) {
	for js, want := range map[string]string{
		`const r = await tools.exec_command({yield_time_ms: 1000, cmd: "sed -n 1,4p file.go"});`: "Bash:sed",
		`const r = await tools.exec_command({"workdir":"/x","cmd":"git status"});`:               "Bash:git status",
		`const r = await tools.exec_command({opts: {cmd: "sed x"}, cmd: "go test ./..."});`:      "Bash:go test",
		`const r = await tools.exec_command({note: "a, cmd: \"sed x\"", cmd: "ls"});`:            Class("Bash", "ls"),
		`const r = await tools.exec_command({note: "cmd: \"sed x\""});`:                          "Bash:other",
		`const r = await tools.exec_command({list: [1, {cmd: "sed"}], yield_time_ms: 5});`:       "Bash:other",
		`const r = await tools.exec_command({cmd: 'sed single'});`:                               "Bash:other",
	} {
		if got := codexClass(js); got != want {
			t.Errorf("%s: %q, want %q", js, got, want)
		}
	}
}
