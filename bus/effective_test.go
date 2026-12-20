package bus

import "testing"

func TestEffectiveStateReadsAStuckFlipAsIdle(t *testing.T) {
	const min = int64(60_000)
	now := int64(1_000_000_000)
	flipped := AgentSnapshot{State: "working", Auto: AutoTurn, TS: now - 60*min}
	ready := &Observation{At: now - 5_000, Since: now - 3*min, State: "idle"}
	if st, since := EffectiveState(flipped, ready, now, 2*min); st != "idle" || since != now-3*min {
		t.Fatalf("a flip, ready for 3 min: %s since %d", st, since)
	}
	// The since is bounded below by the flip's ts (reviewer-codex).
	recent := flipped
	recent.TS = now - 2*min - 30_000
	old := &Observation{At: now - 5_000, Since: now - 30*min, State: "idle"}
	if st, since := EffectiveState(recent, old, now, 2*min); st != "idle" || since != recent.TS {
		t.Fatalf("bounded by the flip: %s since %d (ts %d)", st, since, recent.TS)
	}
	cases := []struct {
		name string
		snap AgentSnapshot
		obs  *Observation
	}{
		{"declared working", AgentSnapshot{State: "working", TS: now - 60*min}, ready},
		{"under the threshold", flipped, &Observation{At: now - 5_000, Since: now - min, State: "idle"}},
		{"stale observation", flipped, &Observation{At: now - ObservedTTL - 1, Since: now - 30*min, State: "idle"}},
		{"busy", flipped, &Observation{At: now - 5_000, Since: now - 30*min, Busy: true, State: "working"}},
		{"blocked", flipped, &Observation{At: now - 5_000, Since: now - 30*min, State: "blocked"}},
		// Readiness must be proved: an uninspected client reads unknown (reviewer-codex).
		{"unknown", flipped, &Observation{At: now - 5_000, Since: now - 30*min, State: "unknown"}},
		{"no state", flipped, &Observation{At: now - 5_000, Since: now - 30*min}},
		{"no observation", flipped, nil},
		{"0 = off", flipped, ready},
	}
	for _, c := range cases {
		after := 2 * min
		if c.name == "0 = off" {
			after = 0
		}
		if st, since := EffectiveState(c.snap, c.obs, now, after); st != "working" || since != c.snap.TS {
			t.Errorf("%s: %s since %d", c.name, st, since)
		}
	}
}

// nsw-api-error: a Claude Code agent whose turn ended without its end hook
// (an interrupt, a lost StopFailure) after it declared working keeps a
// declared working with Auto empty. Its client ready for turn_stale_after
// reads idle, as a stuck flip does, only when this process's hooks are
// proved to run (its SessionStart hook proved the session: IdentSessionAt,
// reset with a new process). Grok (whose hooks may not be installed: a
// schema-1 manifest, an untrusted folder, a failed write; reviewer-codex
// r1), Codex and the rest keep their declared working (no-silent-wait §6 D3).
func TestEffectiveStateReadsAHookProvedDeclaredWorkingAsIdle(t *testing.T) {
	const min = int64(60_000)
	now := int64(1_000_000_000)
	ready := &Observation{At: now - 5_000, Since: now - 3*min, State: "idle"}
	declared := AgentSnapshot{State: "working", TS: now - 60*min, Client: "claude-code", IdentSessionAt: 1}
	if st, since := EffectiveState(declared, ready, now, 2*min); st != "idle" || since != now-3*min {
		t.Errorf("declared working, ready for 3 min: %s since %d", st, since)
	}
	done := &Observation{At: now - 5_000, Since: now - 3*min, State: "done"}
	if st, _ := EffectiveState(declared, done, now, 2*min); st != "idle" {
		t.Errorf("declared working, host done for 3 min: %s", st)
	}
	// Bounded below by the declaration's time.
	recent := declared
	recent.TS = now - 2*min - 30_000
	old := &Observation{At: now - 5_000, Since: now - 30*min, State: "idle"}
	if st, since := EffectiveState(recent, old, now, 2*min); st != "idle" || since != recent.TS {
		t.Errorf("bounded by the declaration: %s since %d (ts %d)", st, since, recent.TS)
	}
	for _, c := range []struct {
		name  string
		obs   *Observation
		after int64
	}{
		{"under the threshold", &Observation{At: now - 5_000, Since: now - min, State: "idle"}, 2 * min},
		{"stale observation", &Observation{At: now - ObservedTTL - 1, Since: now - 30*min, State: "idle"}, 2 * min},
		{"busy", &Observation{At: now - 5_000, Since: now - 30*min, Busy: true, State: "idle"}, 2 * min},
		{"working on screen", &Observation{At: now - 5_000, Since: now - 30*min, State: "working"}, 2 * min},
		{"blocked", &Observation{At: now - 5_000, Since: now - 30*min, State: "blocked"}, 2 * min},
		{"unknown", &Observation{At: now - 5_000, Since: now - 30*min, State: "unknown"}, 2 * min},
		{"no since", &Observation{At: now - 5_000, State: "idle"}, 2 * min},
		{"no observation", nil, 2 * min},
		{"0 = off", ready, 0},
	} {
		if st, since := EffectiveState(declared, c.obs, now, c.after); st != "working" || since != declared.TS {
			t.Errorf("%s: %s since %d", c.name, st, since)
		}
	}
	// Only working is read: a declared blocked, waiting, done or idle is the agent's word.
	for _, s := range []string{"blocked", "waiting", "done", "idle"} {
		snap := declared
		snap.State = s
		if st, since := EffectiveState(snap, ready, now, 2*min); st != s || since != snap.TS {
			t.Errorf("declared %s: %s since %d", s, st, since)
		}
	}
	// No proof that this process's hooks run, or a client whose hooks are
	// not proved by it: the declared working stands.
	for _, c := range []struct {
		name string
		snap AgentSnapshot
	}{
		{"claude-code, session not proved", AgentSnapshot{State: "working", TS: now - 60*min, Client: "claude-code"}},
		{"grok, no-hook launch possible", AgentSnapshot{State: "working", TS: now - 60*min, Client: "grok", IdentSessionAt: 1}},
		{"codex", AgentSnapshot{State: "working", TS: now - 60*min, Client: "codex", IdentSessionAt: 1}},
		{"kimi-cli", AgentSnapshot{State: "working", TS: now - 60*min, Client: "kimi-cli", IdentSessionAt: 1}},
		{"agy", AgentSnapshot{State: "working", TS: now - 60*min, Client: "agy", IdentSessionAt: 1}},
		{"no client", AgentSnapshot{State: "working", TS: now - 60*min, IdentSessionAt: 1}},
		{"case differs", AgentSnapshot{State: "working", TS: now - 60*min, Client: "Claude-Code", IdentSessionAt: 1}},
	} {
		if st, since := EffectiveState(c.snap, ready, now, 2*min); st != "working" || since != c.snap.TS {
			t.Errorf("%s: %s since %d", c.name, st, since)
		}
	}
}
