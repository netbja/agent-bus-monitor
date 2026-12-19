package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

// busmon's ACL rows and confirm box (acl-sync §2, §6; PR 2b).

func aclViewOf(t *testing.T, js string) aclView {
	t.Helper()
	var r aclReport
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatal(err)
	}
	return aclView{Known: true, Rep: r, At: shellNow.Add(-time.Minute)}
}

// Health's row: unknown is never fine; the person's lines, a block, a
// guarded removal or a failed addition are For you; reviewer additions alone
// are busmon's own; in sync and off are fine.
func TestACLHealthPlaces(t *testing.T) {
	for name, c := range map[string]struct {
		v       aclView
		place   guardian.Place
		state   string
		command string
	}{
		"refused":           {v: aclView{Refused: "the person's act, not coder's", At: shellNow}, place: guardian.PlaceNotMeasured, state: "not checked: the person's act"},
		"not checked yet":   {v: aclView{}, place: guardian.PlaceNotMeasured, state: "not checked yet"},
		"failed":            {v: aclView{Err: "acl check: admin does not log in", At: shellNow}, place: guardian.PlaceNotMeasured, state: "cannot be checked: acl check: admin does not log in"},
		"in sync":           {v: aclViewOf(t, aclJSONInSync), place: guardian.PlaceFine, state: "ACL in sync"},
		"off":               {v: aclViewOf(t, `{"state":"off","summary":"broker ACL off: nothing to sync","lines":[],"digest":""}`), place: guardian.PlaceFine, state: "broker ACL off"},
		"remote":            {v: aclViewOf(t, `{"state":"remote","note":"checked on the broker's host only","summary":"checked on the broker's host only","lines":[],"digest":""}`), place: guardian.PlaceNotMeasured, state: "checked on the broker's host only"},
		"elsewhere":         {v: aclViewOf(t, `{"state":"elsewhere","note":"managed from /src/ab","summary":"managed from /src/ab","lines":[],"digest":""}`), place: guardian.PlaceNotMeasured, state: "managed from /src/ab"},
		"the person's":      {v: aclViewOf(t, aclJSONDrift), place: guardian.PlaceForYou, state: "ACL out of sync", command: aclConfirmWord},
		"blocked":           {v: aclViewOf(t, aclJSONBlocked), place: guardian.PlaceForYou, state: "ACL blocked", command: "enter: the lines"},
		"guarded":           {v: aclViewOf(t, aclJSONGuarded), place: guardian.PlaceForYou, command: "enter: the lines"},
		"additions pending": {v: aclViewOf(t, aclJSONAuto), place: guardian.PlaceInHand},
		"addition failed": {v: func() aclView { v := aclViewOf(t, aclJSONAuto); v.AddErr = "locked"; return v }(),
			place: guardian.PlaceForYou, command: "enter: the lines"},
		"in sync, addition failed": {v: func() aclView { v := aclViewOf(t, aclJSONInSync); v.AddErr = "locked"; return v }(),
			place: guardian.PlaceForYou, command: "enter: the lines"},
		"unknown user": {v: aclViewOf(t, `{"state":"drift","summary":"ACL out of sync: ?1","digest":"6666666666666666","lines":[{"kind":"?","user":"x"}]}`),
			place: guardian.PlaceForYou, command: "enter: the lines"},
	} {
		t.Run(name, func(t *testing.T) {
			h := aclHealthOf(c.v)
			if h.place != c.place || !strings.HasPrefix(h.state, c.state) || h.command != c.command {
				t.Fatalf("%+v", h)
			}
		})
	}
}

// The page: the row in its place, counted in the title; Enter's facts are
// the escaped lines and the digest; a selected For-you row's command is
// what y copies; no row without a watcher.
func TestHealthPageACLRow(t *testing.T) {
	v := aclViewOf(t, `{"state":"drift","summary":"ACL out of sync: +0 to add, -1 to remove, ~0 rules to update","digest":"abcdef0123456789","lines":[{"kind":"-","user":"rev:x\u202e:y"}]}`)
	v.Added = []string{"rev:demo:reviewer-codex"}
	title, body, items, _ := healthPageACL(nil, nil, shellNow, "demo", healthView{open: map[string]bool{aclHealthID: true}}, 120, &v)
	if !strings.Contains(title, "1 to do") {
		t.Errorf("title %q", title)
	}
	i := slices.IndexFunc(items, func(it healthItem) bool { return it.id == aclHealthID })
	if i < 0 {
		t.Fatalf("no ACL row: %+v", items)
	}
	plain := linesPlain(body)
	for _, want := range []string{"For you", aclHealthTitle, aclConfirmWord, "- \"rev:x\\u202e:y\" ? (unknown)", "digest abcdef0123456789", "added on their own: rev:demo:reviewer-codex"} {
		if !strings.Contains(plain, want) {
			t.Errorf("no %q in\n%s", want, plain)
		}
	}
	if strings.ContainsRune(plain, 0x202e) {
		t.Error("a bidi control reached the screen")
	}
	if _, _, _, p := healthPageACL(nil, nil, shellNow, "demo", healthView{sel: i}, 120, &v); p != aclConfirmWord {
		t.Errorf("plain %q", p)
	}
	if _, body, items, _ := healthPageACL(nil, nil, shellNow, "demo", healthView{}, 120, nil); slices.ContainsFunc(items, func(it healthItem) bool { return it.id == aclHealthID }) || strings.Contains(linesPlain(body), aclHealthTitle) {
		t.Error("a row without a watcher")
	}
	// Fine: folded with the fine ones, shown with all.
	in := aclViewOf(t, aclJSONInSync)
	if _, body, _, _ := healthPageACL(nil, nil, shellNow, "demo", healthView{}, 120, &in); strings.Contains(linesPlain(body), aclHealthTitle) {
		t.Error("a fine row shown folded")
	}
	if _, body, _, _ := healthPageACL(nil, nil, shellNow, "demo", healthView{all: true}, 120, &in); !strings.Contains(linesPlain(body), "ACL in sync") {
		t.Errorf("all:\n%s", linesPlain(body))
	}
	// Narrow: the For-you command on its own line.
	if _, body, _, _ := healthPageACL(nil, nil, shellNow, "demo", healthView{}, 80, &v); !strings.Contains(linesPlain(body), "    "+aclConfirmWord) {
		t.Errorf("narrow:\n%s", linesPlain(body))
	}
}

// Now's row: Needs you when the yes applies lines, Needs attention when
// only a block, a guarded removal, an unknown user or a failed addition
// stands; none when in sync, unknown, or only busmon's own additions.
func TestNowACLRow(t *testing.T) {
	for name, c := range map[string]struct {
		v       aclView
		section nowSection
		word    string
		note    string
		none    bool
	}{
		"the person's": {v: aclViewOf(t, aclJSONDrift), section: nowNeedsYou, word: "confirm"},
		"blocked":      {v: aclViewOf(t, aclJSONBlocked), section: nowAttention, word: "blocked", note: "default user on"},
		"guarded":      {v: aclViewOf(t, aclJSONGuarded), section: nowAttention, word: "blocked", note: "no template for project demo here"},
		"guarded and the person's": {v: aclViewOf(t, `{"state":"drift","summary":"s","digest":"7777777777777777","lines":[{"kind":"~","user":"agent"},{"kind":"-","user":"rev:demo:x","blocked":"no template for project demo here"}]}`),
			section: nowNeedsYou, word: "confirm", note: "no template"},
		"addition failed": {v: func() aclView { v := aclViewOf(t, aclJSONAuto); v.AddErr = "locked"; return v }(), section: nowAttention, note: "the automatic addition failed: locked"},
		"an unknown user": {v: aclViewOf(t, `{"state":"drift","summary":"s","digest":"7777777777777777","lines":[{"kind":"?","user":"weird"}]}`), section: nowAttention, word: "blocked"},
		"additions only":  {v: aclViewOf(t, aclJSONAuto), none: true},
		"in sync":         {v: aclViewOf(t, aclJSONInSync), none: true},
		"unknown":         {v: aclView{Err: "x", At: shellNow}, none: true},
		"refused":         {v: aclView{Refused: "x", At: shellNow}, none: true},
	} {
		t.Run(name, func(t *testing.T) {
			in := nowIn(shellNow)
			in.acl = c.v
			m := nowOf(in)
			i := slices.IndexFunc(m.Rows, func(r nowRow) bool { return r.Key == aclNowKey })
			if c.none {
				if i >= 0 {
					t.Fatalf("a row: %+v", m.Rows[i])
				}
				return
			}
			if i < 0 {
				t.Fatal("no row")
			}
			r := m.Rows[i]
			if r.Section != c.section || c.word != "" && r.State != c.word || !strings.Contains(r.Note, c.note) || r.Subject != Preview(c.v.Rep.Summary) || r.Owner != in.self {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// aclShell is a shell with a drift for the person, its watcher faked.
func aclShell(t *testing.T, f *aclFake, env map[string]string, ancestor string, aerr error) Model {
	t.Helper()
	m := shellWith(t, 140, 40, shellConfig{}, false)
	m.cfg.acl = aclWatchOf(f, "")
	m.cfg.getenv = func(k string) string { return env[k] }
	m.cfg.ancestor = func(context.Context) (string, error) { return ancestor, aerr }
	snap := m.snap
	snap.acl = aclViewOf(t, aclJSONDrift)
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	m.focusTab(PanelNow)
	m.refresh()
	return m
}

// aclV opens the box as the person does: the ACL card in master's chat, the
// send key on an empty input (board-redesign §4.1, §4.3: no Board card).
func aclV(t *testing.T, m Model) Model {
	t.Helper()
	m.refresh()
	card, ok := inboxCardOf(&m, "acl", "")
	if !ok {
		t.Fatalf("no ACL card in master's chat: %+v", m.inboxOpen())
	}
	return keys(t, inboxFocusOn(t, openChat(t, m, "master"), card.key), kCtrlS)
}

var (
	kEnterACL = tea.Key{Code: tea.KeyEnter}
	kEscACL   = tea.Key{Code: tea.KeyEscape}
	kBackACL  = tea.Key{Code: tea.KeyBackspace}
)

// An agent-run busmon opens no box and runs nothing.
func TestACLConfirmRefusesAnAgent(t *testing.T) {
	for name, c := range map[string]struct {
		env      map[string]string
		ancestor string
		err      error
	}{
		"AGENT_BUS_AGENT":       {env: map[string]string{"AGENT_BUS_AGENT": "coder"}},
		"an agent ancestor":     {ancestor: "agent-bus-monitor/coder"},
		"ancestry not readable": {err: errors.New("broker down")},
	} {
		t.Run(name, func(t *testing.T) {
			f := &aclFake{answers: map[string][]aclAnswer{}}
			m := aclV(t, aclShell(t, f, c.env, c.ancestor, c.err))
			if m.ui.acl != nil || !m.ui.flashErr || len(f.verbs()) != 0 {
				t.Fatalf("box %v, flash %q, calls %q", m.ui.acl != nil, m.ui.flash, f.verbs())
			}
		})
	}
}

// The person's busmon: v opens the box with the exact lines and digest;
// anything but yes runs nothing; yes runs acl sync --all with that digest,
// as the person; the result is said and the drift checked again.
func TestACLConfirmRunsThePersonsYes(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: `{"state":"in-sync","summary":"x","lines":[],"digest":"","applied":[{"kind":"-","user":"rev:old:reviewer-codex"},{"kind":"~","user":"agent"}]}`}}}}
	m := aclV(t, aclShell(t, f, nil, "", nil))
	if m.ui.acl == nil || m.ui.acl.rep.Digest != "abcdef0123456789" {
		t.Fatal("no box")
	}
	screen := m.grid().plain()
	for _, want := range []string{"Broker ACL", "- rev:old:reviewer-codex", "~ agent (+~*:outbox:*:result)", "digest abcdef0123456789", "Type yes"} {
		if !strings.Contains(screen, want) {
			t.Errorf("no %q in the box:\n%s", want, screen)
		}
	}
	m = keys(t, m, 'n', 'o', kEnterACL)
	if m.ui.acl == nil || !strings.Contains(m.ui.acl.note, "type yes") || len(f.verbs()) != 0 {
		t.Fatalf("no: box %v calls %q", m.ui.acl != nil, f.verbs())
	}
	m = keys(t, m, kBackACL, kBackACL, 'y', 'e', 's')
	m, cmd := pressCmd(t, m, kEnterACL)
	if m.ui.acl == nil || !m.ui.acl.busy || cmd == nil {
		t.Fatal("yes ran nothing")
	}
	select {
	case <-m.cfg.acl.kick:
		t.Fatal("kicked before the answer")
	default:
	}
	m = run(t, m, cmd)
	if calls := f.verbs(); !slices.Equal(calls, []string{"acl sync --all --expect abcdef0123456789 --by charlie --json"}) {
		t.Fatalf("calls %q", calls)
	}
	if m.ui.acl != nil || m.ui.flashErr || m.ui.flash != "broker ACL synced: 2 lines applied" {
		t.Fatalf("box %v flash %q", m.ui.acl != nil, m.ui.flash)
	}
	select {
	case <-m.cfg.acl.kick:
	default:
		t.Error("the drift not checked again")
	}
}

// The yes is checked against the refusal again when typed: a box opened
// before an agent took the busmon over runs nothing.
func TestACLConfirmChecksTheRefusalAgain(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{}}
	env := map[string]string{}
	m := aclV(t, aclShell(t, f, env, "", nil))
	env["AGENT_BUS_AGENT"] = "coder"
	m = keys(t, m, 'y', 'e', 's', kEnterACL)
	if m.ui.acl != nil || !m.ui.flashErr || len(f.verbs()) != 0 {
		t.Fatalf("box %v flash %q calls %q", m.ui.acl != nil, m.ui.flash, f.verbs())
	}
}

// A changed drift: the box shows the fresh lines and digest, the word typed
// again; the next yes carries the new digest. A failure is said, the box
// closed.
func TestACLConfirmChangedAndFailed(t *testing.T) {
	changed := `{"state":"drift","summary":"ACL out of sync: +0 to add, -2 to remove, ~0 rules to update","digest":"9999999999999999","lines":[{"kind":"-","user":"rev:a:b"},{"kind":"-","user":"rev:c:d"}],"applied":[],"error":"the drift changed since you confirmed: look again"}`
	f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: changed, code: 3}, {out: `{"state":"drift","summary":"x","lines":[],"digest":"","error":"users.acl not saved"}`, code: 1}}}}
	m := keys(t, aclV(t, aclShell(t, f, nil, "", nil)), 'y', 'e', 's')
	m, cmd := pressCmd(t, m, kEnterACL)
	m = run(t, m, cmd)
	if m.ui.acl == nil || m.ui.acl.rep.Digest != "9999999999999999" || m.ui.acl.typed != "" || m.ui.acl.busy || !strings.Contains(m.ui.acl.note, "changed") {
		t.Fatalf("box %+v", m.ui.acl)
	}
	if screen := m.grid().plain(); !strings.Contains(screen, "- rev:c:d") || !strings.Contains(screen, "digest 9999999999999999") {
		t.Errorf("fresh lines not shown:\n%s", screen)
	}
	m = keys(t, m, 'y', 'e', 's')
	m, cmd = pressCmd(t, m, kEnterACL)
	m = run(t, m, cmd)
	if calls := f.verbs(); len(calls) != 2 || !strings.Contains(calls[1], "--expect 9999999999999999") {
		t.Fatalf("calls %q", calls)
	}
	if m.ui.acl != nil || !m.ui.flashErr || !strings.Contains(m.ui.flash, "users.acl not saved") {
		t.Fatalf("box %v flash %q", m.ui.acl != nil, m.ui.flash)
	}
}

// v with nothing for the person, or a busmon that runs no check: no box.
// Esc closes the box; a busy box ignores keys.
func TestACLConfirmEdges(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{}}
	m2 := aclShell(t, f, nil, "", nil)
	m2.cfg.acl = nil
	if m2 = aclV(t, m2); m2.ui.acl != nil || !m2.ui.flashErr {
		t.Errorf("no watcher: box %v flash %q", m2.ui.acl != nil, m2.ui.flash)
	}
	m2 = aclShell(t, f, nil, "", nil)
	snap := m2.snap
	snap.acl = aclViewOf(t, aclJSONGuarded)
	m2 = step(t, m2, pollMsg{snap: snap, at: shellNow})
	if _, ok := inboxCardOf(&m2, "acl", ""); ok { // the guarded drift is the Board's Blocked card, nothing to confirm
		t.Error("a card to confirm a drift with nothing to confirm")
	}
	m := aclShell(t, f, nil, "", nil)
	m = keys(t, aclV(t, m), kEscACL)
	if m.ui.acl != nil {
		t.Error("esc left the box open")
	}
	m = keys(t, aclV(t, m), 'y')
	m.ui.acl.busy = true
	if m = keys(t, m, kEscACL, 'x'); m.ui.acl == nil || m.ui.acl.typed != "y" {
		t.Errorf("a busy box took keys: %+v", m.ui.acl)
	}
}

// Many lines: the box scrolls; the last one is reachable.
func TestACLConfirmScrolls(t *testing.T) {
	var ls []string
	for i := 0; i < 60; i++ {
		ls = append(ls, `{"kind":"-","user":"rev:p`+string(rune('a'+i%26))+`:r`+strings.Repeat("x", i/26+1)+`"}`)
	}
	js := `{"state":"drift","summary":"many","digest":"8888888888888888","lines":[` + strings.Join(ls, ",") + `]}`
	f := &aclFake{answers: map[string][]aclAnswer{}}
	m := aclShell(t, f, nil, "", nil)
	snap := m.snap
	snap.acl = aclViewOf(t, js)
	m.snap = snap
	m = aclV(t, m)
	if m.ui.acl == nil {
		t.Fatal("no box")
	}
	last := "- rev:ph:rxxx"
	if strings.Contains(m.grid().plain(), last) {
		t.Fatal("all lines fit: the test needs more")
	}
	for i := 0; i < 80; i++ {
		m = keys(t, m, tea.Key{Code: tea.KeyDown})
	}
	if screen := m.grid().plain(); !strings.Contains(screen, last) || !strings.Contains(screen, "digest 8888888888888888") {
		t.Errorf("the last line not reachable:\n%s", screen)
	}
}

// F5 checks the drift again.
func TestHealthPageKicksTheACLCheck(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{}}
	m := aclShell(t, f, nil, "", nil)
	m.push(page{kind: ovHealth})
	select {
	case <-m.cfg.acl.kick:
	default:
		t.Fatal("no check asked")
	}
	if !strings.Contains(m.grid().plain(), aclHealthTitle) {
		t.Errorf("no ACL row on F5:\n%s", m.grid().plain())
	}
}

// Security 2a nit a: an acl-sync audit entry's detail (a live rule's token)
// reaches the Audit page with its C0, C1 and bidi controls taken out.
func TestAuditPageACLDetail(t *testing.T) {
	e := bus.AuditEntry{ID: "1-0", At: shellNow.UnixMilli(), Action: "acl-sync", Actor: "charlie", Outcome: "ok",
		Target: "agent", Detail: "rules: +~x\u009b31m\u202eevil\u2066\u001b[0m", Ref: "abcdef0123456789"}
	_, body, _ := auditBody(auditView{loaded: true, entries: []bus.AuditEntry{e}, open: map[string]bool{"1-0": true}}, 0, time.UTC, 140)
	plain := linesPlain(body)
	if !strings.Contains(plain, "rules: +~x31mevil[0m") {
		t.Errorf("detail not shown:\n%s", plain)
	}
	for _, r := range []rune{0x9b, 0x202e, 0x2066, 0x1b} {
		if strings.ContainsRune(plain, r) {
			t.Errorf("%U reached the page", r)
		}
	}
}

// Enter on Now's ACL row: the drawer shows the escaped lines (now-tab-
// readability: at most three, the first and how many more) and says v opens
// the box; r writes no message.
func TestNowACLDrawerAndNoReply(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{}}
	m := aclShell(t, f, nil, "", nil)
	snap := m.snap
	snap.acl = aclViewOf(t, aclJSONBlocked) // the Board's ACL card: a drift the yes cannot apply, in Blocked (the person's lines are master's chat's card, board-redesign §4.3)
	snap.acl.Rep.Lines = append([]aclLine{{Kind: "?", User: "a\nb"}}, snap.acl.Rep.Lines...)
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	if !m.selectCardKey(aclNowKey) { // its drawer's lines in the detail pane (board-redesign §3.2)
		t.Fatalf("no ACL card on the Board: %q", m.lists.now.Selected())
	}
	screen := m.grid().plain()
	if want := `? "a\nb" ? (unknown)`; !strings.Contains(screen, want) {
		t.Errorf("no %q in the drawer:\n%s", want, screen)
	}
	if want := "more lines: v opens its box"; !strings.Contains(drawerFlat(m), want) { // on two lines in a quarter's pane (board-v3-plan §3.1)
		t.Errorf("no %q in the drawer:\n%s", want, drawerFlat(m))
	}
	m = keys(t, m, 'r')
	if m.ui.line == lineNowReply || !m.ui.flashErr || !strings.Contains(m.ui.flash, "its own box") {
		t.Fatalf("line %v flash %q", m.ui.line, m.ui.flash)
	}
	// A reply line left open on the row (it changed under it) sends nothing.
	fw := &fakeWriter{}
	m.cfg.w = fw
	m.ui.line, m.ui.edit, m.ui.flash = lineNowReply, "hello", ""
	m = keys(t, m, kEnterACL)
	if !strings.Contains(m.ui.flash, "its own box") || len(fw.sent) != 0 {
		t.Fatalf("flash %q sent %v", m.ui.flash, fw.sent)
	}
}

// The yes applies only what the box shows (reviewer-codex on 2b): a box
// too small to show its lines, its digest and its question runs nothing on
// enter, and says why; once the window is large enough again, the same yes
// applies.
func TestACLConfirmRefusesWhatItCannotShow(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 21, Height: 40}, {Width: 140, Height: 5}, {Width: 40, Height: 40}, {Width: 140, Height: 7}} {
		f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: `{"state":"in-sync","summary":"x","lines":[],"digest":"","applied":[{"kind":"~","user":"agent"}]}`}}}}
		m := keys(t, aclV(t, aclShell(t, f, nil, "", nil)), 'y', 'e', 's')
		m = step(t, m, size)
		if m.ui.acl == nil {
			t.Fatalf("%v: the box closed on a resize", size)
		}
		if strings.Contains(m.grid().plain(), "Type yes") {
			t.Fatalf("%v: the box is drawn: pick a smaller size", size)
		}
		m, cmd := pressCmd(t, m, kEnterACL)
		if cmd != nil || len(f.verbs()) != 0 || m.ui.acl == nil || m.ui.acl.busy {
			t.Fatalf("%v: applied unseen: %q", size, f.verbs())
		}
		if !strings.Contains(m.ui.flash, "too small") || !m.ui.flashErr {
			t.Errorf("%v: flash %q", size, m.ui.flash)
		}
		m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
		if screen := m.grid().plain(); !strings.Contains(screen, "digest abcdef0123456789") || !strings.Contains(screen, "~ agent") {
			t.Fatalf("%v: not shown once large:\n%s", size, screen)
		}
		m, cmd = pressCmd(t, m, kEnterACL)
		if cmd == nil {
			t.Fatalf("%v: the yes ran nothing once shown", size)
		}
		run(t, m, cmd)
		if !slices.Equal(f.verbs(), []string{"acl sync --all --expect abcdef0123456789 --by charlie --json"}) {
			t.Errorf("%v: calls %q", size, f.verbs())
		}
	}
}

// Lines below the box's fold have not been shown: the yes waits until ↓ has
// brought the last one on screen.
func TestACLConfirmNeedsEveryLineShown(t *testing.T) {
	var ls []string
	for i := 0; i < 60; i++ {
		ls = append(ls, `{"kind":"-","user":"rev:p`+string(rune('a'+i%26))+`:r`+strings.Repeat("x", i/26+1)+`"}`)
	}
	js := `{"state":"drift","summary":"many","digest":"8888888888888888","lines":[` + strings.Join(ls, ",") + `]}`
	f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: `{"state":"in-sync","summary":"x","lines":[],"digest":"","applied":[]}`}}}}
	m := aclShell(t, f, nil, "", nil)
	snap := m.snap
	snap.acl = aclViewOf(t, js)
	m.snap = snap
	m = keys(t, aclV(t, m), 'y', 'e', 's')
	m, cmd := pressCmd(t, m, kEnterACL)
	if cmd != nil || len(f.verbs()) != 0 || !strings.Contains(m.ui.acl.note, "↓") {
		t.Fatalf("applied with lines unseen: %q note %q", f.verbs(), m.ui.acl.note)
	}
	last := "- rev:ph:rxxx"
	downs := 0
	for !strings.Contains(m.grid().plain(), last) {
		if _, cmd := pressCmd(t, m, kEnterACL); cmd != nil || len(f.verbs()) != 0 {
			t.Fatalf("applied after %d ↓, before the last line was shown", downs)
		}
		m = keys(t, m, tea.Key{Code: tea.KeyDown})
		downs++
	}
	// Seen to the end, then scrolled back up: every line was shown once.
	m = keys(t, m, tea.Key{Code: tea.KeyUp}, tea.Key{Code: tea.KeyUp})
	if _, cmd := pressCmd(t, m, kEnterACL); cmd == nil {
		t.Fatalf("every line seen, the yes ran nothing: note %q", m.ui.acl.note)
	}
}

// A long ~ detail is wrapped, never cut (security on 2b): every token of
// the line the digest binds comes on screen before the yes applies it.
func TestACLConfirmShowsLongLinesWhole(t *testing.T) {
	var toks []string
	for i := 0; i < 60; i++ {
		toks = append(toks, fmt.Sprintf("+tok%03d", i))
	}
	js := `{"state":"drift","summary":"one long","digest":"9999999999999999","lines":[{"kind":"~","user":"agent","detail":"` + strings.Join(toks, " ") + `"}]}`
	f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: `{"state":"in-sync","summary":"x","lines":[],"digest":"","applied":[]}`}}}}
	m := aclShell(t, f, nil, "", nil)
	m = step(t, m, tea.WindowSizeMsg{Width: 60, Height: 14})
	snap := m.snap
	snap.acl = aclViewOf(t, js)
	m.snap = snap
	m = keys(t, aclV(t, m), 'y', 'e', 's')
	seen := map[string]bool{}
	look := func() {
		screen := m.grid().plain()
		if strings.Contains(screen, "+tok") && strings.Contains(screen, GlyphEllipsis+"\n") {
			t.Fatalf("a line is cut:\n%s", screen)
		}
		for _, tok := range toks {
			if strings.Contains(screen, tok+" ") || strings.Contains(screen, tok+")") {
				seen[tok] = true
			}
		}
	}
	look()
	for steps := 0; len(seen) < len(toks); steps++ {
		if _, cmd := pressCmd(t, m, kEnterACL); cmd != nil || len(f.verbs()) != 0 {
			t.Fatalf("applied with %d of %d tokens shown", len(seen), len(toks))
		}
		m = keys(t, m, tea.Key{Code: tea.KeyDown})
		look()
		if steps > 200 {
			t.Fatalf("tokens never shown: %d of %d", len(seen), len(toks))
		}
	}
	if _, cmd := pressCmd(t, m, kEnterACL); cmd == nil {
		t.Fatalf("every token shown, the yes ran nothing: %q", m.ui.acl.note)
	}
}
