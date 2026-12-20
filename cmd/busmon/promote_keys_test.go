package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon's typed promotion (busmon-future §6.1, step 3).

const (
	pkSha   = "4aa07cdd0123456789abcdef0123456789abcdef"
	pkDecoy = "9bb18dee0123456789abcdef0123456789abcdef"
	pkAsk   = "1796800000000-0"
)

// pkKeys is keys with a string typed rune by rune.
func pkKeys(t *testing.T, m Model, ks ...any) Model {
	t.Helper()
	for _, k := range ks {
		if s, ok := k.(string); ok {
			for _, r := range s {
				m = keys(t, m, r)
			}
			continue
		}
		m = keys(t, m, k)
	}
	return m
}

// pkRecord is master's open record: the dialog's one source.
func pkRecord() *bus.PromoteRecord {
	return &bus.PromoteRecord{Ask: pkAsk, Sha: pkSha, Count: 122, Check: []string{"check green: 62 packages", "release gate ok \x1b[31mred", "update from v0.35 ok"}}
}

// pkAskOf is an open ask with one question qid, its text question.
func pkAskOf(id, from, qid, question string, now time.Time) bus.Ask {
	return bus.Ask{ID: id, From: from, Title: "Promote", State: "open", CreatedAt: now.UnixMilli(), Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{
		ID: qid, Header: "Promotion", Question: question, Options: []bus.AskOption{{Label: bus.PromoteYes, Recommended: true}}}}}}
}

// The row: master's open record whose ask is open is the promotion's row,
// in Needs you, its phrase with the sha (the one exception to nowScrub), and
// the ask is no row of its own. Without the record the ask is an ordinary
// ask; a record whose ask is not open, or not master's, draws nothing.
func TestNowPromotionRow(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.asks = []bus.Ask{pkAskOf(pkAsk, "master", bus.PromoteQID(pkSha), "Promote dev 4aa07cdd to main ?", now)}
	in.promote = pkRecord()
	m := nowOf(grouped(in))
	r := nowRowOf(t, m, "promote:"+pkSha)
	if r.Section != nowNeedsYou || r.Phrase != "release: dev 4aa07cdd checked, promotion to main" || r.Owner != "master" {
		t.Fatalf("row %v %q %q", r.Section, r.Phrase, r.Owner)
	}
	if len(r.Actions) != 1 || r.Actions[0] != "v promote" {
		t.Fatalf("actions %q", r.Actions)
	}
	if rowCount(m, "ask:"+pkAsk) != 0 {
		t.Fatal("the promotion's ask is a row of its own")
	}
	in.promote = nil
	if m := nowOf(grouped(in)); rowCount(m, "promote:"+pkSha) != 0 || rowCount(m, "ask:"+pkAsk) != 1 {
		t.Fatal("no record: the ask must be an ordinary ask row")
	}
	in.promote = pkRecord()
	in.asks = nil // the ask answered, withdrawn or gone
	if m := nowOf(grouped(in)); rowCount(m, "promote:"+pkSha) != 0 {
		t.Fatal("a record whose ask is not open draws a row")
	}
	in.asks = []bus.Ask{pkAskOf(pkAsk, "coder", bus.PromoteQID(pkSha), "Promote dev 4aa07cdd to main ?", now)}
	if m := nowOf(grouped(in)); rowCount(m, "promote:"+pkSha) != 0 || rowCount(m, "ask:"+pkAsk) != 1 {
		t.Fatal("an agent's ask under the record's id draws the promotion")
	}
}

// promoteFake is the shell's writer with the person's promotion yes recorded.
type promoteFake struct {
	*fakeWriter
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *promoteFake) TypedPromotionApproval(_ context.Context, person, askID, sha string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, person+" "+askID+" "+sha)
	return "7-0", f.err
}

// pkShell is a shell with master's open promotion, its ask's question
// rewritten to a decoy sha (the ask is agent-writable): the record is what
// counts. env and ancestor are the person's environment and ancestry.
func pkShell(t *testing.T, env map[string]string, ancestor string, err error) (Model, *promoteFake) {
	t.Helper()
	pinLocal(t)
	m := shellWith(t, 120, 40, shellConfig{}, false)
	snap := m.snap
	snap.pause = nil
	snap.asks = []bus.Ask{
		pkAskOf(pkAsk, "master", bus.PromoteQID(pkSha), "Promote dev 9bb18dee to main ?", shellNow),
		pkAskOf("1796800000001-0", "coder", bus.PromoteQID(pkDecoy), "Promote dev 9bb18dee to main ?", shellNow),
	}
	snap.promote = pkRecord()
	m.snap = snap
	f := &promoteFake{fakeWriter: &fakeWriter{}}
	m.cfg.w = f
	m.cfg.getenv = func(k string) string { return env[k] }
	m.cfg.ancestor = func(context.Context) (string, error) { return ancestor, err }
	m.refresh()
	return m, f
}

// onPromoteCard is m in master's chat, the promotion's card focused: the
// promotion names no task, so it is no Board card but a card in master's
// thread (board-redesign §3.1, §4.1); the send key on an empty input runs it.
func onPromoteCard(t *testing.T, m Model) Model {
	t.Helper()
	card, ok := inboxCardOf(&m, "promote", "")
	if !ok {
		t.Fatalf("no promotion card in master's chat: %+v", m.inboxOpen())
	}
	return inboxFocusOn(t, openChat(t, m, "master"), card.key)
}

// The dialog (§6.1): the card's send key opens the dialog; it says the
// question with the record's sha (never the ask's), master's check lines
// under "master says:" (cleaned), the count; anything but yes writes
// nothing; yes writes the person's yes to the record's ask and sha.
func TestPromotionDialogWritesThePersonsYes(t *testing.T) {
	m, f := pkShell(t, nil, "", nil)
	m = onPromoteCard(t, m)
	if m.ui.promote != nil {
		t.Fatal("focusing the card opened the dialog")
	}
	m = pkKeys(t, m, kCtrlS)
	if m.ui.promote == nil {
		t.Fatal("the card's send key opened no dialog")
	}
	got := m.grid().plain()
	for _, want := range []string{"Promote dev 4aa07cdd to main ?", "master says:", "check green: 62 packages", "release gate ok", "update from v0.35 ok",
		"fast-forward of 122 commits", "Type yes to confirm"} {
		if !strings.Contains(got, want) {
			t.Errorf("the dialog lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "9bb18dee") || strings.Contains(got, "\x1b") || strings.Contains(got, "[31m") {
		t.Fatalf("the dialog shows the ask's sha or a control sequence:\n%s", got)
	}
	for _, typed := range []string{"y", "1", "no", "yes please"} {
		m = pkKeys(t, m, typed, kEnter)
		if len(f.calls) != 0 || m.ui.promote == nil {
			t.Fatalf("%q: calls %v, dialog %v", typed, f.calls, m.ui.promote != nil)
		}
		for range typed {
			m = pkKeys(t, m, kBackspce)
		}
	}
	m = pressRun(t, pkKeys(t, m, "yes"), kEnter)
	if len(f.calls) != 1 || f.calls[0] != m.cfg.self+" "+pkAsk+" "+pkSha {
		t.Fatalf("calls %v", f.calls)
	}
	if m.ui.promote != nil || m.ui.flashErr || !strings.Contains(m.ui.flash, "master") {
		t.Fatalf("after: dialog %v, flash %q", m.ui.promote != nil, m.ui.flash)
	}
}

// esc closes the dialog with nothing written; a refused write says why.
func TestPromotionDialogEscAndRefusal(t *testing.T) {
	m, f := pkShell(t, nil, "", nil)
	m = pkKeys(t, onPromoteCard(t, m), kCtrlS, "ye", kEsc)
	if m.ui.promote != nil || len(f.calls) != 0 {
		t.Fatalf("esc: dialog %v, calls %v", m.ui.promote != nil, f.calls)
	}
	f.err = errors.New("ask refused: not master's open promotion")
	m = pressRun(t, pkKeys(t, onPromoteCard(t, m), kCtrlS, "yes"), kEnter)
	if len(f.calls) != 1 || !m.ui.flashErr || !strings.Contains(m.ui.flash, "not master's open promotion") {
		t.Fatalf("refused: calls %v, flash %q", f.calls, m.ui.flash)
	}
}

// An agent-run busmon never opens the dialog: AGENT_BUS_AGENT set, an agent
// among its ancestors, an ancestry that cannot be read.
func TestPromotionDialogRefusesAnAgent(t *testing.T) {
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
			m, f := pkShell(t, c.env, c.ancestor, c.err)
			m = pkKeys(t, onPromoteCard(t, m), kCtrlS)
			if m.ui.promote != nil || !m.ui.flashErr || len(f.calls) != 0 {
				t.Fatalf("dialog %v, flash %q, calls %v", m.ui.promote != nil, m.ui.flash, f.calls)
			}
		})
	}
}

// The ask panel (§6.3): a digit, enter or Other on master's open promotion
// opens the dialog, never an answer; on a promote- question the record does
// not name (an agent's look-alike), it is refused with "not master's open
// promotion"; nothing is written either way.
func TestAskPanelRefusesPromotionDigits(t *testing.T) {
	for _, key := range []any{'1', kEnter, 'o'} {
		m, f := pkShell(t, nil, "", nil)
		m = run(t, m, m.pushAsk(pkAsk))
		m = pkKeys(t, m, key)
		if m.ui.promote == nil || len(f.sent) != 0 || len(f.calls) != 0 {
			t.Fatalf("%v on master's promotion: dialog %v, sent %v, calls %v", key, m.ui.promote != nil, f.sent, f.calls)
		}
		m, f = pkShell(t, nil, "", nil)
		m = run(t, m, m.pushAsk("1796800000001-0"))
		m = pkKeys(t, m, key)
		if m.ui.promote != nil || len(f.sent) != 0 || !m.ui.flashErr || !strings.Contains(m.ui.flash, "not master's open promotion") {
			t.Fatalf("%v on a look-alike: dialog %v, sent %v, flash %q", key, m.ui.promote != nil, f.sent, m.ui.flash)
		}
	}
}

// Every answer path, not only the panel's digits (foureyes F1): the input
// line's "@master yes" (answerPrefilled) never opens the answer window on a
// promote- question; master's open one opens the dialog, the typed text is
// kept as a message draft to master, and nothing is answered.
func TestPromotionNeverAnsweredByText(t *testing.T) {
	m, f := pkShell(t, nil, "", nil)
	m = run(t, m, m.answerPrefilled("master", "yes"))
	if m.ui.compose != nil && m.ui.compose.kind == composeAnswer {
		t.Fatalf("the answer window opened on %s", m.ui.compose.qid)
	}
	m = pressRun(t, m, kCtrlS)
	if len(f.sent) != 0 || len(f.calls) != 0 {
		t.Fatalf("answered: sent %v, calls %v", f.sent, f.calls)
	}
	if m.ui.promote == nil {
		t.Fatal("master's open promotion: no dialog")
	}
	if d := m.draftOf("master"); d.to != "master" || d.body != "yes" {
		t.Fatalf("the typed text is not kept as a message draft: %+v", d)
	}
	// The look-alike: refused, nothing answered.
	m, f = pkShell(t, nil, "", nil)
	m = run(t, m, m.answerPrefilled("coder", "yes"))
	m = pressRun(t, m, kCtrlS)
	if len(f.sent) != 0 || m.ui.promote != nil || !m.ui.flashErr || !strings.Contains(m.ui.flash, "not master's open promotion") {
		t.Fatalf("look-alike: sent %v, dialog %v, flash %q", f.sent, m.ui.promote != nil, m.ui.flash)
	}
}

// The last funnel: an answer window already open on a promote- question
// (opened before the guard, or by any path) sends nothing on ctrl+S.
func TestPromotionComposeSendRefused(t *testing.T) {
	m, f := pkShell(t, nil, "", nil)
	a := m.snap.asks[0]
	m.ui.compose = &composeState{kind: composeAnswer, area: newField("yes", answerMaxRunes), agent: a.From, askID: a.ID, qid: a.Questions[0].ID, header: a.Questions[0].Header}
	m.layoutCompose()
	m = pressRun(t, m, kCtrlS)
	if len(f.sent) != 0 || len(f.calls) != 0 {
		t.Fatalf("answered: sent %v, calls %v", f.sent, f.calls)
	}
	if m.ui.promote == nil {
		t.Fatal("no dialog")
	}
}
