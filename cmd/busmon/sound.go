package main

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/sound"
)

// Sounds (busmon-sounds, the sounds proposal): busmon plays one sound per
// poll for the events that rang, on the person's machine, through a native
// player; the terminal bell when sound.mode is bell, over SSH (a player
// would play on the remote host) or with no player for the file.

// soundOut is what plays: the players found, the runner (sound.ExecRunner;
// a test's fake), the cache the embedded sounds are written to, SSH, the
// clock and the throttle.
type soundOut struct {
	players  sound.Players
	run      sound.Runner
	cacheDir string
	ssh      bool
	now      func() time.Time
	throttle sound.Throttle
}

// newSoundOut is the machine's: its players on PATH, the real runner, the
// user cache directory.
func newSoundOut(getenv func(string) string) *soundOut {
	cache, _ := os.UserCacheDir()
	return &soundOut{players: sound.Find(runtime.GOOS, exec.LookPath), run: sound.ExecRunner, cacheDir: cache,
		ssh: getenv("SSH_CONNECTION") != "", now: time.Now}
}

// signal is the signal for events after a poll: the bell or one sound, the
// highest event that sounds; signalled false when nothing was made.
func (m *Model) signal(events []string) (tea.Cmd, bool) {
	s, out := m.cfg.settings, m.cfg.sound
	if out == nil { // no sound wired: the bell, as before sounds
		if !s.Bell {
			return nil, false
		}
		return m.bell(), true
	}
	mode := sound.ResolveMode(sound.ModeInput{Mode: s.Sound.Mode, LegacyBellOff: !s.Bell, SSH: out.ssh, HavePlayer: out.players.Any()})
	if mode == sound.Off {
		return nil, false
	}
	var on []string
	for _, e := range events {
		if slices.Contains(s.Sound.Events, e) {
			on = append(on, e)
		}
	}
	event := sound.Pick(on)
	if event == "" {
		return nil, false
	}
	now := out.now()
	if q, ok := config.ParseQuiet(s.Sound.Quiet); ok && q.Holds(now) {
		return nil, false
	}
	if !out.throttle.Allow(now) {
		return nil, false
	}
	if mode == sound.Bell {
		return m.bell(), true
	}
	played, silent := out.play(event, s.Sound)
	switch {
	case silent:
		return nil, false
	case !played: // no player reads that file: the bell
		return m.bell(), true
	}
	m.sig.sounds++
	return nil, true
}

// play plays event's sound: silent when its file is none (or none of its
// family is embedded), played false when no player reads it.
func (o *soundOut) play(event string, s soundSettings) (played, silent bool) {
	kind, file := sound.ResolveFile(event, s.Files[event], s.ConfigDir)
	switch kind {
	case sound.None:
		return false, true
	case sound.Builtin:
		p, err := sound.Materialize(o.cacheDir, file, sound.Data(file))
		if err != nil {
			return false, false
		}
		file = p
	}
	p, ok := o.players.For(file)
	if !ok {
		return false, false
	}
	sound.PlayAsync(o.run, p, file, s.Volume, 0)
	return true, false
}

func init() { // each sound.file.<event> row picks among soundChoices
	for _, e := range config.RaisedSoundEvents {
		settingChoices["sound.file."+e] = soundChoices
	}
}

// previewSound plays value as event's sound now, from the settings page (p):
// no throttle, no quiet hours, whatever sound.mode says; it returns why
// nothing played ("" when it did).
func (m *Model) previewSound(event, value string) string {
	out := m.cfg.sound
	switch {
	case out == nil:
		return "no sound output in this busmon"
	case out.ssh:
		return "over SSH: a player would play on the remote host, not here"
	case !out.players.Any():
		return "no sound player found on this machine (paplay, pw-play, ffplay, mpg123 or mpv)"
	}
	s := m.cfg.settings.Sound
	files := map[string]string{event: value}
	s.Files = files
	played, silent := out.play(event, s)
	switch {
	case silent:
		return "none: this event makes no sound"
	case !played:
		return "no player found here reads that file"
	}
	return ""
}

// choiceValue is the value a choice row opens on: a sound.file row's
// "request (default)" opens on request (busmon-sounds), and "none (no done
// sound embedded)" on none.
func choiceValue(r settingRow) string {
	if strings.HasPrefix(r.Key, "sound.file.") {
		if v, _, cut := strings.Cut(r.Value, " ("); cut {
			return v
		}
	}
	return r.Value
}
