package dispatchsvc

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
)

// The relay's health (reviewer-acl-user §3, 2b): the relay down means
// nothing a reviewer does is applied, so the dispatch service says so, from
// each reviewer outbox's depth (entries not answered) and its oldest entry's
// age. A read that fails is unknown, never ok.

// relayWarnAge and relayFailAge: the relay answers in seconds; an entry
// waiting longer means it is not running, or failing.
const (
	relayWarnAge = time.Minute
	relayFailAge = 10 * time.Minute
)

type outboxBacklog struct {
	n      int
	oldest time.Time
}

// relayOutcome judges the backlogs (role → its backlog) at now.
func relayOutcome(roles []string, backlogs map[string]outboxBacklog, now time.Time) (health.Status, string) {
	if len(roles) == 0 {
		return health.OK, "the relay is off: broker.acl is off or no reviewer is named"
	}
	status, worst := health.OK, time.Duration(0)
	var parts []string
	sorted := append([]string(nil), roles...)
	sort.Strings(sorted)
	for _, r := range sorted {
		bl := backlogs[r]
		if bl.n == 0 {
			continue
		}
		age := max(now.Sub(bl.oldest), 0)
		worst = max(worst, age)
		parts = append(parts, fmt.Sprintf("%s: %d waiting, oldest %s", r, bl.n, age.Truncate(time.Second)))
	}
	switch {
	case len(parts) == 0:
		return health.OK, fmt.Sprintf("every reviewer outbox is answered (%s)", strings.Join(sorted, ", "))
	case worst >= relayFailAge:
		status = health.Fail
	case worst >= relayWarnAge:
		status = health.Warn
	}
	return status, strings.Join(parts, "; ")
}

// relayHealthCheck is the relay check over roles (the relay's, empty when
// it is off).
func relayHealthCheck(b *bus.Bus, roles []string) dispatch.HealthCheck {
	return healthTask("relay", func(ctx context.Context) (health.Status, string, error) {
		return relayHealth(ctx, roles, b.ServerTime, b.OutboxBacklog)
	})
}

// relayHealth reads each role's backlog at the server's time: a failed
// read is unknown, never ok.
func relayHealth(ctx context.Context, roles []string, now func(context.Context) (time.Time, error),
	backlog func(context.Context, string) (int, time.Time, error)) (health.Status, string, error) {
	if len(roles) == 0 {
		s, d := relayOutcome(nil, nil, time.Time{})
		return s, d, nil
	}
	at, err := now(ctx)
	if err != nil {
		return health.Unknown, "server time unavailable", err
	}
	backlogs := map[string]outboxBacklog{}
	for _, r := range roles {
		n, oldest, err := backlog(ctx, r)
		if err != nil {
			return health.Unknown, "the outbox of " + r + " is unreadable", err
		}
		backlogs[r] = outboxBacklog{n, oldest}
	}
	s, d := relayOutcome(roles, backlogs, at)
	return s, d, nil
}
