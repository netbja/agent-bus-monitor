package bus

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/service"
)

// nativeHome is a home with a native broker that serves projects, and its paths.
func nativeHome(t *testing.T, projects ...string) service.Paths {
	t.Helper()
	home, err := os.MkdirTemp("", "ab") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	for _, k := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", home)
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	s, err := server.Listen(server.Config{Dir: paths.BrokerDir(), Build: "test", ValidProject: ValidName,
		ProcStart: func(int) (uint64, error) { return 1, nil }, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
	defer a.Close()
	for _, p := range projects {
		if err := a.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

// noRedis points the environment at a Redis that is not there.
func noRedis(t *testing.T) {
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1?max_retries=-1")
}

// A native project needs no Redis; the host's others say why they do not open.
func TestConnectWithoutRedis(t *testing.T) {
	noRedis(t)
	paths := nativeHome(t)
	if c, err := Connect(""); err == nil {
		t.Fatalf("no native project, and no error: %+v", c)
	}
	a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
	defer a.Close()
	for _, p := range []string{"nat", "nat2"} {
		if err := a.Create(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b, err := Open(c, "nat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "coder", "idle", "", AgentIdent{}); err != nil {
		t.Error(err)
	}
	b2, err := Open(c, "nat")
	if err != nil {
		t.Fatal(err)
	}
	if as, err := b2.Agents(ctx); err != nil || len(as) != 1 {
		t.Errorf("%v %v", as, err)
	}
	if b.Address() != wire.Socket(paths.BrokerDir()) {
		t.Error(b.Address())
	}
	if _, _, ok, err := b.TokensOf(ctx, "nat2"); err != nil || ok {
		t.Errorf("another native project: %v %v", ok, err)
	}
	if _, _, _, err := b.TokensOf(ctx, "redis"); err == nil || !strings.Contains(err.Error(), "Redis does not answer") {
		t.Errorf("a project on Redis, from a native one: %v", err)
	}
	if _, err := Open(c, "redis"); err == nil || !strings.Contains(err.Error(), "Redis does not answer") {
		t.Errorf("a project on Redis: %v", err)
	}
	if c.Down() == nil {
		t.Error("Redis is said to answer")
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	if _, err := b.Agents(ctx); err == nil {
		t.Error("the connection is closed, and its project still answers")
	}

	// A Redis that the person names is that one, or nothing.
	if _, err := Connect("redis://127.0.0.1:2?max_retries=-1"); err == nil {
		t.Error("the named Redis does not answer, and no error")
	}
}

// A Redis that comes back is found, by a program that was started without it.
func TestRedisComesBack(t *testing.T) {
	testredis.Configure(t)
	o, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := l.Addr().String()
	l.Close()
	t.Setenv("REDIS_URL", "redis://"+at)
	nativeHome(t, "nat")
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := Open(c, "redis"); err == nil {
		t.Fatal("nothing listens, and the project opens")
	}
	if l, err = net.Listen("tcp", at); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial(o.Network, o.Addr)
			if err != nil {
				in.Close()
				return
			}
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			go func() { _, _ = io.Copy(in, out); in.Close() }()
		}
	}()
	b, err := Open(c, "redis")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Agents(context.Background()); err != nil {
		t.Error(err)
	}
}

// The file decides, at each Open: the project as Redis had it is never read again.
func TestTheFileDecides(t *testing.T) {
	testredis.Configure(t)
	paths := nativeHome(t)
	ctx := context.Background()
	p := "t" + strings.ToLower(strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""))
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	send := func(from string) *Bus {
		t.Helper()
		b, err := Open(c, p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Status(ctx, from, "idle", "", AgentIdent{}); err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := func(b *Bus) string {
		t.Helper()
		as, err := b.Agents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(slices.Sorted(maps.Keys(as)), " ")
	}
	old := send("redis")
	t.Cleanup(func() { c.r.Del(ctx, p+":status", p+":agents") })
	if got := first(old); got != "redis" {
		t.Error(got)
	}
	a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
	defer a.Close()
	if err := a.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := first(send("native")); got != "native" {
		t.Error(got)
	}
	if got := first(old); got != "redis" {
		t.Errorf("Redis's own copy changed: %s", got)
	}
	if other, err := Open(c, p+"x"); err != nil || other.native {
		t.Errorf("a project without a file: %+v %v", other, err)
	}

	// --host and --url name a Redis: the project is not on it.
	named, err := Connect(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer named.Close()
	if _, err := Open(named, p); err == nil || !strings.Contains(err.Error(), "--host") {
		t.Errorf("%v", err)
	}
	if other, err := Open(named, p+"x"); err != nil || other.native {
		t.Errorf("a named Redis's own project: %+v %v", other, err)
	}
}

// What cannot be told is refused: Redis may have the project as it was.
func TestAFileThatCannotBeRead(t *testing.T) {
	noRedis(t)
	paths := nativeHome(t, "nat")
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := os.Symlink(paths.BrokerFile("nat"), paths.BrokerFile("link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(c, "link"); err == nil || !strings.Contains(err.Error(), "no regular file") {
		t.Errorf("a link: %v", err)
	}
	if _, err := DumpProject(context.Background(), c, "link"); err == nil || !strings.Contains(err.Error(), "no regular file") {
		t.Errorf("a backup of it would take what Redis had: %v", err)
	}
	c.native.paths.DataHome = paths.BrokerFile("nat") // a file where the folder is looked for
	if _, err := Open(c, "nat"); err == nil || !strings.Contains(err.Error(), "whether nat is on the native broker") {
		t.Errorf("unreadable: %v", err)
	}
}

// nativeAndRedis is a connection to a host that has nat on its native broker and
// p on Redis, where nat still is as it was before it moved.
func nativeAndRedis(t *testing.T) (c *Conn, p, nat string) {
	t.Helper()
	testredis.Configure(t)
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	p, nat = "r"+stamp, "n"+stamp
	ctx := context.Background()
	was, err := Connect("") // before the host has a native project
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, name := range []string{p, nat} {
			if _, err := DeleteProject(ctx, was, name); err != nil {
				t.Error(err)
			}
		}
		was.Close()
	})
	status := func(c *Conn, project string, agents ...string) {
		t.Helper()
		b, err := Open(c, project)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range agents {
			if _, err := b.Status(ctx, a, "idle", "", AgentIdent{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	was.native = nil
	status(was, p, "coder")
	status(was, nat, "old1", "old2", "old3")
	nativeHome(t, nat)
	if c, err = Connect(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	status(c, nat, "coder", "master")
	return c, p, nat
}

// The host's projects are those of both brokers, a native one once and as it is.
func TestProjectsOfBothBrokers(t *testing.T) {
	c, p, nat := nativeAndRedis(t)
	ctx := context.Background()
	names, err := ProjectNames(ctx, c)
	if err != nil || !slices.IsSorted(names) {
		t.Fatalf("%v %v", names, err)
	}
	ours := slices.DeleteFunc(names, func(n string) bool { return n != p && n != nat })
	if !slices.Equal(ours, []string{nat, p}) {
		t.Error(ours)
	}
	agents := map[string]int{}
	ps, err := Projects(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ps {
		agents[s.Project] = agents[s.Project]*10 + s.Agents
	}
	if agents[p] != 1 || agents[nat] != 2 {
		t.Errorf("%d and %d agents", agents[p], agents[nat])
	}
	if keys, err := ProjectKeys(ctx, c, nat); err != nil || !slices.Equal(keys, []string{nat + ":agents", nat + ":cmd", nat + ":status"}) {
		t.Errorf("%v %v", keys, err)
	}
	for name, n := range map[string]int64{p: 1, nat: 2} {
		if f, err := ProjectFootprint(ctx, c, name); err != nil || f.Keys == 0 || f.Streams["status"] != n || f.Streams["cmd"] != 0 || len(f.Streams) != len(detailStreams) {
			t.Errorf("%+v %v", f, err)
		}
	}

	// Redis's own page is of what is on Redis, asked from a native project too.
	b, err := Open(c, nat)
	if err != nil {
		t.Fatal(err)
	}
	d, err := b.RedisDetail(ctx)
	if err != nil || d.Info.Version == "" || d.Peer == "" || d.ProjectsErr != "" {
		t.Fatalf("%+v %v", d, err)
	}
	var on []string
	for _, r := range d.Projects {
		on = append(on, r.Project)
	}
	if !slices.Contains(on, p) || slices.Contains(on, nat) {
		t.Error(on)
	}
	if _, err := b.Persistence(ctx); err != nil {
		t.Error(err)
	}
	if err := b.MergeACLEnforced(ctx); !errors.Is(err, ErrMergeACLOff) || !strings.Contains(err.Error(), "agentbus broker restart") {
		t.Errorf("%v", err)
	}
	// broker.acl is no way out on the native broker, whatever asks.
	for _, err := range []error{b.MergeACLEnforced(ctx), b.drainACL(ctx), b.InstallProvable(ctx)} {
		if err == nil || strings.Contains(err.Error(), "acl on") {
			t.Errorf("%v", err)
		}
	}
	if err := b.drainACL(ctx); !errors.Is(err, ErrDrainACLOff) {
		t.Errorf("%v", err)
	}
	if err := b.InstallProvable(ctx); !errors.Is(err, ErrInstallACLOff) {
		t.Errorf("%v", err)
	}

	// A Redis that was named has its own projects alone.
	named, err := Connect(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer named.Close()
	if names, native, err := projectNames(ctx, named); err != nil || !slices.Contains(names, nat) || len(native) > 0 {
		t.Errorf("%v %v %v", names, native, err)
	}
}

// Deleting a native project deletes its file and what Redis had of it: the name is
// free on both.
func TestDeleteANativeProject(t *testing.T) {
	for name, del := range map[string]func(context.Context, *Conn, string) (int64, []string, error){
		"quiet": DeleteProjectIfQuiet,
		"any": func(ctx context.Context, c *Conn, p string) (int64, []string, error) {
			n, err := DeleteProject(ctx, c, p)
			return n, nil, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, p, nat := nativeAndRedis(t)
			ctx := context.Background()
			if n, left, err := del(ctx, c, nat); n != 3 || len(left) != 0 || err != nil {
				t.Errorf("%d %v %v", n, left, err)
			}
			if _, err := os.Stat(c.native.paths.BrokerFile(nat)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("its file: %v", err)
			}
			if keys, err := redisKeys(ctx, c, nat); err != nil || len(keys) != 0 {
				t.Errorf("%v %v", keys, err)
			}
			if names, err := ProjectNames(ctx, c); err != nil || slices.Contains(names, nat) || !slices.Contains(names, p) {
				t.Errorf("%v %v", names, err)
			}
		})
	}
}

// What refuses the deletion, or stops it, leaves the file.
func TestDeleteANativeProjectNot(t *testing.T) {
	c, _, nat := nativeAndRedis(t)
	ctx := context.Background()
	b, err := Open(c, nat)
	if err != nil {
		t.Fatal(err)
	}
	stays := func(what string, redis int) {
		t.Helper()
		if _, err := os.Stat(c.native.paths.BrokerFile(nat)); err != nil {
			t.Errorf("%s: its file: %v", what, err)
		}
		if keys, err := redisKeys(ctx, c, nat); err != nil || len(keys) != redis {
			t.Errorf("%s: on Redis: %v %v", what, keys, err)
		}
	}
	got, err := b.AcquireDispatch(ctx, "here", time.Minute)
	if err != nil || !got {
		t.Fatal(err)
	}
	var refused *DeleteRefusal
	if _, _, err := DeleteProjectIfQuiet(ctx, c, nat); !errors.As(err, &refused) {
		t.Errorf("%v", err)
	}
	stays("a dispatcher runs", 3)
	if err := b.ReleaseDispatch(ctx, "here"); err != nil {
		t.Fatal(err)
	}

	beforeRecords = func() {
		if got, err := b.AcquireDispatch(ctx, "here", time.Minute); err != nil || !got {
			t.Error(got, err)
		}
	}
	defer func() { beforeRecords = nil }()
	var old *OldCopyGone
	if _, _, err := DeleteProjectIfQuiet(ctx, c, nat); !errors.As(err, &refused) || !errors.As(err, &old) {
		t.Errorf("what Redis had is gone, and that is not said: %v", err)
	}
	stays("a dispatcher starts", 0)
	if err := b.ReleaseDispatch(ctx, "here"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DeleteProjectIfQuiet(ctx, c, nat); !errors.As(err, &refused) || errors.As(err, &old) {
		t.Errorf("Redis had nothing: %v", err)
	}
	beforeRecords = nil
	if err := b.ReleaseDispatch(ctx, "here"); err != nil {
		t.Fatal(err)
	}

	afterQuietScript = func() {
		if _, err := b.Status(ctx, "coder", "idle", "", AgentIdent{}); err != nil {
			t.Error(err)
		}
	}
	n, left, err := DeleteProjectIfQuiet(ctx, c, nat)
	afterQuietScript = nil
	if n == 0 || len(left) != 3 || err != nil {
		t.Errorf("%d %v %v", n, left, err)
	}
	stays("an agent writes", 0)

	// Written once the last look found nothing: the broker itself refuses.
	for what, w := range map[string]func() error{
		"writes last": func() error { _, err := b.Status(ctx, "coder", "idle", "", AgentIdent{}); return err },
		"writes last what expires": func() error {
			_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Set("ask", broker.T("1"), time.Hour)}})
			return err
		},
	} {
		beforeFile = func() {
			if err := w(); err != nil {
				t.Error(err)
			}
		}
		_, left, err = DeleteProjectIfQuiet(ctx, c, nat)
		beforeFile = nil
		if len(left) == 0 || err != nil {
			t.Errorf("%s: %v %v", what, left, err)
		}
		stays(what, 0)
		if keys, err := b.Keys(ctx); err != nil || !slices.Equal(keys, left) {
			t.Errorf("%s: it has %v, not %v (%v)", what, keys, left, err)
		}
	}

	// The broker cannot delete the file: that is said, and doing it again does it.
	file := c.native.paths.BrokerFile(nat)
	kept := file + ".replaced"
	if err := os.MkdirAll(filepath.Join(kept, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	n, _, err = DeleteProjectIfQuiet(ctx, c, nat)
	var stopped *RescanError
	if n == 0 || !errors.As(err, &stopped) || !stopped.File || !strings.Contains(err.Error(), "delete its file") {
		t.Errorf("%d %v", n, err)
	}
	stays("its file cannot go", 0)
	if err := os.RemoveAll(kept); err != nil {
		t.Fatal(err)
	}
	if n, left, err := DeleteProjectIfQuiet(ctx, c, nat); n != 0 || len(left) > 0 || err != nil {
		t.Errorf("%d %v %v", n, left, err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its file: %v", err)
	}
}

// What Redis still has of a native project may be in use, by what nobody stopped when
// it moved: nothing is deleted then, on either broker.
func TestDeleteANativeProjectInUseOnRedis(t *testing.T) {
	c, _, nat := nativeAndRedis(t)
	ctx := context.Background()
	b, err := Open(c, nat)
	if err != nil {
		t.Fatal(err)
	}
	old := b.OldCopy()
	native, err := ProjectKeys(ctx, c, nat)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(what string, del func() error) {
		t.Helper()
		redis, err := old.Keys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ref *DeleteRefusal
		if err := del(); !errors.As(err, &ref) || !strings.Contains(err.Error(), "what Redis has of it") {
			t.Errorf("%s: %v", what, err)
		}
		if got, err := old.Keys(ctx); err != nil || !slices.Equal(got, redis) {
			t.Errorf("%s: Redis has %v, not %v (%v)", what, got, redis, err)
		}
		if got, err := ProjectKeys(ctx, c, nat); err != nil || !slices.Equal(got, native) {
			t.Errorf("%s: the native broker has %v, not %v (%v)", what, got, native, err)
		}
	}
	del := func() error { _, _, err := DeleteProjectIfQuiet(ctx, c, nat); return err }
	quiet := func() error { return ProjectQuiet(ctx, c, nat) }
	if err := quiet(); err != nil {
		t.Errorf("nothing runs: %v", err)
	}

	lease := func() {
		if got, err := old.AcquireDispatch(ctx, "there", time.Minute); err != nil || !got {
			t.Error(got, err)
		}
	}
	lease()
	refused("a dispatcher, the look", quiet)
	refused("a dispatcher", del)
	if err := old.ReleaseDispatch(ctx, "there"); err != nil {
		t.Fatal(err)
	}
	// It starts between the scan and the change: the change itself refuses.
	var before sync.Once
	beforeQuietScript = func() { before.Do(lease) }
	_, _, err = DeleteProjectIfQuiet(ctx, c, nat)
	beforeQuietScript = nil
	var ref *DeleteRefusal
	if !errors.As(err, &ref) {
		t.Errorf("a dispatcher that starts: %v", err)
	}
	if err := old.ReleaseDispatch(ctx, "there"); err != nil {
		t.Fatal(err)
	}

	// An agent that writes there once it is deleted: the native project stays.
	var after sync.Once
	afterQuietScript = func() {
		after.Do(func() {
			if _, err := old.Status(ctx, "coder", "idle", "", AgentIdent{}); err != nil {
				t.Error(err)
			}
		})
	}
	n, _, err := DeleteProjectIfQuiet(ctx, c, nat)
	afterQuietScript = nil
	var gone *OldCopyGone
	if n != 0 || !errors.As(err, &gone) || !strings.Contains(err.Error(), "still writes to it on Redis") {
		t.Errorf("%d %v", n, err)
	}
	if got, err := ProjectKeys(ctx, c, nat); err != nil || !slices.Equal(got, native) {
		t.Errorf("the native broker has %v, not %v (%v)", got, native, err)
	}
}

// Two deletions of one project, and a look beside one: whoever comes second finds that
// it is gone.
func TestDeleteANativeProjectDeletedMeanwhile(t *testing.T) {
	ctx := context.Background()
	for what, at := range map[string]*func(){"before the look": nil, "before the old copy": &beforeQuietScript,
		"before the records": &beforeRecords, "before the file": &beforeFile} {
		t.Run(what, func(t *testing.T) {
			c, _, nat := nativeAndRedis(t)
			b, err := Open(c, nat)
			if err != nil {
				t.Fatal(err)
			}
			var once sync.Once
			other := func() {
				once.Do(func() {
					if _, err := DeleteProject(ctx, c, nat); err != nil {
						t.Error(err)
					}
				})
			}
			if at == nil {
				other()
				if err := b.quietOnBoth(ctx); err != nil {
					t.Error(err)
				}
				if _, left, err := b.deleteBothIfQuiet(ctx); len(left) > 0 || !errors.Is(err, broker.ErrNoProject) {
					t.Errorf("%v %v", left, err)
				}
				return
			}
			*at = other
			_, left, err := DeleteProjectIfQuiet(ctx, c, nat)
			*at = nil
			if len(left) > 0 || err != nil {
				t.Errorf("%v %v", left, err)
			}
			if names, err := ProjectNames(ctx, c); err != nil || slices.Contains(names, nat) {
				t.Errorf("%v %v", names, err)
			}
		})
	}
}

// The old copy is deleted, then Redis does not answer: that it is gone is said.
func TestDeleteANativeProjectRedisGoesMeanwhile(t *testing.T) {
	c, _, nat := nativeAndRedis(t)
	ctx := context.Background()
	real := c.r
	defer func() { c.r = real }()
	c.r = redis.NewClient(real.Options())
	afterQuietScript = func() { c.r.Close() }
	n, _, err := DeleteProjectIfQuiet(ctx, c, nat)
	afterQuietScript = nil
	var gone *OldCopyGone
	if n != 0 || !errors.As(err, &gone) {
		t.Errorf("%d %v", n, err)
	}
	c.r = real
	if keys, err := ProjectKeys(ctx, c, nat); err != nil || len(keys) != 3 {
		t.Errorf("%v %v", keys, err)
	}
}

// A Redis that answered and does no more is asked again: nothing is deleted.
func TestDeleteANativeProjectOnceRedisIsGone(t *testing.T) {
	c, _, nat := nativeAndRedis(t)
	ctx := context.Background()
	if err := c.Down(); err != nil {
		t.Fatal(err)
	}
	before, err := ProjectKeys(ctx, c, nat)
	if err != nil || len(before) == 0 {
		t.Fatal(before, err)
	}
	real := c.r
	c.r = redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer c.r.Close()
	n, left, err := DeleteProjectIfQuiet(ctx, c, nat)
	if n != 0 || left != nil || err == nil || !strings.Contains(err.Error(), "connect") {
		t.Errorf("%d %v %v", n, left, err)
	}
	if _, err := DeleteProject(ctx, c, nat); err == nil {
		t.Error("deleted")
	}
	c.r.Close()
	c.r = real
	if after, err := ProjectKeys(ctx, c, nat); err != nil || !slices.Equal(after, before) {
		t.Errorf("%v, before %v: %v", after, before, err)
	}
}

// Without Redis nothing of a native project is deleted, nor are the host's projects
// known: the list would lack those of Redis.
func TestTheHostWithoutRedis(t *testing.T) {
	noRedis(t)
	paths := nativeHome(t, "nat")
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	b, err := Open(c, "nat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "coder", "idle", "", AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	if n, _, err := DeleteProjectIfQuiet(ctx, c, "nat"); n != 0 || err == nil {
		t.Errorf("%d %v", n, err)
	}
	if _, err := DeleteProject(ctx, c, "nat"); err == nil {
		t.Error("deleted")
	}
	if as, err := b.Agents(ctx); err != nil || len(as) != 1 {
		t.Errorf("%v %v", as, err)
	}
	if names, err := ProjectNames(ctx, c); err == nil {
		t.Errorf("%v", names)
	}
	c.native.paths.DataHome = paths.BrokerFile("nat") // a file where the folder is looked for
	if _, _, err := projectNames(ctx, c); err == nil || !strings.Contains(err.Error(), "the projects of the native broker") {
		t.Errorf("%v", err)
	}
}

// Without a usable HOME the file still decides: the account's home is looked at, or
// the folder XDG_DATA_HOME names. With neither, no project opens.
func TestTheFileDecidesWithoutHome(t *testing.T) {
	testredis.Configure(t)
	paths := nativeHome(t, "nat")
	old := accountHome
	t.Cleanup(func() { accountHome = old })
	account := func() (string, error) { return paths.Home, nil }
	nobody := func() (string, error) { return "", errors.New("no such user") }
	for name, c := range map[string]struct {
		home, data string
		account    func() (string, error)
		lost       bool
	}{
		"the account's home":           {account: account},
		"a HOME that is no full path":  {home: "here", account: account},
		"the data folder":              {data: paths.DataHome, account: nobody},
		"the data folder, an odd HOME": {home: "here", data: paths.DataHome, account: nobody},
		"nothing":                      {account: nobody, lost: true},
		"an account without a home":    {account: func() (string, error) { return "", nil }, lost: true},
		"an odd HOME alone":            {home: "here", account: nobody, lost: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", c.home)
			t.Setenv("XDG_DATA_HOME", c.data)
			accountHome = c.account
			k, err := Connect("")
			if err != nil {
				t.Fatal(err)
			}
			defer k.Close()
			b, err := Open(k, "nat")
			if c.lost {
				if err == nil || !strings.Contains(err.Error(), "set HOME") {
					t.Fatalf("%+v %v", b, err)
				}
				if ps, err := ProjectNames(context.Background(), k); err == nil || !strings.Contains(err.Error(), "set HOME") {
					t.Errorf("the list: %v %v", ps, err)
				}
				return
			}
			if err != nil || !b.native {
				t.Fatalf("%+v %v", b, err)
			}
			if o, err := Open(k, "natx"); err != nil || o.native {
				t.Errorf("a project without a file: %+v %v", o, err)
			}
		})
	}
}
