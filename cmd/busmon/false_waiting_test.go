package main

import (
	"testing"
	"time"
)

// false-waiting (master, 1798729979147-0): an agent that declares waiting with
// no open ask is no decision of the person's. busmon shows its words, and
// nothing of it counts, rings, fades or makes a card; a prompt in its terminal
// still does.

const waitWords = "for PR 12 to merge"

// waitShell is master's chat over a board where coder alone may wait: it
// declares waiting, its client's prompt seen or not.
func waitShell(t *testing.T, prompt bool) Model {
	t.Helper()
	return inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, _ *Model) {
		a := &agentState{state: "waiting", message: waitWords, stateAt: shellNow.Add(-time.Minute), lastSeen: shellNow, registered: true, pid: 10}
		if prompt {
			a.obsPrompt, a.obsState, a.obsOwnPID, a.obsAt, a.obsSince = true, "blocked", true, shellNow, shellNow.Add(-time.Minute)
		}
		st := bnShared(t)
		st.agents["coder"] = a
		*s = takeSnapshot(st, shellNow)
	}})
}

func waitItems(m Model) (n int) {
	for _, it := range forYou(m.snap, nil) {
		if it.Rank == rankWait && it.Agent == "coder" {
			n++
		}
	}
	return n
}

func TestDeclaredWaitingIsNoDecision(t *testing.T) {
	for _, prompt := range []bool{false, true} {
		m := waitShell(t, prompt)
		a, want := m.snap.agents["coder"], 0
		if prompt {
			want = 1
		}
		if n := waitItems(m); n != want {
			t.Errorf("prompt %v: %d For you items, want %d", prompt, n, want)
		}
		if n := waitingQuestions(m.snap.agents); n != want {
			t.Errorf("prompt %v: the header counts %d, want %d", prompt, n, want)
		}
		if n := len(asksFor(m.snap.agents)); n != want {
			t.Errorf("prompt %v: the bell has %d, want %d", prompt, n, want)
		}
		cards := 0
		for _, c := range m.inboxOpen() {
			if c.agent == "coder" {
				cards++
			}
		}
		if cards != want {
			t.Errorf("prompt %v: %d cards in the chat, want %d", prompt, cards, want)
		}
		glyph, word, role, group := stateLook(a)
		if prompt {
			if word != "blocked" || role != RoleAttention || group != 0 {
				t.Errorf("a prompt behind a declared wait reads %q", word)
			}
			continue
		}
		if glyph != GlyphIdle || word != "waiting" || role != RoleMuted || group != 4 {
			t.Errorf("a declared wait looks like %q %q %v %d", glyph, word, role, group)
		}
		if _, why := standingOf(a, m.now); why != "waiting: "+waitWords {
			t.Errorf("the agents' line says %q", why)
		}
		for _, seg := range agentRow(iconsOff, "coder", a, false, TierWide, 120, m.now) {
			if seg.Fade > 0 {
				t.Errorf("its row fades: %+v", seg)
			}
		}
	}
}

// Its own question still makes it a decision, in the same words as before.
func TestWaitingWithAnAskIsADecision(t *testing.T) {
	a := &agentState{state: "waiting", message: "which one", stateAt: shellNow, openAsk: 1}
	if g, w, r, grp := stateLook(a); g != GlyphHuman || w != "waiting" || r != RoleAttention || grp != 0 || !waitsForPerson(a) {
		t.Errorf("%q %q %v %d", g, w, r, grp)
	}
	if _, why := standingOf(a, shellNow); why != "waits for you: which one" {
		t.Errorf("the agents' line says %q", why)
	}
}
