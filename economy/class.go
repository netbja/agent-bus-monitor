package economy

import (
	"regexp"
	"strings"
)

// The closed tables of §5.3: a tool result's class is one of these names,
// or "other". No word of a command line outside them is ever kept, so the
// class never carries text an agent chose (a secret as a first word reads
// "Bash:other"). The tables are docs/audits/context-economy/transcript-tools.py's.
var (
	clientTools = set("Bash", "Read", "Edit", "Write", "Grep", "Glob", "Agent", "Skill", "ToolSearch", "WebSearch", "WebFetch", "NotebookEdit")
	shellWords  = set("sed", "grep", "cat", "ls", "wc", "head", "tail", "find", "python3", "for", "cd", "echo", "awk", "sort", "diff", "rg", "jq",
		"mkdir", "cp", "mv", "rm", "test", "printf", "env", "export", "sleep", "tmux", "redis-cli", "curl", "make")
	gitVerbs = set("show", "diff", "fetch", "log", "worktree", "grep", "rev-parse", "add", "commit", "status", "branch", "merge-base", "rebase",
		"stash", "checkout", "switch", "push", "pull", "ls-files", "blame", "cat-file", "reset", "apply", "merge")
	goVerbs       = set("test", "build", "vet", "run", "install", "list", "fmt", "mod")
	agentbusVerbs = set("status", "report", "reports", "background", "handoff", "park", "checkback", "cmd", "reply", "notify", "thread", "ask",
		"asks", "answer", "listen", "subscribe", "history", "challenge", "verdict", "verdicts", "gate", "audit", "summary", "board", "request",
		"retro", "init", "plan", "idea", "merge-queue", "merge", "promote", "deliver", "ci", "run", "agents", "pop", "retire", "reload", "swap",
		"swaps", "pane", "bind", "screen", "attach", "pilot", "dispatch", "missions", "mission", "usage", "budget", "tokens", "quota", "models",
		"refresh", "limits", "config", "roles", "health", "mem", "version", "help", "review", "show", "economy")
)

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

var (
	leadCd     = regexp.MustCompile(`^(cd [^;&]+(&&|;)\s*)+`)
	leadExport = regexp.MustCompile(`^(export [^;&]+(&&|;)\s*)+`)
	leadAssign = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*=\S*\s+)+`)
)

// Class is a tool call's class: the client's tool by name, "mcp" for an
// MCP tool, and for a shell call its first command after the leading cd,
// export and VAR= words, from the closed tables (agentbus by its verb, git
// and go by theirs); a chained call counts under its first command.
func Class(tool, command string) string {
	if tool != "Bash" {
		switch {
		case clientTools[tool]:
			return tool
		case strings.HasPrefix(tool, "mcp__"):
			return "mcp"
		}
		return "other"
	}
	c := leadCd.ReplaceAllString(strings.TrimSpace(command), "")
	c = leadExport.ReplaceAllString(c, "")
	c = leadAssign.ReplaceAllString(c, "")
	w := strings.Fields(c)
	if len(w) == 0 {
		return "Bash:other"
	}
	verb := func(table map[string]bool, words []string) string {
		for _, x := range words {
			if table[x] {
				return x
			}
		}
		return "other"
	}
	switch w[0] {
	case "agentbus":
		v := verb(agentbusVerbs, w[1:])
		if v == "run" {
			if verb(set("test"), w) == "test" {
				return "Bash:agentbus run go test"
			}
			return "Bash:agentbus run other"
		}
		return "Bash:agentbus " + v
	case "git":
		if len(w) > 1 && gitVerbs[w[1]] {
			return "Bash:git " + w[1]
		}
		return "Bash:git other"
	case "go":
		if len(w) > 1 && goVerbs[w[1]] {
			return "Bash:go " + w[1]
		}
		return "Bash:go other"
	}
	if shellWords[w[0]] {
		return "Bash:" + w[0]
	}
	return "Bash:other"
}

// busRead maps the classes that read the bus to what they read (§5.1:
// bytes read from the bus are these tool results): "cmd" for the drain,
// thread and show, the report and verdicts streams for their readers.
var busRead = map[string]string{
	"Bash:agentbus subscribe": "cmd",
	"Bash:agentbus thread":    "cmd",
	"Bash:agentbus show":      "cmd",
	"Bash:agentbus reports":   "report",
	"Bash:agentbus verdicts":  "verdicts",
}
