package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// redisLeft refuses broker.redis off while Redis has projects that did not move: they
// would be in no list, with nothing that says so. A Redis that does not answer is no
// refusal: turning it back on finds them again.
func redisLeft(getenv func(string) string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	left, err := bus.LeftOnRedis(ctx, getenv)
	if err != nil || len(left) == 0 {
		return nil
	}
	return fmt.Errorf("still on Redis, and would be hidden: %s. Move each one (scripts/redis-to-sqlite) or delete it first", strings.Join(left, ", "))
}
