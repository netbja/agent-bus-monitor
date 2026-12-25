package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// merge-popup-stale: the popup lists the dispatcher's last pass, which reads
// the forge every 5 minutes, so a PR the person merged could stay listed for
// minutes. While the person looks (the popup open on a merge row, or a merge
// page), busmon marks the queue due at most every mergeDueEvery: the pass
// then runs within seconds, and busmon's next read drops what merged. The
// popup says how old its pass is. And x on a merge row is the person's
// "already merged": the row leaves at once, his statement recorded
// (bus.SayMerged), so the queue does not offer it again while it holds.
// busmon still never runs git or gh.

// mergeDueEvery bounds busmon's due marks while the person looks.
const mergeDueEvery = 30 * time.Second

// mergeDueMarker marks the queue due: *bus.Bus.
type mergeDueMarker interface {
	MarkMergeQueueDue(ctx context.Context) error
}

// mergeSaidWriter records the person's "already merged": *bus.Bus.
type mergeSaidWriter interface {
	SayMerged(ctx context.Context, person string, n int, head string) error
}

// mergeSaidReader reads the statements that hold: *bus.Bus.
type mergeSaidReader interface {
	MergeSaid(ctx context.Context) (map[string]bool, error)
}

// mergeSaidMsg is the statement's write.
type mergeSaidMsg struct {
	n    int
	head string
	err  error
}

// mergeDueMsg is a due mark's write; its outcome changes nothing shown.
type mergeDueMsg struct{}

// mergeLooking: the person looks at the merge queue: the popup on a merge
// row, or a merge page on top; or a card waits for master's merge, which only
// the next pass shows (dev-review §F.2).
func (m *Model) mergeLooking() bool {
	if m.mergeWaits() {
		return true
	}
	if d := m.ui.reminder; d != nil {
		for _, it := range d.items {
			if it.Rank == rankMerge && it.Key != mergeUnknownKey {
				return true
			}
		}
	}
	p := m.rd.top()
	return p != nil && p.kind == ovMerge
}

// mergeDue marks the queue due while the person looks, at most every
// mergeDueEvery; a read-only busmon writes nothing.
func (m *Model) mergeDue() tea.Cmd {
	if !m.mergeLooking() || m.readOnly() || (!m.sig.mergeDueAt.IsZero() && m.now.Sub(m.sig.mergeDueAt) < mergeDueEvery) {
		return nil
	}
	w, ok := innerWriter(m.cfg.w).(mergeDueMarker)
	if !ok {
		return nil
	}
	m.sig.mergeDueAt = m.now
	ctx := cmp.Or(m.cfg.ctx, context.Background())
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		_ = w.MarkMergeQueueDue(c) // a mark not written: the 5-minute pass still comes
		return mergeDueMsg{}
	}
}

// mergeChecked is the popup's line on its pass: "checked 12s ago", or when
// the last pass failed, since when the rows are and why; "" with no pass.
func mergeChecked(rec bus.MergeQueueRecord, now time.Time) string {
	if rec.ItemsAt == 0 {
		return ""
	}
	age := humanAge(max(0, now.Sub(time.UnixMilli(rec.ItemsAt))))
	if rec.Reason != "" {
		return "checked " + age + " ago, the last check failed: " + Preview(rec.Reason)
	}
	return "checked " + age + " ago"
}

// openMergeSaid is x on the row at head: the person's "already merged",
// asked once; refused as m is (an agent's busmon, a read-only project).
func (m *Model) openMergeSaid(head string) tea.Cmd {
	it, ok := m.mergeItemOf(head)
	if !ok {
		m.ui.flash, m.ui.flashErr = "x: this PR is no longer in the merge queue", true
		return nil
	}
	if why := m.mergeRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	m.ui.reminder = nil
	m.openConfirm(&confirmDialog{Title: fmt.Sprintf("PR %d already merged?", it.Number), Yes: "Merged", No: "Cancel",
		Body: []string{"busmon stops listing it now; the next check of the forge, run at once, confirms it.",
			"If it is not merged, it stays hidden for a day."},
		OnYes: func(m *Model) tea.Cmd { return m.sayMerged(it) }})
	return nil
}

// sayMerged writes the statement, the refusal checked again.
func (m *Model) sayMerged(it bus.MergeItem) tea.Cmd {
	if why := m.mergeRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	w, ok := innerWriter(m.cfg.w).(mergeSaidWriter)
	if !ok {
		m.ui.flash, m.ui.flashErr = "merged: no bus to write to", true
		return nil
	}
	ctx, person, n, head := cmp.Or(m.cfg.ctx, context.Background()), m.cfg.self, it.Number, it.Head
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		return mergeSaidMsg{n: n, head: head, err: w.SayMerged(c, person, n, head)}
	}
}

// gotMergeSaid drops the row at once, from the shared record too, so the
// next poll does not show it again before the next read filters it.
func (m *Model) gotMergeSaid(msg mergeSaidMsg) {
	// Only the due mark failed: the statement is recorded and the next read
	// filters the row, so it is dropped now too, and the flash says both
	// (reviewer-codex r1, foureyes).
	notDue := errors.Is(msg.err, bus.ErrMergeDueNotMarked)
	if msg.err != nil && !notDue {
		m.ui.flash, m.ui.flashErr = "not recorded: "+Preview(msg.err.Error()), true
		return
	}
	said := map[string]bool{bus.MergeSaidField(msg.n, msg.head): true}
	if st := m.cfg.st; st != nil {
		st.mu.Lock()
		st.mergeQ = bus.DropSaidMerged(st.mergeQ, said)
		st.mu.Unlock()
	}
	m.snap.mergeQ = bus.DropSaidMerged(m.snap.mergeQ, said)
	m.ui.flash, m.ui.flashErr = fmt.Sprintf("PR %d dropped from the merge queue: you said it is merged", msg.n), false
	if notDue {
		m.ui.flash, m.ui.flashErr = fmt.Sprintf("PR %d dropped: you said it is merged; %s", msg.n, Preview(msg.err.Error())), true
	}
}
