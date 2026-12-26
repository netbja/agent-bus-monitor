package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/history"
)

// chat-ui-v2-plan §10 (slice C0b): the chat's four new settings, each a row
// of the settings page's Display group, read by busmon, applied live.
func TestChatSettings(t *testing.T) {
	for _, c := range []struct {
		key, label, value string
		kind              config.Kind
		def               any
	}{
		{"chat.width", "Chat width (% of the screen)", "60", config.Int, 60},
		{"chat.timestamps", "Chat times", "clock", config.String, "clock"},
		{"chat.backgrounds", "Chat backgrounds", "off", config.Bool, false},
		{"chat.history_days", "Chat history (days)", "3", config.Int, 3},
	} {
		k, ok := config.Lookup(c.key)
		if !ok {
			t.Errorf("%s not registered", c.key)
			continue
		}
		if k.Kind != c.kind || k.Default != c.def || k.ReadBy != "busmon" || k.Group() != config.GroupDisplay || k.Applies() != config.AppliesLive {
			t.Errorf("%s: %+v group %q applies %v", c.key, k, k.Group(), k.Applies())
		}
		getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
		var themed string
		m := showGroup(t, press(t, settingsShell(t, getenv, &themed), 'C'), config.GroupDisplay)
		if r := settingRowOf(t, m.rd.top().set.groups, c.key); r.Label != c.label || r.Value != c.value || !r.Editable {
			t.Errorf("%s row %+v", c.key, r)
		}
	}
	if k, ok := config.Lookup("chat.timestamps"); ok {
		var vs []string
		for _, o := range k.Choices() {
			vs = append(vs, o.Value)
		}
		if strings.Join(vs, ",") != "clock,relative,off" {
			t.Errorf("chat.timestamps options %v", vs)
		}
	}
}

// editInt types n into key's row on the settings page and returns the file,
// busmon's settings and the page's error.
func editInt(t *testing.T, key, n string) (string, busmonSettings, string) {
	t.Helper()
	getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
	var themed string
	m := showGroup(t, press(t, settingsShell(t, getenv, &themed), 'C'), config.GroupDisplay)
	m = press(t, selectSetting(t, m, key), tea.Key{Code: tea.KeyEnter})
	for range 8 {
		m = press(t, m, tea.Key{Code: tea.KeyBackspace})
	}
	for _, r := range n {
		m = press(t, m, r)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEnter})
	return configText(t, getenv), m.cfg.settings, m.rd.top().set.err
}

// The bounds, typed on the page: chat.width 40 to 80, chat.history_days 1 to
// 7 (7 is the ask hash's life); a value past them is refused by the
// registry, and the page never saves it (its digits refused as typed).
func TestChatSettingsBounds(t *testing.T) {
	for _, c := range []struct {
		key, n string
		ok     bool
	}{
		{"chat.width", "40", true}, {"chat.width", "80", true}, {"chat.width", "39", false}, {"chat.width", "81", false},
		{"chat.history_days", "1", true}, {"chat.history_days", "7", true}, {"chat.history_days", "0", false}, {"chat.history_days", "8", false},
	} {
		file, s, e := editInt(t, c.key, c.n)
		name := strings.TrimPrefix(c.key, "chat.")
		saved := strings.Contains(file, name+" = ")
		if saved != c.ok || (c.ok && e != "") {
			t.Errorf("%s = %s: file %q err %q", c.key, c.n, file, e)
		}
		k, _ := config.Lookup(c.key)
		n, _ := strconv.ParseInt(c.n, 10, 64)
		if why := k.Refusal(n); (why == "") != c.ok || (!c.ok && !strings.Contains(why, "whole number from")) {
			t.Errorf("%s = %s: the registry says %q", c.key, c.n, why)
		}
		if c.ok {
			got := s.ChatWidth
			if c.key == "chat.history_days" {
				got = s.ChatHistoryDays
			}
			if want := c.n; strconv.Itoa(got) != want {
				t.Errorf("%s = %s: busmon's setting %d", c.key, c.n, got)
			}
		}
	}
}

// chat.history_days is how far back the thread is read on open: a message
// four days old shows with 5, not with the default 3, and an empty
// thread's note says the days it read.
func TestChatHistoryDaysReadsTheThread(t *testing.T) {
	dir := t.TempDir()
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-4 * 24 * time.Hour)),
		F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "four days old"}})
	for _, c := range []struct {
		days  int
		shown bool
	}{{3, false}, {5, true}} {
		m := chatShell(t, 140, 45, &fakeWriter{}, dir)
		m.cfg.settings.ChatHistoryDays = c.days // as loadBusmonSettings read it (TestChatSettingsLoaded)
		pane := strings.Join(paneText(openChat(t, m, "coder")), "\n")
		if strings.Contains(pane, "four days old") != c.shown {
			t.Errorf("history_days %d: shown %v:\n%s", c.days, !c.shown, pane)
		}
	}
	empty := chatShell(t, 140, 45, &fakeWriter{}, t.TempDir())
	empty.cfg.settings.ChatHistoryDays = 6
	if pane := strings.Join(paneText(openChat(t, empty, "architect")), "\n"); !strings.Contains(pane, "no message with architect in the last 6 days") {
		t.Errorf("history_days 6: the note:\n%s", pane)
	}
}

// busmon reads the four keys from config.toml, and their defaults without one.
func TestChatSettingsLoaded(t *testing.T) {
	s := loadBusmonSettings(settingsEnv(t, "", "", nil), settingsFlags{})
	if s.ChatWidth != 60 || s.ChatTimestamps != "clock" || s.ChatBackgrounds || s.ChatHistoryDays != 3 {
		t.Errorf("defaults: %d %q %v %d", s.ChatWidth, s.ChatTimestamps, s.ChatBackgrounds, s.ChatHistoryDays)
	}
	s = loadBusmonSettings(settingsEnv(t, "[chat]\nwidth = 45\ntimestamps = \"off\"\nbackgrounds = true\nhistory_days = 7\n", "", nil), settingsFlags{})
	if s.ChatWidth != 45 || s.ChatTimestamps != "off" || !s.ChatBackgrounds || s.ChatHistoryDays != 7 {
		t.Errorf("from the file: %d %q %v %d", s.ChatWidth, s.ChatTimestamps, s.ChatBackgrounds, s.ChatHistoryDays)
	}
	// Past the bounds in the file: refused, the default read.
	s = loadBusmonSettings(settingsEnv(t, "[chat]\nwidth = 90\ntimestamps = \"soon\"\nhistory_days = 8\n", "", nil), settingsFlags{})
	if s.ChatWidth != 60 || s.ChatTimestamps != "clock" || s.ChatHistoryDays != 3 {
		t.Errorf("refused in the file: %d %q %d", s.ChatWidth, s.ChatTimestamps, s.ChatHistoryDays)
	}
}
