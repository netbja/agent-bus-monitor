package codeintel

// The relay as an LSP client (code-intel §3.1, step 1i, the person's Q8 A):
// JSON-RPC 2.0 framed by Content-Length, with no new dependency. The relay
// sends only lspMethods, compiled in; a request the server sends it is
// answered and never acted on: it applies no edit but its own rename's.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// lspMethods is every method the relay sends, requests and notifications:
// §3.1's table and the lifecycle. Nothing else is ever sent, whatever a
// setting or a server says.
var lspMethods = []string{
	"initialize", "initialized", "shutdown", "exit",
	"textDocument/didOpen", "textDocument/didClose", "workspace/didChangeWatchedFiles",
	"workspace/symbol", "textDocument/documentSymbol", "textDocument/definition",
	"textDocument/references", "textDocument/prepareCallHierarchy", "callHierarchy/incomingCalls",
	"textDocument/implementation", "textDocument/prepareRename", "textDocument/rename",
}

// maxHeader bounds one header line of a frame.
const maxHeader = 4 << 10

// readFrame is one message's body: headers to an empty line, then exactly
// Content-Length bytes. A length past maxBackendLine, or none, is an error,
// and so is a header past maxHeader.
func readFrame(br *bufio.Reader) ([]byte, error) {
	length := -1
	for n := 0; ; n++ {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) || len(line) > maxHeader {
			return nil, errors.New("a frame's header is too long")
		}
		if err != nil {
			if n > 0 && errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		h := strings.TrimRight(string(line), "\r\n")
		if h == "" {
			break
		}
		k, v, ok := strings.Cut(h, ":")
		if !ok {
			return nil, fmt.Errorf("a frame's header %q has no colon", h)
		}
		if textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(k)) == "Content-Length" {
			l, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || l < 0 {
				return nil, fmt.Errorf("a frame's Content-Length %q", v)
			}
			length = l
		}
		if n > 32 {
			return nil, errors.New("a frame has too many headers")
		}
	}
	if length < 0 {
		return nil, errors.New("a frame without Content-Length")
	}
	if length > maxBackendLine {
		return nil, fmt.Errorf("a frame of %d bytes, past the %d limit", length, maxBackendLine)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(br, body); err != nil {
		return nil, io.ErrUnexpectedEOF
	}
	return body, nil
}

// writeFrame writes one message, in one write.
func writeFrame(w io.Writer, body []byte) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(body))
	buf.Write(body)
	_, err := w.Write(buf.Bytes())
	return err
}

// serverReply is the relay's reply to a request the server sent (§3.1): what a
// server needs to go on, never an action.
func serverReply(id json.RawMessage, method string, params json.RawMessage) map[string]any {
	ok := func(v any) map[string]any { return map[string]any{"jsonrpc": "2.0", "id": id, "result": v} }
	switch method {
	case "workspace/applyEdit":
		return ok(map[string]any{"applied": false, "failureReason": "code-intel applies only its own rename"})
	case "workspace/configuration":
		var p struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(params, &p)
		return ok(make([]any, len(p.Items)))
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create", "window/showMessageRequest":
		return ok(nil)
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{-32601, "method not found"}}
}

// message is one message from the server: an answer (no method), a request of
// its own, or a notification (a method, no id).
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// progressOf reads a $/progress of the server's work (dev-review §E1): its
// token, a text or a number, and begin, report or end. ok false: any other
// notification, a partial result's progress included.
func progressOf(m message) (token any, kind string, ok bool) {
	if m.Method != "$/progress" {
		return nil, "", false
	}
	var p struct {
		Token any `json:"token"`
		Value struct {
			Kind string `json:"kind"`
		} `json:"value"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return nil, "", false
	}
	switch p.Token.(type) {
	case string, float64:
		return p.Token, p.Value.Kind, true
	}
	return nil, "", false
}

// serverCaps is what the server's initialize answer offers, of what the
// relay uses.
type serverCaps struct {
	Rename, PrepareRename, CallHierarchy, Implementation, DocumentSymbol, WorkspaceSymbol bool
}

// provided reads one capability: true, or an options object.
func provided(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "false" && s != "null"
}

func parseCaps(raw json.RawMessage) serverCaps {
	var r struct {
		Capabilities struct {
			Rename          json.RawMessage `json:"renameProvider"`
			CallHierarchy   json.RawMessage `json:"callHierarchyProvider"`
			Implementation  json.RawMessage `json:"implementationProvider"`
			DocumentSymbol  json.RawMessage `json:"documentSymbolProvider"`
			WorkspaceSymbol json.RawMessage `json:"workspaceSymbolProvider"`
		} `json:"capabilities"`
	}
	_ = json.Unmarshal(raw, &r)
	c := r.Capabilities
	var prep struct {
		PrepareProvider bool `json:"prepareProvider"`
	}
	_ = json.Unmarshal(c.Rename, &prep)
	return serverCaps{
		Rename: provided(c.Rename), PrepareRename: prep.PrepareProvider,
		CallHierarchy: provided(c.CallHierarchy), Implementation: provided(c.Implementation),
		DocumentSymbol: provided(c.DocumentSymbol), WorkspaceSymbol: provided(c.WorkspaceSymbol),
	}
}

// fileURI is path as a file:// URI.
func fileURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// uriPath is a file:// URI's path; any other URI is an error.
func uriPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.Path == "" || u.Opaque != "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("not a file:// URI: %q", uri)
	}
	return filepath.FromSlash(u.Path), nil
}

// clientCaps are the capabilities the relay declares: only what its methods
// use, applyEdit false, UTF-16 positions, no dynamic file watching (§3.1);
// its progress, which says when it indexes (dev-review §E1).
var clientCaps = map[string]any{
	"general": map[string]any{"positionEncodings": []string{"utf-16"}},
	"workspace": map[string]any{
		"applyEdit":             false,
		"workspaceEdit":         map[string]any{"documentChanges": true},
		"didChangeWatchedFiles": map[string]any{"dynamicRegistration": false},
		"symbol":                map[string]any{"dynamicRegistration": false},
		"workspaceFolders":      true,
		"configuration":         false,
	},
	"textDocument": map[string]any{
		"synchronization": map[string]any{"dynamicRegistration": false},
		"definition":      map[string]any{"linkSupport": true},
		"references":      map[string]any{},
		"implementation":  map[string]any{"linkSupport": true},
		"documentSymbol":  map[string]any{"hierarchicalDocumentSymbolSupport": true},
		"callHierarchy":   map[string]any{},
		"rename":          map[string]any{"prepareSupport": true},
	},
	"window": map[string]any{"workDoneProgress": true},
}

// handshake is §3.1's initialize, then initialized.
func (b *backend) handshake(ctx context.Context, w Worktree) error {
	b.call.Lock()
	defer b.call.Unlock()
	root := fileURI(w.Path)
	raw, err := b.request(ctx, "initialize", map[string]any{
		"processId":        os.Getpid(),
		"clientInfo":       map[string]any{"name": "agentbus-code-intel", "version": "1"},
		"rootUri":          root,
		"workspaceFolders": []any{map[string]any{"uri": root, "name": filepath.Base(w.Path)}},
		"capabilities":     clientCaps,
	})
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	b.caps = parseCaps(raw)
	if err := b.notify("initialized", map[string]any{}); err != nil {
		return err
	}
	b.stand(func() { b.up = true })
	return nil
}

// shutdownWait bounds the polite end before stop's signals.
var shutdownWait = time.Second

// shutdown sends shutdown, then exit, when no call holds the backend, and
// reports whether exit was sent; stop's signals follow either way (§3.1).
func (b *backend) shutdown() bool {
	if !b.alive() || !b.call.TryLock() {
		return false
	}
	defer b.call.Unlock()
	select {
	case <-b.quit:
		return false // already stopping
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	// A server deaf to its stdin: the write ends with ctx, whoever is in it.
	defer context.AfterFunc(ctx, func() { b.in.Close() })()
	if _, err := b.request(ctx, "shutdown", nil); err != nil {
		return false
	}
	return b.notify("exit", nil) == nil
}
