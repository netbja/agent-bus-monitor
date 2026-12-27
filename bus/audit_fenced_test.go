package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// foureyes on audit-step2: the line that goes with an act passes step 1's checks
// (auditArgs: the bounds, control characters, whole-field redaction). A refused
// entry is no line (said on AuditWarn), never refusing its act.
func TestAppendAuditChecksItsFields(t *testing.T) {
	var warned []error
	old := AuditWarn
	AuditWarn = func(err error) { warned = append(warned, err) }
	t.Cleanup(func() { AuditWarn = old })
	fields := func(e AuditEntry) map[string]string {
		w := appendAudit(e)
		if len(w) == 0 {
			return nil
		}
		out := map[string]string{}
		for _, p := range w[0].Entry {
			out[p.Name] = p.Value[0].Text
		}
		return out
	}
	e := AuditEntry{Action: "ci-handoff", Actor: "dispatch", Target: "pr 42", Outcome: AuditOK, Detail: "hand-off 1 of 3 to coder, head aaaaaaaa"}
	if got := fields(e); got["target"] != "pr 42" || got["detail"] != e.Detail || len(got) != 8 || len(warned) != 0 {
		t.Fatalf("line %q, warned %v", got, warned)
	}
	for name, bad := range map[string]AuditEntry{
		"a control character": {Action: "quota-pause", Actor: "dispatch", Target: "anthropic", Outcome: AuditOK, Detail: "paused\nuntil"},
		"a target over 200":   {Action: "merge", Actor: "dispatch", Target: strings.Repeat("b", 201), Outcome: AuditOK},
		"a detail over 300":   {Action: "merge", Actor: "dispatch", Target: "x", Outcome: AuditOK, Detail: strings.Repeat("d", 301)},
	} {
		warned = nil
		if got := fields(bad); got != nil || len(warned) != 1 {
			t.Errorf("%s: line %q, warned %v", name, got, warned)
		}
	}
	// A credential shape: the field whole.
	tok := "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	if got := fields(AuditEntry{Action: "merge", Actor: "dispatch", Target: tok, Outcome: AuditOK, Detail: "head " + tok + " #1"}); got["target"] != "[redacted]" || got["detail"] != "[redacted]" {
		t.Fatalf("redacted line %q", got)
	}
}

// End to end: a merge whose branch holds a credential shape writes its line
// with the target redacted whole; one whose branch is over 200 runes writes
// none and still closes the request.
func TestRequestMergedAuditChecksItsFields(t *testing.T) {
	var warned []error
	old := AuditWarn
	AuditWarn = func(err error) { warned = append(warned, err) }
	t.Cleanup(func() { AuditWarn = old })
	b := ciLease(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(ctx, AuditKey(b.project)) })
	tokBranch := "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	inReview(t, b, "t1", ReviewOpts{Branch: tokBranch, ReviewBase: mBase})
	if got, err := b.FencedRequestMerged(ctx, "tok", "t1", tokBranch, mHead, "dev", 1, 0); err != nil || got != MergedClosed {
		t.Fatalf("%q %v", got, err)
	}
	es, _ := b.AuditEntries(ctx, 0)
	if len(es) != 1 || es[0].Target != "[redacted]" || strings.Contains(es[0].Detail, "ghp_") {
		t.Fatalf("the merge's line %+v", es)
	}
	long := "coder/" + strings.Repeat("b", 200)
	inReview(t, b, "t2", ReviewOpts{Branch: long, ReviewBase: mBase})
	if got, err := b.FencedRequestMerged(ctx, "tok", "t2", long, mHead, "dev", 1, 0); err != nil || got != MergedClosed {
		t.Fatalf("a long branch: %q %v", got, err)
	}
	if es, _ = b.AuditEntries(ctx, 0); len(es) != 1 || len(warned) == 0 {
		t.Fatalf("a long branch's line written (%d lines), or not said (%v)", len(es), warned)
	}
	if _, err := b.FencedRequestMerged(ctx, "stale", "t2", long, mHead, "dev", 1, 0); !errors.Is(err, ErrNotHolder) {
		t.Fatal(err)
	}
}
