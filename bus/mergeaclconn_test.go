package bus

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// connPwBroker starts a private redis-server on a socket (never the shared
// test broker, whose default user every other test logs in as) with the ACL
// user agent (password agent-pw) and the default user as defaultRule says. The
// environment then names no broker and no password but agent's own file.
func connPwBroker(t *testing.T, defaultRule string) (sock string) {
	t.Helper()
	if os.Getenv("AGENTBUS_TEST_REDIS_URL") == "" {
		t.Skip("Redis integration test: set AGENTBUS_TEST_REDIS_URL (this one starts its own disposable redis-server)")
	}
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("no redis-server on PATH")
	}
	dir, err := os.MkdirTemp("", "cpw") // short: a socket path has 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	aclfile := filepath.Join(dir, "users.acl")
	if err := os.WriteFile(aclfile, []byte("user agent reset on >agent-pw ~* &* +@all\nuser default reset "+defaultRule+" ~* &* +@all\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sock = filepath.Join(dir, "r.sock")
	cmd := exec.Command(server, "--port", "0", "--unixsocket", sock, "--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--aclfile", aclfile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 250; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data")) // no native broker: demo is on this Redis
	for _, k := range []string{"REDIS_URL", "REDIS_HOST", "REDIS_PORT", "REDIS_PASSWORD"} {
		t.Setenv(k, "")
	}
	if err := WritePassword(UserPasswordFile(os.Getenv, ACLAgent), "agent-pw"); err != nil {
		t.Fatal(err)
	}
	return sock
}

// The default-user-off proof tries the password of the connection in use,
// whatever this process's environment names by then (security S1 on cli-c1: a
// broker of --url, not in REDIS_URL). One case per way a
// connection gets its password; in each the default user takes it.
func TestMergeACLEnforcedTriesTheConnectionsPassword(t *testing.T) {
	// dial connects with REDIS_URL=url as user, then takes the URL back out of
	// the environment.
	dial := func(url, user string) func(*testing.T, string) *Conn {
		return func(t *testing.T, sock string) *Conn {
			t.Setenv("REDIS_URL", strings.Replace(url, "SOCK", sock, 1))
			c, err := ConnectAsContext(context.Background(), "", user)
			if err != nil {
				t.Fatal(err)
			}
			os.Setenv("REDIS_URL", "")
			return c
		}
	}
	cases := []struct {
		name, defaultRule string
		on                bool
		connect           func(*testing.T, string) *Conn
	}{
		{"the URL's, replaced by the ACL user's", "on >url-pw", true, dial("unix://:url-pw@SOCK", ACLAgent)},
		{"the URL's, of a user it names, replaced by the ACL user's", "on >url-pw", true, dial("unix://pat:url-pw@SOCK", ACLAgent)},
		{"the URL's, logged in with", "on >own-pw", true, func(t *testing.T, sock string) *Conn {
			admin := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: "agent", Password: "agent-pw"})
			defer admin.Close()
			if err := admin.Do(context.Background(), "ACL", "SETUSER", "pat", "on", ">own-pw", "~*", "+@all").Err(); err != nil {
				t.Fatal(err)
			}
			return dial("unix://pat:own-pw@SOCK", "")(t, sock)
		}},
		{"a client Connect did not make", "on >own-pw", true, func(t *testing.T, sock string) *Conn {
			admin := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: "agent", Password: "agent-pw"})
			defer admin.Close()
			if err := admin.Do(context.Background(), "ACL", "SETUSER", "pat", "on", ">own-pw", "~*", "+@all").Err(); err != nil {
				t.Fatal(err)
			}
			return OnRedis(redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: "pat", Password: "own-pw"}))
		}},
		{"--url's, replaced by the ACL user's", "on >url-pw", true, func(t *testing.T, sock string) *Conn {
			c, err := ConnectAsContext(context.Background(), "unix://:url-pw@"+sock, ACLAgent)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}},
		{"the default user off", "off >url-pw", false, dial("unix://:url-pw@SOCK", ACLAgent)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sock := connPwBroker(t, c.defaultRule)
			r := c.connect(t, sock)
			defer r.Close()
			b, err := Open(r, "demo")
			if err != nil {
				t.Fatal(err)
			}
			err = b.MergeACLEnforced(context.Background())
			if c.on && (!errors.Is(err, ErrMergeACLOff) || !strings.Contains(err.Error(), "the default user logs in")) {
				t.Fatalf("the default user takes the connection's password, the proof says %v", err)
			}
			if !c.on && err != nil {
				t.Fatalf("the default user is off, the proof says %v", err)
			}
			if err != nil && (strings.Contains(err.Error(), "url-pw") || strings.Contains(err.Error(), "own-pw")) {
				t.Fatalf("the refusal prints the password: %v", err)
			}
		})
	}
}

// A password the host knows twice (REDIS_URL's is the connection's too) is
// tried once: the broker logs every refusal in its capped ACL log.
func TestTheProofTriesEachPasswordOnce(t *testing.T) {
	sock := connPwBroker(t, "off >url-pw")
	c := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: "agent", Password: "agent-pw"})
	defer c.Close()
	refused := func(passwords ...string) (n int64) {
		ctx := context.Background()
		if err := c.ACLLogReset(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		if err := defaultUserOff(ctx, c.Options(), passwords); err != nil {
			t.Fatal(err)
		}
		log, err := c.ACLLog(ctx, 128).Result()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range log {
			n += e.Count
		}
		return n
	}
	once, twice := refused("url-pw", "other-pw"), refused("url-pw", "other-pw", "url-pw", "other-pw")
	if once == 0 || twice != once {
		t.Errorf("%d refused logins with each password given twice, want %d", twice, once)
	}
}
