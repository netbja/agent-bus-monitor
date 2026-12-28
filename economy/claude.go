package economy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/netbja/agent-bus-monitor/tokens"
)

// wakeMark opens the dispatcher's wake line (termhost/line.go): a user text
// holding it in its first 200 bytes is a wake.
const wakeMark = "[agentbus#"

type claudeEntry struct {
	Type        string `json:"type"`
	Subtype     string `json:"subtype"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
}

// ReadClaude reads a Claude Code transcript's main thread (a sidechain line
// is a subagent's, skipped): each request once by its key
// (tokens.ClaudeRequest), each tool result's size under its call's class,
// each compaction and each wake. A line that does not parse, and a last line
// with no newline (a log being written), are skipped. Nothing of a body, a
// result or a command line is kept: sizes, times and classes only.
func ReadClaude(r io.Reader) (Log, error) {
	var lg Log
	seen := map[string]bool{}
	uses := map[string]string{} // tool_use id → class
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		raw, err := br.ReadBytes('\n')
		if err == io.EOF {
			return lg, nil // a partial last line is the log still being written
		}
		if err != nil {
			return lg, err
		}
		var e claudeEntry
		if json.Unmarshal(raw, &e) != nil || e.IsSidechain {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
		switch e.Type {
		case "system":
			if e.Subtype == "compact_boundary" {
				lg.Compactions = append(lg.Compactions, at)
			}
		case "assistant":
			if key, _, u, ok := tokens.ClaudeRequest(raw); ok && !seen[key] {
				seen[key] = true
				lg.Requests = append(lg.Requests, Request{At: at, In: u.In, Write: u.Write, Read: u.Read, Out: u.Out})
			}
			for _, b := range blocks(e.Message.Content) {
				if b.Type == "tool_use" {
					var in struct {
						Command string `json:"command"`
					}
					_ = json.Unmarshal(b.Input, &in)
					if _, again := uses[b.ID]; !again && b.Name == "Bash" {
						lg.Calls = addCall(lg.Calls, at, PipesOf(in.Command))
					}
					uses[b.ID] = Class(b.Name, in.Command)
				}
			}
		case "user":
			var text string
			if json.Unmarshal(e.Message.Content, &text) == nil {
				if isWake(text) {
					lg.Wakes = append(lg.Wakes, at)
				}
				continue
			}
			for _, b := range blocks(e.Message.Content) {
				switch b.Type {
				case "text":
					if isWake(b.Text) {
						lg.Wakes = append(lg.Wakes, at)
					}
				case "tool_result":
					class := uses[b.ToolUseID]
					if class == "" {
						class = "other"
					}
					lg.Tools = append(lg.Tools, ToolResult{At: at, Class: class, Bytes: resultBytes(b.Content)})
				}
			}
		}
	}
}

// addCall adds a shell call when it runs agentbus, or may.
func addCall(calls []BusCall, at time.Time, c BusCall) []BusCall {
	if !c.Bus && !c.Run && !c.NotRead {
		return calls
	}
	c.At = at
	return append(calls, c)
}

func blocks(raw json.RawMessage) []claudeBlock {
	var bs []claudeBlock
	_ = json.Unmarshal(raw, &bs)
	return bs
}

func isWake(text string) bool {
	head := text
	if len(head) > 200 {
		head = head[:200]
	}
	return bytes.Contains([]byte(head), []byte(wakeMark))
}

// resultBytes is a tool result's size: its text, a string or text blocks.
func resultBytes(raw json.RawMessage) int64 {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return int64(len(s))
	}
	var n int64
	for _, b := range blocks(raw) {
		n += int64(len(b.Text))
	}
	return n
}
