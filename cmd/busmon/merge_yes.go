package main

import (
	"context"
	"os"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// The merge card after the person's yes (dev-review §F.2): with master,
// it is in Merge and asks nothing; when the PR did not merge it waits for the person
// again and says how long that yes holds. The record is the bus's
// (bus.MergeAsked), a display fact: master's check never reads it.

const (
	// mergeYesWait is how long a yes may stay with master before its card
	// waits for the person again, in the busmon that sent it as in any other.
	mergeYesWait = 10 * time.Minute
	// mergeTrustEvery is how long the broker's ACL answer is kept: each check
	// is refused logins in the broker's capped ACL log (security's N5).
	mergeTrustEvery = 5 * time.Minute
)

// mergeAskedReader reads the yeses recorded, and whether only the person's
// busmon can have written them: *bus.Bus.
type mergeAskedReader interface {
	MergeAsked(ctx context.Context) (map[string]bus.MergeAsk, time.Time, error)
	MergeACLEnforced(ctx context.Context) error
}

// mergeYeses are the yeses busmon knows, by bus.MergeSaidField, on this
// machine's clock.
type mergeYeses struct {
	asked map[string]bus.MergeAsk // the broker's records of the rows listed; replaced whole on each read
	own   map[string]bus.MergeAsk // the ones this busmon sent (signalState.mergeOwn)
	max   time.Duration           // merge.approval_max: how long a yes can be used
}

// mergeTrust is the last answer of MergeACLEnforced.
type mergeTrust struct {
	at time.Time
	ok bool
}

type mergeYesState int

const (
	yesNone  mergeYesState = iota // no yes, or one that no longer says anything
	yesWith                       // with master: nothing to ask
	yesBack                       // not merged, and still usable
	yesEnded                      // not merged, and master can no longer use it
)

// of is what the yes given to it says at now, and the row's words for it.
func (y mergeYeses) of(it bus.MergeItem, now time.Time) (mergeYesState, string) {
	f := bus.MergeSaidField(it.Number, it.Head)
	a, ok := y.asked[f]
	if o, mine := y.own[f]; mine && now.Sub(o.At) < mergeYesWait && (!ok || o.At.After(a.At)) {
		a, ok = o, true
	}
	age := now.Sub(a.At)
	switch ended := age >= y.max; {
	case !ok, ended && !it.Mergeable: // m would be refused: an ordinary row, with its reason
		return yesNone, ""
	case ended:
		return yesEnded, "your yes has ended " + GlyphNone + " m to give it again"
	case it.Mergeable && age < mergeYesWait:
		return yesWith, "yes " + humanAge(age) + " ago"
	}
	return yesBack, "not merged yet " + GlyphNone + " your yes holds until " + a.At.Add(y.max).Local().Format("15:04")
}

// since is how long the yes to it has been with master, false when it is not.
func (y mergeYeses) since(it bus.MergeItem, now time.Time) (string, bool) {
	if st, _ := y.of(it, now); st != yesWith {
		return "", false
	}
	return humanAge(now.Sub(y.at(it, now))), true
}

// at is when the yes that of reads was given to it.
func (y mergeYeses) at(it bus.MergeItem, now time.Time) time.Time {
	f := bus.MergeSaidField(it.Number, it.Head)
	at := y.asked[f].At
	if o, mine := y.own[f]; mine && now.Sub(o.At) < mergeYesWait && o.At.After(at) {
		at = o.At
	}
	return at
}

// asks are items without the merges that are with master.
func (y mergeYeses) asks(items []attentionItem, rec bus.MergeQueueRecord, now time.Time) []attentionItem {
	with := map[string]bool{}
	for _, it := range rec.Items {
		if st, _ := y.of(it, now); st == yesWith {
			with[it.Head] = true
		}
	}
	if len(with) == 0 {
		return items
	}
	var out []attentionItem
	for _, it := range items {
		if !with[it.Head] { // only a merge has a head
			out = append(out, it)
		}
	}
	return out
}

// readMergeYeses is the yeses recorded for rec's rows, false when they cannot
// be read: the last ones are kept. The broker's ACL is asked about only when
// there is one, and its answer, whatever it is, kept mergeTrustEvery; without
// it anyone could have written the record, so there is none.
func readMergeYeses(ctx context.Context, r mergeAskedReader, st *shared, rec bus.MergeQueueRecord) (map[string]bus.MergeAsk, bool) {
	all, brokerNow, err := r.MergeAsked(ctx)
	if err != nil {
		return nil, false
	}
	// To this machine's clock, by whole seconds: the read's own latency would
	// move a yes by some ms at each poll.
	skew := time.Since(brokerNow).Round(time.Second)
	asked := map[string]bus.MergeAsk{}
	for _, it := range append(append([]bus.MergeItem{}, rec.Items...), rec.Blocked...) {
		f := bus.MergeSaidField(it.Number, it.Head)
		if a, ok := all[f]; ok {
			a.At = a.At.Add(skew)
			asked[f] = a
		}
	}
	if len(asked) == 0 {
		return nil, true
	}
	st.mu.Lock()
	trust := st.mergeTrust
	st.mu.Unlock()
	if trust.at.IsZero() || time.Since(trust.at) >= mergeTrustEvery {
		trust = mergeTrust{at: time.Now(), ok: r.MergeACLEnforced(ctx) == nil}
		st.mu.Lock()
		st.mergeTrust = trust
		st.mu.Unlock()
	}
	if !trust.ok {
		return nil, true
	}
	return asked, true
}

// mergeApprovalMax is the person's merge.approval_max, read at each read of
// the queue, as agentbus merge approved reads it at each run.
func mergeApprovalMax() time.Duration {
	return config.Machine(os.Getenv).Duration("merge.approval_max")
}

// setSnap replaces the model's snapshot. The yeses this busmon sent are added
// each time: a poll and the live tail both replace it, and without them the
// card would wait for the person again.
func (m *Model) setSnap(s snapshot) {
	s.mergeYes.own = m.sig.mergeOwn
	m.snap = s
}

// rememberYes is the yes to it just sent (dev-review §F.3): its card moves now,
// before the record is read back, or when it could not be written.
func (m *Model) rememberYes(it bus.MergeItem) {
	m.sig.mergeOwn[bus.MergeSaidField(it.Number, it.Head)] = bus.MergeAsk{Person: m.cfg.self, At: m.now}
	m.setSnap(m.snap)
	m.gen++
	m.refresh()
}

// forgetYes: the yes was refused, so it is not with master.
func (m *Model) forgetYes(n int, head string) {
	delete(m.sig.mergeOwn, bus.MergeSaidField(n, head))
	m.gen++
}

// mergeRow is the live queue's row at head, in For you or with master.
func (m *Model) mergeRow(head string) (attentionItem, bool) {
	for _, it := range mergeItems(m.snap) {
		if head != "" && it.Head == head {
			return it, true
		}
	}
	return attentionItem{}, false
}

// mergeWaits: a listed card's yes is with master.
func (m *Model) mergeWaits() bool {
	for _, it := range m.snap.mergeQ.Items {
		if st, _ := m.snap.mergeYes.of(it, m.now); st == yesWith {
			return true
		}
	}
	return false
}

// yesRefusal is why m takes no second yes on it, "" when it may.
func (m *Model) yesRefusal(it bus.MergeItem) string {
	if since, with := m.snap.mergeYes.since(it, m.now); with {
		return "your yes is with master since " + since
	}
	return ""
}

// yesMarked: the record of the yes sent as entry id is on the broker, so
// another busmon, or this one after a restart, draws its card with master.
// Read back: TypedMergeApproval gives no error for a record it could not write.
func yesMarked(ctx context.Context, w any, person string, n int, head, id string) bool {
	r, ok := w.(mergeAskedReader)
	if !ok {
		return true // nothing to read it with: nothing to say
	}
	asked, _, err := r.MergeAsked(ctx)
	a := asked[bus.MergeSaidField(n, head)]
	return err == nil && a.Person == person && !a.At.Before(bus.IDTime(id))
}
