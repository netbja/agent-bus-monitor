package agentstate

import (
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// BusRefusedOn reports the CLI's bus-refused marker (bus.BusRefusedMarker,
// codex-sandbox-network part 2 §4) among the screen's last dialogLines
// non-blank lines, whatever the client: its own words, never a client's
// dialog. A marker scrolled away is over.
func BusRefusedOn(screen string) bool {
	return strings.Contains(bottomLines(screen), bus.BusRefusedMarker)
}
