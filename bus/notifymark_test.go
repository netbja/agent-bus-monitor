package bus

import (
	"context"
	"testing"
	"time"
)

// no-silent-wait S4: a person notice carries the once-mark of the check that
// wrote it, so the notifier filters by writer, not by the text's opening.
func TestPersonNoticeCarriesItsMark(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	if sent, err := b.FencedNotifyOnceForPerson(ctx, "tok", "stall-master-person", "e1", "dispatch", "Stall guard: master idle"); err != nil || !sent {
		t.Fatalf("once = %v, %v", sent, err)
	}
	es, err := b.StreamAfter(ctx, "notify", "0", 10)
	if err != nil || len(es) != 1 {
		t.Fatalf("entries %v, %v", es, err)
	}
	if f := es[0].Fields; f[NotifyMarkField] != "stall-master-person" || f["for"] != ForPerson || f["message"] != "Stall guard: master idle" {
		t.Fatalf("fields %v", f)
	}
}
