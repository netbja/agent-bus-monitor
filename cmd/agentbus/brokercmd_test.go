package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/service"
)

// The command itself, killed in the middle of writes: every one it confirmed is
// found again, and the next broker needs nobody to clean up.
func TestBrokerRun(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	home, err := os.MkdirTemp("", "ab") // a socket's path is short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	dir := (service.Paths{DataHome: home}).BrokerDir()
	command := func() *exec.Cmd {
		c := exec.Command(bin, "broker", "run")
		c.Env = []string{"HOME=" + home, "XDG_DATA_HOME=" + home, "PATH=" + os.Getenv("PATH")} // no project, no Redis
		return c
	}
	run := func() *exec.Cmd {
		t.Helper()
		c := command()
		errs, err := c.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill() })
		line, _ := bufio.NewReader(errs).ReadString('\n')
		if !strings.Contains(line, wire.Socket(dir)) {
			t.Fatalf("it says %q", line)
		}
		go io.Copy(io.Discard, errs)
		return c
	}
	b := run()
	if err := sqlitebroker.Create(server.ProjectFile(dir, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	if out, err := command().CombinedOutput(); err == nil || !strings.Contains(string(out), fmt.Sprintf("runs already on %s (pid %d)", dir, b.Process.Pid)) {
		t.Errorf("a second one: %v %s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	hi := client.Open(wire.Socket(dir), "demo", "test")
	if h, err := hi.Hello(ctx); err != nil || !h.PersonOnly {
		t.Errorf("it does not check who says yes: %+v %v", h, err)
	}
	hi.Close()
	var mu sync.Mutex
	confirmed, unknown := map[string]bool{}, 0
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := client.Open(wire.Socket(dir), "demo", "test")
			defer c.Close()
			for {
				select {
				case <-stop:
					return
				default:
				}
				a, err := c.Apply(ctx, broker.Change{Writes: []broker.Write{
					broker.Append("j", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "1")), broker.Add("m", "n", 1)}})
				mu.Lock()
				switch {
				case err == nil:
					confirmed[a.Results[0]] = true
				case errors.Is(err, broker.ErrUnknown):
					unknown++
				default:
					t.Errorf("a write: %v", err)
				}
				mu.Unlock()
			}
		}()
	}
	for range 5 {
		time.Sleep(200 * time.Millisecond)
		_ = b.Process.Kill()
		_ = b.Wait()
		b = run()
	}
	close(stop)
	wg.Wait()
	c := client.Open(wire.Socket(dir), "demo", "test")
	defer c.Close()
	es, err := c.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: "j"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		delete(confirmed, e.ID)
	}
	if len(confirmed) != 0 {
		t.Errorf("%d confirmed writes are lost", len(confirmed))
	}
	s, err := c.Get(ctx, broker.All("m"))
	if err != nil || s.Found[0].Fields["n"] != fmt.Sprint(len(es)) {
		t.Errorf("n is %v for %d entries: half a change was kept: %v", s.Found, len(es), err)
	}
	t.Logf("%d entries, %d answers unknown", len(es), unknown)

	_ = b.Process.Signal(syscall.SIGTERM)
	if err := b.Wait(); err != nil {
		t.Errorf("SIGTERM: %v", err)
	}
	if _, err := os.Stat(wire.Socket(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket is left: %v", err)
	}
}
