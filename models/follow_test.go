package models

import (
	"testing"
	"time"
)

// model-follow §3, step 1: the well-formed id, the family, the split
// (generation, variant, codename), follows, line-newer and the proposal.

func TestWellFormed(t *testing.T) {
	cases := []struct {
		id, accepted string
		want         bool
	}{
		{"gemini-4.1-hydrogen-high", "gemini-4-hydrogen-high", true},
		{"gpt-6.2-astra", "gpt-6-luna", true},
		{"kimi-code/k3", "kimi-code/k3", true},
		{"claude-fable-5-2[1m]", "claude-fable-5-2[1m]", true},
		{"claude-fable-5-3[1m]", "claude-fable-5-2[1m]", true},
		{"claude-fable-5-3[2m]", "claude-fable-5-2[1m]", false},          // another bracket
		{"claude-fable-5-3", "claude-fable-5-2[1m]", false},              // the bracket dropped
		{"gemini-4.1-hydrogen-high[x]", "gemini-4-hydrogen-high", false}, // a bracket a does not carry
		{"gemini-4.1-hydrogen-high-20261210", "gemini-4-hydrogen-high", false},
		{"gemini-4.1-hydrogen-high-2026-12-10", "gemini-4-hydrogen-high", false},
		{"gemini-4.1-hydrogen-high\x1b[31m", "gemini-4-hydrogen-high", false},
		{"gemini-4.1-hydrogen‮high", "gemini-4-hydrogen-high", false},
		{"gemini-4.1-hydrogen-high --flag", "gemini-4-hydrogen-high", false},
		{"Gemini-4.1-hydrogen-high", "gemini-4-hydrogen-high", false},
		{"-gemini-4.1", "gemini-4", false},
		{"", "gemini-4", false},
		{"g123456789012345678901234567890123456789012345678901234567890123", "g1", true},   // 64
		{"g1234567890123456789012345678901234567890123456789012345678901234", "g1", false}, // 65
		{"claude-fable-5-3[abcdefgh]", "claude-fable-5-2[abcdefgh]", true},                 // a bracket of 8
		{"claude-fable-5-3[abcdefghi]", "claude-fable-5-2[abcdefghi]", false},              // of 9
		{"claude-fable-5-3[1M]", "claude-fable-5-2[1M]", false},
		{"claude-fable-5-3[]", "claude-fable-5-2[]", false},
	}
	for _, c := range cases {
		if got := WellFormed(c.id, c.accepted); got != c.want {
			t.Errorf("WellFormed(%q, %q) = %v, want %v", c.id, c.accepted, got, c.want)
		}
	}
}

func TestProviderFamily(t *testing.T) {
	want := map[string]string{"anthropic": "claude", "openai": "gpt", "google": "gemini", "xai": "grok", "moonshot": "kimi"}
	if len(ProviderFamily) != len(want) {
		t.Errorf("ProviderFamily has %d entries, want %d", len(ProviderFamily), len(want))
	}
	for p, f := range want {
		if ProviderFamily[p] != f {
			t.Errorf("ProviderFamily[%s] = %q, want %q", p, ProviderFamily[p], f)
		}
	}
	rows := []struct {
		r    Row
		want string
	}{
		{Row{Provider: "google", ID: "gemini-4-hydrogen-high"}, "gemini"},
		{Row{Provider: "google", ID: "claude-opus-5-5", Family: "anthropic"}, "claude"}, // another maker's row on agy
		{Row{Provider: "google", ID: "gpt-x", Family: "openai"}, "gpt"},
		{Row{Provider: "openai", ID: "gpt-6-luna"}, "gpt"},
		{Row{Provider: "acme", ID: "a-1"}, "acme"},                 // an unknown provider is its own family
		{Row{Provider: "google", ID: "m", Family: "acme"}, "acme"}, // an unknown maker too
	}
	for _, c := range rows {
		if got := FamilyOf(c.r); got != c.want {
			t.Errorf("FamilyOf(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
}

func TestSplitID(t *testing.T) {
	cases := []struct {
		id                string
		prefix, version   string
		gen               int
		variant, codename string
	}{
		{"gemini-4-hydrogen-high", "gemini-", "4", 4, "high", "-hydrogen"},
		{"gemini-4.1-hydrogen-xhigh", "gemini-", "4.1", 4, "xhigh", "-hydrogen"},
		{"gpt-6.2-astra", "gpt-", "6.2", 6, "astra", ""},
		{"grok-4.6", "grok-", "4.6", 4, "", ""},
		{"claude-opus-5-5", "claude-opus-", "5-5", 5, "", ""},
		{"claude-fable-5-2[1m]", "claude-fable-", "5-2", 5, "", ""},
		{"kimi-code/k3.1-pro", "kimi-code/k", "3.1", 3, "pro", ""},
		{"gpt-4o", "gpt-", "4", 4, "o", ""},
		{"grok-4.7-build-fast", "grok-", "4.7", 4, "fast", "-build"},
	}
	for _, c := range cases {
		p, ok := SplitID(c.id)
		if !ok {
			t.Errorf("SplitID(%q) failed", c.id)
			continue
		}
		if p.Prefix != c.prefix || p.Version != c.version || p.Generation != c.gen || p.Variant != c.variant || p.Codename != c.codename {
			t.Errorf("SplitID(%q) = %+v, want %s %s %d %q %q", c.id, p, c.prefix, c.version, c.gen, c.variant, c.codename)
		}
	}
	if _, ok := SplitID("opus"); ok {
		t.Error("SplitID(opus): an id with no version splits")
	}
}

func TestFollowsAndLineNewer(t *testing.T) {
	type cmp struct{ follows, line bool }
	cases := []struct {
		a, c string
		want cmp
	}{
		// model-follow §9
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high", cmp{true, true}},
		{"gemini-4-hydrogen-high", "gemini-4.1-helium-high", cmp{false, true}},
		{"gemini-4-hydrogen-high", "gemini-5-helium-high", cmp{false, true}},
		{"gemini-4-hydrogen-high", "gemini-5-hydrogen-high", cmp{false, true}}, // a new generation never follows
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-low", cmp{false, false}},
		{"gpt-6-luna", "gpt-6.2-luna", cmp{true, true}},
		{"gpt-6-luna", "gpt-6.2-astra", cmp{false, false}},
		{"claude-fable-5-2[1m]", "claude-fable-5-3[1m]", cmp{true, true}},
		{"claude-fable-5-2[1m]", "claude-fable-5-3[2m]", cmp{false, false}},
		// planted rows (security r3 S1)
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high[x]", cmp{false, false}},
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high-20261210", cmp{false, false}},
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high\x1b", cmp{false, false}},
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-hig‮h", cmp{false, false}},
		{"gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high --flag", cmp{false, false}},
		// model-detection §3.3's examples
		{"grok-4.6", "grok-4.7", cmp{true, true}},
		{"gpt-6-sol", "gpt-6.1-sol", cmp{true, true}},
		{"claude-opus-5", "claude-opus-5-5", cmp{true, true}},
		{"model-4-20251001", "model-5-20251001", cmp{false, false}}, // a dated tail is never well-formed
		{"gemini-3.8-flash-high", "gemini-4-flash-high", cmp{false, true}},
		{"grok-4.6", "grok-4.7-build-fast", cmp{false, false}},
		{"kimi-code/k3", "kimi-code/k3.1-pro", cmp{false, false}},
		{"claude-haiku-4-5", "claude-haiku-4-5-20251001", cmp{false, false}},
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5", cmp{false, false}},
		{"claude-haiku-4-5-20250101", "claude-haiku-4-5-20251001", cmp{false, false}},
		{"m-2025-01-01", "m-2025-06-01", cmp{false, false}},
		{"claude-fable-5-1[1m]", "claude-fable-5-1", cmp{false, false}},
		{"gpt-4o", "gpt-4.1", cmp{false, false}},
		{"gpt-4.1", "gpt-4o", cmp{false, false}},
		{"gemini-3.8-flash-low", "gemini-3.8-flash-high", cmp{false, false}},
		// an ill-formed accepted id moves nowhere
		{"gemini-4-hydrogen-high-20261210", "gemini-4.1-hydrogen-high", cmp{false, false}},
		{"Gemini-4-hydrogen-high", "Gemini-4.1-hydrogen-high", cmp{false, false}},
		// never down, never the same
		{"gemini-4.1-hydrogen-high", "gemini-4-hydrogen-high", cmp{false, false}},
		{"gemini-5-helium-high", "gemini-4.1-helium-high", cmp{false, false}},
		{"gpt-6-luna", "gpt-6-luna", cmp{false, false}},
		// another prefix is another line
		{"gemini-4-hydrogen-high", "gemma-5-hydrogen-high", cmp{false, false}},
	}
	for _, c := range cases {
		if got := Follows(c.a, c.c); got != c.want.follows {
			t.Errorf("Follows(%q, %q) = %v, want %v", c.a, c.c, got, c.want.follows)
		}
		if got := LineNewer(c.a, c.c); got != c.want.line {
			t.Errorf("LineNewer(%q, %q) = %v, want %v", c.a, c.c, got, c.want.line)
		}
	}
}

// followTable is a fresh google read of ids, in source order.
func followTable(now time.Time, provider string, rows ...Row) *Table {
	for i := range rows {
		if rows[i].Provider == "" {
			rows[i].Provider = provider
		}
	}
	return &Table{Providers: map[string]*Provider{provider: {OK: true, ReadAt: now.UnixMilli(), Rows: rows}}}
}

func TestFollowOf(t *testing.T) {
	now := time.UnixMilli(1797000000000)
	ids := func(ss ...string) []Row {
		var out []Row
		for _, s := range ss {
			out = append(out, Row{ID: s})
		}
		return out
	}
	cases := []struct {
		name     string
		provider string
		a        string
		rows     []Row
		c, n     string
	}{
		{"nothing listed above", "google", "gemini-4-hydrogen-high", ids("gemini-4-hydrogen-high", "gemini-4-hydrogen-low"), "", ""},
		{"the highest that follows", "google", "gemini-4-hydrogen-high",
			ids("gemini-4.1-hydrogen-high", "gemini-4.3-hydrogen-high", "gemini-4.2-hydrogen-high"), "gemini-4.3-hydrogen-high", ""},
		{"the highest line-newer that does not follow is the proposal", "google", "gemini-4-hydrogen-high",
			ids("gemini-4.1-helium-high", "gemini-5-helium-high", "gemini-4.1-hydrogen-high", "gemini-5-helium-low"),
			"gemini-4.1-hydrogen-high", "gemini-5-helium-high"},
		{"a proposal tie goes to the source's default", "google", "gemini-4-hydrogen-high",
			[]Row{{ID: "gemini-5-helium-high"}, {ID: "gemini-5-neon-high", Default: true}}, "", "gemini-5-neon-high"},
		{"else to source order", "google", "gemini-4-hydrogen-high",
			ids("gemini-5-helium-high", "gemini-5-neon-high"), "", "gemini-5-helium-high"},
		{"a planted row is neither", "google", "gemini-4-hydrogen-high",
			ids("gemini-4.1-hydrogen-high[x]", "gemini-4.1-hydrogen-high-20261210", "gemini-5-helium-high --flag"), "", ""},
		{"another maker's row on the provider is another family", "google", "claude-opus-5",
			[]Row{{ID: "claude-opus-5"}, {ID: "claude-opus-6", Family: "anthropic"}}, "", ""},
		{"another maker's row follows its own family", "google", "claude-opus-5",
			[]Row{{ID: "claude-opus-5", Family: "anthropic"}, {ID: "claude-opus-6", Family: "anthropic"}, {ID: "claude-opus-5-5", Family: "anthropic"}},
			"claude-opus-5-5", "claude-opus-6"},
		{"a gone accepted id: its family is the provider's", "openai", "gpt-6-luna",
			ids("gpt-6.2-luna", "gpt-6.2-astra", "gpt-7-luna"), "gpt-6.2-luna", "gpt-7-luna"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, ok := followTable(now, c.provider, c.rows...).Follow(c.provider, c.a, now)
			if !ok {
				t.Fatal("a fresh read cannot say")
			}
			if f.Follows != c.c || f.Proposal != c.n {
				t.Fatalf("Follow = %+v, want follows %q, proposal %q", f, c.c, c.n)
			}
		})
	}
}

// The table cannot say on a stale, failed or missing read (§5): ok false.
func TestFollowOfNeedsAFreshRead(t *testing.T) {
	now := time.UnixMilli(1797000000000)
	stale := followTable(now.Add(-MaxAge-time.Minute), "google", Row{ID: "gemini-4.1-hydrogen-high"})
	if _, ok := stale.Follow("google", "gemini-4-hydrogen-high", now); ok {
		t.Error("a stale read says")
	}
	none := &Table{Providers: map[string]*Provider{}}
	if _, ok := none.Follow("google", "gemini-4-hydrogen-high", now); ok {
		t.Error("a missing provider says")
	}
	never := &Table{Providers: map[string]*Provider{"google": {OK: false, Rows: []Row{{ID: "gemini-4.1-hydrogen-high", Provider: "google"}}}}}
	if _, ok := never.Follow("google", "gemini-4-hydrogen-high", now); ok {
		t.Error("a read that never succeeded says")
	}
}

// VersionNewer keeps every behaviour of model-detection §3.3 after its loop
// moved into versionCmp.
func TestVersionCmp(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"4", "4.1", -1}, {"4.1", "4", 1}, {"4", "4.0", 0}, {"5-5", "5-4", 1}, {"6.2", "6.10", -1},
	}
	for _, c := range cases {
		if got := versionCmp(c.a, c.b); got != c.want {
			t.Errorf("versionCmp(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
