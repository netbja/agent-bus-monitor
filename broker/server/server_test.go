package server

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/brokertest"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

var ctx = context.Background()

// shortDir is a directory whose sockets have short paths.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "ab")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return filepath.Join(d, "agentbus", "broker")
}

func config(dir string) Config {
	return Config{Dir: dir, Build: "test", ValidProject: regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`).MatchString,
		ProcStart: func(int) (uint64, error) { return 7, nil }, Log: func(string, ...any) {}}
}

// start runs a server until stop, which waits for its end.
func start(t *testing.T, cfg Config) (stop func()) {
	t.Helper()
	s, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(c) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(20 * time.Second):
				t.Error("the server does not stop")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

// demo is a server with the project demo.
func demo(t *testing.T) (cfg Config, stop func()) {
	t.Helper()
	cfg = config(shortDir(t))
	stop = start(t, cfg)
	if err := sqlitebroker.Create(ProjectFile(cfg.Dir, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	return cfg, stop
}

func open(t *testing.T, cfg Config, project string) *client.Client {
	t.Helper()
	c := client.Open(wire.Socket(cfg.Dir), project, "test")
	t.Cleanup(func() { c.Close() })
	return c
}

// engine is demo through the socket. What the suite does behind the operations
// goes through a connection to the file of the test's own.
type engine struct {
	*client.Client
	db *sql.DB
}

func (e engine) Project() string { return "demo" }

func (e engine) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

const recordOf = "(SELECT id FROM record WHERE key=?)"

func (e engine) OpenReader(t *testing.T, journal Key, reader string) {
	t.Helper()
	e.exec(t, "INSERT INTO reader VALUES("+recordOf+",?,0,0)", string(journal), reader)
}

func (e engine) Pending(t *testing.T, journal Key, reader string) (out []brokertest.Pending) {
	t.Helper()
	rows, err := e.db.Query("SELECT ms||'-'||n, consumer, attempt FROM pending WHERE record="+recordOf+" AND reader=? ORDER BY ms, n", string(journal), reader)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var p brokertest.Pending
		if err := rows.Scan(&p.ID, &p.Consumer, &p.Attempt); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func (e engine) RemoveEntries(t *testing.T, journal Key, ids ...string) {
	t.Helper()
	for _, id := range ids {
		e.exec(t, "DELETE FROM entry WHERE record="+recordOf+" AND ms||'-'||n=?", string(journal), id)
	}
	// A Rev the server never gives: any other than before.
	e.exec(t, "UPDATE record SET rev=-rev, length=length-? WHERE key=?", len(ids), string(journal))
}

func (e engine) AppendAt(t *testing.T, journal Key, id string, fields map[string]string) {
	t.Helper()
	body, _ := json.Marshal(fields)
	var ms, n int64
	fmt.Sscanf(id, "%d-%d", &ms, &n)
	e.exec(t, "INSERT INTO record(key, type, rev, last_ms, last_n, length) VALUES(?,?,-1,?,?,1)", string(journal), string(TypeJournal), ms, n)
	e.exec(t, "INSERT INTO entry VALUES("+recordOf+",?,?,?)", string(journal), ms, n, string(body))
}

func (e engine) Left(t *testing.T, k Key) time.Duration {
	t.Helper()
	var at sql.NullInt64
	if err := e.db.QueryRow("SELECT expires FROM record WHERE key=?", string(k)).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if !at.Valid {
		return 0
	}
	return time.Until(time.UnixMilli(at.Int64))
}

// What every engine must do, through the socket.
func TestBroker(t *testing.T) {
	brokertest.Run(t, func(t *testing.T) brokertest.Engine {
		cfg, _ := demo(t)
		db, err := sql.Open("sqlite", "file:"+ProjectFile(cfg.Dir, "demo")+"?mode=rw&_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return engine{open(t, cfg, "demo"), db}
	})
}

func put(t *testing.T, c *client.Client, v string) {
	t.Helper()
	if _, err := c.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T(v))}}); err != nil {
		t.Fatal(err)
	}
}

func field(t *testing.T, c *client.Client) string {
	t.Helper()
	s, err := c.Get(ctx, All("m"))
	if err != nil {
		t.Fatal(err)
	}
	return s.Found[0].Fields["f"]
}

// Everything the broker makes is its owner's alone, and is never committed.
func TestTheDirectory(t *testing.T) {
	cfg, stop := demo(t)
	put(t, open(t, cfg, "demo"), "v")
	for name, mode := range map[string]os.FileMode{".": 0o700, "broker.sock": 0o600, lockName: 0o600, ".gitignore": 0o600, "demo.db": 0o600, "demo.db-wal": 0o600, "demo.db-shm": 0o600} {
		info, err := os.Stat(filepath.Join(cfg.Dir, name))
		if err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %v", name, info, err, mode)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.Dir, ".gitignore")); string(b) != "*\n" {
		t.Errorf(".gitignore holds %q", b)
	}
	// One broker at a time; its pid is told.
	if _, err := Listen(cfg); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("pid %d", os.Getpid())) {
		t.Errorf("a second broker: %v", err)
	}
	stop()
	for _, gone := range []string{"broker.sock", "demo.db-wal"} {
		if _, err := os.Stat(filepath.Join(cfg.Dir, gone)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left after the end: %v", gone, err)
		}
	}
	// A socket left by a broker that was killed is no obstacle.
	if err := os.WriteFile(wire.Socket(cfg.Dir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stop = start(t, cfg)
	if got := field(t, open(t, cfg, "demo")); got != "v" {
		t.Errorf("m.f is %q", got)
	}
	stop()
	if err := os.Chmod(cfg.Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(cfg); err == nil || !strings.Contains(err.Error(), "chmod 700") {
		t.Errorf("a directory others can read: %v", err)
	}
	link := cfg.Dir + "2"
	if err := os.Symlink(cfg.Dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(config(link)); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("a link: %v", err)
	}
	if _, err := Listen(config(filepath.Join(cfg.Dir, strings.Repeat("d", 100)))); err == nil || !strings.Contains(err.Error(), "XDG_DATA_HOME") {
		t.Errorf("a long path: %v", err)
	}
}

// raw is a connection that speaks lines.
type raw struct {
	*net.UnixConn
	r *bufio.Reader
}

func dial(t *testing.T, cfg Config) raw {
	t.Helper()
	c, err := net.Dial("unix", wire.Socket(cfg.Dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	return raw{c.(*net.UnixConn), bufio.NewReaderSize(c, 1<<16)}
}

func (r raw) ask(t *testing.T, line string) string {
	t.Helper()
	if _, err := r.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	a, err := r.r.ReadString('\n')
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	return a
}

const hello = `{"op":"hello","hello":{"protocol":1,"project":"demo","build":"t"}}`

func TestTheWire(t *testing.T) {
	cfg, _ := demo(t)
	for name, c := range map[string]struct{ first, line, want string }{
		"no hello":           {"", `{"op":"get"}`, `"kind":"invalid","text":"broker: hello comes first"`},
		"another protocol":   {"", `{"op":"hello","hello":{"protocol":2,"project":"demo","build":"v9"}}`, "speaks protocol 1, agentbus v9 protocol 2"},
		"a name of a path":   {"", `{"op":"hello","hello":{"protocol":1,"project":"../demo"}}`, "invalid project name"},
		"no such project":    {"", `{"op":"hello","hello":{"protocol":1,"project":"other"}}`, `"kind":"noproject"`},
		"not JSON":           {hello, `nonsense`, `"kind":"invalid"`},
		"an unknown guard":   {hello, `{"op":"apply","apply":{"guards":[{"kind":"new","key":"a"}],"writes":[{"kind":"drop","key":"a"}]}}`, `"kind":"invalid"`},
		"a guard's new part": {hello, `{"op":"apply","apply":{"guards":[{"kind":"absent","key":"a","unless":1}],"writes":[{"kind":"drop","key":"a"}]}}`, "unless"},
		"an unknown op":      {hello, `{"op":"sing"}`, "unknown operation"},
		"nothing to apply":   {hello, `{"op":"apply"}`, "an empty apply"},
		"another project":    {hello, `{"op":"hello","hello":{"protocol":1,"project":"other"}}`, "is demo's"},
		"hello again":        {hello, hello, fmt.Sprintf(`"caller":"pid:%d:7"`, os.Getpid())},
	} {
		r := dial(t, cfg)
		if c.first != "" {
			r.ask(t, c.first)
		}
		if got := r.ask(t, c.line); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s want %s", name, got, c.want)
		}
	}
	// A line holds one request: with anything after it, none is done.
	here := open(t, cfg, "demo")
	put(t, here, "kept")
	drop := `{"op":"apply","apply":{"writes":[{"kind":"drop","key":"m"}]}}`
	for _, more := range []string{" {}", drop, " x", "]"} {
		r := dial(t, cfg)
		r.ask(t, hello)
		if a := r.ask(t, drop+more); !strings.Contains(a, `"kind":"invalid"`) {
			t.Errorf("%q after a request: %s", more, a)
		}
	}
	if got := field(t, here); got != "kept" {
		t.Errorf("m.f is %q", got)
	}
	r := dial(t, cfg)
	r.ask(t, hello)
	if a := r.ask(t, drop+" \t\r"); strings.Contains(a, "error") {
		t.Errorf("spaces after a request: %s", a)
	}
	// A project asked for is never made.
	if _, err := os.Stat(ProjectFile(cfg.Dir, "other")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("other: %v", err)
	}
	if _, err := open(t, cfg, "other").Hello(ctx); !errors.Is(err, ErrNoProject) {
		t.Errorf("the client: %v", err)
	}
	// A line cut short is no request, even one that reads as whole.
	r = dial(t, cfg)
	r.ask(t, hello)
	if _, err := r.Write([]byte(`{"op":"apply","apply":{"writes":[{"kind":"put","key":"cut","field":[{"text":"f"}],"value":[{"text":"v"}]}]}}`)); err != nil {
		t.Fatal(err)
	}
	r.CloseWrite()
	if rest, err := r.r.ReadString('\n'); err == nil {
		t.Errorf("answered: %s", rest)
	}
	c := open(t, cfg, "demo")
	if recs, err := c.List(ctx, ""); err != nil || recs != nil {
		t.Errorf("%v %v", recs, err)
	}
	// A request too long is refused by the client, and by the broker.
	big := Change{Writes: []Write{Put("m", T("f"), T(strings.Repeat("x", wire.MaxRequest)))}}
	if _, err := c.Apply(ctx, big); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "16 MiB") {
		t.Errorf("%v", err)
	}
	r = dial(t, cfg)
	r.ask(t, hello)
	go r.Write([]byte(strings.Repeat("x", wire.MaxRequest+1)))
	if a, err := r.r.ReadString('\n'); err != nil || !strings.Contains(a, "16 MiB") {
		t.Errorf("%s %v", a, err)
	}
	// One just under it passes, and its answer, longer, too.
	most := strings.Repeat("é\"", (wire.MaxRequest-1000)/4)
	put(t, c, most)
	if got := field(t, c); got != most {
		t.Errorf("%d bytes back, want %d", len(got), len(most))
	}
	// Bytes that JSON would replace are refused before they are sent.
	for _, bad := range []error{
		func() error { _, err := c.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("\xff"))}}); return err }(),
		func() error { _, err := c.Apply(ctx, Change{Guards: []Guard{FieldIs("m", "f", "\xff")}}); return err }(),
		func() error { _, err := c.Get(ctx, Fields("m", "\xff")); return err }(),
	} {
		if !errors.Is(bad, ErrInvalid) || !strings.Contains(bad.Error(), "UTF-8") {
			t.Errorf("%v", bad)
		}
	}
}

// A client that is slow, or too many, costs the others nothing.
func TestSlowClients(t *testing.T) {
	cfg := config(shortDir(t))
	cfg.Slow, cfg.MaxConns = 300*time.Millisecond, 4
	start(t, cfg)
	if err := sqlitebroker.Create(ProjectFile(cfg.Dir, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	c := open(t, cfg, "demo")
	put(t, c, strings.Repeat("x", 4<<20))
	silent, deaf := dial(t, cfg), dial(t, cfg)
	deaf.ask(t, hello)
	if _, err := deaf.Write([]byte(`{"op":"get","get":[{"key":"m","what":2}]}` + "\n")); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if _, err := c.Apply(ctx, Change{Writes: []Write{Put("n", T("f"), T("v"))}}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d > cfg.Slow {
		t.Errorf("a write took %v beside a client that does not read", d)
	}
	time.Sleep(3 * cfg.Slow)
	// Both are gone: the first said nothing, the second's answer stops midway.
	if _, err := silent.r.ReadByte(); err == nil {
		t.Error("a client that says nothing is kept")
	}
	if line, err := deaf.r.ReadString('\n'); err == nil {
		t.Errorf("the deaf one had its whole answer, %d bytes", len(line))
	}
	for range 3 {
		dial(t, cfg).ask(t, hello)
	}
	over := dial(t, cfg)
	if a, err := over.r.ReadString('\n'); err != nil || !strings.Contains(a, "4 connections already") {
		t.Errorf("one too many: %s %v", a, err)
	}
	if _, err := c.Get(ctx, All("n")); err != nil {
		t.Errorf("who was there: %v", err)
	}
}

// A restart is not seen: who waits goes on waiting, who writes is answered, and
// no change is unknown or done twice.
func TestARestartUnderLoad(t *testing.T) {
	cfg, stop := demo(t)
	first := open(t, cfg, "demo")
	if _, err := first.Apply(ctx, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", "0"))}}); err != nil {
		t.Fatal(err)
	}
	const writers, each = 8, 60
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := map[string]bool{}
	read := make(chan string, 1)
	go func() {
		es, err := open(t, cfg, "demo").Read(ctx, ReadRequest{After: []From{{Journal: "last"}}, Wait: 30 * time.Second})
		read <- fmt.Sprint(len(es), err)
	}()
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := client.Open(wire.Socket(cfg.Dir), "demo", "test")
			defer c.Close()
			for i := range each {
				a, err := c.Apply(ctx, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", fmt.Sprint(w, i))), Add("m", "n", 1)}})
				if err != nil {
					t.Errorf("writer %d: %v", w, err)
					return
				}
				mu.Lock()
				done[a.Results[0]] = true
				mu.Unlock()
				time.Sleep(time.Millisecond)
			}
		}()
	}
	for range 3 {
		time.Sleep(50 * time.Millisecond)
		stop()
		stop = start(t, cfg)
	}
	wg.Wait()
	es, err := first.Read(ctx, ReadRequest{Range: &Range{Journal: "j"}})
	if err != nil || len(es) != writers*each+1 || len(done) != writers*each {
		t.Fatalf("%d entries, %d told: %v", len(es), len(done), err)
	}
	if _, err := first.Apply(ctx, Change{Writes: []Write{Append("last", AppendOptions{Keep: KeepAll}, F("a", "1"))}}); err != nil {
		t.Fatal(err)
	}
	if got := <-read; got != "1 <nil>" {
		t.Errorf("who waited through the restarts: %s", got)
	}
}

// A stop tells each client that nothing it was not answered for was done, on
// every system: what a closed socket still lets through is not the same on all.
func TestAStopSaysWhatWasNotDone(t *testing.T) {
	cfg, stop := demo(t)
	idle, waits, late := dial(t, cfg), dial(t, cfg), dial(t, cfg)
	idle.ask(t, hello)
	waits.ask(t, hello)
	if _, err := waits.Write([]byte(`{"op":"read","read":{"after":[{"journal":"j"}],"wait":20000000000}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // both it and late, which said nothing, are waited for
	stop()
	for name, r := range map[string]raw{"idle": idle, "waits": waits, "late": late} {
		if a, err := r.r.ReadString('\n'); err != nil || a != wire.ClosingLine {
			t.Errorf("%s: %q %v", name, a, err)
		}
		if _, err := r.r.ReadByte(); err == nil {
			t.Errorf("%s: still open", name)
		}
	}
}

// proxy is a broker's socket that a test can cut: it lets n lines from the broker
// through on a connection, then closes both sides.
func proxy(t *testing.T, cfg Config, through int) (socket string) {
	t.Helper()
	socket = filepath.Join(filepath.Dir(cfg.Dir), "p.sock")
	os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for first := true; ; first = false {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("unix", wire.Socket(cfg.Dir))
			if err != nil {
				in.Close()
				continue
			}
			go func() {
				b := make([]byte, 1<<16)
				for {
					n, err := in.Read(b)
					if err != nil {
						out.Close()
						return
					}
					out.Write(b[:n])
				}
			}()
			go func() {
				defer in.Close()
				defer out.Close()
				r := bufio.NewReader(out)
				for n := 0; ; n++ {
					line, err := r.ReadBytes('\n')
					if err != nil || first && n == through {
						return
					}
					in.Write(line)
				}
			}()
		}
	}()
	return socket
}

// An answer lost: a change is told as unknown and never sent again, a read is
// asked again, and an entry handed out comes again.
func TestALostAnswer(t *testing.T) {
	cfg, _ := demo(t)
	direct := open(t, cfg, "demo")
	put(t, direct, "v")
	via := func() *client.Client {
		c := client.Open(proxy(t, cfg, 1), "demo", "test") // hello's answer passes
		t.Cleanup(func() { c.Close() })
		return c
	}
	c := via()
	if _, err := c.Apply(ctx, Change{Writes: []Write{Add("m", "n", 1)}}); !errors.Is(err, ErrUnknown) {
		t.Errorf("apply: %v", err)
	}
	s, err := c.Get(ctx, All("m")) // the same client goes on
	if err != nil || s.Found[0].Fields["n"] != "1" {
		t.Errorf("n is %v, want it done once: %v", s.Found, err)
	}
	if s, err = via().Get(ctx, All("m")); err != nil || s.Found[0].Fields["f"] != "v" {
		t.Errorf("get: %v %v", s, err)
	}
	id := pend(t, cfg, direct)
	take := TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: ValueIs("lease", "tok")}
	got, err := via().Take(ctx, take)
	if err != nil || got == nil || got.ID != id || got.Attempt != 2 || !got.Again {
		t.Errorf("take: %+v %v", got, err)
	}
	if err := via().Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id}); !errors.Is(err, ErrUnknown) {
		t.Errorf("ack: %v", err)
	}
	if err := direct.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id}); !errors.Is(err, ErrNotPending) {
		t.Errorf("the ack was not done: %v", err)
	}
}

// pend is an entry for reader coder in cmd, not taken yet, its lease held.
func pend(t *testing.T, cfg Config, c *client.Client) string {
	t.Helper()
	a, err := c.Apply(ctx, Change{Writes: []Write{Set("lease", T("tok"), time.Minute), Append("cmd", AppendOptions{Keep: KeepAll}, F("a", "1"))}})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+ProjectFile(cfg.Dir, "demo")+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine{c, db}.OpenReader(t, "cmd", "coder")
	return a.Results[1]
}

// Who names no project is told who answers, and nothing else.
func TestPing(t *testing.T) {
	cfg, stop := demo(t)
	if b, err := client.Ping(ctx, wire.Socket(cfg.Dir), "v9"); err != nil || b.Build != "test" || b.PID != os.Getpid() {
		t.Errorf("%+v %v", b, err)
	}
	r := dial(t, cfg)
	r.ask(t, `{"op":"hello","hello":{"protocol":1,"project":"","build":"t"}}`)
	if a := r.ask(t, `{"op":"get","get":[{"key":"v"}]}`); !strings.Contains(a, "needs a hello that names a project") {
		t.Errorf("a record of no project: %s", a)
	}
	if a := r.ask(t, hello); !strings.Contains(a, "this connection is for no project") {
		t.Errorf("a project after none: %s", a)
	}
	r = dial(t, cfg)
	r.ask(t, hello)
	if a := r.ask(t, `{"op":"hello","hello":{"protocol":1,"project":""}}`); !strings.Contains(a, "is demo's") {
		t.Errorf("a project's connection: %s", a)
	}
	stop()
	began := time.Now()
	if b, err := client.Ping(ctx, wire.Socket(cfg.Dir), "v9"); err == nil || time.Since(began) > time.Second {
		t.Errorf("no broker: %+v %v after %v", b, err, time.Since(began))
	}
}

// Any wait finds an entry that is there: one below zero is none, and the longest
// one is no error.
func TestOddWaits(t *testing.T) {
	cfg, _ := demo(t)
	c := open(t, cfg, "demo")
	pend(t, cfg, c)
	for _, wait := range []time.Duration{-time.Minute, math.MaxInt64} {
		if es, err := c.Read(ctx, ReadRequest{After: []From{{Journal: "cmd"}}, Wait: wait}); err != nil || len(es) != 1 {
			t.Errorf("read, wait %v: %v %v", wait, es, err)
		}
		if got, err := c.Take(ctx, TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: ValueIs("lease", "tok"), Wait: wait}); err != nil || got == nil {
			t.Errorf("take, wait %v: %v %v", wait, got, err)
		}
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		c.Apply(ctx, Change{Writes: []Write{Append("later", AppendOptions{Keep: KeepAll}, F("a", "1"))}})
	}()
	if es, err := c.Read(ctx, ReadRequest{After: []From{{Journal: "later"}}, Wait: math.MaxInt64}); err != nil || len(es) != 1 {
		t.Errorf("the longest wait: %v %v", es, err)
	}
}

// Who leaves while waiting takes nothing with them.
func TestAClientThatLeaves(t *testing.T) {
	cfg, _ := demo(t)
	c := open(t, cfg, "demo")
	first := pend(t, cfg, c)
	take := TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: ValueIs("lease", "tok"), Wait: 20 * time.Second}
	if got, err := c.Take(ctx, take); err != nil || got.ID != first {
		t.Fatalf("%+v %v", got, err)
	}
	if err := c.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: first}); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	if got, err := c.Take(short, take); !errors.Is(err, context.DeadlineExceeded) || got != nil || time.Since(began) > 5*time.Second {
		t.Fatalf("%+v %v after %v", got, err, time.Since(began))
	}
	time.Sleep(100 * time.Millisecond) // the broker sees it go
	a, err := c.Apply(ctx, Change{Writes: []Write{Append("cmd", AppendOptions{Keep: KeepAll}, F("a", "2"))}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Take(ctx, take); err != nil || got == nil || got.ID != a.Results[0] || got.Attempt != 1 {
		t.Fatalf("%+v %v, want %s for the first time", got, err, a.Results[0])
	}
}

// No broker: an error within the time of a restart, that names the socket.
func TestNoBroker(t *testing.T) {
	cfg := config(shortDir(t))
	began := time.Now()
	_, err := open(t, cfg, "demo").Get(ctx, All("m"))
	if d := time.Since(began); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), wire.Socket(cfg.Dir)) || d < 4*time.Second || d > 10*time.Second {
		t.Fatalf("%v after %v", err, d)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := open(t, cfg, "demo").Get(short, All("m")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
}

// A project nobody uses is closed, and opened again for who comes.
func TestAnIdleProjectIsClosed(t *testing.T) {
	cfg := config(shortDir(t))
	cfg.Idle = 50 * time.Millisecond
	var mu sync.Mutex
	var logs []string
	cfg.Log = func(f string, a ...any) { mu.Lock(); logs = append(logs, fmt.Sprintf(f, a...)); mu.Unlock() }
	start(t, cfg)
	if err := sqlitebroker.Create(ProjectFile(cfg.Dir, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	c := open(t, cfg, "demo")
	put(t, c, "v")
	time.Sleep(4 * cfg.Idle)
	wal := ProjectFile(cfg.Dir, "demo") + "-wal"
	if _, err := os.Stat(wal); err != nil {
		t.Fatalf("closed while a client is connected: %v", err)
	}
	c.Close()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(wal); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("still open")
		}
	}
	var wg sync.WaitGroup
	for range 20 { // all at once: one opening
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := client.Open(wire.Socket(cfg.Dir), "demo", "test")
			defer c.Close()
			if s, err := c.Get(ctx, All("m")); err != nil || s.Found[0].Fields["f"] != "v" {
				t.Errorf("%v %v", s, err)
			}
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(logs[:min(3, len(logs))], []string{"demo opened", "demo closed", "demo opened"}) {
		t.Errorf("%q", logs)
	}
}
