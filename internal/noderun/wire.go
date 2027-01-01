// Package noderun runs one capped command on another machine over ssh (spec
// docs/superpowers/specs/2026-12-31-remote-nodes-design.md §4). The host
// takes an exact snapshot of the worktree and sends what the node lacks of
// it; the node (agentbus node serve, on ssh's standard input and output)
// checks it out in a worktree of its own and runs the command under its own
// caps and slots. Nothing comes back but the output and the exit status.
package noderun

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/netbja/agent-bus-monitor/internal/frames"
)

// Proto is the link's version: additive changes only within it. Another one
// is refused in words, never guessed at.
const Proto = 1

// ServeCommand is a key's forced command; ServeLine is what the host asks of
// ssh: the same where a command that ssh runs, which reads no login file,
// does not look in ~/.local/bin. A forced command accepts these two alone.
const (
	ServeCommand = "agentbus node serve"
	ServeLine    = `sh -c 'PATH="$PATH:$HOME/.local/bin" exec agentbus node serve'`
)

// Frame types. In order: both hellos (twice after a probe, which only asks
// what the node is); the node's have; the host's pack, ended by an empty
// frame; the node's ready; the host's run; then out and err from the node,
// signal from the host, and the node's exit. The node may send exit at any time before.
const (
	frameHello  byte = 1
	frameHave   byte = 2
	framePack   byte = 3
	frameRun    byte = 4
	frameOut    byte = 5
	frameErr    byte = 6
	frameSignal byte = 7
	frameExit   byte = 8
	frameReady  byte = 9
)

// hello opens the link from the host, which names where its tree goes; the
// node's answer carries what the node is.
type hello struct {
	Proto  int    `json:"proto"`
	Build  string `json:"build"`
	OS     string `json:"os,omitempty"`
	Arch   string `json:"arch,omitempty"`
	Cores  string `json:"cores,omitempty"`
	Dir    string `json:"dir,omitempty"`    // the node's folder, as the person's configuration gives it
	Format string `json:"format,omitempty"` // the repository's object format
	Repo   string `json:"repo,omitempty"`   // the host and repository's key
	Tree   string `json:"tree,omitempty"`   // the worktree's key
	Node   string `json:"node,omitempty"`   // the node's name on the host, for its messages
	Host   string `json:"host,omitempty"`   // the host's key: whose copies these are

	// Ready: the node says so once it holds the whole pack, and the host
	// sends the run after that word: a link lost before it ran nothing. Both
	// ask for it, as R1's builds know no such frame.
	Ready bool `json:"ready,omitempty"`

	// A probe: the node says what it is and waits for the next hello.
	Probe  bool   `json:"probe,omitempty"`
	Slots  int    `json:"slots,omitempty"`  // the person's number for this node, 0 its own
	Check  bool   `json:"check,omitempty"`  // with its Report
	Copies string `json:"copies,omitempty"` // with this host's copies: "list", or "remove" to remove them first

	// The node's answer to one.
	Most   int     `json:"most,omitempty"` // its slots; 0 is a node that knows no probe
	Free   int     `json:"free,omitempty"`
	Report *Report `json:"report,omitempty"`
	Mine   *Copies `json:"mine,omitempty"`
}

// Report is what agentbus node check shows of a node.
type Report struct {
	Self     string            `json:"self"`  // the agentbus that answers
	Dir      string            `json:"dir"`   // the node's folder
	Tools    map[string]string `json:"tools"` // git, go, redis-server: a path, "" for none
	Cap      string            `json:"cap"`   // how a run's memory is capped there
	Mem      string            `json:"mem"`   // one run's memory cap
	Free     int64             `json:"free"`  // the folder's free disk, in bytes
	GoCache  string            `json:"gocache,omitempty"`
	CacheRAM bool              `json:"cache_ram,omitempty"` // Go's cache is in memory (tmpfs)
	Unix     int64             `json:"unix"`                // its clock, in seconds
}

// Copies are one host's repositories on a node.
type Copies struct {
	Dir   string `json:"dir"`
	Repos int    `json:"repos"`
	Busy  int    `json:"busy,omitempty"` // in use, so not removed
	Bytes int64  `json:"bytes"`
}

// have lists the snapshots the node holds.
type have struct {
	Snapshots []string `json:"snapshots"`
}

// Ask is the run asked of the node. Mem, Time and CPU are the host's caps, ""
// for none: the node keeps the smaller of each and its own.
type Ask struct {
	Snapshot   string            `json:"snapshot"`
	Prefix     string            `json:"prefix,omitempty"` // the folder in the tree, "" its top
	Argv       []string          `json:"argv"`
	Mem        string            `json:"mem,omitempty"`
	Time       string            `json:"time,omitempty"`
	CPU        int               `json:"cpu,omitempty"`
	TestBroker bool              `json:"test_broker,omitempty"`
	Slots      int               `json:"slots,omitempty"`   // as a probe's
	NoWait     bool              `json:"no_wait,omitempty"` // no free slot: refused at once
	Env        map[string]string `json:"env,omitempty"`
}

type signalFrame struct {
	Signal int `json:"signal"`
}

// exit ends the link. With Refused the command did not run.
type exit struct {
	Code    int    `json:"code"`
	Refused string `json:"refused,omitempty"`
	Waited  int64  `json:"waited_ms,omitempty"`
	Changed int    `json:"changed,omitempty"` // tracked files the command changed on the node
	Go      string `json:"go,omitempty"`
}

// sender writes frames from several goroutines.
type sender struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *sender) raw(typ byte, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return frames.Write(s.w, typ, b)
}

func (s *sender) json(typ byte, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.raw(typ, b)
}

// stream is an io.Writer of typ's frames.
type stream struct {
	s   *sender
	typ byte
}

func (w stream) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		c := p[:min(len(p), 64<<10)]
		if err := w.s.raw(w.typ, c); err != nil {
			return n, err
		}
		n, p = n+len(c), p[len(c):]
	}
	return n, nil
}

var (
	keyRE  = regexp.MustCompile(`^[0-9a-f]{12}$`)
	oidRE  = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	envRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	nodeRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

func (h hello) check() error {
	switch {
	case !keyRE.MatchString(h.Repo) || !keyRE.MatchString(h.Tree):
		return fmt.Errorf("not a repository's or a worktree's key")
	case h.Format != "sha1" && h.Format != "sha256":
		return fmt.Errorf("unknown object format %q", h.Format)
	case !nodeRE.MatchString(h.Node):
		return fmt.Errorf("not a node's name")
	case h.Host != "" && !keyRE.MatchString(h.Host):
		return fmt.Errorf("not a host's key")
	}
	return nil
}

func (a Ask) check() error {
	if !oidRE.MatchString(a.Snapshot) {
		return fmt.Errorf("not a snapshot")
	}
	if len(a.Argv) == 0 {
		return fmt.Errorf("no command")
	}
	if a.Prefix != "" && !filepath.IsLocal(a.Prefix) {
		return fmt.Errorf("the folder %q is out of the tree", a.Prefix)
	}
	for k, v := range a.Env {
		if !envRE.MatchString(k) || strings.HasPrefix(k, "AGENT_BUS_") || strings.ContainsRune(v, 0) {
			return fmt.Errorf("the variable %q is not taken", k)
		}
	}
	return nil
}
