package bus

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A new project is made on the native broker (native-broker §9): by ClaimLife, the
// person's creation, on a Bus of OpenNew. Every other write of a name that no broker has
// goes where Open says, which is Redis.

// Absent is whether no broker has the project: no life, and no key but what a
// dispatcher leaves of one that was deleted.
func (b *Bus) Absent(ctx context.Context) (bool, error) {
	l, err := b.Life(ctx)
	if err != nil || l != (Life{}) {
		return false, err
	}
	keys, err := b.HasKeysBesidesDispatch(ctx)
	return !keys && err == nil, err
}

// OwnRedis is whether the Redis reached is this machine's: one on another machine
// holds projects that others share, and its new ones stay with them. Nor is one that
// --host or --url named.
func (c *Conn) OwnRedis() bool {
	if c.native == nil || c.native.named != "" || c.native.pass != nil {
		return false
	}
	o := c.r.Options()
	if o.Network == "unix" {
		return true
	}
	host, _, err := net.SplitHostPort(o.Addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// OpenNew opens project on the native broker, where ClaimLife makes it. The caller has
// seen that Redis has none of that name (Absent).
func OpenNew(c *Conn, project string) (*Bus, error) {
	n := c.native
	switch {
	case n == nil || n.named != "":
		return nil, fmt.Errorf("%s cannot be made on the native broker: this connection is to a Redis that was named", project)
	case n.pass != nil:
		return nil, fmt.Errorf("%s is an external agent: the person makes the projects", n.pass.Agent)
	case n.lost != nil:
		return nil, fmt.Errorf("the native broker: %w", n.lost)
	}
	b, err := OpenNative(n.client(project), project, n.socket())
	if err != nil {
		return nil, err
	}
	b.conn = c
	b.create = func(ctx context.Context, first ...broker.Write) error {
		a := n.admin()
		defer a.Close()
		return a.Create(ctx, project, first...)
	}
	return b, nil
}
