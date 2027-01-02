package bus

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// Conn is a connection to a broker, with every project on it: what Connect gives
// and Open takes. The projects' data goes through the broker interface; the list of
// projects is here, as an interface bound to one project cannot have it.
type Conn struct {
	r *redis.Client
	// given is the password the broker was given with (its URL's, else the
	// environment's), which an ACL user's then replaces in the client's options.
	given string
	peer  *atomic.Value // the last dialed remote address (a string); nil: not recorded
	// unasked: Redis has not answered yet, on a host that has native projects, which
	// need none. Under mu.
	unasked bool
	mu      sync.Mutex
	// native says where this host's native projects are; nil: every project is on Redis.
	native *nativeHost
	// off: this host has no Redis (RedisOff), and r reaches nothing.
	off bool
}

// OnRedis is a Conn over a client made elsewhere: setup's, which logs in as another
// user, and the tests'.
func OnRedis(r *redis.Client) *Conn { return &Conn{r: r} }

// withoutRedis is a Conn to the native broker alone: no password is read and nothing
// of Redis is dialed.
func withoutRedis(getenv func(string) string) *Conn {
	r := redis.NewClient(&redis.Options{Addr: "off", MaxRetries: -1,
		Dialer: func(context.Context, string, string) (net.Conn, error) { return nil, ErrRedisOff }})
	return &Conn{r: r, native: nativeHostOf(getenv, ""), off: true}
}

// Redis is the client itself, for what is about Redis and not about a project (a
// snapshot of the broker), and for the tests. TestWhoHoldsTheRedisClient has the
// list of who asks for it.
func (c *Conn) Redis() *redis.Client { return c.r }

// Close ends the connection, and with it every Bus opened on it.
func (c *Conn) Close() error {
	if c.native != nil {
		c.native.close()
	}
	return c.r.Close()
}

// askIn bounds the PING that Connect left to Down.
const askIn = 5 * time.Second

// Down is why Redis does not answer, nil once it has. Connect asks it, but on a host
// that has native projects: there it is asked for a project of Redis's.
func (c *Conn) Down() error {
	if c.off {
		return ErrRedisOff
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.unasked {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), askIn)
	defer cancel()
	if err := c.r.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("Redis does not answer: %w", err)
	}
	c.unasked = false
	return nil
}

// Username is who the connection logs in as, "" the default user.
func (c *Conn) Username() string { return c.r.Options().Username }

// Broker names the broker the connection really reaches: network, address,
// database, and tls when it is used; never a username or a password.
func (c *Conn) Broker() string {
	if c.off {
		return "unix " + c.native.socket()
	}
	return brokerName(c.r.Options())
}

// BrokerOf is the name (Conn.Broker) of the broker that Connect would reach from
// getenv and host (ConnectOptions), without a connection; an error for a URL that
// is none.
func BrokerOf(getenv func(string) string, host string) (string, error) {
	if host == "" && RedisOff(getenv) {
		return withoutRedis(getenv).Broker(), nil
	}
	o, err := ConnectOptions(getenv, host)
	if err != nil {
		return "", err
	}
	return brokerName(o), nil
}

func brokerName(o *redis.Options) string {
	network := o.Network
	if network == "" {
		network = "tcp"
	}
	k := fmt.Sprintf("%s %s db%d", network, o.Addr, o.DB)
	if o.TLSConfig != nil {
		k += " tls"
	}
	return k
}

// PeerAddr is the remote address the last connection really reached, "" when
// unknown (a client Connect did not make, none yet). A host name does not say it
// (localhost may connect to ::1 or to 127.0.0.1), and busmon's Redis page states a
// container's facts only for the broker it reads (busmon-redis-detail).
func (c *Conn) PeerAddr() string {
	if c.peer == nil {
		return ""
	}
	s, _ := c.peer.Load().(string)
	return s
}

// recordingDialer dials with base (Connect passes go-redis's own
// redis.NewDialer, so dial_timeout, TLS and keep-alive are unchanged) and
// keeps the remote address of each connection it opens.
func recordingDialer(rec *atomic.Value, base func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := base(ctx, network, addr)
		if err == nil {
			rec.Store(c.RemoteAddr().String())
		}
		return c, err
	}
}
