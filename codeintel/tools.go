package codeintel

// The relay's tools over LSP (code-intel §3.1): each tool sends exactly its
// row of methods, a position is converted from the file on disk before any
// request, a symbol name is resolved by workspace/symbol and never guessed,
// and every location comes back as path:line:column and its line's text.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// Call is one relay call's checked arguments: File is the path argument
// resolved (absolute, symlinks resolved, in its worktree, §4); a nil field
// was not given. Trees is the project's worktrees as the relay read them for
// this call, which a rename's files are checked against (§4's deepest root);
// nil: the worktree alone.
type Call struct {
	File    string
	Query   *string
	Symbol  *string
	Line    *int
	Column  *int
	NewName *string
	Trees   *Trees
}

// DefaultServers is §3's marker table as built: Go only, gopls speaking LSP
// on its stdio (step 1i; the other languages are step 5).
var DefaultServers = []Server{
	{Name: "gopls", Protocol: ProtocolLSP, Markers: []string{"go.mod"}, Argv: []string{"gopls"}},
}

// maxLocations bounds one answer (§3.1).
const maxLocations = 200

// ignoredNote is the first answer's line from each backend (§3.1).
const ignoredNote = "note: files git ignores are not reported to the server; their changes may be seen late"

// query is one call prepared: its file read and its position converted
// before any backend starts.
type query struct {
	tool    string
	call    Call
	file    text // c.File's text, for a call on the file
	at      *pos // the position given, converted
	symbol  string
	newName string
}

// prepare checks a call's form and reads what it needs from disk: a
// position past its line, or a file that is not UTF-8, is refused here,
// with no request sent.
func prepare(tool string, c Call) (*query, error) {
	q := &query{tool: tool, call: c}
	pos := c.Line != nil && c.Column != nil
	switch tool {
	case "symbols":
		if c.Query != nil && strings.TrimSpace(*c.Query) != "" {
			return q, nil
		}
	case "definition", "references":
		if c.Symbol != nil {
			q.symbol = strings.TrimSpace(*c.Symbol)
			if q.symbol == "" || pos {
				return nil, refusal(tool + ": give either line and column, or symbol (Foo, T.M, lib.Bar), not both")
			}
			return q, nil
		}
		if !pos {
			return nil, refusal(tool + ": give either line and column, or symbol (Foo, T.M, lib.Bar), not both")
		}
	case "callers", "implementations":
		if !pos {
			return nil, refusal(tool + ": line and column are required, from 1")
		}
	case "rename":
		if !pos || c.NewName == nil || strings.TrimSpace(*c.NewName) == "" {
			return nil, refusal("rename: line, column and new_name are required")
		}
		q.newName = strings.TrimSpace(*c.NewName)
	default:
		return nil, refusal("unknown tool " + tool)
	}
	t, err := readText(c.File)
	if err != nil {
		return nil, err
	}
	q.file = t
	if pos {
		p, err := t.toLSP(*c.Line, *c.Column)
		if err != nil {
			return nil, refusal(fmt.Sprintf("%s: %v", c.File, err))
		}
		q.at = &p
	}
	return q, nil
}

// session runs one prepared call on b, which the caller holds: the changes
// on disk first, then the tool's methods.
func (p *Pool) session(ctx context.Context, b *backend, s Server, w Worktree, q *query) (result, error) {
	if err := has(s, b.caps, q); err != nil {
		return result{}, err
	}
	note, err := p.report(ctx, b, w)
	if err != nil {
		return result{}, err
	}
	a := &answerer{tree: w.Path, files: map[string]text{}}
	if q.file.data != nil { // read already: the same text the server was given
		a.files[q.call.File] = q.file
	}
	var lines []string
	switch {
	case q.tool == "symbols" && q.at == nil && q.call.Query != nil:
		raw, err := b.request(ctx, "workspace/symbol", map[string]any{"query": strings.TrimSpace(*q.call.Query)})
		if err != nil {
			return result{}, err
		}
		lines = a.symbols(raw, "")
	case q.tool == "symbols":
		err = b.opened(ctx, q.call.File, q.file, func() error {
			raw, err := b.request(ctx, "textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": fileURI(q.call.File)}})
			lines = a.symbols(raw, q.call.File)
			return err
		})
	case q.tool == "rename":
		lines, err = p.rename(ctx, b, s, w, q)
	default:
		file, at, t := q.call.File, q.at, q.file
		if q.symbol != "" {
			m, err := b.resolveSymbol(ctx, a, q.symbol)
			if err != nil {
				return result{}, err
			}
			file, at, t = m.path, &m.at, m.text
		}
		err = b.opened(ctx, file, t, func() error {
			var err error
			lines, err = b.positional(ctx, a, q.tool, file, *at)
			return err
		})
	}
	if err != nil {
		return result{}, err
	}
	if !b.noted {
		b.noted = true
		lines = append(lines, ignoredNote)
	}
	if note != "" {
		lines = append(lines, note)
	}
	return result{Content: []content{{"text", strings.Join(lines, "\n")}}}, nil
}

// has refuses a tool the server did not offer at initialize: it is never
// sent.
func has(s Server, c serverCaps, q *query) error {
	need := map[string]bool{
		"callers": c.CallHierarchy, "implementations": c.Implementation, "rename": c.Rename,
	}
	if q.tool == "symbols" && q.call.Query == nil {
		need["symbols"] = c.DocumentSymbol
	}
	if q.symbol != "" || (q.tool == "symbols" && q.call.Query != nil) {
		need[q.tool] = c.WorkspaceSymbol
	}
	if ok, listed := need[q.tool]; listed && !ok {
		if q.tool == "rename" {
			return refusal(fmt.Sprintf("the %s backend has no rename: use your editor's tools and git diff", s.Name))
		}
		return refusal(fmt.Sprintf("the %s backend has no %s: use grep and the files", s.Name, q.tool))
	}
	return nil
}

// opened runs fn with path open on the server: didOpen with its text from
// disk at version 1, then didClose, fn's error kept first.
func (b *backend) opened(ctx context.Context, path string, t text, fn func() error) error {
	uri := fileURI(path)
	if err := b.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": uri, "languageId": languageID(path), "version": 1, "text": string(t.data),
	}}); err != nil {
		return err
	}
	err := fn()
	if cerr := b.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri}}); err == nil {
		err = cerr
	}
	return err
}

// languageID is LSP's language identifier for path.
func languageID(path string) string {
	switch base := filepath.Base(path); {
	case base == "go.mod":
		return "go.mod"
	case base == "go.sum":
		return "go.sum"
	}
	switch filepath.Ext(path) {
	case ".go":
		return "go"
	case ".py":
		return "python"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "typescriptreact"
	case ".js":
		return "javascript"
	case ".rs":
		return "rust"
	}
	return "plaintext"
}

func docPos(path string, at pos) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": fileURI(path)}, "position": at}
}

// positional is definition, references, callers or implementations at one
// position, as §3.1's table sends them.
func (b *backend) positional(ctx context.Context, a *answerer, tool, path string, at pos) ([]string, error) {
	switch tool {
	case "definition", "implementations":
		method := "textDocument/definition"
		if tool == "implementations" {
			method = "textDocument/implementation"
		}
		raw, err := b.request(ctx, method, docPos(path, at))
		if err != nil {
			return nil, err
		}
		return a.locations(raw), nil
	case "references":
		params := docPos(path, at)
		params["context"] = map[string]any{"includeDeclaration": true}
		raw, err := b.request(ctx, "textDocument/references", params)
		if err != nil {
			return nil, err
		}
		return a.locations(raw), nil
	case "callers":
		raw, err := b.request(ctx, "textDocument/prepareCallHierarchy", docPos(path, at))
		if err != nil {
			return nil, err
		}
		var items []json.RawMessage
		_ = json.Unmarshal(raw, &items)
		var found []loc
		for _, item := range items {
			raw, err := b.request(ctx, "callHierarchy/incomingCalls", map[string]any{"item": item})
			if err != nil {
				return nil, err
			}
			var calls []struct {
				From struct {
					Name string `json:"name"`
					URI  string `json:"uri"`
				} `json:"from"`
				FromRanges []span `json:"fromRanges"`
			}
			_ = json.Unmarshal(raw, &calls)
			for _, c := range calls {
				for _, r := range c.FromRanges {
					found = append(found, loc{label: "in " + c.From.Name, uri: c.From.URI, at: r.Start})
				}
			}
		}
		return a.format(found), nil
	}
	return nil, refusal("unknown tool " + tool)
}

// symbolMatch is one location a name resolved to.
type symbolMatch struct {
	path string
	at   pos
	text text
}

// resolveSymbol is §3.1's symbol convenience: workspace/symbol with the
// name's last part, kept when the name equals it and the container ends with
// the qualifier; exactly one match is used, none or several refused.
func (b *backend) resolveSymbol(ctx context.Context, a *answerer, name string) (symbolMatch, error) {
	last, qual := name, ""
	if i := strings.LastIndex(name, "."); i >= 0 {
		qual, last = name[:i], name[i+1:]
	}
	raw, err := b.request(ctx, "workspace/symbol", map[string]any{"query": last})
	if err != nil {
		return symbolMatch{}, err
	}
	var syms []struct {
		Name      string `json:"name"`
		Container string `json:"containerName"`
		Location  struct {
			URI   string `json:"uri"`
			Range *span  `json:"range"`
		} `json:"location"`
	}
	_ = json.Unmarshal(raw, &syms)
	var matches []loc
	seen := map[string]bool{}
	for _, s := range syms {
		n, c := s.Name, s.Container
		if i := strings.LastIndex(n, "."); i >= 0 { // gopls names a method T.M
			if c == "" {
				c = n[:i]
			} else {
				c = c + "." + n[:i]
			}
			n = n[i+1:]
		}
		if n != last || s.Location.Range == nil {
			continue
		}
		if qual != "" && c != qual && !strings.HasSuffix(c, "."+qual) && !strings.HasSuffix(c, "/"+qual) {
			continue
		}
		l := loc{uri: s.Location.URI, at: s.Location.Range.Start}
		key := fmt.Sprintf("%s:%d:%d", l.uri, l.at.Line, l.at.Character)
		if !seen[key] {
			seen[key] = true
			matches = append(matches, l)
		}
	}
	switch len(matches) {
	case 0:
		return symbolMatch{}, noSymbol("no symbol " + name)
	case 1:
		path, err := uriPath(matches[0].uri)
		if err != nil {
			return symbolMatch{}, refusal(fmt.Sprintf("symbol %s: %v", name, err))
		}
		t, err := readText(path)
		if err != nil {
			return symbolMatch{}, err
		}
		return symbolMatch{path: path, at: matches[0].at, text: t}, nil
	}
	return symbolMatch{}, refusal(fmt.Sprintf("symbol %s matches %d symbols; give line and column for one:\n%s", name, len(matches), strings.Join(a.format(matches), "\n")))
}

// loc is one location of an answer, with a label.
type loc struct {
	label string
	uri   string
	at    pos
}

// answerer formats locations against the files it reads once each.
type answerer struct {
	tree  string
	files map[string]text
}

// file is path's text, read once; the empty text when unreadable.
func (a *answerer) file(path string) (text, bool) {
	if t, ok := a.files[path]; ok {
		return t, t.data != nil
	}
	t, err := readText(path)
	a.files[path] = t
	return t, err == nil
}

// format is each location as path:line:column and its line's text, the
// path relative inside the worktree and absolute outside it; at most
// maxLocations, then how many more.
func (a *answerer) format(locs []loc) []string {
	if len(locs) == 0 {
		return []string{"no results"}
	}
	var out []string
	for i, l := range locs {
		if i == maxLocations {
			out = append(out, fmt.Sprintf("(%d more; narrow the query)", len(locs)-maxLocations))
			break
		}
		path, err := uriPath(l.uri)
		if err != nil {
			out = append(out, fmt.Sprintf("%s:%d:%d", l.uri, l.at.Line+1, l.at.Character+1))
			continue
		}
		shown := path
		if within(path, a.tree) {
			if r, err := filepath.Rel(a.tree, path); err == nil {
				shown = r
			}
		}
		line, col, src := l.at.Line+1, l.at.Character+1, ""
		if t, ok := a.file(path); ok {
			line, col = t.fromLSP(l.at)
			src = strings.TrimSpace(string(t.line(line - 1)))
		}
		s := fmt.Sprintf("%s:%d:%d", shown, line, col)
		if l.label != "" {
			s += "  " + l.label
		}
		if src != "" {
			s += "  " + src
		}
		out = append(out, s)
	}
	return out
}

// locations reads Location, Location[] or LocationLink[] (its target's
// selection), null as none.
func (a *answerer) locations(raw json.RawMessage) []string {
	var many []json.RawMessage
	if json.Unmarshal(raw, &many) != nil {
		many = []json.RawMessage{raw}
	}
	var locs []loc
	for _, m := range many {
		var l struct {
			URI       string `json:"uri"`
			Range     *span  `json:"range"`
			TargetURI string `json:"targetUri"`
			TargetSel *span  `json:"targetSelectionRange"`
		}
		if json.Unmarshal(m, &l) != nil {
			continue
		}
		switch {
		case l.TargetURI != "" && l.TargetSel != nil:
			locs = append(locs, loc{uri: l.TargetURI, at: l.TargetSel.Start})
		case l.URI != "" && l.Range != nil:
			locs = append(locs, loc{uri: l.URI, at: l.Range.Start})
		}
	}
	return a.format(locs)
}

// symbolKinds names LSP's SymbolKind, 1 to 26.
var symbolKinds = []string{"", "file", "module", "namespace", "package", "class", "method", "property", "field",
	"constructor", "enum", "interface", "function", "variable", "constant", "string", "number", "boolean",
	"array", "object", "key", "null", "enum member", "struct", "event", "operator", "type parameter"}

func kindName(k int) string {
	if k > 0 && k < len(symbolKinds) {
		return symbolKinds[k]
	}
	return "symbol"
}

// symbols reads SymbolInformation[], WorkspaceSymbol[] or, for a file
// (path), DocumentSymbol[] flattened, each labelled with its kind and name.
func (a *answerer) symbols(raw json.RawMessage, path string) []string {
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items)
	var locs []loc
	var walk func(m json.RawMessage, container string)
	walk = func(m json.RawMessage, container string) {
		var s struct {
			Name      string `json:"name"`
			Kind      int    `json:"kind"`
			Container string `json:"containerName"`
			Location  *struct {
				URI   string `json:"uri"`
				Range *span  `json:"range"`
			} `json:"location"`
			Selection *span             `json:"selectionRange"`
			Children  []json.RawMessage `json:"children"`
		}
		if json.Unmarshal(m, &s) != nil {
			return
		}
		if s.Container != "" {
			container = s.Container
		}
		label := kindName(s.Kind) + " " + s.Name
		if container != "" {
			label += " in " + container
		}
		switch {
		case s.Location != nil && s.Location.Range != nil:
			locs = append(locs, loc{label: label, uri: s.Location.URI, at: s.Location.Range.Start})
		case s.Location != nil:
			locs = append(locs, loc{label: label, uri: s.Location.URI})
		case s.Selection != nil && path != "":
			locs = append(locs, loc{label: label, uri: fileURI(path), at: s.Selection.Start})
		}
		for _, c := range s.Children {
			walk(c, s.Name)
		}
	}
	for _, m := range items {
		walk(m, "")
	}
	return a.format(locs)
}
