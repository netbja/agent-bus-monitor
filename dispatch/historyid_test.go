package dispatch

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// archive-isolation: the chore publishes its archive's id on the broker it
// archives, within the lease only.
func TestHistoryPassPublishesTheArchiveID(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	l := &loop{b: b, token: "mine", cfg: Config{Log: &syncBuf{}, History: HistoryConfig{Dir: dir, KeepDays: 90}}}
	l.historyPass(ctx)
	if id, err := b.ArchiveID(ctx); id != "" || err != nil {
		t.Fatalf("published without the lease: %q %v", id, err)
	}
	if ok, err := b.AcquireDispatch(ctx, "mine", 15*time.Second); !ok || err != nil {
		t.Fatalf("acquire: %v %v", ok, err)
	}
	l.historyPass(ctx)
	want, err := history.ArchiveID(dir)
	if err != nil || want == "" {
		t.Fatalf("the archive's id: %q %v", want, err)
	}
	if got, err := b.ArchiveID(ctx); got != want || err != nil {
		t.Fatalf("broker holds %q (%v), the archive %q", got, err, want)
	}
}
