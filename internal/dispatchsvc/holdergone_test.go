package dispatchsvc

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/service"
)

// cleaning-up-agents §6.1, step 3 (spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): health
// holder names the agents of a build that no longer answers, each with its
// presence as agents-lost judges it.
func TestHolderCheckNamesAGoneBuild(t *testing.T) {
	b, r := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	gone := service.BuildKey("v0")
	now, err := b.ServerTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// docs (optional) was proved in t2 of build v0 an hour ago; its process
	// (an unused pid with a start time) is gone.
	snap := `{"state":"idle","ts":1,"pane":"` + gone + `/t2","pid":999999999,"pid_start":42,"ident_ts":` + strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10) + `}`
	r.HSet(ctx, bus.AgentsKey(p), "docs", snap)
	// The merge-queue pass's losable record, fresh: docs holds no stash and no
	// unpushed branch (unread, it would be lost on "unknown: losable work").
	if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := b.FencedPutLosable(ctx, "tok", map[string]bus.Losable{"docs": {}}); err != nil {
		t.Fatal(err)
	}
	cur := health.HolderBuild{Key: service.BuildKey("v1"), Raw: "v1", Current: true, Unit: true, Answers: true, Terms: 1, Since: time.Minute}
	evidence := func() (health.HolderEvidence, error) {
		return health.HolderEvidence{Known: true, Builds: []health.HolderBuild{cur}}, nil
	}
	roles, _ := filepath.Abs("../../roles.toml")
	getenv := func(k string) string {
		if k == "ROLES_TOML" {
			return roles
		}
		return ""
	}
	live := func(context.Context) map[string]bool { return map[string]bool{} } // the holder answered: no terminal of docs
	check := holderCheck(b, evidence, getenv, live)
	out, err := check(ctx)
	if err != nil || out.Status != health.OK || !strings.Contains(out.Detail, "holder build "+gone+" gone: 1 agent(s): docs stopped") {
		t.Fatalf("docs owes nothing: %+v %v", out, err)
	}
	// docs now owes an open ask: lost, and the check warns.
	if _, _, err := b.Ask(ctx, bus.AskDef{From: "docs", Title: "t", Task: "x", Questions: []bus.AskQuestion{{ID: "q1", Header: "h", Question: "q?", Options: []bus.AskOption{{Label: "a"}, {Label: "b"}}}}}, ""); err != nil {
		t.Fatal(err)
	}
	if out, _ := check(ctx); out.Status != health.Warn || !strings.Contains(out.Detail, "docs lost") {
		t.Fatalf("docs owes an ask: %+v", out)
	}
	// The holder's terminals unread (the read failed): docs, whose process is
	// proved gone, is unjudged and warns, never read as running and dropped
	// from the line (foureyes on step 3).
	unread := holderCheck(b, evidence, getenv, func(context.Context) map[string]bool { return nil })
	if out, _ := unread(ctx); out.Status != health.Warn || !strings.Contains(out.Detail, "holder build "+gone+" gone: 1 agent(s): docs presence unknown") {
		t.Fatalf("terminals unread: %+v", out)
	}
}
