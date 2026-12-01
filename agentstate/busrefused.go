package agentstate

import (
	"strings"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
)

// BusRefusedOn reports the CLI's bus-refused marker (bus.BusRefusedMarker,
// codex-sandbox-network part 2 §4) as a line of its own among the screen's
// last dialogLines non-blank lines, whatever the client: behind nothing but
// a client's output gutter (spaces, box drawing such as └ │ ⎿). A screen that
// merely shows the text, in a grep, a diff, a quote or prose, is no refusal
// (foureyes). A marker scrolled away is over.
func BusRefusedOn(screen string) bool {
	for _, l := range strings.Split(bottomLines(screen), "\n") {
		if strings.TrimRightFunc(strings.TrimLeftFunc(l, isGutter), unicode.IsSpace) == bus.BusRefusedMarker {
			return true
		}
	}
	return false
}

// isGutter is a client's output gutter: space, box drawing, ⎿.
func isGutter(r rune) bool {
	return unicode.IsSpace(r) || r >= 0x2500 && r <= 0x257F || r == '⎿'
}
