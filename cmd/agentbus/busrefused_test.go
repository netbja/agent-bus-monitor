package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// codex-sandbox-network part 2 (§4): a broker dial a sandbox refused gets the
// fixed marker line, alone on its line, for the dispatcher to read on the
// agent's screen; any other connection failure gets none.
func TestBusRefusedMarkerOnlyOnASandboxRefusal(t *testing.T) {
	var w bytes.Buffer
	printBusRefused(&w, &net.OpError{Op: "dial", Err: os.NewSyscallError("socket", syscall.EPERM)})
	if w.String() != bus.BusRefusedMarker+"\n" {
		t.Fatalf("EPERM: %q", w.String())
	}
	for _, err := range []error{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, errors.New("timeout"), nil} {
		w.Reset()
		if printBusRefused(&w, err); w.Len() != 0 {
			t.Errorf("%v: %q", err, w.String())
		}
	}
	if len(bus.BusRefusedMarker) > 72 {
		t.Errorf("the marker is %d characters: it may wrap in a narrow pane", len(bus.BusRefusedMarker))
	}
}
