package bus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"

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

// NothingListens is whether err, of a connection, says that there is no Redis there: no
// socket, or nobody behind it, or no such host. Any other, such as a password refused or a
// wait that ends, says that there may be one.
func NothingListens(err error) bool {
	var dns *net.DNSError
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) || errors.As(err, &dns) && dns.IsNotFound
}

// HiddenOnRedis is a deletion refused: what Redis has under a native project's name is
// not what that one was before it moved. It was made with broker.redis off, beside a
// project that stayed on Redis.
type HiddenOnRedis struct{ Project string }

func (e *HiddenOnRedis) Error() string {
	return fmt.Sprintf("Redis has another project named %s, that this one hides, or its ids do not show that it is the same one. To delete this one alone, set broker.redis to off first: what Redis has stays, and shows again once it is on", e.Project)
}

// hides refuses (HiddenOnRedis) when Redis has something under this native project's
// name and the project's id is not the same there: a move keeps it.
func (b *Bus) hides(ctx context.Context) error {
	old := b.OldCopy()
	if old == nil {
		return nil
	}
	keys, err := redisKeys(ctx, b.conn, b.project)
	if err != nil || len(keys) == 0 {
		return ofOldCopy(err)
	}
	there, err := old.ProjectID(ctx)
	if err != nil {
		return ofOldCopy(err)
	}
	here, err := b.ProjectID(ctx)
	if err == nil && here != there {
		err = &HiddenOnRedis{b.project}
	}
	return err
}

// Hidden are the native projects that hide another one of their name on Redis.
func Hidden(ctx context.Context, c *Conn) (out []string, err error) {
	if c.off {
		return nil, nil
	}
	native, err := c.native.projects()
	for _, p := range native {
		b, err := Open(c, p)
		if err != nil {
			return nil, err
		}
		var h *HiddenOnRedis
		switch err := b.hides(ctx); {
		case errors.As(err, &h):
			out = append(out, p)
		case err != nil:
			return nil, err
		}
	}
	return out, err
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
