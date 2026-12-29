package busmon

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// approvedWorld is a World on a broker of its own that enforces the project's
// users (bus.ACLFile): no merge yes is accepted on any other. The world itself
// writes as admin; busmon and w.As(bus.ACLBusmon) log in as busmon.
type approvedWorld struct {
	*World
	sock string
	pw   map[string]string
}

func newApprovedWorld(t *testing.T, isRequired bool) *approvedWorld {
	t.Helper()
	if os.Getenv("AGENTBUS_TEST_REDIS_URL") == "" && !isRequired {
		t.Skip("acceptance test: set AGENTBUS_TEST_REDIS_URL (this one starts a broker of its own)")
	}
	server, err := exec.LookPath("redis-server")
	if err != nil {
		if isRequired {
			t.Fatal("no redis-server on PATH: this PR's acceptance tests are required")
		}
		t.Skip("no redis-server on PATH")
	}
	pw := map[string]string{}
	for _, r := range bus.ACLRoles {
		pw[r] = "pw-of-" + r
	}
	users, err := bus.ACLFile(pw)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	aclfile, sock := filepath.Join(dir, "users.acl"), filepath.Join(dir, "r.sock")
	if err := os.WriteFile(aclfile, users, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := exec.Command(server, "--port", "0", "--unixsocket", sock, "--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--aclfile", aclfile)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Process.Kill(); _ = srv.Wait() })
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("setup: the broker with the project's users did not start")
		}
	}
	as := func(user string) string {
		return (&url.URL{Scheme: "unix", User: url.UserPassword(user, pw[user]), Path: sock}).String()
	}
	t.Setenv("AGENTBUS_TEST_REDIS_URL", as(bus.ACLAdmin))
	w := NewWorld(t, isRequired)
	t.Setenv("REDIS_URL", as(bus.ACLBusmon))
	// The check of the ACL tries the passwords the host's files hold: from here
	// on, the ones of the world's own home, which has none.
	t.Setenv("HOME", w.Home)
	t.Setenv("XDG_CONFIG_HOME", w.path("config"))
	w.Set("waiting.popup_after", `"0"`) // no popup over the Board
	return &approvedWorld{World: w, sock: sock, pw: pw}
}

// Client is a connection as one of the broker's users.
func (w *approvedWorld) Client(user string) *redis.Client {
	c := redis.NewClient(&redis.Options{Network: "unix", Addr: w.sock, Username: user, Password: w.pw[user]})
	w.t.Cleanup(func() { _ = c.Close() })
	return c
}

// As is the bus as one of the broker's users.
func (w *approvedWorld) As(user string) *bus.Bus {
	w.t.Helper()
	b, err := bus.Open(bus.OnRedis(w.Client(user)), w.Project)
	if err != nil {
		w.t.Fatal(err)
	}
	return b
}

// askedKey is the record of the person's yes (§F.3).
func (w *World) askedKey() string { return w.Project + ":mergequeue:asked" }

// Now is the broker's time, in ms.
func (w *World) Now() int64 {
	w.t.Helper()
	now, err := w.R.Time(bgCtx()).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return now.UnixMilli()
}

// Asked writes the record of a yes to it, given age ago (negative: ahead).
func (w *World) Asked(it bus.MergeItem, age time.Duration) {
	w.t.Helper()
	w.AskedRaw(it.Number, it.Head, person+"|"+strconv.FormatInt(w.Now()-age.Milliseconds(), 10))
}

// AskedRaw writes a record as given.
func (w *World) AskedRaw(n int, head, value string) {
	w.t.Helper()
	if err := w.R.HSet(bgCtx(), w.askedKey(), strconv.Itoa(n)+"@"+head, value).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// Yeses are the person's merge yes sent for PR n: the entries that wake
// master, and the proofs.
func (w *World) Yeses(n int) (entries, proofs int) {
	w.t.Helper()
	for _, m := range w.SentBy("0") {
		ref, _ := m.Values["ref"].(string)
		if got, ok := bus.MergeApprovalPR(ref); ok && got == n {
			entries++
		}
	}
	keys, err := w.R.Keys(bgCtx(), bus.MergeYesKey(w.Project, n, "*")).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return entries, len(keys)
}

// RefusedLogins are the logins the broker refused since the last reset of its
// log.
func (w *approvedWorld) RefusedLogins() int {
	w.t.Helper()
	log, err := w.R.ACLLog(bgCtx(), 128).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	n := 0
	for _, e := range log {
		if strings.EqualFold(e.Reason, "auth") {
			n += int(e.Count)
		}
	}
	return n
}
