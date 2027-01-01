package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/update"
)

// undelivered-role R3 on the native broker (the acceptance tests have it on Redis).

func nativeDemo(t *testing.T) *bus.Bus {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.db")
	if err := sqlitebroker.Create(path, "demo"); err != nil {
		t.Fatal(err)
	}
	k, err := sqlitebroker.Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { k.Close() })
	b, err := bus.OpenNative(k, "demo", "here")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOldServices(t *testing.T) {
	ctx, b, dir := context.Background(), nativeDemo(t), t.TempDir()
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: service.Kinds, Manager: "test"}); err != nil {
		t.Fatal(err)
	}
	says := func(kind, build string) {
		t.Helper()
		if ok, err := b.PutServiceState(ctx, kind, bus.ServiceRecord{State: "ready", PID: 1, Build: build}); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	a := installedAgentbus{path: filepath.Join(dir, "bin-agentbus")}
	getenv := func(k string) string { return map[string]string{"XDG_STATE_HOME": dir}[k] }
	stale, fails := "", ""
	a.run = func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == fails {
			return "", errors.New("exit 1")
		}
		if args[0] == "version" {
			return "agentbus protocol v1\nagentbus version v2\nagentbus build v2+abc\n", nil
		}
		return stale, nil
	}
	read := func() health.ServiceBuildInput {
		t.Helper()
		in, err := oldServices(ctx, b, a, getenv, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	if _, err := oldServices(ctx, b, a, getenv, time.Now()); err == nil {
		t.Error("no installed agentbus, no error")
	}
	if err := os.WriteFile(a.path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, fails = range []string{"version", "service"} {
		if _, err := oldServices(ctx, b, a, getenv, time.Now()); err == nil {
			t.Errorf("%s fails, no error", fails)
		}
	}
	fails = ""
	if err := update.WriteAuto(update.Dir(dir), update.AutoState{Services: map[string]map[string]update.ServiceHold{"demo": {
		"dispatch": {Build: "v2+abc", State: update.ServicePostponed, Reason: "agent coder is working"},
		"missions": {Build: "v2+abc", State: update.ServiceFailed, Reason: "no"}}}}); err != nil {
		t.Fatal(err)
	}
	says("dispatch", "v1")
	says("missions", "v1")
	stale = "demo dispatch v1\nother missions v1\n" // missions failed, and does not run
	want := []health.OldService{{Kind: "dispatch", Build: "v1", Reason: "postponed: agent coder is working"}, {Kind: "missions", Build: "v1", Reason: "failed: no"}}
	if in := read(); in.Installed != "v2+abc" || in.InstalledAt.IsZero() || !slices.Equal(in.Old, want) {
		t.Errorf("read %+v", in)
	}
	stale = "demo missions -\n" // dispatch restarted by hand; missions runs, and says no build
	says("dispatch", "v2+abc")
	if in := read(); !slices.Equal(in.Old, []health.OldService{{Kind: "missions", Reason: "failed: no"}}) {
		t.Errorf("read %+v", in.Old)
	}
	stale = "" // both restarted by hand
	says("missions", "v2+abc")
	if in := read(); len(in.Old) != 0 {
		t.Errorf("services on the installed build: %+v", in.Old)
	}
}

func TestJudgeProjectReadsTheStarts(t *testing.T) {
	ctx, b := context.Background(), nativeDemo(t)
	if ok, err := b.AcquireDispatch(ctx, "me", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := b.AutoPopDecline(ctx, "me", "security", "no quota", "1-1", 1); err != nil {
		t.Fatal(err)
	}
	judge := func() string {
		t.Helper()
		j, err := judgeProject(ctx, serviceCmdDeps{Bus: func(string) (*bus.Bus, error) { return b, nil }}, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return update.InWork(j)
	}
	if why := judge(); why != "" {
		t.Errorf("a declined start: %q", why)
	}
	if err := b.BeginAutoPop(ctx, "me", "n1", bus.AutoPopBegin{Role: "docs", Profile: "fake", AutoPop: "any", LiveMax: 2, TriggerID: "1-1", TriggerType: "directive", Sender: "master", Waiting: 1}); err != nil {
		t.Fatal(err)
	}
	if why := judge(); !strings.Contains(why, "the dispatcher is starting docs") {
		t.Errorf("a start under way: %q", why)
	}
}
