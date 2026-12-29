package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// project-admin §6.5: past close asks who calls before it reads or asks
// anything, and a caller that cannot be told is refused: an agent that clears
// its name and points REDIS_URL at nothing closes no life. Once the caller is
// the person, the same life closes.
func TestPastCloseIsRefusedWithoutACaller(t *testing.T) {
	_, r := dialMain(t)
	const project, id = "pastcaller", "0123456789abcdef0123456789abcdef"
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	archive := filepath.Join(state, "agentbus", project, "history", id)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archive, "2026-01-01.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	here := func(ctx context.Context) (string, error) { return "", nil }
	up := func(_ context.Context, p string) (*bus.Bus, func(), error) {
		b, err := bus.Open(bus.OnRedis(r), p)
		return b, func() {}, err
	}
	for _, c := range []struct {
		name  string
		agent func(context.Context) (string, error)
		open  func(context.Context, string) (*bus.Bus, func(), error)
		want  string // "" closes
	}{
		{"no broker", here, func(context.Context, string) (*bus.Bus, func(), error) {
			return nil, nil, errors.New("connection refused")
		}, "the broker does not answer"},
		{"under an agent", func(context.Context) (string, error) { return "demo/zoe", nil }, up, "zoe"},
		{"ancestry unread", func(context.Context) (string, error) { return "", errors.New("i/o timeout") }, up, "cannot check"},
		{"the person", here, up, ""},
	} {
		var out, errw bytes.Buffer
		code := runPast(context.Background(), project, []string{"close", id[:8]}, pastDeps{Getenv: func(k string) string {
			if k == "AGENT_BUS_AGENT" {
				return ""
			}
			return os.Getenv(k)
		}, Holder: func(string) string { return "" }, Open: c.open, Agent: c.agent, Stdin: strings.NewReader(project + "\n"),
			Lock:    func(string) (func(), error) { return func() {}, nil },
			Running: func(string) life.Running { return func() (string, error) { return "", nil } },
		}, &out, &errw)
		_, err := os.Stat(archive)
		if c.want == "" {
			if code != 0 || err == nil {
				t.Errorf("%s: exit %d, archive %v\n%s%s", c.name, code, err, out.String(), errw.String())
			}
			continue
		}
		if code != 1 || err != nil || out.Len() != 0 || !strings.Contains(errw.String(), c.want) {
			t.Errorf("%s: exit %d, archive %v\n%s%s", c.name, code, err, out.String(), errw.String())
		}
	}
}

// project-admin §7.1: past close asks the broker of --url about the life, never
// the environment's: a life that is there is refused, and one that was served
// from another broker closes, the question naming the broker that nobody asked.
func TestPastCloseAsksTheBrokerOfAURL(t *testing.T) {
	_, r := dialMain(t)
	ctx := context.Background()
	const p, id, at = "pasturl", "0123456789abcdef0123456789abcdef", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	url := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1") // nothing answers there
	t.Setenv("AGENT_BUS_AGENT", "")
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	mark := filepath.Join(state, "agentbus", p, "life")
	m, _ := json.Marshal(life.Mark{Copy: life.Copy{ID: id, Copy: at, Broker: "old:1"}})
	if err := os.MkdirAll(filepath.Dir(mark), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mark, m, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Del(ctx, bus.ProjectIDKey(p), bus.ProjectCopyKey(p)) })
	run := func() (int, string) {
		d := realPastDeps(url)
		d.Holder = func(string) string { return "" }
		d.Agent = func(context.Context) (string, error) { return "", nil }
		d.Running = func(string) life.Running { return func() (string, error) { return "", nil } }
		d.Stdin = strings.NewReader(p + "\n")
		var out bytes.Buffer
		return runPast(ctx, p, []string{"close", id[:8]}, d, &out, &out), out.String()
	}
	r.Set(ctx, bus.ProjectIDKey(p), id, 0)
	r.Set(ctx, bus.ProjectCopyKey(p), at, 0)
	code, out := run()
	if _, err := os.Stat(mark); err != nil || code != 1 || !strings.Contains(out, "the broker has this life") {
		t.Fatalf("a life the broker of --url has: exit %d, mark %v\n%s", code, err, out)
	}
	r.Del(ctx, bus.ProjectIDKey(p), bus.ProjectCopyKey(p))
	code, out = run()
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) || code != 0 || !strings.Contains(out, "Its broker, old:1, was not asked") {
		t.Fatalf("a life of another broker: exit %d, mark %v\n%s", code, err, out)
	}
}

// security, S2: the caller names the broker that is asked who it is. One that
// answers and knows no agent lets nobody through who runs under a holder. This
// test is the holder, by its socket; the process it starts closes.
func TestPastCloseUnderAHolderWithABrokerThatKnowsNobody(t *testing.T) {
	const project, id = "pastholder", "0123456789abcdef0123456789abcdef"
	if root := os.Getenv("PAST_CLOSE_CHILD"); root != "" {
		os.Setenv("XDG_STATE_HOME", filepath.Join(root, "state")) // TestMain gave its own
		os.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
		d := realPastDeps("")
		d.Stdin = strings.NewReader(project + "\n")
		fmt.Printf("exit %d\n", runPast(context.Background(), project, []string{"close", id[:8]}, d, os.Stdout, os.Stdout))
		return
	}
	testredis.Configure(t)
	root, err := os.MkdirTemp("/tmp", "pc") // short: a socket's path is bounded
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	archive := filepath.Join(root, "state", "agentbus", project, "history", id)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := holder.ProjectDir(func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": root}[k] }, "other")
	if err != nil {
		t.Fatal(err)
	}
	run := func() string {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "PAST_CLOSE_CHILD="+root, "AGENT_BUS_AGENT=", "XDG_RUNTIME_DIR="+root)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "h-0011223344556677.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	out := run()
	if _, err := os.Stat(archive); err != nil || !strings.Contains(out, "exit 1") || !strings.Contains(out, fmt.Sprintf("under the holder (pid %d)", os.Getpid())) {
		t.Fatalf("under a holder: archive %v\n%s", err, out)
	}
	l.Close()
	out = run()
	if _, err := os.Stat(archive); !errors.Is(err, os.ErrNotExist) || !strings.Contains(out, "exit 0") {
		t.Fatalf("with no holder above it: archive %v\n%s", err, out)
	}
}

// foureyes, F2: a reviewer's broker user may not scan. The look needs no scan
// for a life that has an id, so `agentbus health` says of this machine what it
// says to the person; where it does need one, the refused right is no line.
func TestLifeHealthAsAReviewer(t *testing.T) {
	_, admin := dialMain(t)
	ctx := context.Background()
	const p, id, other, at = "lifehealth", "0123456789abcdef0123456789abcdef", "f123456789abcdef0123456789abcdef", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	user := "lifehealth-reviewer"
	args := []any{"ACL", "SETUSER", user, "reset", "on", "nopass"}
	for _, r := range strings.Fields(strings.Join(bus.ReviewerACLRules(p, "foureyes"), " ")) {
		args = append(args, r)
	}
	if err := admin.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Do(ctx, "ACL", "DELUSER", user)
		admin.Del(ctx, bus.ProjectIDKey(p), bus.ProjectCopyKey(p), p+":board")
	})
	opt := *admin.Options()
	opt.Username, opt.Password = user, "x"
	c := redis.NewClient(&opt)
	defer c.Close()
	b, err := bus.Open(bus.OnRedis(c), p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.HasKeysBesidesDispatch(ctx); err == nil {
		t.Fatal("this user may scan: the test proves nothing")
	}
	if err := admin.HSet(ctx, p+":board", "t", "{}").Err(); err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct{ name, id, mark, want string }{
		{"ours", id, id, ""},
		{"another's", id, other, "this machine holds the files of another life of " + p},
		{"no id yet", "", "", ""},
	} {
		admin.Del(ctx, bus.ProjectIDKey(p), bus.ProjectCopyKey(p))
		if w.id != "" {
			admin.Set(ctx, bus.ProjectIDKey(p), w.id, 0)
			admin.Set(ctx, bus.ProjectCopyKey(p), at, 0)
		}
		dir := filepath.Join(state, "agentbus", p)
		os.RemoveAll(dir)
		if w.mark != "" {
			m, _ := json.Marshal(life.Mark{Copy: life.Copy{ID: w.mark, Copy: at, Broker: "a:1"}})
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "life"), m, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := lifeHealth(ctx, b); got != w.want && (w.want == "" || !strings.HasPrefix(got, w.want)) {
			t.Errorf("%s: %q", w.name, got)
		}
	}
}
