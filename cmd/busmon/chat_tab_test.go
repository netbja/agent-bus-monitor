package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// board-plan-k K5b (busmon-future §8.1, busmon-kanban §9): in the chat,
// Tab alone moves to the next agent of the team, master first, then the
// roles in roles.toml's order, and reloads its history; @name alone and
// Tab still reaches an agent by name.

// tabShell is enterShell (the chat to coder, input.enter_sends as on) with
// a roles.toml declaring roles in body's order ("" none at all).
func tabShell(t *testing.T, on bool, body string) (Model, *fakeWriter) {
	t.Helper()
	env := map[string]string{"ROLES_TOML": filepath.Join(t.TempDir(), "roles.toml")}
	if body != "" {
		if err := os.WriteFile(env["ROLES_TOML"], []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pinLocal(t)
	fw := &fakeWriter{}
	cfg := shellConfig{w: fw, getenv: func(k string) string { return env[k] }}
	cfg.settings.EnterSends = on
	setEnterSends(on)
	t.Cleanup(func() { setEnterSends(false) })
	m := shellWith(t, 140, 40, cfg, false)
	m.cfg.histDir = t.TempDir()
	stepInputs(t)
	m = typeText(t, keys(t, m, 'I'), "@cod")
	m = keys(t, m, kTab)
	if c := m.ui.compose; c == nil || c.onTo || c.recipient() != "coder" {
		t.Fatalf("not in the text to coder: %+v", c)
	}
	return m, fw
}

// rolesBody declares roles in that order.
func rolesBody(roles ...string) string {
	b := "schema_version = 2\n[defaults]\nprofile = \"p\"\n[profiles.p]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"m\"\n"
	for _, r := range roles {
		b += "[roles." + r + "]\ntier = \"pop\"\n"
	}
	return b
}

// tabAlone presses Tab as a person does: alone, then its tick (with
// enter_sends off, at once), and runs the thread's load.
func tabAlone(t *testing.T, m Model) Model {
	t.Helper()
	var cmds []tea.Cmd
	return fireLoad(t, burst(t, m, &cmds, kTab), cmds)
}

// fireLoad is fire, the thread's load fed back too.
func fireLoad(t *testing.T, m Model, cmds []tea.Cmd) Model {
	t.Helper()
	for _, c := range cmds {
		for _, msg := range runAll(t, c, 200*time.Millisecond) {
			switch msg.(type) {
			case deferTickMsg, runTickMsg, chatLoadMsg:
				next, more := m.Update(msg)
				m = fireLoad(t, next.(Model), []tea.Cmd{more})
			}
		}
	}
	return m
}

// walk is the recipients n Tabs go through.
func walk(t *testing.T, m Model, n int) (Model, []string) {
	t.Helper()
	var got []string
	for range n {
		m = tabAlone(t, m)
		c := m.ui.compose
		if c == nil || c.onTo {
			t.Fatalf("Tab left the text: %+v", c)
		}
		got = append(got, c.recipient())
	}
	return m, got
}

// The rest of the team, after the roles, is the panel's other agents by name.
func others(m Model, skip ...string) []string {
	var out []string
	for _, n := range m.names(m.ui.showAll) {
		if !slices.Contains(skip, n) {
			out = append(out, n)
		}
	}
	return out
}

func TestChatTabWalksTheTeamMasterFirstThenRolesTomlOrder(t *testing.T) {
	for _, on := range []bool{true, false} {
		// gone is declared but not registered: not in the walk.
		m, fw := tabShell(t, on, rolesBody("sentinel", "coder", "gone", "foureyes", "master", "architect"))
		m = typeText(t, m, "draft")
		rest := others(m, "master", "sentinel", "coder", "foureyes", "architect")
		team := append([]string{"master", "sentinel", "coder", "foureyes", "architect"}, rest...)
		m, got := walk(t, m, len(team))
		// From coder: the walk goes on after it and comes back to it.
		want := append(slices.Clone(team[3:]), team[:3]...)
		if !slices.Equal(got, want) {
			t.Fatalf("enter_sends %v: Tab walked %q, want %q", on, got, want)
		}
		c := m.ui.compose
		if c.area.value() != "draft" || len(fw.sent) != 0 {
			t.Fatalf("enter_sends %v: draft %q, sent %q", on, c.area.value(), fw.sent)
		}
		if c.chat == nil || c.chat.agent != "coder" {
			t.Fatalf("enter_sends %v: the thread is %+v's, not coder's", on, c.chat)
		}
	}
}

func TestChatTabReloadsTheNextAgentsThread(t *testing.T) {
	m, _ := tabShell(t, true, rolesBody("coder", "foureyes"))
	before := m.ui.compose.chat
	m = tabAlone(t, m)
	c := m.ui.compose
	if c.recipient() != "foureyes" || c.chat == nil || c.chat.agent != "foureyes" || c.chat == before {
		t.Fatalf("recipient %q, thread %+v", c.recipient(), c.chat)
	}
	if !c.chat.loaded {
		t.Fatal("foureyes's history was not read")
	}
}

// No roles.toml, or one that cannot be read: master, then the panel's
// agents by name.
func TestChatTabWithoutRolesTomlIsMasterThenByName(t *testing.T) {
	for name, body := range map[string]string{"missing": "", "unreadable": "[roles\n"} {
		m, _ := tabShell(t, true, body)
		team := append([]string{"master"}, others(m, "master")...)
		i := slices.Index(team, "coder")
		m, got := walk(t, m, len(team))
		want := append(slices.Clone(team[i+1:]), team[:i+1]...)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: Tab walked %q, want %q", name, got, want)
		}
	}
}

// What Tab did before stays: @name alone and Tab takes the name (a name
// outside the walk too), several matches open the list, and Tab on the
// recipient field goes back to the text.
func TestChatTabKeepsAtNameAndTheRecipientField(t *testing.T) {
	m, _ := tabShell(t, true, rolesBody("coder"))
	m = typeText(t, m, "@sen")
	m = tabAlone(t, m)
	if c := m.ui.compose; c.recipient() != "sentinel" || c.onTo || c.area.value() != "" {
		t.Fatalf("@sen Tab: recipient %q, onTo %v, text %q", c.recipient(), c.onTo, c.area.value())
	}
	m = typeText(t, m, "@ui-")
	m = tabAlone(t, m)
	if c := m.ui.compose; !c.onTo || len(m.toCompletionsOf(c)) < 2 {
		t.Fatalf("@ui- Tab: onTo %v, list %q", c.onTo, m.toCompletionsOf(c))
	}
	m.ui.compose.to.set("@nobody") // no completion: Tab is the field's own
	m = keys(t, m, kTab)
	if c := m.ui.compose; c.onTo || c.recipient() != "nobody" {
		t.Fatalf("Tab on the recipient field: onTo %v, recipient %q", c.onTo, c.recipient())
	}
}

// Shift+Tab ends the selection of the field it leaves (foureyes K5b nit):
// back in the text, a key types at the cursor, never over the old selection.
func TestChatShiftTabEndsTheSelection(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, t.TempDir()), "coder")
	m = keys(t, typeText(t, m, "hello"), kShiftLeft, kShiftLeft, kBacktab, kBacktab, 'X')
	if c := m.ui.compose; c.onTo || c.area.value() != "helXlo" {
		t.Fatalf("on the recipient %v, text %q: want helXlo", c.onTo, c.area.value())
	}
}
