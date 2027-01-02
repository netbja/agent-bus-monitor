package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// redisLeft refuses broker.redis off while Redis has projects that did not move: they
// would be in no list. One that is there and does not say refuses too. When nothing
// listens, a stopped container or a machine that never had one, it is let through, and
// said is that nobody could look.
func redisLeft(getenv func(string) string) (said string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	left, err := bus.LeftOnRedis(ctx, getenv)
	switch {
	case bus.NothingListens(err):
		return "saved, but Redis does not run: nobody looked for a project left on it. Restart the services", nil
	case err != nil:
		return "", fmt.Errorf("whether a project is still on Redis is unknown: %w. Nothing changed", err)
	case len(left) > 0:
		return "", fmt.Errorf("still on Redis, and would be hidden: %s. Move each one (scripts/redis-to-sqlite) or delete it first", strings.Join(left, ", "))
	}
	return "", nil
}
