package config

import "testing"

// The sound keys (busmon-sounds, the proposal's item 3): busmon's, in the
// Attention group, set from config.toml or Shift+C; AGENT_BUS_SOUND on
// sound.mode mutes (off) whatever the file says.
func TestSoundKeys(t *testing.T) {
	want := map[string]any{
		"sound.mode":   "player",
		"sound.volume": 70,
		"sound.events": "decision,prompt",
		"sound.quiet":  "",
	}
	for _, e := range RaisedSoundEvents {
		want["sound.file."+e] = ""
	}
	// Only the events busmon raises have settings (foureyes on 094bf28b).
	for _, e := range []string{"blocked", "stall", "fail", "for-you", "done", "merged"} {
		if _, ok := Lookup("sound.file." + e); ok {
			t.Errorf("sound.file.%s is offered, but nothing raises %s", e, e)
		}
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
		{"sound.events", []any{"prompt", "decision"}, "prompt,decision"},
		{"sound.events", []any{"decision", "done"}, nil}, // done is not raised yet
		{"sound.events", []any{"fail"}, nil},
		{"sound.events", []any{}, ""},
		{"sound.events", []any{"report"}, nil},
		{"sound.file.decision", "request2", "request2"},
		{"sound.file.decision", "none", "none"},
		{"sound.file.decision", "", ""},
		{"sound.file.prompt", "/abs/x.ogg", "/abs/x.ogg"},
		{"sound.file.prompt", "/abs/x.MP3", "/abs/x.MP3"},
		{"sound.file.prompt", "~/sounds/ding.wav", nil}, // sound-settings-fix: an absolute path only
		{"sound.file.prompt", "sounds/ding.wav", nil},
		{"sound.file.prompt", "x.MP3", nil},
		{"sound.file.prompt", "-x.wav", nil},
		{"sound.file.prompt", "/abs/a\x7fb.wav", nil},
		{"sound.file.prompt", "x.flac", nil},
		{"sound.file.prompt", "Request", nil},
		{"sound.file.prompt", "re quest", nil},
		{"sound.file.prompt", "a\nb.wav", nil},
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

// AGENT_BUS_SOUND: off, bell or player (any case) win over the file; any
// other value is ignored.
func TestSoundModeEnv(t *testing.T) {
	k, _ := Lookup("sound.mode")
	for raw, want := range map[string]any{"off": "off", "OFF": "off", " bell ": "bell", "player": "player", "mute": nil, "1": nil} {
		v, res := k.env(raw)
		if want == nil {
			if res != envSkip {
				t.Errorf("%q: %v %v, want skipped", raw, v, res)
			}
			continue
		}
		if res != envUse || v != want {
			t.Errorf("%q: %v %v, want %v", raw, v, res, want)
		}
	}
}

// Every key with an environment variable has a rule to read it: Get calls
// it, so a missing one panics at the first set variable (sound.mode had
// none in busmon-sounds' first draft).
func TestEveryEnvKeyHasItsRule(t *testing.T) {
	for _, k := range Keys {
		if k.Env != "" && k.env == nil {
			t.Errorf("%s: env %s has no rule", k.Name, k.Env)
		}
	}
}
