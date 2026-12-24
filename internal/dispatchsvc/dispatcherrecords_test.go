package dispatchsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The service's writes of the dispatcher's records that no other test runs on a
// real broker: the ACL inventory (bus/aclrecord.go) records what each sends.
func TestDispatcherRecordWritersOnARealBroker(t *testing.T) {
	b, ctx := notifyBus(t), context.Background()
	h := newNotifyHome(t, twoTargets)
	n := newNotifier(b, h, &fakeSender{})
	if err := b.FencedNotifiedSent(ctx, "tok", "decision|ask:1-0|gone", "_target|gone"); err != nil {
		t.Fatal(err)
	}
	if err := n.pass(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	if rec, err := b.Notified(ctx); err != nil || rec["decision|ask:1-0|gone"] != "" || rec["_target|phone"] == "" {
		t.Fatalf("%v %v", rec, err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "projects", "p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	turn := `{"type":"assistant","timestamp":"2026-07-23T09:00:00.000Z","message":{"model":"claude-x","usage":{"input_tokens":3,"cache_read_input_tokens":141000,"output_tokens":9}}}`
	if err := os.WriteFile(filepath.Join(dir, "sess-coder.jsonl"), []byte(turn+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "coder", "working", "", bus.AgentIdent{Session: "sess-coder", PID: 42, PIDStart: 7}); err != nil {
		t.Fatal(err)
	}
	began := time.Now().Add(-time.Minute).UnixMilli()
	if err := usageRefresh(b)(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	if u, err := b.Usage(ctx); err != nil || u["coder"].Model != "claude-x" || u["coder"].TS < began {
		t.Fatalf("%+v %v", u, err)
	}
}
