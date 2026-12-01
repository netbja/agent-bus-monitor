package main

import (
	"fmt"
	"io"

	"github.com/netbja/agent-bus-monitor/bus"
)

// printBusRefused writes bus.BusRefusedMarker on its own line when err is a
// broker dial a sandbox refused (codex-sandbox-network part 2, spec §4): the
// dispatcher reads it on the agent's screen, the only place it can be seen.
func printBusRefused(w io.Writer, err error) {
	if bus.SandboxRefused(err) {
		fmt.Fprintln(w, bus.BusRefusedMarker)
	}
}
