package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The agent selector's order (chat-v3-plan C5) is Tab's old walk
// (board-plan-k K5b, busmon-future §8.1, busmon-kanban §9): master first,
// then the roles in roles.toml's order, then the panel's other agents by
// name, then @all. Tab itself no longer switches agent (chat_pick_test.go).

// tabShell is the chat to coder, with a roles.toml declaring roles in
// body's order ("" none at all).
func tabShell(t *testing.T, body string) Model {
	t.Helper()
	env := map[string]string{"ROLES_TOML": filepath.Join(t.TempDir(), "roles.toml")}
	if body != "" {
		if err := os.WriteFile(env["ROLES_TOML"], []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pinLocal(t)
	cfg := shellConfig{w: &fakeWriter{}, getenv: func(k string) string { return env[k] }}
	m := shellWith(t, 140, 40, cfg, false)
	m.cfg.histDir, _ = ownArchive(t)
	return openChat(t, m, "coder")
}

// rolesBody declares roles in that order.
func rolesBody(roles ...string) string {
	b := "schema_version = 2\n[defaults]\nprofile = \"p\"\n[profiles.p]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"m\"\n"
	for _, r := range roles {
		b += "[roles." + r + "]\ntier = \"pop\"\n"
	}
	return b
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

// pickOrder is the selector's rows, unfiltered, through Ctrl+A.
func pickOrder(t *testing.T, m Model) []string {
	t.Helper()
	m = keys(t, m, kCtrlA)
	if m.ui.compose.focus != chatPick {
		t.Fatalf("Ctrl+A: state %v", m.ui.compose.focus)
	}
	return m.chatPickRows(m.ui.compose)
}

func TestChatPickOrderIsMasterFirstThenRolesTomlOrder(t *testing.T) {
	// gone is declared but not registered: not in the list.
	m := tabShell(t, rolesBody("sentinel", "coder", "gone", "foureyes", "master", "architect"))
	rest := others(m, "master", "sentinel", "coder", "foureyes", "architect")
	want := append(append([]string{"master", "sentinel", "coder", "foureyes", "architect"}, rest...), "all")
	if got := pickOrder(t, m); !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
}

// No roles.toml, or one that cannot be read: master, then the panel's
// agents by name.
func TestChatPickOrderWithoutRolesTomlIsMasterThenByName(t *testing.T) {
	for name, body := range map[string]string{"missing": "", "unreadable": "[roles\n"} {
		m := tabShell(t, body)
		want := append(append([]string{"master"}, others(m, "master")...), "all")
		if got := pickOrder(t, m); !slices.Equal(got, want) {
			t.Fatalf("%s: rows %q, want %q", name, got, want)
		}
	}
}

// Tab and Shift+Tab end the selection of the text they leave (foureyes
// K5b nit): back in the text, a key types at the cursor, never over the
// old selection.
func TestChatTabEndsTheSelection(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, t.TempDir()), "coder")
	m = keys(t, typeText(t, m, "hello"), kShiftLeft, kShiftLeft, kBacktab, kBacktab, 'X')
	if c := m.ui.compose; c.focus != chatCompose || c.area.value() != "helXlo" {
		t.Fatalf("state %v, text %q: want helXlo", c.focus, c.area.value())
	}
}
