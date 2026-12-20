package usage

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// toolEntry is one main-thread assistant turn whose content ends with a
// tool_use item named name (no-silent-wait S2a).
func toolEntry(name, ts string) string {
	return `{"type":"assistant","isSidechain":false,"timestamp":"` + ts + `","message":{"model":"m","content":[` +
		`{"type":"tool_use","id":"t","name":` + jsonString(name) + `,"input":{"x":1}}],` +
		`"usage":{"input_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":1}}}`
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func ms(ts string) int64 {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

// S2a: the last main-thread turn with a tool_use names it, with that turn's
// time; a later text-only turn does not erase it, a sidechain's tool is not
// the agent's (the recorded transcript, in Claude Code's shape).
func TestReadTranscriptLastTool(t *testing.T) {
	got, err := ReadTranscript("testdata/tooluse.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if got.LastTool != "Bash" || got.LastToolTS != ms("2026-12-19T17:38:41.516Z") {
		t.Errorf("last tool %q at %d, want Bash at %d", got.LastTool, got.LastToolTS, ms("2026-12-19T17:38:41.516Z"))
	}
	if got.TS != ms("2026-12-19T17:40:02Z") || got.Model != "claude-opus-5-5" {
		t.Errorf("the last turn's model and time moved: %+v", got)
	}
}

func TestReadTranscriptLastToolCases(t *testing.T) {
	text := entry("m", 1, 0, 0, false, "2026-12-19T10:00:00Z")
	for _, c := range []struct {
		name   string
		lines  []string
		tool   string
		toolTS int64
	}{
		{"no tool in the read window", []string{text}, "", 0},
		{"an MCP tool's name is kept", []string{toolEntry("mcp__codegraph__search", "2026-12-19T10:01:00Z")}, "mcp__codegraph__search", ms("2026-12-19T10:01:00Z")},
		{"the later of two tools", []string{toolEntry("Read", "2026-12-19T10:01:00Z"), toolEntry("Edit", "2026-12-19T10:02:00Z"), text}, "Edit", ms("2026-12-19T10:02:00Z")},
		{"a name with a space is unreadable: its time, no name", []string{toolEntry("rm -rf", "2026-12-19T10:03:00Z")}, "", ms("2026-12-19T10:03:00Z")},
		{"a name of 81 runes is unreadable", []string{toolEntry(strings.Repeat("a", 81), "2026-12-19T10:04:00Z")}, "", ms("2026-12-19T10:04:00Z")},
		{"an empty name is unreadable", []string{toolEntry("", "2026-12-19T10:05:00Z")}, "", ms("2026-12-19T10:05:00Z")},
		{"an unreadable name after a good one replaces it", []string{toolEntry("Bash", "2026-12-19T10:01:00Z"), toolEntry("a\nb", "2026-12-19T10:06:00Z")}, "", ms("2026-12-19T10:06:00Z")},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := writeTranscript(t, "s", c.lines...)
			got, err := ReadTranscript(p)
			if err != nil {
				t.Fatal(err)
			}
			if got.LastTool != c.tool || got.LastToolTS != c.toolTS {
				t.Errorf("last tool %q at %d, want %q at %d", got.LastTool, got.LastToolTS, c.tool, c.toolTS)
			}
		})
	}
}

// S2a: the snapshot carries the tool's name and time, never its input: the
// JSON written holds no byte of the command (a secret-looking string in it).
func TestCollectAgentUsageCarriesTheToolNameOnly(t *testing.T) {
	root := t.TempDir()
	body, err := os.ReadFile("testdata/tooluse.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	writeAgentTranscript(t, root, "sess-rev", strings.TrimSpace(string(body)))
	got, _ := CollectAgentUsage(map[string]bus.AgentSnapshot{"foureyes": {PID: 7, PIDStart: 1, IdentSession: "sess-rev"}}, root)
	u, ok := got["foureyes"]
	if !ok {
		t.Fatalf("no snapshot: %v", got)
	}
	if u.LastTool != "Bash" || u.LastToolTS != ms("2026-12-19T17:38:41.516Z") {
		t.Errorf("snapshot last tool %q at %d", u.LastTool, u.LastToolTS)
	}
	raw, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"SECRET", "REDIS_PASSWORD", "go test", "Run tests", "toolu_01", "Grep"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("the written snapshot holds %q: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), `"last_tool":"Bash"`) || !strings.Contains(string(raw), `"last_tool_ts":`) {
		t.Errorf("snapshot JSON lacks last_tool fields: %s", raw)
	}
	// additive and omitempty: a snapshot without a tool writes neither field
	none, _ := json.Marshal(bus.UsageSnapshot{Model: "m", TS: 1})
	if strings.Contains(string(none), "last_tool") {
		t.Errorf("an empty tool is written: %s", none)
	}
}
