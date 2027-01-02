package bus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
)

// RedisInfo is what busmon's Services page says about the broker itself
// (read-only: INFO server and memory, DBSIZE).
type RedisInfo struct {
	Product    string // the server: "redis", or "valkey" when INFO names it (server_name, valkey_version)
	Version    string // redis_version (Valkey keeps a compatibility value there)
	UptimeSecs int64  // uptime_in_seconds
	UsedMemory string // used_memory_human
	Keys       int64  // DBSIZE: every key of the database, all projects
	PID        int    // process_id
	Executable string // executable (Redis 7+)
}

// RedisInfo reads the facts of the host's Redis, wherever b's project is.
func (b *Bus) RedisInfo(ctx context.Context) (RedisInfo, error) { return b.conn.RedisInfo(ctx) }

// RedisInfo reads the broker's own facts.
func (c *Conn) RedisInfo(ctx context.Context) (RedisInfo, error) {
	if c.off {
		return RedisInfo{}, ErrRedisOff
	}
	raw, err := c.r.Info(ctx, "server", "memory").Result()
	if err != nil {
		return RedisInfo{}, err
	}
	ri := parseServerInfo(raw)
	if ri.Keys, err = c.r.DBSize(ctx).Result(); err != nil {
		return ri, err
	}
	return ri, nil
}

// RedisDetail is the Redis card's page (busmon-redis-detail): the card's
// facts, the memory limits, persistence and clients, and per project its
// keys and stream lengths. Read-only: INFO, DBSIZE, SCAN and XLEN.
type RedisDetail struct {
	Info            RedisInfo
	PeakMemory      string // used_memory_peak_human
	MaxMemory       string // maxmemory_human ("0B" = no limit)
	MaxMemoryPolicy string // maxmemory_policy
	RDBLastSave     int64  // rdb_last_save_time, Unix seconds (0 = never)
	RDBStatus       string // rdb_last_bgsave_status
	AOFEnabled      bool   // aof_enabled
	AOFStatus       string // aof_last_write_status
	Clients         int    // connected_clients
	Projects        []ProjectRedis
	ProjectsErr     string // the project scan failed: the rows are unknown, never empty
	Peer            string // the address this client's socket reached (PeerAddr), "" unknown
}

// ProjectRedis is one project's footprint on the broker.
type ProjectRedis struct {
	Project string
	Keys    int              // every {p}:* key
	Streams map[string]int64 // status, report, notify, cmd, verdicts -> XLEN
}

// detailStreams are the streams whose lengths the page shows, in this order.
var detailStreams = []string{"status", "report", "notify", "cmd", "verdicts"}

// RedisDetail reads the broker's detail page. An unreadable project scan is
// stated in ProjectsErr; the INFO part fails the call, as RedisInfo does.
func (b *Bus) RedisDetail(ctx context.Context) (RedisDetail, error) {
	info, err := b.RedisInfo(ctx)
	d := RedisDetail{Info: info, Peer: b.conn.PeerAddr()}
	if err != nil {
		return d, err
	}
	raw, err := b.conn.r.Info(ctx, "memory", "persistence", "clients").Result()
	if err != nil {
		return d, err
	}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch k {
		case "used_memory_peak_human":
			d.PeakMemory = v
		case "maxmemory_human":
			d.MaxMemory = v
		case "maxmemory_policy":
			d.MaxMemoryPolicy = v
		case "rdb_last_save_time":
			d.RDBLastSave, _ = strconv.ParseInt(v, 10, 64)
		case "rdb_last_bgsave_status":
			d.RDBStatus = v
		case "aof_enabled":
			d.AOFEnabled = v == "1"
		case "aof_last_write_status":
			d.AOFStatus = v
		case "connected_clients":
			d.Clients, _ = strconv.Atoi(v)
		}
	}
	projects, _, err := projectNames(ctx, b.conn)
	if err != nil {
		d.ProjectsErr = err.Error()
		return d, nil
	}
	for _, p := range projects {
		row, err := ProjectFootprint(ctx, b.conn, p)
		if err != nil {
			d.Projects, d.ProjectsErr = nil, err.Error() // no partial rows beside the ?
			return d, nil
		}
		d.Projects = append(d.Projects, row)
	}
	return d, nil
}

// ProjectFootprint is one project's keys and its streams' lengths (the Redis
// page's row, the Projects page's keys): an invalid name is refused by
// ProjectKeys before any glob.
func ProjectFootprint(ctx context.Context, c *Conn, project string) (ProjectRedis, error) {
	row := ProjectRedis{Project: project, Streams: map[string]int64{}}
	b, err := Open(c, project)
	if err != nil {
		return row, err
	}
	keys, err := b.Keys(ctx)
	if err != nil {
		return row, err
	}
	row.Keys = len(keys)
	var tails []broker.Read
	for _, s := range detailStreams {
		tails = append(tails, broker.Tail(broker.Key(s)))
	}
	got, err := b.k.Get(ctx, tails...)
	if err != nil {
		return row, err
	}
	for i, s := range detailStreams {
		row.Streams[s] = got.Found[i].Length
	}
	return row, nil
}

// DetailStreams are the stream kinds RedisDetail measures, in display order.
func DetailStreams() []string { return slices.Clone(detailStreams) }

// parseServerInfo reads INFO server and memory's lines: the product (valkey
// when the server says so, broker-hardening step 3), the version, uptime,
// memory, pid and executable.
func parseServerInfo(raw string) RedisInfo {
	ri := RedisInfo{Product: "redis"}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch k {
		case "redis_version":
			ri.Version = v
		case "server_name":
			if v == "valkey" {
				ri.Product = "valkey"
			}
		case "valkey_version":
			ri.Product = "valkey"
		case "uptime_in_seconds":
			ri.UptimeSecs, _ = strconv.ParseInt(v, 10, 64)
		case "used_memory_human":
			ri.UsedMemory = v
		case "process_id":
			ri.PID, _ = strconv.Atoi(v)
		case "executable":
			ri.Executable = v
		}
	}
	return ri
}

// ErrConfigRefused: the broker answered CONFIG GET with an error reply of its
// own (an unknown or renamed command, NOPERM on a managed broker), or with no
// value. A connection or context failure is never this.
var ErrConfigRefused = errors.New("the broker refused CONFIG GET")

// refusalReplies are the server replies that mean CONFIG is not this
// client's to run: no permission, or the command renamed or disabled (a
// managed broker). Every other reply (LOADING, BUSY, MASTERDOWN…) is a
// broker that cannot answer now, not a refusal.
var refusalReplies = []string{"NOPERM", "ERR unknown command", "ERR unknown subcommand"}

// configErr tells a refusal from a failure: only a refusal reply is
// ErrConfigRefused; any other server reply, a transport or a context failure
// is returned as it is (reviewer-codex).
func configErr(err error) error {
	var reply redis.Error
	if errors.As(err, &reply) {
		for _, p := range refusalReplies {
			if strings.HasPrefix(reply.Error(), p) {
				return fmt.Errorf("%w: %v", ErrConfigRefused, err)
			}
		}
	}
	return err
}

// PersistenceConfig is the broker's persistence settings, as CONFIG GET
// answers them: appendonly, appendfsync and save.
type PersistenceConfig struct {
	AppendOnly, AppendFsync, Save string
}

// Persistence is the broker's persistence settings: CONFIG GET appendonly,
// appendfsync and save; ErrConfigRefused when the broker refuses them.
func (b *Bus) Persistence(ctx context.Context) (PersistenceConfig, error) {
	var p PersistenceConfig
	for _, f := range []struct {
		name string
		v    *string
	}{{"appendonly", &p.AppendOnly}, {"appendfsync", &p.AppendFsync}, {"save", &p.Save}} {
		m, err := b.conn.r.ConfigGet(ctx, f.name).Result()
		if err != nil {
			return PersistenceConfig{}, configErr(err)
		}
		v, ok := m[f.name]
		if !ok {
			return PersistenceConfig{}, fmt.Errorf("%w: no value", ErrConfigRefused)
		}
		*f.v = v
	}
	return p, nil
}
