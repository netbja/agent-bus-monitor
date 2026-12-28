package economy

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// bus-ease §3: a call where an agentbus verb is piped, by what follows;
// agentbus run apart; a | inside quotes is no pipe; found anywhere.
func TestPipesOf(t *testing.T) {
	type c = BusCall
	secret := "sk-" + strings.Repeat("A", 40)
	for _, x := range []struct {
		cmd  string
		want BusCall
	}{
		// each name of the table, and other
		{"agentbus board | grep x", c{Bus: true, After: []string{"grep"}}},
		{"agentbus board | cut -c1-9", c{Bus: true, After: []string{"cut"}}},
		{"agentbus board | head -3", c{Bus: true, After: []string{"head"}}},
		{"agentbus board | tail -3", c{Bus: true, After: []string{"tail"}}},
		{"agentbus board | sed -n 1p", c{Bus: true, After: []string{"sed"}}},
		{"agentbus board --json | jq .", c{Bus: true, After: []string{"jq"}}},
		{"agentbus board --json | python3 -c 'x'", c{Bus: true, After: []string{"python3"}}},
		{"agentbus board | " + secret, c{Bus: true, After: []string{"other"}}},
		{"agentbus board | while read x; do echo $x; done", c{Bus: true, After: []string{"other"}}},
		// no pipe
		{"agentbus board", c{Bus: true}},
		{"agentbus board || head x", c{Bus: true}},
		{"agentbus board; ls | head", c{Bus: true}},
		{"agentbus board >| f", c{Bus: true}},
		{"ls | grep agentbus", c{}},
		{"grep -rn agentbus status | head", c{}},
		{"echo x | agentbus report coder", c{Bus: true}},
		{"", c{}},
		// quotes, comments and heredocs hold no pipe
		{`agentbus report coder "a | grep b"`, c{Bus: true}},
		{`agentbus report coder 'a | grep b'`, c{Bus: true}},
		{`agentbus report coder a\|grep`, c{Bus: true}},
		{`agentbus report coder $'it\'s | grep b'`, c{Bus: true}},
		{"echo 'agentbus board | head'", c{}},
		{"ls # agentbus board | head", c{}},
		{"cat >f <<'E'\nagentbus board | head\nE\nls", c{}},
		{"cat >f <<-E\n\tagentbus board | head\n\tE\nagentbus show 1 | tail", c{Bus: true, After: []string{"tail"}}},
		{"agentbus report coder \"$(cat <<'E'\nit's a | grep b\nE\n)\"", c{Bus: true}},
		{"echo $((1<<2)); agentbus board | head", c{Bus: true, After: []string{"head"}}},
		{"cat <<<x; agentbus board | head", c{Bus: true, After: []string{"head"}}},
		// anywhere in the call
		{"cd /x && FOO=1 agentbus -p demo board 2>&1 | head", c{Bus: true, After: []string{"head"}}},
		{"git fetch -q; agentbus board |& grep x", c{Bus: true, After: []string{"grep"}}},
		{"ls\nagentbus board \\\n | grep x", c{Bus: true, After: []string{"grep"}}},
		{"agentbus board |\n  grep x", c{Bus: true, After: []string{"grep"}}},
		{`x=$(agentbus show 1 | jq .a); echo "$x"`, c{Bus: true, After: []string{"jq"}}},
		{`echo "n: $(agentbus board | grep -c x)"`, c{Bus: true, After: []string{"grep"}}},
		{"echo `agentbus board | head`", c{Bus: true, After: []string{"head"}}},
		{"diff <(agentbus board | sed 1d) f", c{Bus: true, After: []string{"sed"}}},
		{`agentbus board | grep "$(agentbus show 1)"`, c{Bus: true, After: []string{"grep"}}},
		{`echo "$(agentbus show 1)" | head`, c{Bus: true}}, // echo is piped, not the verb
		// a group's output is its verbs'
		{"(agentbus board; agentbus asks) | head", c{Bus: true, After: []string{"head"}}},
		{"{ ls; agentbus board; } 2>&1 | head", c{Bus: true, After: []string{"head"}}},
		{"for i in 1 2; do agentbus show $i; done | grep x", c{Bus: true, After: []string{"grep"}}},
		{"if agentbus board; then ls; fi | cut -c1", c{Bus: true, After: []string{"cut"}}},
		{"for i in 1 2; do agentbus show $i | tail -1; done | grep x", c{Bus: true, After: []string{"tail"}}},
		{"agentbus board | (head -1; tail -1)", c{Bus: true, After: []string{"head"}}},
		{"case $x in a|b) agentbus board | head;; *) agentbus asks;; esac", c{Bus: true, After: []string{"head"}}},
		// ways to name it
		{"./agentbus board | head", c{Bus: true, After: []string{"head"}}},
		{"rtk bypass agentbus board | rtk grep x", c{Bus: true, After: []string{"grep"}}},
		{"timeout 10s agentbus board | /usr/bin/head", c{Bus: true, After: []string{"head"}}},
		{"env -u X A=b agentbus board | head", c{Bus: true, After: []string{"head"}}},
		{"ls | xargs -n 1 agentbus show | head", c{Bus: true, After: []string{"head"}}},
		{`P="agentbus --project demo"; $P board | grep x`, c{Bus: true, After: []string{"grep"}}},
		{`export B=/x/agentbus && "$B" board | head; ${B} asks`, c{Bus: true, After: []string{"head"}}},
		{"agentbus nosuchverb | head", c{Bus: true, After: []string{"head"}}},
		// what follows is the first filter; each counts once a call
		{"agentbus board | grep x | head", c{Bus: true, After: []string{"grep"}}},
		{"agentbus board | grep x; agentbus asks | head; agentbus show 1 | grep y", c{Bus: true, After: []string{"grep", "head"}}},
		// agentbus run apart
		{"agentbus run --cap -- go test ./... | tail -5", c{Run: true, RunAfter: []string{"tail"}}},
		{"agentbus run -- make", c{Run: true}},
		{"agentbus run -- make | tail; agentbus board | head", c{Bus: true, Run: true, After: []string{"head"}, RunAfter: []string{"tail"}}},
		// broken lines end, and give what was read
		{"agentbus board | head 'x", c{Bus: true, After: []string{"head"}}},
		{"agentbus board | grep $(", c{Bus: true, After: []string{"grep"}}},
		{"agentbus board |", c{Bus: true, After: []string{"other"}}},
		{"cat <<E\nagentbus board | head", c{}},
		{") } done agentbus", c{}},
	} {
		if got := PipesOf(x.cmd); !reflect.DeepEqual(got, x.want) {
			t.Errorf("%q\n got %+v\nwant %+v", x.cmd, got, x.want)
		}
		if s := fmt.Sprintf("%+v", PipesOf(x.cmd)); strings.Contains(s, "sk-") {
			t.Errorf("a word of the line is kept: %s", s)
		}
	}
}

// Any bytes end: no loop, no panic.
func FuzzPipesOf(f *testing.F) {
	for _, s := range []string{"a|b", "$((", "`\\`", "<<E\n", "\"$(", "${", "a=(", ">(", "case x in a)", "{ ( } )"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { PipesOf(s) })
}

func pipeRow(rep Report, name string) PipeRow {
	for _, r := range rep.Pipes {
		if r.Role == name {
			return r
		}
	}
	return PipeRow{}
}

// Per role, calls in range only, a repeated line once, a subagent's never;
// the class of a piped call is what it was.
func TestMeasurePipesPerRole(t *testing.T) {
	use := bash("u2", "agentbus board | grep x; agentbus asks | head")
	x := (&tx{}).request(-5, "z", 100, 0, bash("u0", "agentbus board | jq .")).
		request(1, "a", 100, 0, bash("u1", "agentbus board")).
		request(2, "b", 100, 0, use).request(2, "b", 100, 0, use).result(3, "u2", "123").
		request(4, "c", 100, 0, bash("u3", "agentbus run -- go test ./x | tail"))
	x.add(map[string]any{"type": "assistant", "isSidechain": true, "timestamp": ts(3), "message": map[string]any{"content": []any{bash("u9", "agentbus board | sed 1d")}}})
	rep := Measure(Sources{Sessions: []Session{{ID: "s1", Agent: "coder", Client: "claude-code", Log: x.log(t)},
		{ID: "s2", Agent: "docs", Client: "claude-code", Log: (&tx{}).request(1, "d", 9, 0, bash("v1", "ls | head")).log(t)}}}, at(0), at(60), 10)
	want := PipeRow{Role: "coder", Calls: 2, Piped: 1, By: map[string]int{"grep": 1, "head": 1}, RunCalls: 1, RunPiped: 1, RunBy: map[string]int{"tail": 1}}
	if got := pipeRow(rep, "coder"); !reflect.DeepEqual(got, want) {
		t.Errorf("coder\n got %+v\nwant %+v", got, want)
	}
	if got := pipeRow(rep, "docs"); got.Role != "" {
		t.Errorf("a role with no agentbus call: %+v", got)
	}
	found := false
	for _, s := range rep.Top {
		found = found || s.Source == "tool: Bash:agentbus board" && s.Fresh == 3
	}
	if !found {
		t.Errorf("the class of a piped call moved: %+v", rep.Top)
	}
}

// A Codex exec call's commands are read the same way, each of them.
func TestReadCodexPipes(t *testing.T) {
	line := func(min int, js string) string {
		b, _ := json.Marshal(map[string]any{"timestamp": at(min).Format(time.RFC3339Nano), "type": "response_item",
			"payload": map[string]any{"type": "custom_tool_call", "call_id": fmt.Sprint(min), "input": js}})
		return string(b) + "\n"
	}
	lg, err := ReadCodex(strings.NewReader(
		line(1, `await tools.exec_command({cmd:"agentbus board | grep x"})`) +
			line(2, `await Promise.all([tools.exec_command({cmd:"ls"}),tools.exec_command({"cmd":"agentbus show 1 | head"})])`) +
			line(3, `await tools.exec_command({cmd:"ls | head"})`) +
			// a command line the log does not show: a stored function, a variable, a template
			line(4, `await eval(load("bus"))("board")`) +
			line(5, "const c='x';await tools.exec_command({cmd:c})") +
			line(6, "await Promise.all([tools.exec_command({cmd:`agentbus board`}),tools.exec_command({cmd:\"agentbus show 1\"})])") +
			line(7, `await tools.write_stdin({session_id:1,chars:"eval"})`)))
	if err != nil {
		t.Fatal(err)
	}
	want := []BusCall{{At: at(1), Bus: true, After: []string{"grep"}}, {At: at(2), Bus: true, After: []string{"head"}},
		{At: at(4), NotRead: true}, {At: at(5), NotRead: true}, {At: at(6), Bus: true, NotRead: true}}
	if !reflect.DeepEqual(lg.Calls, want) {
		t.Errorf("got %+v\nwant %+v", lg.Calls, want)
	}
	rep := Measure(Sources{Sessions: []Session{{ID: "s1", Agent: "cx", Client: "codex", Log: lg}}}, at(0), at(60), 10)
	if got := pipeRow(rep, "cx"); got.Calls != 3 || got.Piped != 2 || got.NotRead != 3 {
		t.Errorf("the calls not read are counted, not dropped: %+v", got)
	}
}

// §3: a client whose log is not read is unknown wherever its role shows,
// never 0; a role that also has sessions read keeps their figures.
func TestMeasureUnreadClients(t *testing.T) {
	lg := (&tx{}).request(5, "a", 100, 0).log(t)
	rep := Measure(Sources{Sessions: []Session{{ID: "s1", Agent: "both", Client: "claude-code", Log: lg}},
		Unread:  []Unread{{Role: "both", Client: "grok"}, {Role: "ui", Client: "kimi-cli"}},
		Entries: []Entry{{At: at(1), Type: "report", From: "ui", To: "both", Bytes: 9}},
		Windows: []Window{{Task: "t1", Agent: "ui", From: at(0), To: at(30), Reviewer: true, Rounds: 1},
			{Task: "t1", Agent: "both", From: at(0), To: at(30), Reviewer: true, Rounds: 1}}}, at(0), at(60), 10)
	if want := []Unread{{Role: "both", Client: "grok"}, {Role: "ui", Client: "kimi-cli"}}; !reflect.DeepEqual(rep.Unread, want) {
		t.Errorf("unread %+v", rep.Unread)
	}
	if r := roleRow(rep, "ui"); r.Role != "" {
		t.Errorf("ui has a row of zeros: %+v", r)
	}
	if r := roleRow(rep, "both"); r.Requests != 1 {
		t.Errorf("both %+v", r)
	}
	if r := task(rep, "t1", "ui"); !r.Unread || r.Rounds != 1 {
		t.Errorf("t1 ui %+v", r)
	}
	if r := task(rep, "t1", "both"); r.Unread || r.Requests != 1 {
		t.Errorf("t1 both %+v", r)
	}
	for _, r := range rep.Types {
		if r.Unread != (r.Role == "ui") {
			t.Errorf("type row %+v", r)
		}
	}
}
