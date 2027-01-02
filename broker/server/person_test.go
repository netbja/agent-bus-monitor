package server

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// Every request that may write a record of the person's asks who writes, and no
// other does.
func TestThePersonsRecords(t *testing.T) {
	refuse, asked := errors.New("it is an agent's"), 0
	var saw []string
	cfg := config(shortDir(t))
	cfg.Person = &Person{Only: func(k Key) bool { return strings.HasPrefix(string(k), "yes:") },
		Check: func(ctx context.Context, pid int, start uint64, each func(func(string, Broker) error) error) error {
			asked++
			if pid != os.Getpid() || start != 7 {
				t.Errorf("%d %d", pid, start)
			}
			saw = nil
			if err := each(func(p string, b Broker) error { saw = append(saw, p); _, err := b.Hello(ctx); return err }); err != nil {
				t.Error(err)
			}
			return refuse
		}}
	start(t, cfg)
	a := admins(t, cfg)
	yes, other := Put("yes:1", T("head"), T("x")), Put("no:1", T("head"), T("x"))
	denied := func(what string, err error, n int) {
		t.Helper()
		if n > 0 != errors.Is(err, ErrDenied) || n == 0 && err != nil || n > 0 && !strings.Contains(err.Error(), refuse.Error()) || asked != n {
			t.Errorf("%s: %v, asked %d times", what, err, asked)
		}
		asked = 0
	}
	denied("create with a yes", a.Create(ctx, "demo", other, yes), 1)
	denied("create", a.Create(ctx, "demo", other), 0)
	denied("another", a.Create(ctx, "second"), 0)
	k := client.Open(wire.Socket(cfg.Dir), "demo", "test")
	defer k.Close()
	if h, err := k.Hello(ctx); err != nil || !h.PersonOnly {
		t.Errorf("%+v %v", h, err)
	}
	apply := func(ws ...Write) error { _, err := k.Apply(ctx, Change{Writes: ws}); return err }
	denied("a plain write", apply(other), 0)
	for _, w := range []Write{yes, Drop("yes:1"), Expire("yes:1", 1e9), Append("yes:1", AppendOptions{Keep: KeepAll}, F("a", "b"))} {
		denied(string(w.Kind), apply(other, w), 1)
	}
	if !slices.Equal(saw, []string{"demo", "second"}) {
		t.Error(saw)
	}
	// What is confirmed in the same change as a write is no way round.
	if err := apply(Set("lease", T("me"), 1e12), OpenReader("j", "me", "0-0"), Append("j", AppendOptions{Keep: KeepAll}, F("a", "b"))); err != nil {
		t.Fatal(err)
	}
	got, err := k.Take(ctx, TakeRequest{Journal: "j", Reader: "me", Consumer: "c", Lease: ValueIs("lease", "me")})
	if err != nil || got == nil {
		t.Fatalf("%+v %v", got, err)
	}
	ack := func(ws ...Write) error {
		return k.Ack(ctx, AckRequest{Journal: "j", Reader: "me", ID: got.Entry.ID, Change: Change{Writes: ws}})
	}
	denied("a yes in an ack", ack(other, yes), 1)
	if all, err := k.List(ctx, "yes:"); err != nil || len(all) != 0 {
		t.Errorf("%v %v", all, err)
	}
	denied("an ack", ack(other), 0)
	var file bytes.Buffer
	if err := k.SaveTo(ctx, &file); err != nil {
		t.Fatal(err)
	}
	denied("restore", a.Restore(ctx, "demo", bytes.NewReader(file.Bytes()), true), 1)

	refuse = nil
	if err := apply(yes); err != nil {
		t.Error(err)
	}
	if err := a.Restore(ctx, "demo", bytes.NewReader(file.Bytes()), true); err != nil {
		t.Error(err)
	}
}

// A process that cannot be told from a later one of its pid is not the person's.
func TestAnUnknownProcessIsNotThePerson(t *testing.T) {
	cfg := config(shortDir(t))
	cfg.ProcStart = func(int) (uint64, error) { return 0, errors.New("unreadable") }
	cfg.Person = &Person{Only: func(Key) bool { return true }, Check: func(context.Context, int, uint64, func(func(string, Broker) error) error) error {
		t.Error("asked")
		return nil
	}}
	start(t, cfg)
	if err := admins(t, cfg).Create(ctx, "demo", Put("yes", T("a"), T("b"))); !errors.Is(err, ErrDenied) {
		t.Error(err)
	}
}
