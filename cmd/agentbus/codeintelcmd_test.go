package main

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/dispatch"
)

// code-intel watch's words: the backend's argv after -- is never read as
// flags; a usage error is 2; a relay not alive starts nothing (1); the
// backend's exit code comes back.
func TestRunCodeIntelWatch(t *testing.T) {
	for _, args := range [][]string{
		nil, {"mcp"}, {"watch"}, {"watch", "--parent"}, {"watch", "--parent", "1:2"},
		{"watch", "--parent", "1:2", "--"}, {"watch", "--parent", "x", "--", "true"},
		{"watch", "--bogus", "1", "--", "true"}, {"watch", "--", "true"},
	} {
		var e bytes.Buffer
		if code := runCodeIntel(args, &e); code != 2 || !strings.Contains(e.String(), "usage: agentbus code-intel watch") {
			t.Errorf("%q: %d %q", args, code, e.String())
		}
	}
	self, err := dispatch.ProcStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	parent := strconv.Itoa(os.Getpid()) + ":" + strconv.FormatUint(self, 10)
	var e bytes.Buffer
	if code := runCodeIntel([]string{"watch", "--parent", parent, "--", "sh", "-c", "exit 5", "--parent", "x"}, &e); code != 5 {
		t.Fatalf("backend exit: %d %q", code, e.String())
	}
	stale := strconv.Itoa(os.Getpid()) + ":" + strconv.FormatUint(self+1, 10)
	e.Reset()
	if code := runCodeIntel([]string{"watch", "--parent", stale, "--", "true"}, &e); code != 1 || !strings.Contains(e.String(), "the relay is gone") {
		t.Fatalf("relay gone: %d %q", code, e.String())
	}
}
