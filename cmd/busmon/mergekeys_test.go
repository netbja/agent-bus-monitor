package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon's m and p (merge-ready §6, step 3).

// mergeFake is the shell's writer with the person's merge yes recorded.
type mergeFake struct {
	*fakeWriter
	mu    sync.Mutex
	calls []string
}

func (f *mergeFake) TypedMergeApproval(_ context.Context, person string, n int, head string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, person+" "+head)
	if n != 309 {
		return "", "", errors.New("unexpected PR")
	}
	return "merge:309:0123456789abcdef", "5-0", nil
}

func (f *mergeFake) TypedGuardrailMergeApproval(_ context.Context, person string, n int, head string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "guardrail "+person+" "+head)
	if n != 309 {
		return "", "", errors.New("unexpected PR")
	}
	return "merge:309:0123456789abcdef", "5-0", nil
}

// mkShell is the merge-ready shell with its writer, the person's
// environment (env) and ancestry (ancestor, err).
func mkShell(t *testing.T, env map[string]string, ancestor string, err error) (Model, *mergeFake) {
	t.Helper()
	m := mreadyShell(t, 120, 40)
	f := &mergeFake{fakeWriter: &fakeWriter{}}
	m.cfg.w = f
	m.cfg.getenv = func(k string) string { return env[k] }
	m.cfg.ancestor = func(context.Context) (string, error) { return ancestor, err }
	return m, f
}

// onMergePage is m with the merge page of head open.
func onMergePage(t *testing.T, m Model, head string) Model {
	t.Helper()
	m = run(t, m, m.push(page{kind: ovMerge, key: head}))
	if p := m.rd.top(); p == nil || p.kind != ovMerge {
		t.Fatalf("no merge page for %s", head)
	}
	return m
}

// An agent-run busmon never produces the yes: AGENT_BUS_AGENT set, a
// registered agent among its ancestors, an ancestry that cannot be read. m on
// a green row shows the refusal, opens nothing and writes nothing.
func TestMergeKeyRefusesAnAgent(t *testing.T) {
	for name, c := range map[string]struct {
		env      map[string]string
		ancestor string
		err      error
		want     string
	}{
		"AGENT_BUS_AGENT":       {env: map[string]string{"AGENT_BUS_AGENT": "coder"}, want: "not coder's"},
		"an agent ancestor":     {ancestor: "agent-bus-monitor/coder", want: "runs under the agent"},
		"ancestry not readable": {err: errors.New("broker down"), want: "cannot check"},
	} {
		t.Run(name, func(t *testing.T) {
			m, f := mkShell(t, c.env, c.ancestor, c.err)
			m = keys(t, onMergePage(t, m, mrGreen), 'm')
			if m.ui.merge != nil || !m.ui.flashErr || !strings.Contains(m.ui.flash, c.want) || len(f.calls) != 0 || len(f.sent) != 0 {
				t.Fatalf("dialog %v, flash %q, calls %v, sent %v", m.ui.merge != nil, m.ui.flash, f.calls, f.sent)
			}
		})
	}
}

// The person's busmon: m opens the confirm; anything but yes sends nothing;
// yes writes the typed yes for that PR and head, as the person.
func TestMergeKeyWritesThePersonsYes(t *testing.T) {
	m, f := mkShell(t, nil, "", nil)
	m = keys(t, onMergePage(t, m, mrGreen), 'm')
	if m.ui.merge == nil || m.ui.merge.problem {
		t.Fatalf("no confirm: flash %q", m.ui.flash)
	}
	if g := m.grid().plain(); !strings.Contains(g, "Merge PR 309 ("+mrGreen[:12]+")? Type yes") {
		t.Fatalf("the question:\n%s", g)
	}
	m = keys(t, m, 'y', 'e', kEnter)
	if m.ui.merge == nil || len(f.calls) != 0 || !strings.Contains(m.grid().plain(), "type yes to merge") {
		t.Fatalf("ye sent or closed: calls %v", f.calls)
	}
	// Esc cancels: nothing written.
	m = keys(t, m, kBackspce, kBackspce, 'y', 'e', 's', kEsc)
	if m.ui.merge != nil || len(f.calls) != 0 {
		t.Fatalf("esc: dialog %v, calls %v", m.ui.merge != nil, f.calls)
	}
	m = pressRun(t, keys(t, m, 'm', 'y', 'e', 's'), kEnter)
	if m.ui.merge != nil || len(f.calls) != 1 || f.calls[0] != "charlie "+mrGreen || m.ui.flashErr || !strings.Contains(m.ui.flash, "PR 309 went to master") {
		t.Fatalf("after yes: dialog %v, calls %v, flash %q", m.ui.merge != nil, f.calls, m.ui.flash)
	}
}

// The refusal is checked again before the write: an environment that became
// an agent's while the confirm was open writes nothing.
func TestMergeKeyChecksAgainBeforeWriting(t *testing.T) {
	m, f := mkShell(t, nil, "", nil)
	m = keys(t, onMergePage(t, m, mrGreen), 'm', 'y', 'e', 's')
	m.cfg.ancestor = func(context.Context) (string, error) { return "agent-bus-monitor/master", nil }
	m = keys(t, m, kEnter)
	if m.ui.merge != nil || len(f.calls) != 0 || !strings.Contains(m.ui.flash, "runs under the agent") {
		t.Fatalf("dialog %v, calls %v, flash %q", m.ui.merge != nil, f.calls, m.ui.flash)
	}
}

// m on a row that is not mergeable: nothing opens, the footer says why.
func TestMergeKeyNotReady(t *testing.T) {
	m, f := mkShell(t, nil, "", nil)
	m = keys(t, onMergePage(t, m, mrAmber), 'm')
	if m.ui.merge != nil || m.ui.flash != "m: not ready — conflict with dev" || len(f.calls) != 0 {
		t.Fatalf("dialog %v, flash %q", m.ui.merge != nil, m.ui.flash)
	}
	if g := m.grid().plain(); !strings.Contains(g, "m: not ready — conflict with dev") {
		t.Fatalf("the footer:\n%s", g)
	}
}

// Q1: an amber row on CI not read alone is mergeable; its confirm states the
// reason first, on its own line above the question.
func TestMergeKeyCINotReadFirst(t *testing.T) {
	m, _ := mkShell(t, nil, "", nil)
	snap := m.snap
	it := &snap.mergeQ.Items[0]
	it.Ready, it.CI, it.CIWhy, it.Reasons, it.Note = false, "unread", "ci.loop off", []string{"CI not read: ci.loop off"}, ""
	m.snap = snap
	m.refresh()
	m = keys(t, onMergePage(t, m, mrGreen), 'm')
	g := m.grid().plain()
	why, q := strings.Index(g, "CI not read: ci.loop off."), strings.Index(g, "Merge PR 309 (")
	if m.ui.merge == nil || why < 0 || q < 0 || why > q {
		t.Fatalf("the reason first:\n%s", g)
	}
}

// From the reminder: m and p on a merge row open the confirm and the picker;
// its footer names them.
func TestMergeKeysInTheReminder(t *testing.T) {
	m, _ := mkShell(t, nil, "", nil)
	items := mergeItems(m.snap)
	reminderOrder(items)
	m.ui.reminder = &reminderDialog{items: items}
	for i, it := range m.ui.reminder.items {
		if it.Head == mrGreen {
			m.ui.reminder.sel = i
		}
	}
	m.refresh()
	if g := m.grid().plain(); !strings.Contains(g, "m merge · p problem · x merged · i") {
		t.Fatalf("the reminder's footer:\n%s", g)
	}
	saved := *m.ui.reminder
	if m = keys(t, m, 'm'); m.ui.merge == nil || m.ui.merge.problem || m.ui.merge.it.Head != mrGreen || m.ui.reminder != nil {
		t.Fatalf("m: %+v", m.ui.merge)
	}
	m = keys(t, m, kEsc)
	m.ui.reminder = &saved
	if m = keys(t, m, 'p'); m.ui.merge == nil || !m.ui.merge.problem {
		t.Fatalf("p: %+v", m.ui.merge)
	}
}

// p routes per kind (Q2): request changes and CI red to the PR's author (its
// branch's request owner), woken, with master's copy as a note that wakes
// nobody; conflict and other to master. The text starts with the problem.
func TestMergeProblemRoutes(t *testing.T) {
	prefix := "[problem: %s] PR 309 (" + mrGreen + "): "
	for _, c := range []struct {
		kind  string
		downs int
		want  []string
	}{
		{"conflict", 0, []string{"cmd master " + strings.Replace(prefix, "%s", "conflict", 1) + "rebase please"}},
		{"CI red", 1, []string{"cmd coder " + strings.Replace(prefix, "%s", "CI red", 1) + "rebase please",
			"cmd master " + strings.Replace(prefix, "%s", "CI red", 1) + "rebase please intent=note context="}},
		{"request changes", 2, []string{"cmd coder " + strings.Replace(prefix, "%s", "request changes", 1) + "rebase please",
			"cmd master " + strings.Replace(prefix, "%s", "request changes", 1) + "rebase please intent=note context="}},
		{"other", 3, []string{"cmd master " + strings.Replace(prefix, "%s", "other", 1) + "rebase please"}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			m, f := mkShell(t, nil, "", nil)
			snap := m.snap
			snap.board = map[string]bus.BoardEntry{"request-priority": {Owner: "coder", State: "accepted", Branch: "feat/request-priority"}}
			m.snap = snap
			m = keys(t, onMergePage(t, m, mrGreen), 'p')
			for range c.downs {
				m = keys(t, m, kDown)
			}
			m = keys(t, m, kEnter)
			if m.ui.compose == nil {
				t.Fatalf("no compose window: flash %q", m.ui.flash)
			}
			for _, r := range "rebase please" {
				m = keys(t, m, r)
			}
			for i := 0; i < 2 && len(f.sent) == 0; i++ { // a recipient with an open ask holds the first send
				m = pressRun(t, m, kCtrlS)
			}
			if strings.Join(f.sent, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("sent:\n%s\nwant:\n%s\nflash %q", strings.Join(f.sent, "\n"), strings.Join(c.want, "\n"), m.ui.flash)
			}
		})
	}
}

// A problem's text never overwrites an unsent draft.
func TestMergeProblemKeepsADraft(t *testing.T) {
	m, _ := mkShell(t, nil, "", nil)
	keepDraft(&m, composeDraft{to: "@master", body: "half a thought"}) // the problem's recipient
	m = keys(t, onMergePage(t, m, mrGreen), 'p', kEnter)
	if c := m.ui.compose; c == nil || c.area.value() != "half a thought" || c.copyTo != "" {
		t.Fatalf("the draft: %+v", c)
	}
}

// A merge page offers m and p, never n p's stepping (the walk is gone,
// busmon-kanban §2).
func TestMergePageOffersMergeAndProblem(t *testing.T) {
	m, _ := mkShell(t, nil, "", nil)
	m = onMergePage(t, m, mrGreen)
	if !m.pageOffers(ActMergeProblem) || !m.pageOffers(ActMergeYes) || m.pageOffers(ActNextItem) || m.pageOffers(ActCopyThread) {
		t.Fatal("a merge page: m and p, no n, no Y")
	}
}

// The copy goes only after the directive; its failure is said, the
// directive standing (a retry would send it twice).
func TestSendCopyToMaster(t *testing.T) {
	p := planSend(sendInput{tgt: "coder", body: "x", directed: true, known: true, copyTo: "master"})
	f := &fakeWriter{failFor: map[string]bool{"master": true}}
	errs := p.exec(context.Background(), f, "charlie")
	if res, flash, isErr := p.outcome(errs, ""); res != sendPartial || !isErr || !strings.Contains(flash, "the copy to master failed") {
		t.Fatalf("a failed copy: %v %q", res, flash)
	}
	f = &fakeWriter{failFor: map[string]bool{"coder": true}}
	if errs = p.exec(context.Background(), f, "charlie"); len(f.sent) != 1 {
		t.Fatalf("a copy after a failed directive: %v", f.sent)
	}
	if res, _, _ := p.outcome(errs, ""); res != sendFailed {
		t.Fatalf("the directive failed: %v", res)
	}
	f = &fakeWriter{}
	if res, flash, _ := p.outcome(p.exec(context.Background(), f, "charlie"), ""); res != sendSent || !strings.Contains(flash, "a copy to master") {
		t.Fatalf("both sent: %v %q", res, flash)
	}
	// @all and a copy to the target itself take none.
	if p := planSend(sendInput{tgt: "master", body: "x", directed: true, known: true, copyTo: "master"}); p.copyTo != "" {
		t.Fatal("a copy to the target")
	}
}

// claude-bp §2.3 (Q4 = A): on a guardrail row the confirm lists the paths
// and asks for the word guardrail; yes sends nothing and says so; guardrail
// writes both proofs (the guardrail writer). A row whose paths were not
// classified asks the same and says why. The row comes from the poller's
// shared state through takeSnapshot.
func TestMergeKeyGuardrailNeedsTheWord(t *testing.T) {
	for name, c := range map[string]struct {
		guardrail  []string
		classified bool
		shows      string
	}{
		"guardrail paths": {[]string{".claude/hooks/x", "scripts/check.sh"}, true, "scripts/check.sh"},
		"not classified":  {nil, false, "paths not classified: treated as guardrail"},
	} {
		t.Run(name, func(t *testing.T) {
			m, f := mkShell(t, nil, "", nil)
			rec := mrRecord(shellNow)
			rec.Items[0].Guardrail, rec.Items[0].Classified = c.guardrail, c.classified
			st := &shared{mergeQ: rec, mergeQRead: true}
			s := takeSnapshot(st, shellNow)
			snap := m.snap
			snap.mergeQ, snap.mergeQRead = s.mergeQ, s.mergeQRead
			m.snap = snap
			m.refresh()
			m = onMergePage(t, m, mrGreen)
			if g := m.grid().plain(); !strings.Contains(g, "Guardrail") || !strings.Contains(g, guardrailLabel(rec.Items[0])) {
				t.Fatalf("the merge page lacks the guardrail field:\n%s", g)
			}
			m = keys(t, m, 'm')
			if m.ui.merge == nil {
				t.Fatalf("no confirm: flash %q", m.ui.flash)
			}
			g := m.grid().plain()
			for _, want := range []string{"guardrail change", c.shows, "Merge PR 309 (" + mrGreen[:12] + ")? Type guardrail"} {
				if !strings.Contains(g, want) {
					t.Fatalf("the confirm lacks %q:\n%s", want, g)
				}
			}
			m = keys(t, m, 'y', 'e', 's', kEnter)
			if m.ui.merge == nil || len(f.calls) != 0 || !strings.Contains(m.grid().plain(), "type guardrail to merge") {
				t.Fatalf("yes on a guardrail row: dialog %v, calls %v\n%s", m.ui.merge != nil, f.calls, m.grid().plain())
			}
			m = keys(t, m, kBackspce, kBackspce, kBackspce)
			m = keys(t, m, wordKeys("guardrail")...)
			m = pressRun(t, m, kEnter)
			if m.ui.merge != nil || len(f.calls) != 1 || f.calls[0] != "guardrail charlie "+mrGreen || m.ui.flashErr {
				t.Fatalf("after guardrail: dialog %v, calls %v, flash %q", m.ui.merge != nil, f.calls, m.ui.flash)
			}
		})
	}
}

// On an ordinary row the word guardrail is no yes: it sends nothing.
func TestMergeKeyGuardrailWordOnOrdinaryRow(t *testing.T) {
	m, f := mkShell(t, nil, "", nil)
	m = keys(t, onMergePage(t, m, mrGreen), 'm')
	m = keys(t, m, wordKeys("guardrail")...)
	m = keys(t, m, kEnter)
	if m.ui.merge == nil || len(f.calls) != 0 || !strings.Contains(m.grid().plain(), "type yes to merge") {
		t.Fatalf("guardrail on an ordinary row: calls %v", f.calls)
	}
}

// wordKeys are s's runes as keys' arguments.
func wordKeys(s string) []any {
	var out []any
	for _, r := range s {
		out = append(out, r)
	}
	return out
}

// The confirm lists at most guardrailMax lines of paths, the rest counted,
// the row's own "+N" included: 7 named and 3 more, 5 shown.
func TestGuardrailLinesCount(t *testing.T) {
	it := bus.MergeItem{Classified: true, Guardrail: []string{"a", "b", "c", "d", "e", "f", "g", "+3"}}
	got := guardrailLines(it)
	if len(got) != 1+guardrailMax || !strings.Contains(lineText(got[len(got)-1]), "… 5 more") {
		t.Fatalf("%d lines, last %q", len(got), lineText(got[len(got)-1]))
	}
	if got := guardrailLines(bus.MergeItem{Classified: true}); got != nil {
		t.Fatalf("an ordinary row: %v", got)
	}
}
