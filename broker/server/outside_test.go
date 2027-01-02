package server

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

func change(t *testing.T, cfg Config, c wire.ExternalsChange) (wire.Externals, error) {
	t.Helper()
	a := client.OpenAdmin(wire.Socket(cfg.Dir), "test")
	defer a.Close()
	return a.Externals(ctx, c)
}

// letIn is agent's pass for demo.
func letIn(t *testing.T, cfg Config, agent string, right external.Right) (p external.Pass) {
	t.Helper()
	x, err := change(t, cfg, wire.ExternalsChange{Replace: true, Allow: &wire.ExternalAgent{Name: agent, Projects: []string{"demo"}, Right: string(right)}})
	if err == nil {
		err = json.Unmarshal(x.Pass, &p)
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func outsider(t *testing.T, p external.Pass, project string) *client.Client {
	t.Helper()
	c := client.OpenPass(p, project, "test")
	t.Cleanup(func() { c.Close() })
	return c
}

func says(agent string) Change {
	return Change{Writes: []Write{Append("status", AppendOptions{Keep: KeepActivity}, F("agent", agent), F("state", "working"))}}
}

func listening(address string) bool {
	c, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// soon fails when f is not done long before the client gives a broker up.
func soon(t *testing.T, what string, f func()) {
	t.Helper()
	at := time.Now()
	if f(); time.Since(at) > 3*time.Second {
		t.Errorf("%s took %v", what, time.Since(at))
	}
}

func TestExternalAgentConnects(t *testing.T) {
	cfg, stop := demo(t)
	if _, err := os.Stat(external.BookPath(cfg.Dir)); err == nil {
		t.Fatal("a book before anybody is let in")
	}
	p := letIn(t, cfg, "timon", external.TakePart)
	c := outsider(t, p, "demo")
	h, err := c.Hello(ctx)
	if err != nil || h.Agent != "timon" || h.Caller != "external:timon" {
		t.Fatalf("hello: %+v, %v", h, err)
	}
	if _, err := c.Apply(ctx, says("timon")); err != nil {
		t.Fatal(err)
	}
	if h, err := open(t, cfg, "demo").Hello(ctx); err != nil || h.Agent != "" {
		t.Fatalf("a process of this machine: %+v, %v", h, err)
	}

	// The gate, and what has no gate because it is never asked.
	if _, err := c.Apply(ctx, says("coder")); !errors.Is(err, ErrDenied) {
		t.Errorf("in another's name: %v", err)
	}
	if err := c.SaveTo(ctx, new(strings.Builder)); !errors.Is(err, ErrDenied) {
		t.Errorf("save: %v", err)
	}
	if _, err := c.Export(ctx); !errors.Is(err, ErrDenied) {
		t.Errorf("export: %v", err)
	}
	for _, project := range []string{"", "other"} {
		if _, err := outsider(t, p, project).Hello(ctx); !errors.Is(err, ErrDenied) {
			t.Errorf("hello for %q: %v", project, err)
		}
	}

	// The same port after a restart: the pass names it.
	stop()
	if listening(p.Address) {
		t.Error("the port outlives the broker")
	}
	start(t, cfg)
	if _, err := c.Apply(ctx, says("timon")); err != nil {
		t.Errorf("after a restart: %v", err)
	}
	x, err := change(t, cfg, wire.ExternalsChange{Remove: "timon"})
	if err != nil || len(x.Agents) != 0 || x.Address != "" || listening(p.Address) {
		t.Errorf("the last one removed: %+v, %v, listening %v", x, err, listening(p.Address))
	}
}

func TestExternalReadOnly(t *testing.T) {
	cfg, _ := demo(t)
	c := outsider(t, letIn(t, cfg, "timon", external.Read), "demo")
	if _, err := c.List(ctx, ""); err != nil {
		t.Error(err)
	}
	if _, err := c.Apply(ctx, says("timon")); !errors.Is(err, ErrDenied) {
		t.Errorf("a write with read: %v", err)
	}
}

func TestExternalKeyRefused(t *testing.T) {
	cfg, _ := demo(t)
	letIn(t, cfg, "other", external.Read) // the port stays open
	old := letIn(t, cfg, "timon", external.TakePart)
	c := outsider(t, old, "demo")
	if _, err := c.Hello(ctx); err != nil {
		t.Fatal(err)
	}
	now := letIn(t, cfg, "timon", external.TakePart)
	soon(t, "the refusal of a former key", func() {
		if _, err := c.Hello(ctx); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "agentbus external add timon") {
			t.Errorf("a former key: %v", err)
		}
	})
	if _, err := outsider(t, now, "demo").Hello(ctx); err != nil {
		t.Errorf("the new key: %v", err)
	}

	// Nothing is answered to who shows no key, or speaks an older TLS.
	conf, err := now.Client()
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*tls.Config){
		"no key":  func(c *tls.Config) { c.Certificates = nil },
		"TLS 1.2": func(c *tls.Config) { c.MinVersion, c.MaxVersion = tls.VersionTLS12, tls.VersionTLS12 },
	} {
		k := conf.Clone()
		edit(k)
		if got, err := rawHello(now.Address, k); err == nil {
			t.Errorf("%s: answered %q", name, got)
		}
	}
	if got, err := rawHello(now.Address, conf); err != nil || !strings.Contains(got, `"agent":"timon"`) {
		t.Errorf("the key: %q, %v", got, err)
	}
}

func rawHello(address string, conf *tls.Config) (string, error) {
	c, err := tls.Dial("tcp", address, conf)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	line, _ := wire.Request{Op: wire.OpHello, Hello: &wire.Greeting{Protocol: Protocol, Project: "demo"}}.Line()
	_, _ = c.Write(line)
	b := make([]byte, 4096)
	n, err := c.Read(b)
	return string(b[:n]), err
}

func TestExternalImpostorGetsNoRequest(t *testing.T) {
	cfg, stop := demo(t)
	p := letIn(t, cfg, "timon", external.TakePart)
	stop()
	// Another broker, with a key of its own, on the same port.
	other, _, err := external.Book{Version: 1, Port: 1}.Allow("timon", []string{"demo"}, external.TakePart, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	conf, err := other.Server(func(ed25519.PublicKey) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", p.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan int, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		n, _ := tls.Server(c, conf).Read(make([]byte, 100))
		got <- n
	}()
	soon(t, "the refusal of an impostor", func() {
		if _, err := outsider(t, p, "demo").Hello(ctx); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "another program") {
			t.Errorf("an impostor: %v", err)
		}
	})
	if n := <-got; n != 0 {
		t.Errorf("it read %d bytes of a request", n)
	}

	// The broker that finds its port taken serves its own machine all the same.
	start(t, cfg)
	if _, err := open(t, cfg, "demo").Hello(ctx); err != nil {
		t.Error(err)
	}
	if x, err := change(t, cfg, wire.ExternalsChange{}); err != nil || x.Trouble == "" || len(x.Agents) != 1 {
		t.Errorf("the port is taken: %+v, %v", x, err)
	}
}

func TestExternalRemovedWhileItWaits(t *testing.T) {
	cfg, _ := demo(t)
	letIn(t, cfg, "other", external.Read)
	c := outsider(t, letIn(t, cfg, "timon", external.TakePart), "demo")
	done := make(chan error, 1)
	go func() {
		_, err := c.Read(ctx, ReadRequest{After: []From{{Journal: "cmd"}}, Wait: time.Minute})
		done <- err
	}()
	for {
		x, err := change(t, cfg, wire.ExternalsChange{})
		if err != nil {
			t.Fatal(err)
		}
		if x.Agents[1].Open == 1 && !x.Agents[1].Seen.IsZero() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := change(t, cfg, wire.ExternalsChange{Remove: "timon"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrDenied) {
			t.Errorf("removed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("it still waits after its removal")
	}
}

func TestExternalLimits(t *testing.T) {
	cfg, _ := demo(t)
	p := letIn(t, cfg, "timon", external.TakePart)
	conf, err := p.Client()
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	for range outsideEach { // each greeted, so counted
		c, err := tls.Dial("tcp", p.Address, conf)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
		line, _ := wire.Request{Op: wire.OpHello, Hello: &wire.Greeting{Protocol: Protocol, Project: "demo"}}.Line()
		_, _ = c.Write(line)
		if _, err := c.Read(make([]byte, 4096)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := outsider(t, p, "demo").Hello(ctx); err == nil || !strings.Contains(err.Error(), "connections already") {
		t.Errorf("one more than %d: %v", outsideEach, err)
	}
	for range outsideConns { // silent ones, some of them too many
		c, err := net.Dial("tcp", p.Address)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	soon(t, "the team's own socket", func() {
		if _, err := open(t, cfg, "demo").Apply(ctx, says("coder")); err != nil {
			t.Error(err)
		}
	})
	for _, c := range held {
		c.Close()
	}
	held = nil

	big := says("timon")
	big.Writes[0].Entry[1].Value = T(strings.Repeat("x", outsideRequest))
	if _, err := outsider(t, p, "demo").Apply(ctx, big); err == nil {
		t.Error("a request over the limit passed")
	}
}

func TestExternalsAreThePersons(t *testing.T) {
	cfg := config(shortDir(t))
	no := errors.New("an agent's process")
	cfg.Person = &Person{Only: func(Key) bool { return false }, Check: func(context.Context, int, uint64, func(func(string, Broker) error) error) error { return no }}
	start(t, cfg)
	if err := sqlitebroker.Create(ProjectFile(cfg.Dir, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []wire.ExternalsChange{
		{Allow: &wire.ExternalAgent{Name: "timon", Projects: []string{"demo"}, Right: "read"}}, {Remove: "timon"}} {
		if _, err := change(t, cfg, c); !errors.Is(err, ErrDenied) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if _, err := change(t, cfg, wire.ExternalsChange{}); err != nil {
		t.Errorf("the list: %v", err)
	}
}

func TestExternalsInvalid(t *testing.T) {
	cfg, _ := demo(t)
	for _, a := range []wire.ExternalAgent{
		{Name: "Ti mon", Projects: []string{"demo"}, Right: "read"}, {Name: "timon", Right: "read"},
		{Name: "timon", Projects: []string{"demo"}, Right: "all"}, {Name: "timon", Projects: []string{"demo", "absent"}, Right: "read"}} {
		if _, err := change(t, cfg, wire.ExternalsChange{Allow: &a}); err == nil {
			t.Errorf("%+v passed", a)
		}
	}
	if _, err := os.Stat(external.BookPath(cfg.Dir)); err == nil {
		t.Error("a refused one left a book")
	}
}

func TestUnreadableBookLetsNobodyIn(t *testing.T) {
	cfg, stop := demo(t)
	p := letIn(t, cfg, "timon", external.TakePart)
	stop()
	if err := os.WriteFile(external.BookPath(cfg.Dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	start(t, cfg)
	if listening(p.Address) {
		t.Error("the port is open")
	}
	if x, err := change(t, cfg, wire.ExternalsChange{}); err != nil || x.Trouble == "" {
		t.Errorf("the list: %+v, %v", x, err)
	}
	if _, err := change(t, cfg, wire.ExternalsChange{Allow: &wire.ExternalAgent{Name: "b", Projects: []string{"demo"}, Right: "read"}}); err == nil {
		t.Error("an add wrote over it")
	}
	if b, _ := os.ReadFile(external.BookPath(cfg.Dir)); string(b) != "{" {
		t.Errorf("the book is now %q", b)
	}
}
