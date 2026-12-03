package codeintel

// The tool mapping (code-intel §3, r11, r12): per backend kind, compiled into
// the relay. A server entry names its kind; its markers and argv may come
// from code_intel.servers, its tools never do, so no setting can map a relay
// tool to edit_file or any other unlisted backend tool. The relay builds the
// backend's arguments itself from the checked call; it never forwards the
// agent's arguments as they came.

import (
	"fmt"
	"strings"
)

// Form is how a call names its symbol (§3).
type Form int

const (
	FormQuery    Form = iota + 1 // a search query
	FormSymbol                   // a name: Foo, T.M, lib.Bar
	FormPosition                 // a line and a column, from 1
)

// Call is one relay call's checked arguments: File is the path argument
// resolved (absolute, symlinks resolved, in its worktree, §4); a nil field
// was not given.
type Call struct {
	File    string
	Query   *string
	Symbol  *string
	Line    *int
	Column  *int
	NewName *string
}

// mapping is one relay tool on one backend kind: the backend tool, the form
// it takes, and its arguments built from the call.
type mapping struct {
	Tool string
	Form Form
	Args func(Call) map[string]any
}

// kind is one backend kind's tools, and a hint for a relay tool it lacks.
type kind struct {
	Tools map[string]mapping
	Hints map[string]string
}

// kinds is §3's per-backend table. gopls v0.24.0 (internal/mcp/mcp.go)
// answers by query and by name only: go_references, its one positional
// tool, is off in headless mode; it has no definition, callers or
// implementations; go_rename_symbol returns a diff (Q8, no rename).
var kinds = map[string]kind{
	"gopls": {
		Tools: map[string]mapping{
			"symbols":    {Tool: "go_search", Form: FormQuery, Args: func(c Call) map[string]any { return map[string]any{"query": *c.Query} }},
			"references": {Tool: "go_symbol_references", Form: FormSymbol, Args: func(c Call) map[string]any { return map[string]any{"file": c.File, "symbol": *c.Symbol} }},
		},
		Hints: map[string]string{
			"definition": "use symbols with the name as query: it names the file that declares each match",
			"callers":    "use references on the function",
		},
	},
}

// DefaultServers is §3's marker table as built: Go only (the other
// languages are step 5).
var DefaultServers = []Server{
	{Name: "gopls", Kind: "gopls", Markers: []string{"go.mod"}, Argv: []string{"gopls", "mcp"}},
}

// backendArgs is the backend tool and its arguments for one call on s, or
// the refusal the agent reads: an unmapped tool, or a form the backend does
// not take, is refused before any backend starts, never guessed (§3).
func backendArgs(s Server, tool string, c Call) (string, map[string]any, error) {
	k, ok := kinds[s.Kind]
	if !ok {
		return "", nil, refusal(fmt.Sprintf("code-intel: the %s backend's kind %q has no tool mapping: use grep and the files", s.Name, s.Kind))
	}
	m, ok := k.Tools[tool]
	if !ok {
		if tool == "rename" { // Q8: a rename only once the relay applies and checks it
			return "", nil, refusal(fmt.Sprintf("the %s backend has no rename: use your editor's tools and git diff", s.Name))
		}
		msg := fmt.Sprintf("the %s backend has no %s: use grep and the files", s.Name, tool)
		if h := k.Hints[tool]; h != "" {
			msg += "; " + h
		}
		return "", nil, refusal(msg)
	}
	switch m.Form {
	case FormQuery:
		if c.Query == nil || strings.TrimSpace(*c.Query) == "" {
			return "", nil, refusal(fmt.Sprintf("the %s backend needs a query: use grep", s.Name))
		}
	case FormSymbol:
		if c.Symbol == nil {
			return "", nil, refusal(fmt.Sprintf("the %s backend's %s takes a symbol: give symbol (Foo, T.M, lib.Bar)", s.Name, tool))
		}
	case FormPosition:
		if c.Line == nil || c.Column == nil {
			return "", nil, refusal(fmt.Sprintf("the %s backend's %s takes a position: give line and column", s.Name, tool))
		}
	default:
		return "", nil, refusal(fmt.Sprintf("code-intel: the %s backend's %s has no form", s.Name, tool))
	}
	return m.Tool, m.Args(c), nil
}
