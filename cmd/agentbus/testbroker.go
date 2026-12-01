package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
)

// agentbus run --cap --test-broker (verdict-inconclusive §7.4): the command
// gets a disposable Redis of its own, started for it and gone with it, so a
// test never meets a stale broker, a broker lost at a reboot, or the
// production one.

// testBrokerEnv is the test broker's variable (not a setting: tests read it,
// internal/testredis).
const testBrokerEnv = "AGENTBUS_TEST_REDIS_URL"

// maxSocketPath is the longest unix socket path the runner uses (sun_path is
// 104 bytes on macOS, 108 on Linux); a longer one takes TCP instead.
const maxSocketPath = 104

type testBrokerDeps struct {
	Getenv       func(string) string
	LookPath     func(string) (string, error)
	Getwd        func() (string, error)
	Pid          int
	Stderr       io.Writer
	StartTimeout time.Duration
	GoEnv        func(key string) (string, error) // go env <key>: Go's default cache
	FreePort     func() (int, error)              // the TCP fallback's port; nil: freePort
}

// testBroker is one run's broker: its URL, its folder, the variables the
// command gets.
type testBroker struct {
	url, dir string
	env      map[string]string
	cmd      *exec.Cmd
	done     chan struct{}
	stop     sync.Once
}

// realTestBrokerDeps reads this process.
func realTestBrokerDeps(stderr io.Writer) testBrokerDeps {
	return testBrokerDeps{Getenv: os.Getenv, LookPath: exec.LookPath, Getwd: os.Getwd, Pid: os.Getpid(), Stderr: stderr,
		StartTimeout: 5 * time.Second,
		GoEnv: func(key string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "go", "env", key).Output()
			return strings.TrimSpace(string(out)), err
		}}
}

// startTestBroker starts the broker in a fresh 0700 folder under the working
// directory (.tb-<pid>): a unix socket there, or 127.0.0.1 on a free port
// when the socket path would not fit. Refused, nothing left behind: a preset
// AGENTBUS_TEST_REDIS_URL, no redis-server, the production broker as target,
// no PING within StartTimeout.
func startTestBroker(d testBrokerDeps) (*testBroker, error) {
	if d.Getenv(testBrokerEnv) != "" {
		return nil, fmt.Errorf("%s is already set: one source of the test broker, unset it or drop --test-broker", testBrokerEnv)
	}
	server, err := d.LookPath("redis-server")
	if err != nil {
		return nil, errors.New("redis-server is not on PATH (docs/testing-redis.md)")
	}
	wd, err := d.Getwd()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(wd, ".tb-"+strconv.Itoa(d.Pid))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	tb := &testBroker{dir: dir, env: map[string]string{}, done: make(chan struct{})}
	fail := func(err error) (*testBroker, error) { tb.Stop(); return nil, err }
	if err := os.Chmod(dir, 0o700); err != nil {
		return fail(err)
	}
	args := []string{"--save", "", "--appendonly", "no", "--dir", dir}
	if sock := filepath.Join(dir, "r.sock"); len(sock) < maxSocketPath {
		args = append([]string{"--port", "0", "--unixsocket", sock, "--unixsocketperm", "700"}, args...)
		tb.url = "unix://" + sock
	} else {
		pick := d.FreePort
		if pick == nil {
			pick = freePort
		}
		port, err := pick()
		if err != nil {
			return fail(err)
		}
		// The port was free when picked, not reserved: the child alone gets a
		// random password (in a 0600 file in the 0700 folder, never on its
		// command line), so only it answers the run's PING (reviewer-codex).
		pass, err := randomToken()
		if err != nil {
			return fail(err)
		}
		conf := filepath.Join(dir, "redis.conf")
		if err := os.WriteFile(conf, []byte("requirepass "+pass+"\n"), 0o600); err != nil {
			return fail(err)
		}
		args = append([]string{conf, "--port", strconv.Itoa(port), "--bind", "127.0.0.1"}, args...)
		tb.url = "redis://:" + pass + "@127.0.0.1:" + strconv.Itoa(port)
		fmt.Fprintf(d.Stderr, "--test-broker: the socket path %s is over %d bytes: a TCP broker on 127.0.0.1:%d instead\n", sock, maxSocketPath, port)
	}
	if isProductionBroker(tb.url, d.Getenv) {
		return fail(fmt.Errorf("%s is the broker agentbus uses (REDIS_URL, else REDIS_HOST/PORT): refused", tb.url))
	}
	logf, err := os.OpenFile(filepath.Join(dir, "redis.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail(err)
	}
	cmd := exec.Command(server, args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	setParentDeathSignal(cmd)
	if err := cmd.Start(); err != nil {
		logf.Close()
		return fail(err)
	}
	tb.cmd = cmd
	go func() { cmd.Wait(); logf.Close(); close(tb.done) }()
	deadline := time.Now().Add(d.StartTimeout)
	for {
		if ourBroker(tb.url, cmd.Process.Pid) { // never another Redis that took the port (reviewer-codex)
			break
		}
		select {
		case <-tb.done:
			return fail(fmt.Errorf("redis-server exited before it answered PING (its log was in %s)", dir))
		default:
		}
		if time.Now().After(deadline) {
			return fail(fmt.Errorf("the test broker did not answer PING within %s (or another Redis answered at its address)", d.StartTimeout))
		}
		time.Sleep(50 * time.Millisecond)
	}
	tb.env[testBrokerEnv] = tb.url
	if err := tb.goPaths(d); err != nil {
		return fail(err)
	}
	return tb, nil
}

// goPaths keeps each of Go's writable paths the command would use when this
// runner can write there, and moves it into the run's folder otherwise,
// saying so (§7.4: a fresh cache makes a run slower, never wrong).
func (tb *testBroker) goPaths(d testBrokerDeps) error {
	cache := d.Getenv("GOCACHE")
	if cache == "" && d.GoEnv != nil {
		cache, _ = d.GoEnv("GOCACHE") // no go here: nothing to check
	}
	tmp := d.Getenv("TMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	for _, p := range []struct{ key, value, into, what string }{
		{"GOCACHE", cache, "gocache", "a fresh cache"},
		{"TMPDIR", tmp, "tmp", "a temporary folder"},
		{"GOTMPDIR", d.Getenv("GOTMPDIR"), "tmp", "a temporary folder"},
	} {
		if p.value == "" || writable(p.value) {
			continue
		}
		into := filepath.Join(tb.dir, p.into)
		if err := os.MkdirAll(into, 0o700); err != nil {
			return err
		}
		tb.env[p.key] = into
		fmt.Fprintf(d.Stderr, "--test-broker: %s not writable here, using %s in %s\n", p.key, p.what, into)
	}
	return nil
}

// writable: a file can be created and removed in dir.
func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".tb-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	return os.Remove(name) == nil
}

// Stop stops the broker (TERM, then KILL after 2 s) and removes its folder;
// a second call does nothing.
func (tb *testBroker) Stop() {
	tb.stop.Do(func() {
		if tb.cmd != nil && tb.cmd.Process != nil {
			tb.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-tb.done:
			case <-time.After(2 * time.Second):
				tb.cmd.Process.Kill()
				<-tb.done
			}
		}
		os.RemoveAll(tb.dir)
	})
}

// ourBroker: the broker at url answers and is the process pid (INFO
// server's process_id): never another Redis listening there.
func ourBroker(url string, pid int) bool {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return false
	}
	opt.DialTimeout, opt.ReadTimeout, opt.MaxRetries = 200*time.Millisecond, 200*time.Millisecond, -1
	c := redis.NewClient(opt)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	info, err := c.Info(ctx, "server").Result()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(info, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "process_id:"); ok {
			return v == strconv.Itoa(pid)
		}
	}
	return false
}

// brokerAnswers: url answers PING.
func brokerAnswers(url string) bool {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return false
	}
	opt.DialTimeout, opt.ReadTimeout, opt.MaxRetries = 200*time.Millisecond, 200*time.Millisecond, -1
	c := redis.NewClient(opt)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	return c.Ping(ctx).Err() == nil
}

// freePort is a TCP port free on 127.0.0.1 now.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// isProductionBroker: url is the broker agentbus itself reaches (REDIS_URL,
// else REDIS_HOST/PORT, localhost:6380 by default). One that cannot be
// resolved counts as it: never a test broker that might be production.
func isProductionBroker(url string, getenv func(string) string) bool {
	prod, err := bus.ConnectOptions(getenv, "")
	if err != nil {
		return true
	}
	tgt, err := redis.ParseURL(url)
	if err != nil {
		return true
	}
	norm := func(network, addr string) string {
		if network == "unix" {
			return "unix:" + filepath.Clean(addr)
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return "tcp:" + addr
		}
		if host == "localhost" || host == "" || host == "::1" {
			host = "127.0.0.1"
		}
		return "tcp:" + host + ":" + port
	}
	return norm(prod.Network, prod.Addr) == norm(tgt.Network, tgt.Addr)
}

// randomToken is 32 hex characters from crypto/rand.
func randomToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
