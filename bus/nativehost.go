package bus

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/service"
)

// nativeHost is this host's native broker as a Conn sees it (native-broker §9): a
// project that has a file there is native, any other is on Redis.
type nativeHost struct {
	paths service.Paths
	named string // the Redis the person named (--host, --url), "" for the host's own

	mu      sync.Mutex
	clients map[string]*client.Client
}

// nativeHostOf is nil without a home directory: no native broker can be there.
func nativeHostOf(getenv func(string) string, host string) *nativeHost {
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return nil
	}
	return &nativeHost{paths: paths, named: host, clients: map[string]*client.Client{}}
}

func (n *nativeHost) socket() string { return wire.Socket(n.paths.BrokerDir()) }

// any is whether a project of this host can be opened without Redis.
func (n *nativeHost) any() bool {
	if n == nil || n.named != "" {
		return false
	}
	ps, err := n.paths.BrokerProjects()
	return err == nil && len(ps) > 0
}

// nativeBroker is project's native broker, nil for a project on Redis. A file that
// cannot be looked at is an error: Redis may still have the project as it was before
// it moved, and nobody must write there.
func (c *Conn) nativeBroker(project string) (broker.Broker, error) {
	n := c.native
	if n == nil {
		return nil, nil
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
	n.mu.Lock()
	defer n.mu.Unlock()
	k := n.clients[project]
	if k == nil {
		k = client.Open(n.socket(), project, buildinfo.ID())
		n.clients[project] = k
	}
	return k, nil
}

func (n *nativeHost) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, k := range n.clients {
		k.Close()
	}
}
