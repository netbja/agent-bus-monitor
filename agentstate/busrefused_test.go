package agentstate

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// codex-sandbox-network part 2 (§4): the CLI's bus-refused marker among the
// screen's last lines is a refusal, whatever the client; one scrolled away
// is over.
func TestBusRefusedOn(t *testing.T) {
	marker := "\x1b[2m  └ " + bus.BusRefusedMarker + "\x1b[0m"
	screen := []string{"• Ran agentbus verdict coder approve", "  └ error: Redis connection failed: dial unix /tmp/r.sock:", "    connect: operation not permitted", marker, "", "› \x1b[2mAsk Codex"}
	if !BusRefusedOn(strings.Join(screen, "\n")) {
		t.Fatal("the marker on the last lines is not read")
	}
	var later []string
	for i := 0; i < 20; i++ {
		later = append(later, "• later output line")
	}
	if BusRefusedOn(strings.Join(append(screen, later...), "\n")) {
		t.Fatal("a marker scrolled away still reads as a refusal")
	}
	if BusRefusedOn("error: Redis connection failed: connection refused\n› ") {
		t.Fatal("a broker that is down reads as a refusal")
	}
}
