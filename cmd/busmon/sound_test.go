package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/internal/sound"
)

// fakeSounds is a soundOut whose players are a fake paplay (or none) and
// whose runner records each play: no test plays a real sound.
type fakeSounds struct {
	mu    sync.Mutex
	plays [][]string
	done  chan struct{}
}

func (f *fakeSounds) run(_ context.Context, bin string, args ...string) error {
	f.mu.Lock()
	f.plays = append(f.plays, append([]string{bin}, args...))
	f.mu.Unlock()
	f.done <- struct{}{}
	return nil
}

// wait is the next play, or fails after a second.
func (f *fakeSounds) wait(t *testing.T) []string {
	t.Helper()
	select {
	case <-f.done:
	case <-time.After(time.Second):
		t.Fatal("no sound played")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.plays[len(f.plays)-1]
}

// none fails when a play comes within 100 ms.
func (f *fakeSounds) none(t *testing.T, why string) {
	t.Helper()
	select {
	case <-f.done:
		t.Fatalf("%s: a sound played", why)
	case <-time.After(100 * time.Millisecond):
	}
}

func newFakeSounds(t *testing.T, players bool, now *time.Time) (*soundOut, *fakeSounds) {
	f := &fakeSounds{done: make(chan struct{}, 8)}
	look := func(name string) (string, error) {
		if players && name == "paplay" {
			return "/usr/bin/paplay", nil
		}
		return "", errors.New("not found")
	}
	return &soundOut{players: sound.Find("linux", look), run: f.run, cacheDir: t.TempDir(), now: func() time.Time { return *now }}, f
}

// soundSettingsOn is the defaults: player, volume 70, the default events.
func soundSettingsOn() busmonSettings {
	return busmonSettings{Bell: true, Sound: soundSettings{Mode: "player", Volume: 70, Events: append([]string{}, sound.DefaultEvents...), Files: map[string]string{}}}
}

// busmon plays one sound per poll on the person's machine (busmon-sounds):
// the event's embedded sound at the volume, through the player found, never
// the bell then; the same facts again play nothing.
func TestBusmonPlaysTheEventsSound(t *testing.T) {
	pinLocal(t)
	now := shellNow
	out, f := newFakeSounds(t, true, &now)
	m := shellWith(t, 140, 40, shellConfig{settings: soundSettingsOn(), sound: out}, false)
	argv := f.wait(t)
	if argv[0] != "/usr/bin/paplay" || argv[1] != "--volume=45875" || filepath.Base(argv[2]) != "request.wav" {
		t.Fatalf("played %q, want paplay at 70%% of request.wav", argv)
	}
	if m.sig.bells != 0 || m.sig.sounds != 1 {
		t.Fatalf("bells %d sounds %d, want the sound alone", m.sig.bells, m.sig.sounds)
	}
	now = now.Add(10 * time.Second)
	m = pollAgain(t, m, shellFixture(shellNow), now)
	f.none(t, "the same facts")
}

// Each setting changes what sounds: the events list, the mode (bell, off,
// the legacy waiting.bell = false while sound.mode is unset), SSH and no
// player (the bell instead), a picked or custom file, none.
func TestBusmonSoundSettings(t *testing.T) {
	pinLocal(t)
	own, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(own, "mine.ogg")
	if err := os.WriteFile(mine, []byte("OggS"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mine, filepath.Join(own, "link.ogg")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		edit    func(*busmonSettings, *soundOut)
		players bool
		bells   int
		file    string // the played file's base name, "" = none
	}{
		{"events without decision and prompt", func(s *busmonSettings, _ *soundOut) { s.Sound.Events = []string{"fail"} }, true, 0, ""},
		{"mode bell", func(s *busmonSettings, _ *soundOut) { s.Sound.Mode = "bell" }, true, 1, ""},
		{"mode off", func(s *busmonSettings, _ *soundOut) { s.Sound.Mode = "off" }, true, 0, ""},
		{"unset mode, waiting.bell off", func(s *busmonSettings, _ *soundOut) { s.Sound.Mode, s.Bell = "", false }, true, 0, ""},
		{"unset mode, waiting.bell on", func(s *busmonSettings, _ *soundOut) { s.Sound.Mode = "" }, true, 0, "request.wav"},
		{"over SSH", func(_ *busmonSettings, o *soundOut) { o.ssh = true }, true, 1, ""},
		{"no player", nil, false, 1, ""},
		{"a picked sound", func(s *busmonSettings, _ *soundOut) {
			s.Sound.Files["decision"], s.Sound.Files["prompt"] = "request3", "request3"
		}, true, 0, "request3.wav"},
		{"none", func(s *busmonSettings, _ *soundOut) {
			s.Sound.Files["decision"], s.Sound.Files["prompt"] = "none", "none"
		}, true, 0, ""},
		{"a custom file", func(s *busmonSettings, _ *soundOut) {
			s.Sound.Files["decision"], s.Sound.Files["prompt"] = mine, mine
		}, true, 0, "mine.ogg"},
		// sound-settings-fix: a path busmon refuses plays the default.
		{"a relative path", func(s *busmonSettings, _ *soundOut) {
			s.Sound.Files["decision"], s.Sound.Files["prompt"] = "mine.ogg", "mine.ogg"
		}, true, 0, "request.wav"},
		{"a symbolic link", func(s *busmonSettings, _ *soundOut) {
			s.Sound.Files["decision"], s.Sound.Files["prompt"] = filepath.Join(own, "link.ogg"), filepath.Join(own, "link.ogg")
		}, true, 0, "request.wav"},
		{"a file gone", func(s *busmonSettings, _ *soundOut) {
			s.Sound.Files["decision"], s.Sound.Files["prompt"] = filepath.Join(own, "gone.ogg"), filepath.Join(own, "gone.ogg")
		}, true, 0, "request.wav"},
		{"quiet hours", func(s *busmonSettings, _ *soundOut) { s.Sound.Quiet = "00:00-23:59" }, true, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := shellNow
			out, f := newFakeSounds(t, c.players, &now)
			s := soundSettingsOn()
			if c.edit != nil {
				c.edit(&s, out)
			}
			m := shellWith(t, 140, 40, shellConfig{settings: s, sound: out}, false)
			if c.file == "" {
				f.none(t, c.name)
			} else if argv := f.wait(t); filepath.Base(argv[len(argv)-1]) != c.file {
				t.Fatalf("played %q, want %s", argv, c.file)
			}
			if m.sig.bells != c.bells {
				t.Fatalf("bells %d, want %d", m.sig.bells, c.bells)
			}
		})
	}
}

// At most one sound every 3 s: a new fact sooner plays nothing, one after
// plays again.
func TestBusmonSoundThrottle(t *testing.T) {
	pinLocal(t)
	now := shellNow
	out, f := newFakeSounds(t, true, &now)
	m := shellWith(t, 140, 40, shellConfig{settings: soundSettingsOn(), sound: out}, false)
	f.wait(t)
	s := shellFixture(shellNow)
	s.agents["master"].askID = "1793030000000-0"
	now = now.Add(time.Second)
	m = pollAgain(t, m, s, now)
	f.none(t, "a new ask a second later")
	s = shellFixture(shellNow)
	s.agents["master"].askID = "1793030000001-0"
	now = now.Add(sound.MinGap)
	m = pollAgain(t, m, s, now)
	f.wait(t)
	if m.sig.sounds != 2 {
		t.Fatalf("sounds %d, want 2", m.sig.sounds)
	}
}

// A prompt episode alone sounds the prompt's file, a new ask the
// decision's.
func TestBusmonSoundEventOfTheFact(t *testing.T) {
	pinLocal(t)
	now := shellNow
	out, f := newFakeSounds(t, true, &now)
	st := soundSettingsOn()
	st.Sound.Files["prompt"], st.Sound.Files["decision"] = "request4", "request2"
	m := shellWith(t, 140, 40, shellConfig{settings: st, sound: out}, false)
	f.wait(t)
	s := shellFixture(shellNow)
	s.agents["sentinel"].obsSince = shellNow.Add(-time.Second)
	now = now.Add(5 * time.Second)
	m = pollAgain(t, m, s, now)
	if argv := f.wait(t); !strings.HasSuffix(argv[len(argv)-1], "request4.wav") {
		t.Fatalf("a prompt episode played %q, want the prompt's file", argv)
	}
	s = shellFixture(shellNow)
	s.agents["sentinel"].obsSince = shellNow.Add(-time.Second)
	s.agents["master"].askID = "1793030000000-0"
	now = now.Add(5 * time.Second)
	pollAgain(t, m, s, now)
	if argv := f.wait(t); !strings.HasSuffix(argv[len(argv)-1], "request2.wav") {
		t.Fatalf("a new ask played %q, want the decision's file", argv)
	}
}

// The sound keys as busmon reads them: an unset sound.mode stays "" (the
// legacy waiting.bell decides), AGENT_BUS_SOUND=off is off, sound.quiet
// falls back to notify.quiet, the events list, each file, the config dir.
func TestLoadSoundSettings(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"XDG_CONFIG_HOME": dir}
	getenv := func(k string) string { return env[k] }
	cfg := filepath.Join(dir, "agentbus", "config.toml")
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("")
	s := loadBusmonSettings(getenv, settingsFlags{}).Sound
	if s.Mode != "" || s.Volume != 70 || strings.Join(s.Events, ",") != "decision,prompt" || s.Quiet != "" {
		t.Fatalf("defaults: %+v", s)
	}
	write("[sound]\nmode = \"bell\"\nvolume = 30\nevents = [\"prompt\"]\n[sound.file]\nprompt = \"/snd/ding.wav\"\n[notify]\nquiet = \"22:00-07:00\"\n")
	s = loadBusmonSettings(getenv, settingsFlags{}).Sound
	if s.Mode != "bell" || s.Volume != 30 || strings.Join(s.Events, ",") != "prompt" || s.Quiet != "22:00-07:00" || s.Files["prompt"] != "/snd/ding.wav" {
		t.Fatalf("from config.toml: %+v", s)
	}
	write("[sound]\nmode = \"player\"\nquiet = \"12:00-13:00\"\nevents = []\n")
	env["AGENT_BUS_SOUND"] = "off"
	s = loadBusmonSettings(getenv, settingsFlags{}).Sound
	if s.Mode != "off" || s.Quiet != "12:00-13:00" || len(s.Events) != 0 {
		t.Fatalf("env off, own quiet, no events: %+v", s)
	}
}

// Shift+C (sound-settings-fix, the person: "a play key is not intuitive,
// choose the sound from a list"): enter on a sound.file.<event> row opens a
// list of the embedded sounds, none, and a file of your own; each sound
// plays as the cursor reaches it, enter writes it, applied at once. p on the
// row still plays the one set; sound.mode picks player, bell or off.
func TestSettingsPageSounds(t *testing.T) {
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	now := shellNow
	out, f := newFakeSounds(t, true, &now)
	m := shellWith(t, 120, 40, shellConfig{getenv: getenv, sound: out}, false)
	m = press(t, m, 'C')
	if got := rowChoices(settingRowOf(t, m.rd.top().set.groups, "sound.mode")); strings.Join(got, ",") != "player,bell,off" {
		t.Fatalf("mode choices %q", got)
	}
	// An unset row shows what it plays: its kind's default, or none.
	if v := settingRowOf(t, m.rd.top().set.groups, "sound.file.decision").Value; v != "request (default)" {
		t.Fatalf("unset decision shows %q", v)
	}
	// Only the events busmon raises have a row (foureyes on 094bf28b).
	for _, g := range m.rd.top().set.groups {
		for _, r := range g.Rows {
			if strings.HasPrefix(r.Key, "sound.file.") && r.Key != "sound.file.decision" && r.Key != "sound.file.prompt" {
				t.Errorf("a row for %s, which nothing raises", r.Key)
			}
		}
	}
	m = selectSetting(t, m, "sound.file.decision")
	m = press(t, m, 'p')
	if argv := f.wait(t); filepath.Base(argv[len(argv)-1]) != "request.wav" {
		t.Fatalf("p on the row played %q, want the default request.wav", argv)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	l := m.rd.top().set.list
	if l == nil {
		t.Fatal("enter opened no list")
	}
	var values []string
	for _, o := range l.opts {
		values = append(values, o.Value)
	}
	if got := strings.Join(values, ","); got != "alert,alert2,done,done2,request,request2,request3,request4,soft,soft2,none,"+soundOwnFile {
		t.Fatalf("the list %q", got)
	}
	if l.current() != "request" {
		t.Fatalf("the list opens on %q, want the default request", l.current())
	}
	if view := m.View().Content; !strings.Contains(view, "request2") || !strings.Contains(view, "plays as") {
		t.Fatalf("the list is not on screen:\n%s", view)
	}
	m = press(t, m, tea.Key{Code: tea.KeyDown})
	if argv := f.wait(t); filepath.Base(argv[len(argv)-1]) != "request2.wav" {
		t.Fatalf("the cursor on request2 played %q", argv)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if !strings.Contains(configText(t, getenv), "decision = \"request2\"") || m.cfg.settings.Sound.Files["decision"] != "request2" || !strings.Contains(m.ui.flash, "applied") {
		t.Fatalf("written %q applied %q flash %q", configText(t, getenv), m.cfg.settings.Sound.Files["decision"], m.ui.flash)
	}
	// The last entry takes a path of the person's own, checked before it is written.
	own, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mine, mp3 := filepath.Join(own, "mine.ogg"), filepath.Join(own, "mine.mp3")
	for _, p := range []string{mine, mp3} {
		if err := os.WriteFile(p, []byte("OggS"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	for m.rd.top().set.list.current() != soundOwnFile {
		m = press(t, m, tea.Key{Code: tea.KeyDown})
		if c := m.rd.top().set.list.current(); c != "none" && c != soundOwnFile {
			f.wait(t) // each sound passed plays
		}
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if s := m.rd.top().set; s.list != nil || s.edit != "sound.file.decision" || s.text != "" {
		t.Fatalf("own file: list %v edit %q text %q", s.list != nil, s.edit, s.text)
	}
	typeText := func(text string) {
		for range []rune(m.rd.top().set.text) {
			m = press(t, m, tea.Key{Code: tea.KeyBackspace})
		}
		for _, r := range text {
			m = press(t, m, r)
		}
		m = press(t, m, tea.Key{Code: tea.KeyEnter})
	}
	for _, c := range [][2]string{{"mine.ogg", "absolute"}, {filepath.Join(own, "gone.ogg"), "no such file"}, {mp3, "no player found here reads .mp3"}} {
		typeText(c[0])
		if s := m.rd.top().set; !strings.Contains(s.err, c[1]) || strings.Contains(configText(t, getenv), c[0]) {
			t.Fatalf("%q: line %q, config %q", c[0], s.err, configText(t, getenv))
		}
	}
	typeText(mine)
	if !strings.Contains(configText(t, getenv), "decision = \""+mine+"\"") || m.cfg.settings.Sound.Files["decision"] != mine {
		t.Fatalf("own file not written: %q", configText(t, getenv))
	}
	// Its path is then in the list, which opens on it.
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := m.rd.top().set.list.current(); got != mine {
		t.Fatalf("the list opens on %q, want %q", got, mine)
	}
	// none, just above the path: the line says it is silent, nothing plays.
	m = press(t, m, tea.Key{Code: tea.KeyUp})
	if got := m.rd.top().set.list.current(); got != "none" {
		t.Fatalf("above the path: %q", got)
	}
	f.none(t, "none")
	if !strings.Contains(m.rd.top().set.err, "none") {
		t.Fatalf("none said %q", m.rd.top().set.err)
	}
	// Over SSH: p says the player would play on the remote host.
	sshOut, h := newFakeSounds(t, true, &now)
	sshOut.ssh = true
	r := shellWith(t, 120, 40, shellConfig{getenv: getenv, sound: sshOut}, false)
	r = selectSetting(t, press(t, r, 'C'), "sound.file.prompt")
	r = press(t, r, 'p')
	h.none(t, "over SSH")
	if !strings.Contains(r.rd.top().set.err, "over SSH") {
		t.Fatalf("over SSH said %q", r.rd.top().set.err)
	}
	// No player on this machine: p says so.
	noOut, g := newFakeSounds(t, false, &now)
	n := shellWith(t, 120, 40, shellConfig{getenv: getenv, sound: noOut}, false)
	n = selectSetting(t, press(t, n, 'C'), "sound.file.prompt")
	n = press(t, n, 'p')
	g.none(t, "no player")
	if !strings.Contains(n.rd.top().set.err, "no sound player") {
		t.Fatalf("no player said %q", n.rd.top().set.err)
	}
	// ... and a file of your own is refused, not saved: no player here can
	// play it (reviewer-codex on 3e5300de).
	n = press(t, n, tea.Key{Code: tea.KeyEnter})
	for n.rd.top().set.list.current() != soundOwnFile {
		n = press(t, n, tea.Key{Code: tea.KeyDown})
	}
	n = press(t, n, tea.Key{Code: tea.KeyEnter})
	for _, r := range mine {
		n = press(t, n, r)
	}
	n = press(t, n, tea.Key{Code: tea.KeyEnter})
	if s := n.rd.top().set; !strings.Contains(s.err, "no sound player found") || strings.Contains(configText(t, getenv), "prompt = ") {
		t.Fatalf("no player, a file of your own: line %q config %q", s.err, configText(t, getenv))
	}
}
