package main

import (
	"bytes"
	"testing"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
)

// version prints the protocol and the build (its spellings: TestGlobalArgs).
func TestPrintVersion(t *testing.T) {
	var out bytes.Buffer
	printVersion(&out)
	want := "agentbus protocol v" + itoa(bus.ProtocolVersion) + "\nagentbus version " + buildinfo.Version + "\nagentbus build " + holder.BuildID() + "\n"
	if out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}
