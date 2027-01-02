package bus

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/service"
)

// nativeHost is this host's native broker as a Conn sees it (native-broker §9): a
// project that has a file there is native, any other is on Redis.
type nativeHost struct {
	paths service.Paths
	lost  error          // why paths names no folder, nil when it does
	named string         // the Redis the person named (--host, --url), "" for the host's own
	pass  *external.Pass // this process is an external agent: the broker tells what there is

	mu      sync.Mutex
	clients map[string]*client.Client
}

// accountHome is the home directory of the user's account, whatever HOME says.
var accountHome = func() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// nativeHostOf takes the account's own home without a usable HOME: its projects may
// be native all the same.
func nativeHostOf(getenv func(string) string, host string) *nativeHost {
	n := nativeHostAt(getenv, host)
	if n.lost == nil {
		n.lost = livebroker.Refuse(n.paths.BrokerDir()) // a test must not find it
	}
	if n.lost == nil && host == "" {
		n.pass, n.lost = passOf(getenv, n.paths)
	}
	return n
}

// passOf is the pass this process connects with, nil for none: the file it is given, or
// the one of its name.
func passOf(getenv func(string) string, paths service.Paths) (*external.Pass, error) {
	self := getenv("AGENT_BUS_AGENT")
	file := getenv("AGENT_BUS_PASS")
	given := file != ""
	if !given {
		if !ValidName(self) {
			return nil, nil
		}
		file = external.PassPath(paths.ConfigHome, self)
	}
	p, err := external.ReadPass(file)
	switch {
	case !given && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, fs.ErrPermission)):
		return nil, nil // nobody spoke of one: an agent that agentbus started, perhaps in a sandbox that closes this folder
	case err != nil:
		return nil, err
	case self != "" && p.Agent != self:
		return nil, fmt.Errorf("the pass %s is %s's, and AGENT_BUS_AGENT is %s", file, p.Agent, self)
	}
	return &p, nil
}

// External is the external agent that this process is, by the pass it connects with; ""
// for none.
func External(getenv func(string) string) (string, error) {
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return "", nil // no home, no pass
	}
	p, err := passOf(getenv, paths)
	if p == nil {
		return "", err
	}
	return p.Agent, nil
}

func nativeHostAt(getenv func(string) string, host string) *nativeHost {
	n := &nativeHost{named: host, clients: map[string]*client.Client{}}
	if n.paths, n.lost = service.PathsFrom(getenv); n.lost == nil && filepath.IsAbs(n.paths.BrokerDir()) {
		return n
	}
	home, err := accountHome()
	n.paths, _ = service.PathsFrom(func(k string) string {
		if k == "HOME" {
			return cmp.Or(home, "?") // still absolute with XDG_DATA_HOME
		}
		return getenv(k)
	})
	if n.lost = nil; !filepath.IsAbs(n.paths.BrokerDir()) {
		n.lost = errors.Join(errors.New("no home directory: set HOME"), err)
	}
	return n
}

// externalAgent is whether name is let in from outside. A broker that does not say, as an
// older one, has none.
func (b *Bus) externalAgent(ctx context.Context, name string) bool {
	if !b.native || b.conn == nil || b.conn.native == nil || b.conn.native.pass != nil {
		return false
	}
	a := b.conn.native.admin()
	defer a.Close()
	x, err := a.Externals(ctx, wire.ExternalsChange{})
	return err == nil && slices.ContainsFunc(x.Agents, func(a wire.ExternalAgent) bool {
		return a.Name == name && slices.Contains(a.Projects, b.project)
	})
}

func (n *nativeHost) socket() string { return wire.Socket(n.paths.BrokerDir()) }

// any is whether a project of this host can be opened without Redis.
func (n *nativeHost) any() bool {
	ps, err := n.projects()
	return err == nil && len(ps) > 0
}

// projects are this host's native projects, sorted; none for a Redis that was named.
func (n *nativeHost) projects() ([]string, error) {
	if n == nil || n.named != "" {
		return nil, nil
	}
	if n.lost != nil {
		return nil, fmt.Errorf("the projects of the native broker: %w", n.lost)
	}
	if n.pass != nil {
		return slices.Sorted(slices.Values(n.pass.Projects)), nil
	}
	ps, err := n.paths.BrokerProjects()
	if err != nil {
		return nil, fmt.Errorf("the projects of the native broker: %w", err)
	}
	return ps, nil
}

func (n *nativeHost) admin() *client.Admin { return client.OpenAdmin(n.socket(), buildinfo.ID()) }

// nativeBroker is project's native broker, nil for a project on Redis. A file that
// cannot be looked at is an error: Redis may still have the project as it was before
// it moved, and nobody must write there.
func (c *Conn) nativeBroker(project string) (broker.Broker, error) {
	n := c.native
	if n == nil {
		return nil, nil
	}
	if n.lost != nil {
		return nil, fmt.Errorf("whether %s is on the native broker: %w", project, n.lost)
	}
	if n.pass != nil { // its broker may have no file here
		return n.client(project), nil
	}
	file := n.paths.BrokerFile(project)
	st, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("whether %s is on the native broker: %w", project, err)
	case !st.Mode().IsRegular():
		return nil, fmt.Errorf("%s is no regular file: it says whether %s is on the native broker", file, project)
	case n.named != "":
		return nil, fmt.Errorf("%s is on this host's native broker, not on the Redis named by --host or --url: leave it out", project)
	}
	return n.client(project), nil
}

// client is project's, the same one at each call.
func (n *nativeHost) client(project string) *client.Client {
	n.mu.Lock()
	defer n.mu.Unlock()
	k := n.clients[project]
	if k == nil {
		if n.pass != nil {
			k = client.OpenPass(*n.pass, project, buildinfo.ID())
		} else {
			k = client.Open(n.socket(), project, buildinfo.ID())
		}
		n.clients[project] = k
	}
	return k
}

func (n *nativeHost) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, k := range n.clients {
		k.Close()
	}
}

// OldCopy is what Redis still has of a native project from before it moved, nil for a
// project that was on Redis when b was opened. Only a deletion looks there: nobody else
// must read or write it.
func (b *Bus) OldCopy() *Bus {
	if !b.native {
		return nil
	}
	return &Bus{conn: b.conn, r: b.conn.r, project: b.project, k: redisbroker.New(b.conn.r, b.project)}
}

// dropOld deletes what Redis still has of project, a native one, whatever uses it. It
// comes before the file: without it, that would be the project again.
func (c *Conn) dropOld(ctx context.Context, project string) error {
	keys, err := redisKeys(ctx, c, project)
	if err == nil && len(keys) > 0 {
		err = c.r.Del(ctx, keys...).Err()
	}
	return ofOldCopy(err)
}

// ofOldCopy is err, met on the old copy.
func ofOldCopy(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("what Redis has of it from before it moved: %w", err)
}

// dropOldIfQuiet is dropOld for deleteBothIfQuiet: with the check that a lease or a
// running service refuses, in the same change. dropped is whether there was anything.
func (b *Bus) dropOldIfQuiet(ctx context.Context) (dropped bool, err error) {
	n, left, err := b.OldCopy().deleteIfQuiet(ctx)
	var rescan *RescanError
	switch {
	case errors.As(err, &rescan):
		err = &OldCopyGone{Err: rescan.Err}
	case err == nil && len(left) > 0:
		err = &OldCopyGone{Err: fmt.Errorf("something still writes to it on Redis (%s)", strings.Join(left, ", "))}
	default:
		err = ofOldCopy(err)
	}
	return n > 0, err
}
