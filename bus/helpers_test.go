package bus

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// code-intel §8, step 1e: the relay records its state in {p}:helpers, field
// <agent>, {state, backends, error, at}; at is Redis TIME. Never {p}:agents.
func TestHelpers(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(context.Background(), HelpersKey(b.Project())) })
	if got, err := b.Helpers(ctx); err != nil || len(got) != 0 {
		t.Fatalf("none yet: %+v %v", got, err)
	}
	agents0, _ := b.r.HGetAll(ctx, AgentsKey(b.project)).Result()
	if err := b.WriteHelper(ctx, "coder", HelperRecord{State: HelperOn}); err != nil {
		t.Fatal(err)
	}
	refused := HelperRecord{State: HelperRefused, Error: "code-intel: launch identity not verified: no snapshot of \"foureyes\""}
	if err := b.WriteHelper(ctx, "foureyes", refused); err != nil {
		t.Fatal(err)
	}
	got, err := b.Helpers(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("read %+v %v", got, err)
	}
	c, f := got["coder"], got["foureyes"]
	if c.State != HelperOn || c.At == 0 || c.Error != "" || c.Backends == nil || len(c.Backends) != 0 {
		t.Errorf("coder %+v", c)
	}
	if f.State != HelperRefused || f.Error != refused.Error || f.At == 0 {
		t.Errorf("foureyes %+v", f)
	}
	// at is the server's: a record's own at is ignored.
	if err := b.WriteHelper(ctx, "coder", HelperRecord{State: HelperOff, At: 1}); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.Helpers(ctx); got["coder"].State != HelperOff || got["coder"].At <= 1 {
		t.Errorf("off %+v", got["coder"])
	}
	if agents1, _ := b.r.HGetAll(ctx, AgentsKey(b.project)).Result(); len(agents1) != len(agents0) {
		t.Error("{p}:agents touched")
	}
	be := HelperBackend{Worktree: "/r/.worktrees/x", Branch: "coder/x", Head: strings.Repeat("a", 40), Server: "gopls", PID: 42, Started: 1795945336255}
	if err := b.WriteHelper(ctx, "coder", HelperRecord{State: HelperOn, Backends: []HelperBackend{be}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.Helpers(ctx); len(got["coder"].Backends) != 1 || got["coder"].Backends[0] != be {
		t.Errorf("a backend %+v", got["coder"])
	}
	for name, bad := range map[string]struct {
		agent string
		rec   HelperRecord
	}{
		"agent":        {"Coder!", HelperRecord{State: HelperOn}},
		"state":        {"coder", HelperRecord{State: "maybe"}},
		"error long":   {"coder", HelperRecord{State: HelperRefused, Error: strings.Repeat("x", HelperErrorMax+1)}},
		"error ctrl":   {"coder", HelperRecord{State: HelperRefused, Error: "a\x1b[2Jb"}},
		"worktree rel": {"coder", HelperRecord{State: HelperOn, Backends: []HelperBackend{{Worktree: "x", Head: be.Head, Server: "gopls", PID: 1, Started: 1}}}},
		"head":         {"coder", HelperRecord{State: HelperOn, Backends: []HelperBackend{{Worktree: "/x", Head: "HEAD", Server: "gopls", PID: 1, Started: 1}}}},
		"server":       {"coder", HelperRecord{State: HelperOn, Backends: []HelperBackend{{Worktree: "/x", Head: be.Head, Server: "rm -rf", PID: 1, Started: 1}}}},
		"pid":          {"coder", HelperRecord{State: HelperOn, Backends: []HelperBackend{{Worktree: "/x", Head: be.Head, Server: "gopls", PID: 0, Started: 1}}}},
	} {
		if err := b.WriteHelper(ctx, bad.agent, bad.rec); err == nil {
			t.Errorf("%s: written", name)
		}
	}
	// A field that does not decode is left out, never an error for the rest.
	b.r.HSet(ctx, HelpersKey(b.project), "docs", "not json")
	if got, err := b.Helpers(ctx); err != nil || len(got) != 2 {
		t.Errorf("a corrupt field: %+v %v", got, err)
	}
}

// Agents may write it: the ACL derives from the key kinds.
func TestHelpersKeyKind(t *testing.T) {
	if c, kind := ClassOf("demo", HelpersKey("demo")); c != KeyRuntime || kind != "helpers" {
		t.Fatalf("%v %q", c, kind)
	}
	found := false
	for _, r := range ACLRules(ACLAgent) {
		found = found || r == "~*:helpers"
	}
	if !found {
		t.Fatalf("agents cannot write {p}:helpers: %v", ACLRules(ACLAgent))
	}
}

// code-intel §8, step 4: the record says the memory bound (hard or soft)
// and why a backend did not start (cap, soft, start, identity); any other
// value is refused, through WriteHelper and the relay alike. Both survive
// the TIME stamp, which rewrites only the trailing at.
func TestHelpersMemoryAndReason(t *testing.T) {
	for _, c := range []struct {
		rec HelperRecord
		ok  bool
	}{
		{HelperRecord{State: HelperOn, Memory: HelperMemorySoft}, true},
		{HelperRecord{State: HelperOn, Memory: HelperMemoryHard, Reason: HelperReasonCap, Error: "memory cap reached"}, true},
		{HelperRecord{State: HelperOn, Reason: HelperReasonSoft, Error: "no hard bound"}, true},
		{HelperRecord{State: HelperOn, Reason: HelperReasonStart, Error: "did not start"}, true},
		{HelperRecord{State: HelperRefused, Reason: HelperReasonIdentity, Error: "not verified"}, true},
		{HelperRecord{State: HelperOn, Memory: "medium"}, false},
		{HelperRecord{State: HelperOn, Reason: "tired"}, false},
		{HelperRecord{State: HelperOn, Reason: HelperReasonCap}, false}, // a reason says itself in the error
	} {
		if err := c.rec.valid(); (err == nil) != c.ok {
			t.Errorf("%+v: %v, want ok %v", c.rec, err, c.ok)
		}
	}
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(context.Background(), HelpersKey(b.Project())) })
	in := HelperRecord{State: HelperOn, Memory: HelperMemorySoft, Reason: HelperReasonCap, Error: "memory cap reached (1G + 2G > 2G)"}
	if err := b.WriteHelper(ctx, "coder", in); err != nil {
		t.Fatal(err)
	}
	got, err := b.Helpers(ctx)
	if c := got["coder"]; err != nil || c.Memory != in.Memory || c.Reason != in.Reason || c.Error != in.Error || c.At == 0 {
		t.Fatalf("read back %+v %v", c, err)
	}
}

// Dev-review §E1: a backend's phase is starting, indexing or ready, or
// absent, as a relay from before it writes; any other word is refused, by
// WriteHelper and the relayed write alike, and read as an unreadable record.
func TestHelpersPhase(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	rec := func(phase string) HelperRecord {
		return HelperRecord{State: HelperOn, Backends: []HelperBackend{{Worktree: "/r/x", Head: strings.Repeat("a", 40), Server: "gopls", PID: 42, Started: 5, Phase: phase}}}
	}
	stored := func() string {
		t.Helper()
		raw, err := b.r.HGet(ctx, HelpersKey(b.project), relayOwner).Result()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, phase := range []string{"starting", "indexing", "ready", ""} {
		relayed, _ := json.Marshal(rec(phase))
		for name, write := range map[string]func() error{
			"written": func() error { return b.WriteHelper(ctx, relayOwner, rec(phase)) },
			"relayed": func() error {
				if res := relayOn(t, b, "helpers", map[string]string{"record": string(relayed)}); res.State != RelayApplied {
					return errors.New(res.Text)
				}
				return nil
			},
		} {
			b.r.Del(ctx, HelpersKey(b.project))
			if err := write(); err != nil {
				t.Errorf("%s %q: %v", name, phase, err)
				continue
			}
			got, err := b.Helpers(ctx)
			if h := got[relayOwner]; err != nil || len(h.Backends) != 1 || h.Backends[0].Phase != phase || h.Valid() != nil {
				t.Errorf("%s %q read back %+v %v", name, phase, h, err)
			}
			if raw := stored(); strings.Contains(raw, `"phase"`) != (phase != "") {
				t.Errorf("%s %q stored as %s", name, phase, raw)
			}
		}
	}
	before := stored()
	for _, phase := range []string{"busy", "Ready", " ready", "ready\n", "off"} {
		relayed, _ := json.Marshal(rec(phase))
		if err := b.WriteHelper(ctx, relayOwner, rec(phase)); err == nil || rec(phase).Valid() == nil {
			t.Errorf("%q written", phase)
		}
		if res := relayOn(t, b, "helpers", map[string]string{"record": string(relayed)}); res.State != RelayRefused {
			t.Errorf("%q relayed: %+v", phase, res)
		}
	}
	if after := stored(); after != before {
		t.Errorf("a refused phase changed the record: %s", after)
	}
}
