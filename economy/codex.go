package economy

import (
	"bufio"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
)

// codexFunctions are the function calls a rollout records by name (closed:
// anything else is "other").
var codexFunctions = set("wait", "sleep", "request_user_input_async", "write_stdin", "exec_command")

type codexEntry struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type   string          `json:"type"`
		Name   string          `json:"name"`
		CallID string          `json:"call_id"`
		Input  string          `json:"input"`
		Output json.RawMessage `json:"output"`
		Role   string          `json:"role"`
		Info   *struct {
			Total struct {
				Total int64 `json:"total_tokens"`
			} `json:"total_token_usage"`
			Last struct {
				Input  int64 `json:"input_tokens"`
				Cached int64 `json:"cached_input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"last_token_usage"`
		} `json:"info"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"payload"`
}

// ReadCodex reads a Codex rollout (step 1b): each request once, as a
// token_count whose running total moved (a repeated total is the same
// request; its context is the input it read, cached included, as
// tokens.CodexScan counts it); each tool output's size under its call's
// class; each compacted line; each wake (a user message holding the wake
// line). A line that does not parse, and a last line with no newline, are
// skipped. Nothing of an input, an output or a message is kept.
func ReadCodex(r io.Reader) (Log, error) { return new(CodexSession).Read(r) }

// CodexSession reads one session's rollouts in their order: a resumed
// session's next file replays its last total first, so the running total
// is followed across files (tokens.CodexScan's rule).
type CodexSession struct {
	lastTotal int64
	seen      bool
}

// Read reads one rollout of the session, as ReadCodex.
func (c *CodexSession) Read(r io.Reader) (Log, error) {
	var lg Log
	calls := map[string]string{} // call_id → class
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		raw, err := br.ReadBytes('\n')
		if err == io.EOF {
			return lg, nil // a partial last line is the log still being written
		}
		if err != nil {
			return lg, err
		}
		var e codexEntry
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
		p := e.Payload
		switch {
		case e.Type == "compacted":
			lg.Compactions = append(lg.Compactions, at)
		case e.Type == "event_msg" && p.Type == "token_count" && p.Info != nil:
			if c.seen && p.Info.Total.Total == c.lastTotal {
				continue
			}
			c.lastTotal, c.seen = p.Info.Total.Total, true
			l := p.Info.Last
			lg.Requests = append(lg.Requests, Request{At: at, In: max(0, l.Input-l.Cached), Read: l.Cached, Out: l.Output})
		case e.Type == "response_item" && p.Type == "custom_tool_call":
			calls[p.CallID] = codexClass(p.Input)
		case e.Type == "response_item" && p.Type == "function_call":
			calls[p.CallID] = "other"
			if codexFunctions[p.Name] {
				calls[p.CallID] = "Codex:" + p.Name
			}
		case e.Type == "response_item" && (p.Type == "custom_tool_call_output" || p.Type == "function_call_output"):
			class := calls[p.CallID]
			if class == "" {
				class = "other"
			}
			lg.Tools = append(lg.Tools, ToolResult{At: at, Class: class, Bytes: resultBytes(p.Output)})
		case e.Type == "response_item" && p.Type == "message" && p.Role == "user":
			for _, c := range p.Content {
				if isWake(c.Text) {
					lg.Wakes = append(lg.Wakes, at)
					break
				}
			}
		}
	}
}

var (
	codexCall = regexp.MustCompile(`tools\.([A-Za-z0-9_]+)\(`)
	codexCmd  = regexp.MustCompile(`^\(\s*\{\s*"?cmd"?\s*:\s*("(?:[^"\\]|\\.)*")`)
)

// codexClass is an exec call's class, from its first tools.* call: an MCP
// tool is mcp; exec_command's cmd, a quoted string, is classed by the
// shell's closed tables (Class); a known function by name; anything else
// other.
func codexClass(js string) string {
	m := codexCall.FindStringSubmatchIndex(js)
	if m == nil {
		return "other"
	}
	name := js[m[2]:m[3]]
	switch {
	case strings.HasPrefix(name, "mcp__"):
		return "mcp"
	case name == "exec_command":
		var cmd string
		if c := codexCmd.FindStringSubmatch(js[m[1]-1:]); c != nil && json.Unmarshal([]byte(c[1]), &cmd) == nil {
			return Class("Bash", cmd)
		}
		return "Bash:other"
	case codexFunctions[name]:
		return "Codex:" + name
	}
	return "other"
}
