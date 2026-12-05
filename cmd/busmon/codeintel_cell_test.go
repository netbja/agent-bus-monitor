package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// code-intel §8, step 4: the Agents row's word and the page's line, from
// the agent's {p}:helpers record: ✓, ✓ soft memory bound, or ✗ and why;
// a live record older than 10 minutes is stale; no record, nothing shown.
func TestCodeIntelLook(t *testing.T) {
	now := shellNow
	at := now.Add(-time.Minute).UnixMilli()
	for _, c := range []struct {
		name      string
		rec       *bus.HelperRecord
		row, page string
		role      Role
	}{
		{"none", nil, "", "", RoleText},
		{"on", &bus.HelperRecord{State: bus.HelperOn, Memory: bus.HelperMemoryHard, At: at}, "code-intel " + GlyphDone, GlyphDone + " serving", RoleMuted},
		{"soft", &bus.HelperRecord{State: bus.HelperOn, Memory: bus.HelperMemorySoft, At: at}, "code-intel " + GlyphDone, GlyphDone + " soft memory bound", RoleMuted},
		{"cap", &bus.HelperRecord{State: bus.HelperOn, Reason: bus.HelperReasonCap, Error: "memory cap reached (9G + 2G > 10G)", At: at}, "code-intel " + GlyphCross, GlyphCross + " cap reached: memory cap reached (9G + 2G > 10G)", RoleAttention},
		{"soft refused", &bus.HelperRecord{State: bus.HelperOn, Reason: bus.HelperReasonSoft, Error: "no hard bound", At: at}, "code-intel " + GlyphCross, GlyphCross + " soft bound not allowed: no hard bound", RoleAttention},
		{"start", &bus.HelperRecord{State: bus.HelperOn, Reason: bus.HelperReasonStart, Error: "gopls did not start", At: at}, "code-intel " + GlyphCross, GlyphCross + " last start failed: gopls did not start", RoleAttention},
		{"identity", &bus.HelperRecord{State: bus.HelperRefused, Reason: bus.HelperReasonIdentity, Error: "launch identity not verified", At: at}, "code-intel " + GlyphCross, GlyphCross + " identity not verified: launch identity not verified", RoleAttention},
		{"refused, older relay", &bus.HelperRecord{State: bus.HelperRefused, Error: "not verified", At: at}, "code-intel " + GlyphCross, GlyphCross + " identity not verified: not verified", RoleAttention},
		{"off", &bus.HelperRecord{State: bus.HelperOff, At: now.Add(-time.Hour).UnixMilli()}, "code-intel " + GlyphCross, GlyphCross + " no relay (it ended 1h ago)", RoleAttention},
		{"stale", &bus.HelperRecord{State: bus.HelperOn, At: now.Add(-10*time.Minute - time.Second).UnixMilli()}, "code-intel " + GlyphCross, GlyphCross + " stale: no word from the relay for 10m", RoleAttention},
		{"fresh at 10m", &bus.HelperRecord{State: bus.HelperOn, At: now.Add(-10 * time.Minute).UnixMilli()}, "code-intel " + GlyphDone, GlyphDone + " serving", RoleMuted},
	} {
		row, page, role := codeIntelLook(c.rec, now)
		if row != c.row || page != c.page || (c.rec != nil && role != c.role) {
			t.Errorf("%s: (%q, %q, %v), want (%q, %q, %v)", c.name, row, page, role, c.row, c.page, c.role)
		}
	}
}

// The agent's page lists each backend: its worktree, branch, head, server
// and age.
func TestCodeIntelBackendLines(t *testing.T) {
	now := shellNow
	rec := &bus.HelperRecord{State: bus.HelperOn, At: now.UnixMilli(), Backends: []bus.HelperBackend{
		{Worktree: "/w/plan-6", Branch: "coder/plan-6", Head: strings.Repeat("ab", 20), Server: "gopls", PID: 7, Started: now.Add(-3 * time.Minute).UnixMilli()},
		{Worktree: "/w/detached", Head: strings.Repeat("c", 40), Server: "gopls", PID: 8, Started: now.Add(-time.Hour).UnixMilli()},
	}}
	got := codeIntelBackends(rec, now)
	want := []string{
		"/w/plan-6 " + GlyphNone + " coder/plan-6 " + GlyphNone + " abababab " + GlyphNone + " gopls " + GlyphNone + " 3m",
		"/w/detached " + GlyphNone + " detached " + GlyphNone + " cccccccc " + GlyphNone + " gopls " + GlyphNone + " 1h",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("backends %q, want %q", got, want)
	}
	// security on code-intel-4: a hostile record's backends are bounded on
	// the page, 16 lines then how many more.
	many := &bus.HelperRecord{State: bus.HelperOn, At: now.UnixMilli()}
	for i := range 20 {
		many.Backends = append(many.Backends, bus.HelperBackend{Worktree: "/w/" + strconv.Itoa(i), Head: strings.Repeat("a", 40), Server: "gopls", PID: i + 1, Started: now.UnixMilli()})
	}
	got = codeIntelBackends(many, now)
	if len(got) != codeIntelBackendLines+1 || !strings.HasPrefix(got[15], "/w/15 ") || got[16] != "and 4 more" {
		t.Errorf("20 backends: %d lines, last %q", len(got), got[len(got)-1])
	}
	many.Backends = many.Backends[:codeIntelBackendLines]
	if got = codeIntelBackends(many, now); len(got) != codeIntelBackendLines || strings.HasPrefix(got[len(got)-1], "and ") {
		t.Errorf("exactly 16: %d lines, last %q", len(got), got[len(got)-1])
	}
	if codeIntelBackends(nil, now) != nil {
		t.Error("no record: backends")
	}
}

// Through the shell: qa (a backend, its last start refused at the cap)
// carries the flag on the Agents row beside held, as every flag does when
// it fits; its page says the reason in full and lists the backend; the
// page of foureyes, whose row has no room, says the soft bound.
func TestCodeIntelOnTheShell(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 200, 60)
	if screen := m.grid().plain(); !strings.Contains(screen, "held "+GlyphNone+" code-intel "+GlyphCross) {
		t.Errorf("qa's row lacks the flag:\n%s", screen)
	}
	m = run(t, m, m.pushAgent("qa"))
	page := m.grid().plain()
	for _, want := range []string{"Code-intel", GlyphCross + " cap reached: memory cap reached (9.0G + 2.0G > 10.0G)", "Backend", "/work/busmon-charm-b " + GlyphNone + " coder/busmon-charm-b " + GlyphNone + " 1a2b3c4d " + GlyphNone + " gopls " + GlyphNone + " 12m"} {
		if !strings.Contains(page, want) {
			t.Errorf("qa's page lacks %q:\n%s", want, page)
		}
	}
	m = fixtureShell(t, 200, 60)
	m = run(t, m, m.pushAgent("foureyes"))
	if page := m.grid().plain(); !strings.Contains(page, GlyphDone+" soft memory bound") {
		t.Errorf("foureyes's page lacks the soft bound:\n%s", page)
	}
}

// The record is the agent's text (an agent writes {p}:helpers; with the ACL
// off, anything does): busmon shows it bounded and stripped of controls,
// a head that is no commit id as ?, and a time in the future as stale.
func TestCodeIntelHostileRecord(t *testing.T) {
	now := shellNow
	evil := "\x1b[31mRED\x1b]8;;http://x\x07link‮⁦\nnext" + strings.Repeat("é", 5000)
	rec := &bus.HelperRecord{State: bus.HelperOn, Reason: bus.HelperReasonStart, Error: evil, At: now.UnixMilli(), Backends: []bus.HelperBackend{
		{Worktree: evil, Branch: evil, Head: "éééééééééé", Server: evil, PID: 1, Started: now.Add(time.Hour).UnixMilli()},
	}}
	_, page, _ := codeIntelLook(rec, now)
	lines := append([]string{page}, codeIntelBackends(rec, now)...)
	for _, l := range lines {
		if strings.ContainsAny(l, "\x1b\x07\n‮⁦") {
			t.Errorf("a control survived: %q", l)
		}
		if w := Width(l); w > 400 {
			t.Errorf("unbounded: %d cells", w)
		}
	}
	if !strings.Contains(lines[1], " ? ") {
		t.Errorf("a head that is no commit id: %q", lines[1])
	}
	if !strings.HasSuffix(lines[1], " 0s") {
		t.Errorf("a start in the future: %q", lines[1])
	}
	future := &bus.HelperRecord{State: bus.HelperOn, At: now.Add(time.Hour).UnixMilli()}
	if row, page, _ := codeIntelLook(future, now); row != "code-intel "+GlyphCross || !strings.HasPrefix(page, GlyphCross+" stale") {
		t.Errorf("a record from the future: %q %q", row, page)
	}
}

// The poll reads {p}:helpers into each agent: a failed read keeps the last
// record (its age says when it was written), a record gone clears it.
func TestPollReadsHelpers(t *testing.T) {
	f := &fakeReader{calls: map[string]int{}, snaps: map[string]bus.AgentSnapshot{"coder": {State: "idle", TS: 1}},
		helpers: map[string]bus.HelperRecord{"coder": {State: bus.HelperOn, Memory: bus.HelperMemorySoft, At: 5}}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	poll := func() {
		for i := 0; i < 5; i++ {
			pollOnce(context.Background(), f, st, i)
		}
	}
	poll()
	if h := st.agents["coder"].helper; h == nil || h.Memory != bus.HelperMemorySoft || h.At != 5 {
		t.Fatalf("read %+v", h)
	}
	f.helpersErr = errors.New("timeout")
	poll()
	if h := st.agents["coder"].helper; h == nil || h.At != 5 {
		t.Fatalf("a failed read dropped the record: %+v", h)
	}
	// foureyes' nit 2 on code-intel-4: a role out of code_intel.roles shows
	// no cell, whatever record its relay left; back in, it shows again.
	f.helpersErr = nil
	st.codeIntelRolesOf = func() map[string]bool { return map[string]bool{"foureyes": true} }
	poll()
	if h := st.agents["coder"].helper; h != nil {
		t.Fatalf("a role out of code_intel.roles kept its cell: %+v", h)
	}
	st.codeIntelRolesOf = func() map[string]bool { return map[string]bool{"coder": true} }
	poll()
	if h := st.agents["coder"].helper; h == nil {
		t.Fatal("a role in code_intel.roles lost its cell")
	}
	st.codeIntelRolesOf = nil
	f.helpersErr, f.helpers = nil, nil
	poll()
	if h := st.agents["coder"].helper; h != nil {
		t.Fatalf("a record gone kept: %+v", h)
	}
}

// reviewer-codex r1: a record bus would refuse never reads healthy. An
// unknown state, reason or memory (a hostile writer, or a newer relay than
// this busmon) shows ✗ unreadable record, and so does a reason with no error.
func TestCodeIntelUnreadableRecord(t *testing.T) {
	now := shellNow
	for name, rec := range map[string]bus.HelperRecord{
		"unknown state":    {State: "unknown", At: now.UnixMilli()},
		"unknown reason":   {State: bus.HelperOn, Reason: "warp", Error: "x", At: now.UnixMilli()},
		"unknown memory":   {State: bus.HelperOn, Memory: "medium", At: now.UnixMilli()},
		"reason, no error": {State: bus.HelperOn, Reason: bus.HelperReasonCap, At: now.UnixMilli()},
		"bad backend":      {State: bus.HelperOn, At: now.UnixMilli(), Backends: []bus.HelperBackend{{Worktree: "relative", Head: strings.Repeat("a", 40), Server: "gopls", PID: 1, Started: 1}}},
	} {
		row, page, role := codeIntelLook(&rec, now)
		if row != "code-intel "+GlyphCross || !strings.HasPrefix(page, GlyphCross+" unreadable record") || role != RoleAttention {
			t.Errorf("%s: (%q, %q, %v)", name, row, page, role)
		}
	}
}

// The roles busmon shows a cell for are the launcher's: code_intel.roles
// from this machine's config.toml, the project's own value first, the
// registry's default with none; read at each call (a role removed shows no
// cell from the next slow poll). wireLocalReaders gives it to the poller.
func TestCodeIntelRolesOf(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return dir
		}
		return ""
	}
	of := localCodeIntelRolesOf("demo", getenv)
	if got := of(); !got["coder"] || !got["coder2"] || !got["foureyes"] || !got["reviewer-codex"] || len(got) != 4 {
		t.Fatalf("no config: %v, want the registry's default", got)
	}
	if err := os.MkdirAll(filepath.Join(dir, "agentbus"), 0o700); err != nil {
		t.Fatal(err)
	}
	conf := "[code_intel]\nroles = [\"foureyes\"]\n\n[project.demo.code_intel]\nroles = [\"coder\", \"qa\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "agentbus", "config.toml"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := of(); !got["coder"] || !got["qa"] || len(got) != 2 {
		t.Fatalf("the project's roles: %v", got)
	}
	if got := localCodeIntelRolesOf("other", getenv)(); !got["foureyes"] || len(got) != 1 {
		t.Fatalf("another project, the machine's roles: %v", got)
	}
	st := &shared{}
	wireLocalReaders(st, "demo", getenv)
	if st.codeIntelRolesOf == nil || !st.codeIntelRolesOf()["qa"] {
		t.Fatal("wireLocalReaders does not give the poller the roles")
	}
}
