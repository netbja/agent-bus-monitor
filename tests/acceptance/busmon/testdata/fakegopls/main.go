// Command fakegopls is a language server a test drives by files under
// $HOME/gopls: it keeps what the client says of itself in initialize.json,
// answers initialize once the file answer is there, sends each file of send/ to
// the client in the order of their names, removing it once sent, ends when die
// is there, and answers every other request with nothing found.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var out sync.Mutex

func send(body []byte) {
	out.Lock()
	defer out.Unlock()
	fmt.Printf("Content-Length: %d\r\n\r\n%s", len(body), body)
}

func main() {
	dir := filepath.Join(os.Getenv("HOME"), "gopls")
	in := bufio.NewReader(os.Stdin)
	for {
		n := 0
		for {
			h, err := in.ReadString('\n')
			if err != nil {
				return
			}
			if h = strings.TrimSpace(h); h == "" {
				break
			}
			if v, ok := strings.CutPrefix(h, "Content-Length: "); ok {
				n, _ = strconv.Atoi(v)
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(in, body); err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if json.Unmarshal(body, &m) != nil || m.Method == "" {
			continue // the client's answer to a request of ours
		}
		switch {
		case m.Method == "initialize":
			_ = os.WriteFile(filepath.Join(dir, "initialize.json"), m.Params, 0o600)
			for {
				if _, err := os.Stat(filepath.Join(dir, "answer")); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			send([]byte(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"result":{"capabilities":{"workspaceSymbolProvider":true}}}`))
		case m.Method == "initialized":
			go func() {
				for ; ; time.Sleep(10 * time.Millisecond) {
					if os.Remove(filepath.Join(dir, "die")) == nil {
						os.Exit(1)
					}
					files, _ := filepath.Glob(filepath.Join(dir, "send", "*.json")) // sorted
					for _, f := range files {
						b, err := os.ReadFile(f)
						if err != nil {
							continue
						}
						send(b)
						_ = os.Remove(f)
					}
				}
			}()
		case m.Method == "exit":
			return
		case len(m.ID) > 0:
			send([]byte(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"result":null}`))
		}
	}
}
