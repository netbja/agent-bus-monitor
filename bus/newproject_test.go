package bus

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// A new project is made on the native broker by the claim alone, once, whoever asks
// at the same time, and with its id in it from the start.
func TestClaimMakesANewProject(t *testing.T) {
	testredis.Configure(t)
	paths := nativeHome(t)
	ctx := context.Background()
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fresh, err := OpenNew(c, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if yes, err := fresh.Absent(ctx); !yes || err != nil {
		t.Fatalf("absent: %v, %v", yes, err)
	}
	if _, err := fresh.Status(ctx, "coder", "idle", "", AgentIdent{}); err == nil {
		t.Error("a status made a project")
	}
	if _, err := os.Lstat(paths.BrokerFile("fresh")); !os.IsNotExist(err) {
		t.Fatalf("a file before the claim: %v", err)
	}
	if b, err := Open(c, "fresh"); err != nil || b.Native() {
		t.Fatalf("before the claim: native %v, %v", b.Native(), err)
	}

	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Go(func() {
			b, err := OpenNew(c, "fresh")
			if err == nil {
				ids[i], err = b.ClaimLife(ctx, NewProjectID())
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	b, err := Open(c, "fresh")
	if err != nil || !b.Native() {
		t.Fatalf("after the claim: native %v, %v", b.Native(), err)
	}
	id, err := b.ProjectID(ctx)
	if err != nil || id == "" {
		t.Fatalf("id %q, %v", id, err)
	}
	for _, got := range ids {
		if got != id {
			t.Errorf("a claim gave %q, the project has %q", got, id)
		}
	}
	if yes, err := b.Absent(ctx); yes || err != nil {
		t.Errorf("absent once made: %v, %v", yes, err)
	}
	if n, err := c.Redis().Exists(ctx, "fresh:project-id").Result(); n != 0 || err != nil {
		t.Errorf("Redis has its id: %v %v", n, err)
	}
}

// What a claim cannot make is an error, and no id.
func TestClaimWithoutTheNativeBroker(t *testing.T) {
	testredis.Configure(t)
	nativeHome(t)
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.native.paths.DataHome = t.TempDir() // no broker there
	b, err := OpenNew(c, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300e6)
	defer cancel()
	if id, err := b.ClaimLife(ctx, NewProjectID()); err == nil || id != "" {
		t.Errorf("id %q, %v", id, err)
	}
}

// Absent: a life or a key is a project; what a dispatcher leaves of a deleted one is not.
func TestAbsent(t *testing.T) {
	ctx := context.Background()
	for _, k := range []struct {
		key    string
		absent bool
	}{{"", true}, {"dispatch", true}, {"observed", true}, {"project-id", false}, {"project-copy", false}, {"status", false}, {"agents", false}} {
		b := dialTest(t)
		if k.key != "" {
			key := b.Project() + ":" + k.key
			if err := b.r.Set(ctx, key, NewProjectID(), 0).Err(); err != nil {
				t.Fatal(err)
			}
			defer b.r.Del(ctx, key)
		}
		if yes, err := b.Absent(ctx); yes != k.absent || err != nil {
			t.Errorf("%s: absent %v, %v", k.key, yes, err)
		}
	}
}

func TestOwnRedis(t *testing.T) {
	for _, k := range []struct {
		opt   redis.Options
		named string
		own   bool
	}{
		{redis.Options{Network: "unix", Addr: "/x/redis.sock"}, "", true},
		{redis.Options{Addr: "localhost:6380"}, "", true},
		{redis.Options{Addr: "127.0.0.1:6380"}, "", true},
		{redis.Options{Addr: "[::1]:6380"}, "", true},
		{redis.Options{Addr: "10.0.0.2:6380"}, "", false},
		{redis.Options{Addr: "redis.example:6380"}, "", false},
		{redis.Options{Addr: "localhost:6380"}, "localhost", false},
	} {
		r := redis.NewClient(&k.opt)
		c := &Conn{r: r, native: &nativeHost{named: k.named, clients: map[string]*client.Client{}}}
		if got := c.OwnRedis(); got != k.own {
			t.Errorf("%s named %q: %v", k.opt.Addr, k.named, got)
		}
		if _, err := OpenNew(c, "p"); (err == nil) != (k.named == "") {
			t.Errorf("%s named %q: %v", k.opt.Addr, k.named, err)
		}
		r.Close()
	}
	if OnRedis(nil).OwnRedis() {
		t.Error("a client made elsewhere")
	}
}
