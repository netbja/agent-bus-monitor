package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// keyTap keeps the keys a program reads, and ends it soon after the first.
type keyTap struct{ got *[]tea.KeyPressMsg }

func (keyTap) Init() tea.Cmd  { return nil }
func (keyTap) View() tea.View { return tea.NewView("") }
func (k keyTap) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if p, ok := msg.(tea.KeyPressMsg); ok {
		*k.got = append(*k.got, p)
		return k, tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return tea.Quit() })
	}
	return k, nil
}

// terminalKeys is what the terminal's reader makes of bytes that come at once.
func terminalKeys(t *testing.T, raw string) []tea.KeyPressMsg {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer w.Close()
	go w.Write([]byte(raw))
	var got []tea.KeyPressMsg
	if _, err := tea.NewProgram(keyTap{&got}, tea.WithContext(ctx), tea.WithInput(r), tea.WithOutput(io.Discard), tea.WithoutSignals()).Run(); err != nil {
		t.Fatalf("%q: %v (keys %v)", raw, err, got)
	}
	return got
}

// typeRaw gives m the keys of raw, each y's short wait and each write run.
func typeRaw(t *testing.T, m Model, raw string) Model {
	t.Helper()
	for _, k := range terminalKeys(t, raw) {
		next, cmd := m.Update(k)
		if m = next.(Model); cmd == nil {
			continue
		}
		msg := cmd()
		next, cmd = m.Update(msg)
		m = run(t, next.(Model), cmd)
	}
	return m
}

// Esc is the no. A key right after it comes joined to it, as Alt and that key
// (foureyes on 2821f2bde): the box closes, whatever the key, nothing is sent.
func TestMergeEscJoinedToAKeyIsNo(t *testing.T) {
	for name, raw := range map[string]string{
		"y": "\x1by", "Y": "\x1bY", "n": "\x1bn", "m": "\x1bm", "enter": "\x1b\r", "ctrl+y": "\x1b\x19",
	} {
		t.Run(name, func(t *testing.T) {
			if ks := terminalKeys(t, raw); len(ks) != 1 || !ks[0].Mod.Contains(tea.ModAlt) {
				t.Fatalf("%q is read as %v, want one key with Alt", raw, ks)
			}
			m, f, _ := mergeBox(t)
			wantNoYes(t, typeRaw(t, m, raw), f, false, "")
		})
	}
	// y alone, through the same reader, is still the yes.
	m, f, _ := mergeBox(t)
	wantYes(t, typeRaw(t, m, "y"), f)
}

// Esc within a y's short wait takes it back, alone or joined to a key.
func TestMergeEscAfterYIsNo(t *testing.T) {
	for name, esc := range map[string]string{"esc": "\x1b", "esc y": "\x1by"} {
		t.Run(name, func(t *testing.T) {
			m, f, wait := mergeBox(t)
			next, tick := m.Update(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"}))
			wait(10 * time.Millisecond)
			m = typeRaw(t, next.(Model), esc)
			m, cmd := endTick(m, tick)
			wantNoYes(t, run(t, m, cmd), f, false, "")
		})
	}
}

// The guardrail box, its word typed: Esc joined to Enter is no there too. The
// problem picker closes and opens no window.
func TestMergeEscJoinedToEnterInTheOtherBoxes(t *testing.T) {
	wait := handClock(t)
	m, f := yesShell(t)
	m.cfg.st.mergeQ.Items[0].Guardrail = []string{"tests/acceptance/x_test.go"}
	m = keys(t, onMergePage(t, yesPoll(t, m, shellNow), mrGreen), 'm')
	wait(time.Second)
	m = typeText(t, m, guardrailWord)
	if g := m.grid().plain(); !strings.Contains(g, guardrailWord) {
		t.Fatalf("the word is not typed:\n%s", g)
	}
	wantNoYes(t, typeRaw(t, m, "\x1b\r"), f, false, "")

	m, f = yesShell(t)
	m = typeRaw(t, keys(t, onMergePage(t, m, mrGreen), 'p'), "\x1b\r")
	wantNoYes(t, m, f, false, "")
	if m.ui.compose != nil {
		t.Fatal("the picker's Esc opened the window")
	}
}
