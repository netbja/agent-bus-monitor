package bus

import (
	"context"
	"errors"
	"os"

	"github.com/netbja/agent-bus-monitor/config"
)

// A host without Redis (native-broker §9): every project is on the native broker.

// ErrRedisOff is what asks Redis itself for something gets there.
var ErrRedisOff = errors.New("this machine has no Redis: broker.redis is off")

// RedisOff is whether getenv's host has no Redis, as its person set. A Redis that
// --host or --url names is reached all the same.
func RedisOff(getenv func(string) string) bool {
	return config.Machine(getenv).String("broker.redis") == "off"
}

// Off is whether the connection is one of a host without Redis.
func (c *Conn) Off() bool { return c.off }

// LeftOnRedis are the projects that turning Redis off would hide: those of getenv's
// Redis that have no file on the native broker. An error is a Redis that does not say.
func LeftOnRedis(ctx context.Context, getenv func(string) string) ([]string, error) {
	c, err := ConnectEnvContext(ctx, func(k string) string {
		if k == config.EnvName("broker.redis") {
			return "on"
		}
		return getenv(k)
	}, "")
	if err != nil {
		return nil, err
	}
	defer c.Close()
	left, _, err := projectNames(ctx, c)
	return left, err
}

// Unmade is whether the project has no broker yet, and is made where b is by its
// creation (ClaimLife).
func (b *Bus) Unmade() bool {
	if b.create == nil {
		return false
	}
	_, err := os.Lstat(b.conn.native.paths.BrokerFile(b.project))
	return errors.Is(err, os.ErrNotExist)
}

// ACLOn is whether the host's broker has the users of broker.acl: that setting is
// about Redis, and says nothing without it.
func ACLOn(getenv func(string) string) bool {
	return config.Machine(getenv).String("broker.acl") == "on" && !RedisOff(getenv)
}
