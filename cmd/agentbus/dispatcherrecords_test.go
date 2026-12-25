package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The commands on the dispatcher's records that no other test runs on a real
// broker. The ACL inventory (bus/aclrecord.go) records what agentbus tokens reads;
// usage and budget write from main itself, which it cannot name.
func TestDispatcherRecordCommandsOnARealBroker(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	for _, args := range [][]string{{"usage", "coder", `{"ctx":"12k"}`}, {"budget", "anthropic", `{"weekly_pct":7}`}, {"usage"}, {"budget"}} {
		cmd := exec.Command(bin, append([]string{"-p", b.Project()}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "AGENT_BUS_AGENT=coder", "REDIS_URL=" + os.Getenv("REDIS_URL")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	usage, err1 := b.Usage(ctx)
	budgets, err2 := b.Budgets(ctx)
	if err1 != nil || err2 != nil || usage["coder"].Ctx != "12k" || usage["coder"].TS == 0 || budgets["anthropic"].WeeklyPct != 7 || budgets["anthropic"].Provider != "anthropic" {
		t.Fatalf("%+v %+v %v %v", usage, budgets, err1, err2)
	}
	r.HSet(ctx, bus.TokensKey(b.Project()), "2026-12-24|coder|anthropic", `{"in":1}`, bus.TokensMetaField, `{"at":1}`)
	if p := readProject(ctx, realTokensDeps(""), b.Project()); !p.Known || len(p.rows) != 1 || p.budgets["anthropic"].WeeklyPct != 7 {
		t.Fatalf("%+v", p)
	}
}
