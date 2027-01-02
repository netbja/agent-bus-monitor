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

// A damaged project refuses whoever writes the person's records, and a restore of
// another project; not its own restore, which repairs it. Who asks for that one is
// still looked at, on the other projects' agents too.
func TestRestoreRepairsADamagedProject(t *testing.T) {
	first := config(shortDir(t))
	stop := start(t, first)
	a := admins(t, first)
	for _, p := range []string{"demo", "hurt"} {
		if err := a.Create(ctx, p, Put("no:1", T("a"), T("b"))); err != nil {
			t.Fatal(err)
		}
	}
	k := client.Open(wire.Socket(first.Dir), "hurt", "test")
	var file bytes.Buffer
	if err := k.SaveTo(ctx, &file); err != nil {
		t.Fatal(err)
	}
	k.Close()
	stop()
	whole, err := os.ReadFile(ProjectFile(first.Dir, "hurt"))
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.Clone(whole)
	for i := 4096; i < len(cut); i++ { // it opens no more, and its header is SQLite's
		cut[i] = 0xff
	}
	newer := bytes.Clone(whole)
	newer[63] = 99 // user_version: another build's, and not damaged
	for name, damage := range map[string][]byte{"no header": []byte("no project"), "no page": cut, "empty": {}, "newer": newer, "unreadable": nil} {
		t.Run(name, func(t *testing.T) {
			cfg := config(shortDir(t))
			if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{"demo", "hurt"} {
				b, err := os.ReadFile(ProjectFile(first.Dir, p))
				if err == nil {
					err = os.WriteFile(ProjectFile(cfg.Dir, p), b, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			damaged, at := name != "newer" && name != "unreadable", ProjectFile(cfg.Dir, "hurt")
			err := os.WriteFile(at, damage, 0o600)
			if name == "unreadable" { // a folder opens, and each read of it fails
				if err = os.Remove(at); err == nil {
					err = os.Mkdir(at, 0o700)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			refuse, saw := errors.New("it is an agent's"), []string(nil)
			cfg.Person = &Person{Only: func(k Key) bool { return k == "yes" }, Check: func(ctx context.Context, _ int, _ uint64, each func(func(string, Broker) error) error) error {
				saw = nil
				if err := each(func(p string, b Broker) error { saw = append(saw, p); _, err := b.List(ctx, ""); return err }); err != nil {
					return err
				}
				return refuse
			}}
			stop := start(t, cfg)
			defer stop()
			a := admins(t, cfg)
			yes := func() error {
				k := client.Open(wire.Socket(cfg.Dir), "demo", "test")
				defer k.Close()
				_, err := k.Apply(ctx, Change{Writes: []Write{Put("yes", T("a"), T("b"))}})
				return err
			}
			restore := func(p string) error { return a.Restore(ctx, p, bytes.NewReader(file.Bytes()), true) }
			if err := restore("hurt"); !errors.Is(err, ErrDenied) || damaged && (!strings.Contains(err.Error(), refuse.Error()) || !slices.Equal(saw, []string{"demo"})) {
				t.Errorf("an agent: %v %v", err, saw)
			}
			refuse = nil
			if err := yes(); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "hurt") {
				t.Errorf("a yes beside it: %v", err)
			}
			if !damaged { // it stands in the way of its own restore too, until it is moved away
				if err := restore("hurt"); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), at) {
					t.Errorf("not damaged: %v", err)
				}
				stop()
				if err := os.Rename(at, at+".aside"); err != nil {
					t.Fatal(err)
				}
				defer start(t, cfg)()
			}
			if err := restore("demo"); damaged && (!errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "hurt")) {
				t.Errorf("another's restore: %v", err)
			}
			if err := restore("hurt"); err != nil {
				t.Fatal(err)
			}
			if err := yes(); err != nil {
				t.Errorf("a yes once it is repaired: %v", err)
			}
		})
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
