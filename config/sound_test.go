package config

import "testing"

// The sound keys (busmon-sounds, the proposal's item 3): busmon's, in the
// Attention group, set from config.toml or Shift+C; AGENT_BUS_SOUND on
// sound.mode mutes (off) whatever the file says.
func TestSoundKeys(t *testing.T) {
	want := map[string]any{
		"sound.mode":   "player",
		"sound.volume": 70,
		"sound.events": "decision,prompt,blocked,stall,fail,for-you",
		"sound.quiet":  "",
	}
	for _, e := range SoundEvents {
		want["sound.file."+e] = ""
	}
	if len(SoundEvents) != len(NotifyEvents)+2 || SoundEvents[len(SoundEvents)-2] != "done" || SoundEvents[len(SoundEvents)-1] != "merged" {
		t.Fatalf("SoundEvents %q: the notify events, then done and merged", SoundEvents)
	}
	for name, def := range want {
		k, ok := Lookup(name)
		if !ok {
			t.Fatalf("%s: not in the registry", name)
		}
		env := ""
		if name == "sound.mode" {
			env = "AGENT_BUS_SOUND"
		}
		if k.Default != def || k.Env != env || k.Group() != GroupAttention || k.List != (name == "sound.events") || !k.MachineOnly || k.Applies() != AppliesLive {
			t.Errorf("%s: %+v group %q applies %v", name, k, k.Group(), k.Applies())
		}
	}
}

func TestSoundFileRules(t *testing.T) {
	cases := []struct {
		key  string
		in   any
		want any // nil = refused
	}{
		{"sound.mode", "player", "player"},
		{"sound.mode", "bell", "bell"},
		{"sound.mode", "off", "off"},
		{"sound.mode", "loud", nil},
		{"sound.volume", int64(0), 0},
		{"sound.volume", int64(100), 100},
		{"sound.volume", int64(101), nil},
		{"sound.volume", int64(-1), nil},
		{"sound.events", []any{"decision", "done"}, "decision,done"},
		{"sound.events", []any{}, ""},
		{"sound.events", []any{"report"}, nil},
		{"sound.file.decision", "request2", "request2"},
		{"sound.file.decision", "none", "none"},
		{"sound.file.decision", "", ""},
		{"sound.file.done", "~/sounds/ding.wav", "~/sounds/ding.wav"},
		{"sound.file.done", "/abs/x.ogg", "/abs/x.ogg"},
		{"sound.file.done", "x.MP3", "x.MP3"},
		{"sound.file.done", "x.flac", nil},
		{"sound.file.done", "Request", nil},
		{"sound.file.done", "re quest", nil},
		{"sound.file.done", "a\nb.wav", nil},
		{"sound.quiet", "22:00-07:30", "22:00-07:30"},
		{"sound.quiet", "", ""},
		{"sound.quiet", "9:00-10:00", nil},
	}
	for _, c := range cases {
		k, _ := Lookup(c.key)
		got, why := k.file(c.in)
		if c.want == nil {
			if why == "" {
				t.Errorf("%s %#v: taken as %#v", c.key, c.in, got)
			}
			continue
		}
		if why != "" || got != c.want {
			t.Errorf("%s %#v: got %#v %q, want %#v", c.key, c.in, got, why, c.want)
		}
	}
}
