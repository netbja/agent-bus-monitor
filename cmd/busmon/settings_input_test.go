package main

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
)

// The person (settings-duration-input): a number or duration field takes
// only what can form its value; letters and other keys are not typed.
func TestSettingFieldTakesOnlyItsValue(t *testing.T) {
	for _, k := range config.Keys {
		if k.Kind != config.Duration && k.Kind != config.Int && k.Kind != config.Float {
			continue
		}
		digits := "10" // a whole number whose rule refuses 10 (chat.width 40-80) types its default
		if k.Kind == config.Int && !k.Valid(int64(10)) {
			digits = strconv.Itoa(k.Default.(int))
		}
		junk := "----dfasdfad" + digits + "e"
		text := ""
		for _, r := range junk {
			text, _ = settingFieldRune(k, text, r)
		}
		allowed := "0123456789"
		switch k.Kind {
		case config.Duration:
			allowed += ".hms"
			if k.Valid("7d") {
				allowed += "d"
			}
		case config.Float:
			allowed += "."
		}
		for i, r := range text {
			if !strings.ContainsRune(allowed, r) && !(r == '-' && i == 0 && settingNegative(k)) {
				t.Errorf("%s: %q typed from %q", k.Name, text, junk)
				break
			}
		}
		if !strings.Contains(text, digits) {
			t.Errorf("%s: the digits were lost: %q", k.Name, text)
		}
	}
	if s, _ := settingFieldRune(mustKey(t, "display.idle_hint_after"), "7", 'd'); s != "7" {
		t.Errorf("a day unit typed where the rule takes none: %q", s)
	}
	if s, _ := settingFieldRune(mustKey(t, "models.source_max_age"), "7", 'd'); s != "7d" {
		t.Errorf("source_max_age takes days: %q", s)
	}
	if s, _ := settingFieldRune(mustKey(t, "display.limit"), "", '-'); s != "-" {
		t.Errorf("display.limit takes a negative: %q", s)
	}
	h := mustKey(t, "display.idle_hint_after")
	for _, c := range [][3]string{{"", "m", ""}, {"10", "m", "10m"}, {"10m", "s", "10ms"}, {"10m", "m", "10m"}, {"1.", ".", "1."}, {"", ".", ""}, {"1.5", ".", "1.5"}, {"1h3", ".", "1h3."}} {
		if got, _ := settingFieldRune(h, c[0], []rune(c[1])[0]); got != c[2] {
			t.Errorf("%q + %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
	if s, _ := settingFieldRune(mustKey(t, "display.theme"), "da", 'r'); s != "dar" {
		t.Errorf("a text field lost a letter: %q", s)
	}
}

func mustKey(t *testing.T, name string) *config.Key {
	t.Helper()
	k, ok := config.Lookup(name)
	if !ok {
		t.Fatalf("no key %s", name)
	}
	return k
}

// + and - step a number or a duration by its own unit, never below 0 where
// the key takes no negative.
func TestSettingFieldSteps(t *testing.T) {
	for _, c := range []struct {
		key, text string
		r         rune
		want      string
	}{
		{"display.idle_hint_after", "10m", '+', "11m"},
		{"display.idle_hint_after", "10m", '-', "9m"},
		{"display.idle_hint_after", "0", '+', "1m"},
		{"display.idle_hint_after", "0", '-', "0"},
		{"display.idle_hint_after", "90s", '+', "91s"},
		{"display.idle_hint_after", "2h", '-', "1h"},
		{"display.idle_hint_after", "1ms", '+', "2ms"}, // ms is its own unit, not a trailing s
		{"display.idle_hint_after", "2ms", '-', "1ms"},
		{"display.idle_hint_after", "1ms", '-', "0"},
		{"display.idle_hint_after", "5us", '+', "6us"},
		{"display.idle_hint_after", "5ns", '+', "6ns"},
		{"dispatch.quota_warn", "0", '-', "0"}, // a float that takes no negative stays at 0
		{"dispatch.quota_warn", "0.5", '-', "0"},
		{"models.source_max_age", "7d", '+', "8d"},
		{"backup.keep", "3", '+', "4"},
		{"backup.keep", "0", '-', "0"},
		{"display.limit", "5", '-', "4"},
		{"display.limit", "0", '-', "-1"},
		{"dispatch.context_alert", "80", '+', "81"},
		{"display.idle_hint_after", "soon", '+', "soon"}, // an unreadable value is left as it is
	} {
		if got, stepped := settingFieldRune(mustKey(t, c.key), c.text, c.r); got != c.want || (got != c.text && !stepped) {
			t.Errorf("%s %q %c: %q, want %q", c.key, c.text, c.r, got, c.want)
		}
	}
}

// On the page: letters typed into Idle? hint after never reach the field.
func TestSettingsPageIgnoresLetters(t *testing.T) {
	getenv := settingsEnv(t, "# mine\n", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	m = press(t, selectSetting(t, m, "display.idle_hint_after"), tea.Key{Code: tea.KeyEnter})
	t.Logf("starts with %q", m.rd.top().set.text)
	for range 12 {
		m = press(t, m, tea.Key{Code: tea.KeyBackspace})
	}
	for _, r := range "----dfasdfad10e" {
		m = press(t, m, r)
	}
	if s := m.rd.top().set; s.text != "10" {
		t.Fatalf("field %q", s.text)
	}
	m = press(t, m, 'm')
	m = press(t, m, '+')
	if s := m.rd.top().set; s.text != "11m" {
		t.Fatalf("field %q", s.text)
	}
}

// A whole number with a range takes no digit that puts it out of range for
// good (sound-settings-fix: the person typed 9023434324 as Sound volume):
// the digit is not typed, + stops at the bound, and the line says why. A
// digit that a longer number may still bring into range is typed.
func TestSettingFieldKeepsItsRange(t *testing.T) {
	vol := mustKey(t, "sound.volume")
	text := ""
	for _, r := range "9023434324" {
		text, _ = settingFieldRune(vol, text, r)
	}
	if text != "90" {
		t.Fatalf("typed %q, want 90", text)
	}
	for _, c := range [][3]string{{"10", "0", "100"}, {"100", "0", "100"}, {"100", "+", "100"}, {"99", "+", "100"}, {"0", "5", "05"}, {"", "0", "0"}} {
		if got, _ := settingFieldRune(vol, c[0], []rune(c[1])[0]); got != c[2] {
			t.Errorf("volume %q + %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
	for _, r := range []rune{'1', 'x', '+'} {
		if why := settingRuneRefusal(vol, "100", r); !strings.Contains(why, "0 to 100") {
			t.Errorf("volume 100 + %q refused with %q", r, why)
		}
	}
	// A rule with only a floor: every digit is typed, a longer number reaches it.
	pos := mustKey(t, "backup.keep")
	if got, _ := settingFieldRune(pos, "", '0'); got != "0" {
		t.Errorf("backup.keep took no 0: %q", got)
	}
	// A number too large for an int is never typed.
	big := strings.Repeat("9", 18)
	if got, _ := settingFieldRune(mustKey(t, "display.limit"), big, '9'); got != big {
		t.Errorf("an overflowing number typed: %q", got)
	}
}

// On the page (the person's screenshot): typing 9023434324 into Sound volume
// leaves 90 in the field and a line naming the range; 95 is typed and
// written, and
// config.toml never holds a volume out of 0..100.
func TestSettingsPageVolumeRange(t *testing.T) {
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	m = press(t, selectSetting(t, m, "sound.volume"), tea.Key{Code: tea.KeyEnter})
	for range 6 {
		m = press(t, m, tea.Key{Code: tea.KeyBackspace})
	}
	for _, r := range "9023434324" {
		m = press(t, m, r)
	}
	s := m.rd.top().set
	if s.text != "90" || !strings.Contains(s.err, "0 to 100") {
		t.Fatalf("field %q, line %q", s.text, s.err)
	}
	if !strings.Contains(m.View().Content, "0 to 100") {
		t.Fatalf("the refusal is not on screen:\n%s", m.View().Content)
	}
	m = press(t, m, tea.Key{Code: tea.KeyBackspace})
	m = press(t, m, '5')
	if s := m.rd.top().set; s.err != "" || s.text != "95" {
		t.Fatalf("a digit in range: field %q, line %q", s.text, s.err)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	if got := configText(t, getenv); !strings.Contains(got, "volume = 95") {
		t.Fatalf("config.toml %q", got)
	}
}
