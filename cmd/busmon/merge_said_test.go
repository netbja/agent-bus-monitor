package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// merge-popup-stale (the person, typed; master's yes to the smaller fix):
// busmon marks the queue due while the person looks, says how old the pass
// is, and x on a merge row is his "already merged". It never runs git or gh.

// saidFake is the shell's writer with the due marks and statements recorded.
type saidFake struct {
	*fakeWriter
	mu    sync.Mutex
	due   int
	said  []string
	fails error
}

func (f *saidFake) MarkMergeQueueDue(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.due++
	return nil
}

func (f *saidFake) SayMerged(_ context.Context, person string, n int, head string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fails != nil {
		return f.fails
	}
	f.said = append(f.said, person+" "+bus.MergeSaidField(n, head))
	return nil
}

func saidShell(t *testing.T) (Model, *saidFake) {
	t.Helper()
	m := mreadyShell(t, 120, 40)
	f := &saidFake{fakeWriter: &fakeWriter{}}
	m.cfg.w = f
	m.cfg.getenv = func(string) string { return "" }
	m.cfg.ancestor = func(context.Context) (string, error) { return "", nil }
	return m, f
}

// withReminder opens the reminder on the merge rows, sel on head.
func withReminder(m Model, head string) Model {
	items := mergeItems(m.snap)
	reminderOrder(items)
	m.ui.reminder = &reminderDialog{items: items}
	for i, it := range items {
		if it.Head == head {
			m.ui.reminder.sel = i
		}
	}
	m.refresh()
	return m
}

// yes answers the open confirm and runs its write.
func yes(t *testing.T, m Model) Model {
	t.Helper()
	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"}))
	return run(t, next.(Model), cmd)
}

// While the person looks (popup on a merge row, or a merge page), at most
// one due mark per 30 s; nothing when he does not, or the project is read-only.
func TestMergeDueWhileLooking(t *testing.T) {
	m, f := saidShell(t)
	m.now = shellNow
	if cmd := m.mergeDue(); cmd != nil {
		t.Fatal("marked due with nothing open")
	}
	m = withReminder(m, mrGreen)
	cmd := m.mergeDue()
	if cmd == nil {
		t.Fatal("the popup on a merge row did not mark the queue due")
	}
	if _, ok := cmd().(mergeDueMsg); !ok || f.due != 1 {
		t.Fatalf("due %d", f.due)
	}
	m.now = shellNow.Add(29 * time.Second)
	if m.mergeDue() != nil {
		t.Fatal("a second mark within 30 s")
	}
	m.now = shellNow.Add(30 * time.Second)
	if cmd := m.mergeDue(); cmd == nil {
		t.Fatal("no mark after 30 s")
	}
	// A merge page on top, no popup: looking too.
	g, _ := saidShell(t)
	g.now = shellNow
	g = onMergePage(t, g, mrGreen)
	if g.mergeDue() == nil {
		t.Fatal("the merge page did not mark the queue due")
	}
	// A read-only project (a stopped one, switched to) writes no mark.
	r, rf := saidShell(t)
	r.now = shellNow
	r = withReminder(r, mrGreen)
	readOnlyOn(t, &r)
	if r.mergeDue() != nil || rf.due != 0 {
		t.Fatal("a read-only busmon marked the queue due")
	}
	// A popup with no merge row is not looking at the queue.
	h, _ := saidShell(t)
	h.now = shellNow
	h.ui.reminder = &reminderDialog{items: []attentionItem{{Rank: rankAsk, Key: "ask:1"}}}
	if h.mergeDue() != nil {
		t.Fatal("marked due for a popup without a merge row")
	}
}

// The popup's title says how old its pass is, and why when it failed.
func TestMergePopupSaysWhenChecked(t *testing.T) {
	m, _ := saidShell(t)
	m.now = shellNow.Add(12 * time.Second)
	m = withReminder(m, mrGreen)
	if g := m.grid().plain(); !strings.Contains(g, "checked 12s ago") {
		t.Fatalf("no age:\n%s", g)
	}
	rec := m.snap.mergeQ
	rec.Reason = "gh: HTTP 502"
	if got := mergeChecked(rec, shellNow.Add(2*time.Minute)); got != "checked 2m ago, the last check failed: gh: HTTP 502" {
		t.Fatalf("failed: %q", got)
	}
	if got := mergeChecked(bus.MergeQueueRecord{}, shellNow); got != "" {
		t.Fatalf("no pass: %q", got)
	}
}

// x on a merge row: a confirm, then the statement; the row leaves at once,
// from the shared record too; the footer names x.
func TestMergeSaidKey(t *testing.T) {
	m, f := saidShell(t)
	st := &shared{}
	st.mergeQ, st.mergeQRead = m.snap.mergeQ, true
	m.cfg.st = st
	m = withReminder(m, mrGreen)
	if g := m.grid().plain(); !strings.Contains(g, "x merged") {
		t.Fatalf("the footer:\n%s", g)
	}
	m = keys(t, m, 'x')
	if m.ui.dialog == nil || !strings.Contains(m.ui.dialog.Title, "PR 309 already merged?") || m.ui.reminder != nil {
		t.Fatalf("x: %+v", m.ui.dialog)
	}
	m = yes(t, m)
	if len(f.said) != 1 || f.said[0] != "charlie "+bus.MergeSaidField(309, mrGreen) {
		t.Fatalf("said %v", f.said)
	}
	if _, ok := m.mergeItemOf(mrGreen); ok {
		t.Fatal("the row is still listed")
	}
	for _, it := range st.mergeQ.Items {
		if it.Head == mrGreen {
			t.Fatal("the shared record still lists it: the next poll would show it again")
		}
	}
	if !strings.Contains(m.ui.flash, "PR 309 dropped") || m.ui.flashErr {
		t.Fatalf("flash %q", m.ui.flash)
	}
	// Cancel writes nothing.
	g, gf := saidShell(t)
	g = withReminder(g, mrGreen)
	g = keys(t, g, 'x', 'n')
	if len(gf.said) != 0 {
		t.Fatalf("cancel wrote %v", gf.said)
	}
	// A failed write keeps the row and says why.
	h, hf := saidShell(t)
	hf.fails = errors.New("connection refused")
	h = withReminder(h, mrGreen)
	h = keys(t, h, 'x')
	h = yes(t, h)
	if _, ok := h.mergeItemOf(mrGreen); !ok || !h.ui.flashErr || !strings.Contains(h.ui.flash, "not recorded: connection refused") {
		t.Fatalf("failed write: %q", h.ui.flash)
	}
	// Recorded, but the due mark failed: the row is dropped (the next read
	// filters it anyway) and the flash says the queue was not marked due.
	d, df := saidShell(t)
	df.fails = fmt.Errorf("%w: %v", bus.ErrMergeDueNotMarked, errors.New("TIME failed"))
	d = withReminder(d, mrGreen)
	d = keys(t, d, 'x')
	d = yes(t, d)
	if _, ok := d.mergeItemOf(mrGreen); ok || !d.ui.flashErr || strings.Contains(d.ui.flash, "not recorded") ||
		!strings.Contains(d.ui.flash, "PR 309 dropped") || !strings.Contains(d.ui.flash, "not marked due") {
		t.Fatalf("due not marked: listed %v, flash %q", ok, d.ui.flash)
	}
	// An agent's busmon may not say it.
	a, af := saidShell(t)
	a.cfg.getenv = func(k string) string { return map[string]string{"AGENT_BUS_AGENT": "coder"}[k] }
	a = withReminder(a, mrGreen)
	a = keys(t, a, 'x')
	if a.ui.dialog != nil || len(af.said) != 0 || !a.ui.flashErr {
		t.Fatalf("agent: dialog %v, said %v, flash %q", a.ui.dialog, af.said, a.ui.flash)
	}
}

// mqSaidReader is a reader of the queue and the statements.
type mqSaidReader struct {
	*fakeReader
	rec     bus.MergeQueueRecord
	said    map[string]bool
	saidErr error
}

func (r mqSaidReader) MergeQueue(context.Context) (bus.MergeQueueRecord, error) { return r.rec, nil }
func (r mqSaidReader) MergeSaid(context.Context) (map[string]bool, error) {
	return r.said, r.saidErr
}

// The read drops the rows said merged; a failed read of the statements
// hides nothing.
func TestReadMergeQueueDropsSaid(t *testing.T) {
	rec := mrRecord(shellNow)
	st := &shared{}
	readMergeQueue(context.Background(), mqSaidReader{fakeReader: &fakeReader{}, rec: rec, said: map[string]bool{bus.MergeSaidField(309, mrGreen): true}}, st)
	if len(st.mergeQ.Items) != 0 || len(st.mergeQ.Blocked) != 2 || st.mergeQErr != "" {
		t.Fatalf("said: %+v %q", st.mergeQ.Items, st.mergeQErr)
	}
	st = &shared{}
	readMergeQueue(context.Background(), mqSaidReader{fakeReader: &fakeReader{}, rec: rec, saidErr: errors.New("down")}, st)
	if len(st.mergeQ.Items) != 1 || st.mergeQErr != "" {
		t.Fatalf("statements unread: %+v %q", st.mergeQ.Items, st.mergeQErr)
	}
}
