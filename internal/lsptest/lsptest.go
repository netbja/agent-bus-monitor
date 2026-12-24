// Package lsptest is a fake language server for the code-intel relay's tests
// (code-intel §3.1, step 1i): a test binary calls Main in a helper mode, and
// it speaks LSP on its stdio, Content-Length framed, as a server would.
//
// Its environment drives it:
//   - LSPTEST_LOG: a file each message it receives is appended to, one JSON
//     line {"method", "params"}, or {"reply", "result", "error"} for a reply
//     to one of its own requests;
//   - LSPTEST_ANSWERS: a JSON file {method: result} read at each request; a
//     result {"$error": "msg"} answers that error; a method it does not hold
//     gets the default below;
//   - LSPTEST_CAPS: the capabilities initialize answers, JSON, in place of
//     every provider;
//   - LSPTEST_PIDS: a file its pid is written to at start;
//   - LSPTEST_SILENT: it never answers; LSPTEST_STAY: deaf to its stdin's end;
//   - LSPTEST_HOLD: a file; initialize is answered once it exists;
//   - LSPTEST_SEND: a folder; each <name>.json in it is sent as one message, in
//     the order of the names, and removed once sent, from the start on;
//   - LSPTEST_FLOOD=<n>: n notifications after each workspace/symbol answer
//     (every <k>th a request with LSPTEST_FLOOD_REQUESTS=<k>), nothing read
//     meanwhile, then LSPTEST_LOG.flooded.
//
// workspace/symbol's query picks a behaviour: "die" exits, "hang" never
// answers, "ask" first sends the server requests of §3.1's table and waits
// for each reply, "big" answers in a frame past 16 MiB. Its default answer is one
// symbol whose container says "pid=<pid>,toolchain=<GOTOOLCHAIN>,dir=<cwd>".
package lsptest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var outMu sync.Mutex

func write(v any) {
	b, _ := json.Marshal(v)
	outMu.Lock()
	defer outMu.Unlock()
	fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
}

func logLine(v any) {
	f := os.Getenv("LSPTEST_LOG")
	if f == "" {
		return
	}
	b, _ := json.Marshal(v)
	fh, err := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fh.Write(append(b, '\n'))
	fh.Close()
}

// read is one frame's body.
func read(br *bufio.Reader) ([]byte, error) {
	n := -1
	for {
		l, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		l = strings.TrimRight(l, "\r\n")
		if l == "" {
			break
		}
		if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
			n, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	b := make([]byte, n)
	_, err := io.ReadFull(br, b)
	return b, err
}

type msg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

var root string // the initialize's rootUri

func answers() map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	if f := os.Getenv("LSPTEST_ANSWERS"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			json.Unmarshal(b, &m)
		}
	}
	return m
}

func reply(id json.RawMessage, result any) {
	write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// Main serves until its stdin ends.
func Main() {
	if f := os.Getenv("LSPTEST_PIDS"); f != "" {
		os.WriteFile(f+".tmp", []byte(fmt.Sprint(os.Getpid())), 0o644)
		os.Rename(f+".tmp", f)
	}
	if d := os.Getenv("LSPTEST_SEND"); d != "" {
		go sendFiles(d)
	}
	br := bufio.NewReader(os.Stdin)
	for {
		body, err := read(br)
		if err != nil {
			if os.Getenv("LSPTEST_STAY") != "" {
				select {}
			}
			os.Exit(0)
		}
		var m msg
		if json.Unmarshal(body, &m) != nil {
			continue
		}
		if m.Method == "" {
			logLine(map[string]any{"reply": m.ID, "result": m.Result, "error": m.Error})
			continue
		}
		logLine(map[string]any{"method": m.Method, "params": m.Params})
		if len(m.ID) == 0 || os.Getenv("LSPTEST_SILENT") != "" {
			if m.Method == "exit" {
				os.Exit(0)
			}
			continue
		}
		handle(br, m)
	}
}

func sendFiles(dir string) {
	for ; ; time.Sleep(5 * time.Millisecond) {
		files, _ := filepath.Glob(filepath.Join(dir, "*.json")) // sorted
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			outMu.Lock()
			fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
			outMu.Unlock()
			os.Remove(f)
		}
	}
}

func handle(br *bufio.Reader, m msg) {
	for hold := os.Getenv("LSPTEST_HOLD"); m.Method == "initialize" && hold != ""; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(hold); err == nil {
			break
		}
	}
	if a, ok := answers()[m.Method]; ok {
		var e struct {
			Err string `json:"$error"`
		}
		if json.Unmarshal(a, &e) == nil && e.Err != "" {
			write(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32603, "message": e.Err}})
			return
		}
		reply(m.ID, a)
		return
	}
	switch m.Method {
	case "initialize":
		var p struct {
			RootURI string `json:"rootUri"`
		}
		json.Unmarshal(m.Params, &p)
		root = p.RootURI
		caps := json.RawMessage(`{"renameProvider":{"prepareProvider":true},"callHierarchyProvider":true,"implementationProvider":true,` +
			`"documentSymbolProvider":true,"workspaceSymbolProvider":true,"definitionProvider":true,"referencesProvider":true}`)
		if c := os.Getenv("LSPTEST_CAPS"); c != "" {
			caps = json.RawMessage(c)
		}
		reply(m.ID, map[string]any{"capabilities": caps, "serverInfo": map[string]any{"name": "lsptest"}})
	case "shutdown":
		reply(m.ID, nil)
	case "workspace/symbol":
		var p struct {
			Query string `json:"query"`
		}
		json.Unmarshal(m.Params, &p)
		switch p.Query {
		case "die":
			os.Exit(0)
		case "hang":
			return
		case "big": // a whole answer, one byte past 16 MiB
			head := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":[],"pad":"`, m.ID)
			pad := strings.Repeat("x", 16<<20+1-len(head)-2)
			outMu.Lock()
			fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s%s\"}", 16<<20+1, head, pad)
			outMu.Unlock()
			return
		case "ask":
			ask(br)
		}
		wd, _ := os.Getwd()
		u, _ := url.Parse(root)
		reply(m.ID, []any{map[string]any{"name": "pid", "kind": 12,
			"containerName": fmt.Sprintf("pid=%d,toolchain=%s,dir=%s", os.Getpid(), os.Getenv("GOTOOLCHAIN"), wd),
			"location":      map[string]any{"uri": (&url.URL{Scheme: "file", Path: filepath.Join(u.Path, "go.mod")}).String(), "range": map[string]any{"start": map[string]int{"line": 0, "character": 0}, "end": map[string]int{"line": 0, "character": 0}}}}})
		flood()
	default:
		reply(m.ID, nil)
	}
}

// ask sends §3.1's server requests, a notification and an answer to an id
// nobody asked, and reads the reply to each request before going on.
func ask(br *bufio.Reader) {
	reqs := []struct {
		method string
		params any
	}{
		{"workspace/applyEdit", map[string]any{"edit": map[string]any{"changes": map[string]any{root + "/go.mod": []any{map[string]any{
			"range": map[string]any{"start": map[string]int{"line": 0, "character": 0}, "end": map[string]int{"line": 0, "character": 0}}, "newText": "applied\n"}}}}}},
		{"workspace/configuration", map[string]any{"items": []any{map[string]any{"section": "gopls"}, map[string]any{}}}},
		{"client/registerCapability", map[string]any{"registrations": []any{}}},
		{"client/unregisterCapability", map[string]any{"unregisterations": []any{}}},
		{"window/workDoneProgress/create", map[string]any{"token": "t"}},
		{"window/showMessageRequest", map[string]any{"type": 1, "message": "pick", "actions": []any{map[string]any{"title": "a"}}}},
		{"x/unknown", map[string]any{}},
	}
	write(map[string]any{"jsonrpc": "2.0", "method": "window/logMessage", "params": map[string]any{"type": 3, "message": "hello"}})
	write(map[string]any{"jsonrpc": "2.0", "id": 999, "result": "stray"})
	for i, r := range reqs {
		write(map[string]any{"jsonrpc": "2.0", "id": fmt.Sprint("s", i), "method": r.method, "params": r.params})
		body, err := read(br)
		if err != nil {
			os.Exit(5)
		}
		var m msg
		json.Unmarshal(body, &m)
		logLine(map[string]any{"reply": m.ID, "request": r.method, "result": m.Result, "error": m.Error})
	}
}

func flood() {
	n, _ := strconv.Atoi(os.Getenv("LSPTEST_FLOOD"))
	every, _ := strconv.Atoi(os.Getenv("LSPTEST_FLOOD_REQUESTS"))
	for i := 0; i < n; i++ {
		m := map[string]any{"jsonrpc": "2.0", "method": "window/logMessage", "params": map[string]any{"type": 3, "message": fmt.Sprint(i)}}
		if every > 0 && i%every == 0 {
			m["id"] = fmt.Sprint("r", i)
		}
		write(m)
	}
	if n > 0 {
		os.WriteFile(os.Getenv("LSPTEST_LOG")+".flooded", nil, 0o644)
	}
}
