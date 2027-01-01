package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// With broker.redis off, up and create make a project with no Redis anywhere, whatever
// the settings that are about Redis say, and the native broker is started first.
func TestNewProjectWithoutRedis(t *testing.T) {
	paths := bustest.NativeHome(t, "other")
	t.Setenv("AGENTBUS_SERVICE_MANAGER", "none")
	for k, v := range map[string]string{"AGENT_BUS_BROKER_REDIS": "off", "AGENT_BUS_BROKER_ACL": "on", "AGENT_BUS_BROKER_NEW_PROJECTS": "redis", "REDIS_URL": "redis://127.0.0.1:1"} {
		t.Setenv(k, v)
	}
	never := func(string) error { panic("a Redis is started") }
	var out bytes.Buffer
	if err := lifeUp("fresh", never, func() error { return errors.New("no manager") }, &out); err == nil || !strings.Contains(err.Error(), "no manager; nothing done") {
		t.Errorf("without the native broker: %v", err)
	}
	started := 0
	for range 2 {
		if err := lifeUp("fresh", never, func() error { started++; return nil }, &out); err != nil {
			t.Fatal(err)
		}
	}
	if started != 1 || strings.Count(out.String(), "a new project, on the native broker") != 1 {
		t.Errorf("the broker asked for %d times, said: %s", started, out.String())
	}
	if err := lifeUp("logs", never, func() error { return nil }, &out); err == nil || !strings.Contains(err.Error(), "take another one") {
		t.Errorf("a kept name: %v", err)
	}

	claim := realCreateDeps(&out, &out).Claim
	ctx := context.Background()
	if before, after, err := claim(ctx, "made", true); before != "" || after != "" || err != nil {
		t.Errorf("dry: %q %q %v", before, after, err)
	}
	if _, err := os.Lstat(paths.BrokerFile("made")); !os.IsNotExist(err) {
		t.Errorf("a dry run made it: %v", err)
	}
	if _, after, err := claim(ctx, "made", false); after == "" || err != nil {
		t.Errorf("%q %v", after, err)
	}
	if err := pingBroker(time.Second); err != nil {
		t.Error(err)
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // no native broker runs there
	if err := pingBroker(time.Second); err == nil {
		t.Error("no broker, and it answers")
	}
	if _, _, err := claim(ctx, "made2", false); err == nil || !strings.Contains(err.Error(), "agentbus broker start") {
		t.Errorf("with no broker: %v", err)
	}
}
