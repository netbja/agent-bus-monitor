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

// foureyes on codex-sandbox-network-2: the marker counts only as a line of its
// own, behind nothing but a client's output gutter; a screen that merely shows
// its text (a grep, a diff, the operator note, a review) is no refusal.
func TestBusRefusedOnNeedsTheMarkerAsItsOwnLine(t *testing.T) {
	m := bus.BusRefusedMarker
	for name, c := range map[string]struct {
		line string
		want bool
	}{
		"codex gutter":       {"  └ " + m, true},
		"claude gutter":      {"  ⎿  " + m, true},
		"a box line":         {"│ " + m + "  ", true},
		"styled":             {"\x1b[2m    " + m + "\x1b[0m", true},
		"bare":               {m, true},
		"grep output":        {`bus/sandbox.go:17:const BusRefusedMarker = "` + m + `"`, false},
		"a diff line":        {`+const BusRefusedMarker = "` + m + `"`, false},
		"the note, quoted":   {"  `" + m + "`; the dispatcher reads it among the", false},
		"prose around it":    {"the CLI prints " + m + " when refused", false},
		"a prefix of a line": {m + " (see the note)", false},
	} {
		if got := BusRefusedOn("• Ran something\n" + c.line + "\n\n› "); got != c.want {
			t.Errorf("%s: %v, want %v (%q)", name, got, c.want, c.line)
		}
	}
}
