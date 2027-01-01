package cli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// built is the two binaries of this checkout, built once.
var built struct {
	once sync.Once
	dir  string
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if built.dir != "" {
		os.RemoveAll(built.dir)
	}
	os.Exit(code)
}

func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func build(root string) error {
	dir, err := os.MkdirTemp("", "acceptance-cli-")
	if err != nil {
		return err
	}
	built.dir = dir
	c := exec.Command("go", "build", "-o", dir+string(filepath.Separator), "./cmd/agentbus", "./cmd/busmon")
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		return errors.New("build: " + err.Error() + "\n" + string(out))
	}
	return nil
}

// World is a home of its own, one project on the disposable broker, and a trap:
// a listener that is no broker and counts who calls.
type World struct {
	t       *testing.T
	Home    string
	Project string
	URL     string // the disposable broker
	R       *redis.Client
	Trap    *Trap
}

// NewWorld is a world for a test of step; "" for one that holds today.
func NewWorld(t *testing.T, step string) *World {
	t.Helper()
	isRequired := step != "" && forStep(t, step)
	url := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	if url == "" {
		if isRequired {
			t.Fatal("AGENTBUS_TEST_REDIS_URL must name an isolated disposable broker: this step's acceptance tests are required")
		}
		t.Skip("acceptance test: set AGENTBUS_TEST_REDIS_URL to an isolated disposable broker")
	}
	t.Parallel()
	built.once.Do(func() { built.err = build(repoRoot(t)) })
	if built.err != nil {
		t.Fatal(built.err)
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	w := &World{t: t, Home: t.TempDir(), Project: "acc" + strconv.FormatInt(time.Now().UnixNano(), 36), URL: url, R: redis.NewClient(opt), Trap: newTrap(t)}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, p := range []string{w.Project, w.Other()} {
			if keys, err := w.R.Keys(ctx, p+":*").Result(); err == nil && len(keys) > 0 {
				w.R.Del(ctx, keys...)
			}
		}
		w.R.Close()
	})
	return w
}

// Other is the name of a second project of this world.
func (w *World) Other() string { return w.Project + "-b" }

// Trap accepts connections, answers none, and counts them.
type Trap struct {
	addr string
	n    atomic.Int64
}

func newTrap(t *testing.T) *Trap {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	tp := &Trap{addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			tp.n.Add(1)
			c.Close()
		}
	}()
	return tp
}

// URL is the trap's, as a broker's.
func (tp *Trap) URL() string { return "redis://" + tp.addr }

// Calls is how many connections came.
func (tp *Trap) Calls() int64 { return tp.n.Load() }

// Run is one finished command line.
type Run struct {
	Line     string
	Out, Err string
	Code     int
}

// Env is a clean environment whose broker is the trap: a command that must
// reach the real one says so itself, and none can reach this machine's own.
// more overrides it; "NAME=" with nothing after unsets NAME.
func (w *World) Env(more ...string) []string {
	host, port, _ := net.SplitHostPort(w.Trap.addr)
	vars := map[string]string{"PATH": os.Getenv("PATH"), "HOME": w.Home, "XDG_RUNTIME_DIR": filepath.Join(w.Home, "run"),
		"REDIS_HOST": host, "REDIS_PORT": port, "AGENT_BUS_BROKER_ACL": "off", "AGENT_BUS_BROKER_NEW_PROJECTS": "redis", // what they read is there
		"AGENT_BUS_AGENT": "zoe", "TERM": "dumb", "LANG": "C.UTF-8"}
	for _, m := range more {
		k, v, _ := strings.Cut(m, "=")
		if vars[k] = v; v == "" {
			delete(vars, k)
		}
	}
	env := make([]string, 0, len(vars))
	for k, v := range vars {
		env = append(env, k+"="+v)
	}
	return env
}

func (w *World) run(bin string, env []string, args ...string) Run {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(built.dir, bin), args...)
	c.Env, c.Dir = env, w.Home
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	r := Run{Line: bin + " " + strings.Join(args, " "), Out: out.String(), Err: errb.String()}
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		w.t.Fatalf("%s did not end in 30 s\n%s%s", r.Line, r.Out, r.Err)
	case errors.As(err, &ee):
		r.Code = ee.ExitCode()
	case err != nil:
		w.t.Fatal(err)
	}
	return r
}

// Agentbus runs agentbus with env's changes to the clean environment.
func (w *World) Agentbus(env []string, args ...string) Run {
	w.t.Helper()
	return w.run("agentbus", w.Env(env...), args...)
}

// Busmon runs busmon, with no terminal.
func (w *World) Busmon(env []string, args ...string) Run {
	w.t.Helper()
	return w.run("busmon", w.Env(env...), args...)
}

// OK fails the test unless r ended with 0 and said nothing on stderr.
func (w *World) OK(r Run) Run {
	w.t.Helper()
	if r.Code != 0 || r.Err != "" {
		w.t.Fatalf("%s: exit %d, want 0 and a silent stderr\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
	}
	return r
}

// Refused fails the test unless r was a refusal: exit 2, nothing on stdout, and
// each of says on stderr. The trap must have had no call.
func (w *World) Refused(r Run, says ...string) {
	w.t.Helper()
	if r.Code != 2 || r.Out != "" {
		w.t.Errorf("%s: exit %d, want a refusal: exit 2 and an empty stdout\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
	}
	for _, s := range says {
		if !strings.Contains(r.Err, s) {
			w.t.Errorf("%s: its refusal does not say %q:\n%s", r.Line, s, r.Err)
		}
	}
	if n := w.Trap.Calls(); n != 0 {
		w.t.Errorf("%s: it called a broker before it refused", r.Line)
	}
}

// Real is the environment change that names the disposable broker.
func (w *World) Real() []string { return []string{"REDIS_URL=" + w.URL} }

// Seed gives project a board entry of its own name, so an answer tells which
// project it was read from.
func (w *World) Seed(project string) {
	w.t.Helper()
	w.OK(w.Agentbus(w.Real(), "--project", project, "board", "claim", "task-of-"+project))
}

// last is the text of the newest entry of the project's stream of kind.
func (w *World) last(kind string) string {
	w.t.Helper()
	key := bus.StreamKey(w.Project, kind)
	es, err := w.R.XRevRangeN(context.Background(), key, "+", "-", 1).Result()
	if err != nil || len(es) != 1 {
		w.t.Fatalf("the last %s: %d (%v)", kind, len(es), err)
	}
	vals := map[string]string{}
	for k, v := range es[0].Values {
		vals[k], _ = v.(string)
	}
	return bus.ParseEntry(key, es[0].ID, vals).Message
}
