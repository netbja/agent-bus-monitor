package main

import (
	"strings"
	"testing"
)

// code-intel's help says what runs today: the relay's backends are pinned
// language servers (gopls), not "no backend yet" (code-intel §3, §5).
func TestCodeIntelHelpNamesItsBackends(t *testing.T) {
	for _, c := range commands {
		if c.Name != "code-intel" {
			continue
		}
		if strings.Contains(c.Summary, "no backend yet") || !strings.Contains(c.Summary, "gopls") || !strings.Contains(c.Summary, "code_intel.idle_stop") {
			t.Fatalf("code-intel's summary: %q", c.Summary)
		}
		return
	}
	t.Fatal("no code-intel command")
}
