package dispatchsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/health"
)

// reviewer-acl-user §3 (2b): the relay's health.
func TestRelayOutcome(t *testing.T) {
	now := time.UnixMilli(1_000_000_000)
	roles := []string{"security", "reviewer-codex"}
	for _, c := range []struct {
		name     string
		roles    []string
		backlogs map[string]outboxBacklog
		want     health.Status
		says     string
	}{
		{"off", nil, nil, health.OK, "off"},
		{"answered", roles, map[string]outboxBacklog{}, health.OK, "reviewer-codex, security"},
		{"fresh", roles, map[string]outboxBacklog{"security": {1, now.Add(-5 * time.Second)}}, health.OK, "security: 1 waiting, oldest 5s"},
		{"a minute", roles, map[string]outboxBacklog{"security": {2, now.Add(-90 * time.Second)}}, health.Warn, "security: 2 waiting, oldest 1m30s"},
		{"ten minutes", roles, map[string]outboxBacklog{"security": {1, now.Add(-time.Second)}, "reviewer-codex": {3, now.Add(-11 * time.Minute)}}, health.Fail, "reviewer-codex: 3 waiting"},
	} {
		s, d := relayOutcome(c.roles, c.backlogs, now)
		if s != c.want || !strings.Contains(d, c.says) {
			t.Errorf("%s: %v %q", c.name, s, d)
		}
	}
}

// The check's definition is registered (busmon lists it).
func TestRelayHealthDefined(t *testing.T) {
	if _, ok := health.ByID("relay"); !ok {
		t.Fatal("no relay definition")
	}
}

// A failed read is unknown, never ok; the backlog is read at the server's time.
func TestRelayHealthReads(t *testing.T) {
	ctx := context.Background()
	at := time.UnixMilli(5_000_000)
	now := func(context.Context) (time.Time, error) { return at, nil }
	noTime := func(context.Context) (time.Time, error) { return time.Time{}, errors.New("down") }
	fresh := func(context.Context, string) (int, time.Time, error) { return 1, at.Add(-2 * time.Minute), nil }
	broken := func(_ context.Context, r string) (int, time.Time, error) {
		if r == "security" {
			return 0, time.Time{}, errors.New("NOPERM")
		}
		return 0, time.Time{}, nil
	}
	roles := []string{"reviewer-codex", "security"}
	if s, d, err := relayHealth(ctx, roles, now, broken); s != health.Unknown || err == nil || !strings.Contains(d, "security") {
		t.Errorf("unread outbox: %v %q %v", s, d, err)
	}
	if s, _, err := relayHealth(ctx, roles, noTime, fresh); s != health.Unknown || err == nil {
		t.Errorf("no server time: %v %v", s, err)
	}
	if s, _, err := relayHealth(ctx, roles, now, fresh); s != health.Warn || err != nil {
		t.Errorf("two minutes: %v %v", s, err)
	}
	if s, _, err := relayHealth(ctx, nil, noTime, broken); s != health.OK || err != nil {
		t.Errorf("off reads nothing: %v %v", s, err)
	}
}
