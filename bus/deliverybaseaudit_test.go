package bus

import (
	"context"
	"testing"
)

// delivery-base-ui §3: the person's change of a base is an audit line, the
// person's name its actor ("person" when none is recorded), typed.
func TestDeliveryBaseAudit(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	for _, e := range []AuditEntry{DeliveryBaseAudit("charlie", "demo", "", "dev"), DeliveryBaseAudit("", "demo", "dev", "")} {
		if _, err := b.Audit(ctx, e); err != nil {
			t.Fatalf("%+v: %v", e, err)
		}
	}
	got, err := b.AuditLast(ctx, 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	want := map[string]bool{"charlie none → dev": true, "person dev → none": true}
	for _, e := range got {
		if e.Action != "delivery-base" || e.Target != "demo" || e.Typed != "yes" || e.Outcome != AuditOK || !want[e.Actor+" "+e.Detail] {
			t.Errorf("%+v", e)
		}
	}
}
