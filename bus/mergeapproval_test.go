package bus

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	maH  = "abcdef0123456789abcdef0123456789abcdef01"
	maH2 = "fedcba9876543210fedcba9876543210fedcba98"
)

// maReady writes a successful pass whose items are items (the lease "mq").
func maReady(t *testing.T, b *Bus, items ...MergeItem) {
	t.Helper()
	ctx := context.Background()
	if _, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil { // held already on a second call: the put says
		t.Fatal(err)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", Items: items}); err != nil {
		t.Fatal(err)
	}
}

func maItem(n int, head string, mergeable bool) MergeItem {
	return MergeItem{Number: n, Branch: "b", Head: head, Subjects: []string{"s"}, Ready: mergeable, Mergeable: mergeable}
}

// maAudit is the audit trail's merge-approval lines, oldest first.
func maAudit(t *testing.T, b *Bus) []AuditEntry {
	t.Helper()
	all, err := b.AuditEntries(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []AuditEntry
	for _, e := range all {
		if e.Action == "merge-approval" {
			out = append(out, e)
		}
	}
	slices.Reverse(out) // AuditEntries is newest first
	return out
}

// TypedMergeApproval refuses a bad person, PR number or head and writes
// nothing then; a good call is one typed reply to master with its own nonce.
func TestTypedMergeApproval(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	for _, c := range []struct {
		person string
		n      int
		head   string
	}{{"Bad Name", 42, maH}, {"", 42, maH}, {"charlie", 0, maH}, {"charlie", -3, maH}, {"charlie", 42, maH[:12]}, {"charlie", 42, strings.ToUpper(maH)}, {"charlie", 42, ""}} {
		if _, _, err := b.TypedMergeApproval(ctx, c.person, c.n, c.head); err == nil {
			t.Errorf("%+v: no refusal", c)
		}
	}
	if n := cmdLen(t, b); n != 0 {
		t.Fatalf("a refused call wrote %d entries", n)
	}
	ref1, id1, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	ref2, id2, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	if ref1 == ref2 || id1 == id2 {
		t.Fatalf("two confirmations share a ref: %s %s", ref1, ref2)
	}
	for _, ref := range []string{ref1, ref2} {
		if n, ok := MergeApprovalPR(ref); !ok || n != 42 {
			t.Fatalf("ref %q is not merge:42:<16 hex>", ref)
		}
	}
	evs, err := b.Thread(ctx, ref1)
	if err != nil || len(evs) != 1 {
		t.Fatalf("thread %v %v", evs, err)
	}
	e := evs[0]
	if e.Type != CmdReply || e.From != "charlie" || e.Target != "master" || !e.Typed || !e.Human || e.QID != maH || e.Said != "yes" || e.Intent != "" ||
		e.Message != "approve & merge PR 42 at "+maH || e.ID != id1 {
		t.Fatalf("the entry: %+v", e)
	}
	if e.NoWake {
		t.Fatal("the yes must wake master")
	}
	lines := maAudit(t, b)
	if len(lines) != 2 || lines[0].Actor != "charlie" || lines[0].Typed != "yes" || lines[0].Human != "yes" || lines[0].Target != "PR 42" ||
		lines[0].Ref != id1 || lines[0].Outcome != AuditOK || !strings.Contains(lines[0].Detail, "written") || !strings.Contains(lines[0].Detail, maH) {
		t.Fatalf("the write's audit line: %+v", lines)
	}
}

// The verb's check: the person's yes passes once, at its head, while the
// queue is current and the item mergeable; every other case refuses.
func TestMergeApprovedPassesOnce(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true))
	ref, yes, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	id, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute)
	if err != nil || id != yes {
		t.Fatalf("the person's yes: %q %v", id, err)
	}
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); !errors.Is(err, ErrMergeApprovalUsed) {
		t.Fatalf("a replay: %v", err)
	}
	lines := maAudit(t, b)
	if len(lines) != 2 || lines[1].Actor != "master" || lines[1].Target != "PR 42" || lines[1].Ref != yes || lines[1].Outcome != AuditOK ||
		lines[1].Typed != "yes" || !strings.Contains(lines[1].Detail, "used") || !strings.Contains(lines[1].Detail, maH) {
		t.Fatalf("write then use, one line each: %+v", lines)
	}
}

func TestMergeApprovedRefusals(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true), maItem(43, maH2, true))
	ref, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	nonce := ref[strings.LastIndex(ref, ":")+1:]
	for name, c := range map[string]struct {
		n         int
		head, ref string
	}{
		"another head":           {42, maH2, ref},
		"a ref of another PR":    {43, maH2, "merge:43:" + nonce},
		"the ref named for 43":   {43, maH2, ref},
		"no nonce":               {42, maH, "merge:42"},
		"a short nonce":          {42, maH, "merge:42:" + nonce[:8]},
		"an upper-case nonce":    {42, maH, "merge:42:" + strings.ToUpper(nonce)},
		"a nonce never written":  {42, maH, "merge:42:0123456789abcdef"},
		"an ask's id as the ref": {42, maH, "1796142587131-0"},
		"a short head":           {42, maH[:12], ref},
	} {
		if _, err := b.MergeApproved(ctx, "master", c.n, c.head, c.ref, 30*time.Minute); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
	// Nothing above consumed the yes: it still passes, once.
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err != nil {
		t.Fatalf("after the refusals: %v", err)
	}
}

// A reply that is not typed=yes, or carries an intent, or says another word,
// is no approval: only TypedMergeApproval's entry is.
func TestMergeApprovedNeedsTheTypedYes(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true))
	for i, extra := range []map[string]any{
		{"human": "yes"},                   // not typed
		{"typed": "yes", "intent": "note"}, // an intent never approves
		{"typed": "yes", "human": "yes", "said": "no"},
	} {
		ref := "merge:42:" + strings.Repeat(strconv.Itoa(i), 16)
		f := map[string]any{"from": "charlie", "target": "master", "type": CmdReply, "ref": ref, "qid": maH, "said": "yes", "command": "x", "text_complete": "yes"}
		for k, v := range extra {
			f[k] = v
		}
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: f}).Err(); err != nil {
			t.Fatal(err)
		}
		if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err == nil {
			t.Errorf("forged reply %v: passed", extra)
		}
	}
}

// A yes older than merge.approval_max is refused, says expired in the audit,
// and is not consumed.
func TestMergeApprovedExpired(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true))
	ref, yes, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 5*time.Millisecond); !errors.Is(err, ErrMergeApprovalExpired) {
		t.Fatalf("an expired yes: %v", err)
	}
	lines := maAudit(t, b)
	if len(lines) != 2 || lines[1].Outcome != AuditRefused || lines[1].Ref != yes || !strings.Contains(lines[1].Detail, "expired") {
		t.Fatalf("the expiry's audit line: %+v", lines)
	}
	if n, _ := b.r.ZCard(ctx, MergeUsedKey(b.project)).Result(); n != 0 {
		t.Fatalf("an expired yes was consumed (%d)", n)
	}
}

// An item no longer mergeable, or a queue that is not current evidence,
// refuses and consumes nothing.
func TestMergeApprovedNeedsCurrentReadiness(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]func(t *testing.T, b *Bus){
		"amber":      func(t *testing.T, b *Bus) { maReady(t, b, maItem(42, maH, false)) },
		"a new head": func(t *testing.T, b *Bus) { maReady(t, b, maItem(42, maH2, true)) },
		"gone":       func(t *testing.T, b *Bus) { maReady(t, b, maItem(43, maH2, true)) },
		"blocked, not mergeable": func(t *testing.T, b *Bus) {
			maReady(t, b)
			if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", Blocked: []MergeItem{maItem(42, maH, false)}}); err != nil {
				t.Fatal(err)
			}
		},
		"no record": func(t *testing.T, b *Bus) {},
		"a failed pass since": func(t *testing.T, b *Bus) {
			maReady(t, b, maItem(42, maH, true))
			time.Sleep(3 * time.Millisecond)
			if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", Reason: "gh timed out"}); err != nil {
				t.Fatal(err)
			}
		},
		"a success older than two passes": func(t *testing.T, b *Bus) {
			maReady(t, b, maItem(42, maH, true))
			old := strconv.FormatInt(time.Now().Add(-MergeQueueFresh-time.Minute).UnixMilli(), 10)
			if err := b.r.HSet(ctx, MergeQueueKey(b.project), "items_at", old, "attempted_at", old).Err(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := dialTest(t)
			setup(t, b)
			ref, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err == nil {
				t.Fatal("passed")
			}
			if n, _ := b.r.ZCard(ctx, MergeUsedKey(b.project)).Result(); n != 0 {
				t.Fatalf("a refused check consumed the yes (%d)", n)
			}
			// The same yes passes once the queue is current and the item mergeable.
			maReady(t, b, maItem(42, maH, true))
			if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err != nil {
				t.Fatalf("after the queue is current again: %v", err)
			}
		})
	}
}

// A failed pass is told apart from a stale success in the refusal.
func TestMergeApprovedNotCurrentSays(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	ref, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); !errors.Is(err, ErrMergeQueueNotCurrent) || !strings.Contains(err.Error(), "wait for its next pass") {
		t.Fatalf("no record: %v", err)
	}
}

// The consumed refs are a record, master's alone to write.
func TestMergeUsedKey(t *testing.T) {
	if c, kind := ClassOf("demo", MergeUsedKey("demo")); c != KeyRecord || kind != "merge:used" {
		t.Fatalf("class %v %q", c, kind)
	}
	if !aclMasterOnly["merge:used"] {
		t.Fatal("merge:used must be master's alone")
	}
}

// A yes is its PR's: PR 42's yes never approves PR 43, even at the same head.
func TestMergeApprovedIsThePRs(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true), maItem(43, maH, true))
	ref, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.MergeApproved(ctx, "master", 43, maH, ref, 30*time.Minute); !errors.Is(err, ErrMergeNoApproval) {
		t.Fatalf("PR 42's yes for PR 43: %v", err)
	}
}

// An attempt after the last success is no current evidence, a reason or not.
func TestMergeApprovedAttemptAfterSuccess(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true))
	rec, err := b.MergeQueue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.r.HSet(ctx, MergeQueueKey(b.project), "attempted_at", strconv.FormatInt(rec.ItemsAt+1000, 10)).Err(); err != nil {
		t.Fatal(err)
	}
	ref, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); !errors.Is(err, ErrMergeQueueNotCurrent) {
		t.Fatalf("an attempt after the success: %v", err)
	}
}
