package update

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// The native broker is restarted with the build, before the services, and again
// by a rollback; a machine without its service never hears of it.
func TestUpdateRestartsTheNativeBroker(t *testing.T) {
	const restart = "agentbus broker restart"
	f := newFlow(t)
	if code := Run(context.Background(), f.deps(false), Options{Project: "a", Yes: true}); code != 0 || slices.Contains(f.r.ran, restart) {
		t.Fatalf("no native broker: exit %d %s, ran %v", code, f.errw.String(), f.r.ran)
	}
	for _, red := range []bool{false, true} {
		f = newFlow(t)
		want, exit := 1, 0
		if red {
			f.r.neverOK, want, exit = "a missions", 2, 1
		}
		d := f.deps(false)
		d.NativeBroker = func() bool { return true }
		if code := Run(context.Background(), d, Options{Project: "a", Yes: true}); code != exit {
			t.Fatalf("exit %d %s", code, f.errw.String())
		}
		if n := countOf(f.r.ran, restart); n != want {
			t.Errorf("red %v: restarted %d times, want %d", red, n, want)
		}
		service := slices.IndexFunc(f.r.ran, func(s string) bool { return strings.Contains(s, "service restart") })
		if i := slices.Index(f.r.ran, restart); i < 0 || i > service {
			t.Errorf("the broker at %d, the first service at %d", i, service)
		}
	}
	f = newFlow(t)
	f.r.failBroker = true
	d := f.deps(false)
	d.NativeBroker = func() bool { return true }
	if code := Run(context.Background(), d, Options{Project: "a", Yes: true}); code != 1 || !strings.Contains(f.errw.String(), "broker: busy") || len(f.r.restarted) != 0 {
		t.Errorf("a broker that does not restart: exit %d, services restarted %v, %s", code, f.r.restarted, f.errw.String())
	}
	f.assertRolledBack(t)
	if got := manualCommands("/u/s1", Manifest{NativeBroker: true}); !slices.Contains(got, restart) {
		t.Errorf("by hand: %v", got)
	}
}
