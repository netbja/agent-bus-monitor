package main

import (
	"testing"
	"time"
)

// In autonomous mode no one holds the pilot lease (pilot ""): Now checks
// master, as the master line does (masterName), so a running master raises no
// "master is down" alert, and a gone one still does, owned by master
// (busmon-agy-fixes-1, item 1).
func TestNowMasterDownAutonomous(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	in := nowIn(now)
	in.pilot = ""
	if n := rowCount(nowOf(grouped(in)), "master:down"); n != 0 {
		t.Fatalf("autonomous mode, master running: %d master:down rows, want 0", n)
	}
	in.agents["master"].state = "idle" // the screenshot's: autonomous, master idle 55s
	if n := rowCount(nowOf(grouped(in)), "master:down"); n != 0 {
		t.Fatalf("autonomous mode, master idle: %d master:down rows, want 0", n)
	}
	delete(in.agents, "master")
	r := nowRowOf(t, nowOf(grouped(in)), "master:down")
	if r.Owner != "master" || r.Section != nowAttention {
		t.Fatalf("autonomous mode, master gone: owner %q section %v, want master in Needs attention", r.Owner, r.Section)
	}
}
