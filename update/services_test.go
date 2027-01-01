package update

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/setup"
)

// installed answers for the installed agentbus: every command is a restart, or
// says what stale and want say.
type installed struct {
	ran  []string
	want string
	fail string // the kind whose restart fails
	move func(project, kind string)
}

func (r *installed) LookPath(string) (string, error) { return "", errors.New("no") }

func (r *installed) Run(_ context.Context, c setup.Cmd) ([]byte, error) {
	args := strings.Join(c.Args, " ")
	r.ran = append(r.ran, args)
	switch {
	case args == "acl want --json":
		return []byte(r.want), nil
	case args == "service stale":
		return nil, nil
	case r.fail != "" && strings.HasSuffix(args, r.fail):
		return []byte("no\nunit"), errors.New("exit 1")
	}
	r.move(c.Args[1], c.Args[4])
	return nil, nil
}

func (r *installed) restarts() (out []string) {
	for _, a := range r.ran {
		if strings.Contains(a, "service restart") {
			out = append(out, a)
		}
	}
	return out
}

type servicesWorld struct {
	r        *installed
	d        Deps
	out      bytes.Buffer
	services []Service
	native   bool
	broker   string // the native broker's build, "" when it does not answer
	asked    int
}

func newServicesWorld(t *testing.T) *servicesWorld {
	w := &servicesWorld{services: []Service{{"a", "dispatch", "old"}, {"a", "missions", ""}, {"b", "dispatch", "old"}, {"c", "dispatch", "new"}}}
	w.r = &installed{want: "{}\n", move: func(p, k string) {
		for i, s := range w.services {
			if s.Project == p && s.Kind == k {
				w.services[i].Build = "new"
			}
		}
	}}
	state := t.TempDir()
	w.d = Deps{R: w.r, Getenv: func(k string) string { return map[string]string{"XDG_STATE_HOME": state}[k] }, Out: &w.out, Err: &w.out,
		Now: func() time.Time { return autoNow }, Sleep: func(time.Duration) {}, Build: "new", BinDir: "/bin",
		Running: func(context.Context) ([]Service, error) { return slices.Clone(w.services), nil },
		Judge:   func(context.Context, string) (Judged, error) { return Judged{Now: autoNow}, nil },
		Native:  func(string) (bool, error) { return w.native, nil },
		NativeBuild: func(context.Context) (string, error) {
			w.asked++
			if w.broker == "" {
				return "", errors.New("no broker")
			}
			return w.broker, nil
		}}
	return w
}

func (w *servicesWorld) pass(t *testing.T, code int, lines ...string) AutoState {
	t.Helper()
	w.out.Reset()
	if got := ServicesPass(context.Background(), w.d); got != code {
		t.Fatalf("exit %d, want %d: %s", got, code, w.out.String())
	}
	for _, l := range lines {
		if !strings.Contains(w.out.String(), l) {
			t.Errorf("the output lacks %q:\n%s", l, w.out.String())
		}
	}
	return ReadAuto(w.d.updates())
}

// On the native broker the services wait for it to run the installed build, and
// the step never restarts it.
func TestServicesPassWaitsForTheNativeBroker(t *testing.T) {
	w := newServicesWorld(t)
	w.native, w.d.BrokerACL = true, func() bool { return true } // the ACL is Redis's alone
	st := w.pass(t, 0, "a dispatch: postponed: the native broker does not answer: no broker")
	if h, ok := st.Hold("a", "missions", "new"); !ok || h.State != ServicePostponed || !h.Since.Equal(autoNow) {
		t.Errorf("kept %+v %v", h, ok)
	}
	w.broker = "older"
	w.d.Now = func() time.Time { return autoNow.Add(time.Minute) }
	st = w.pass(t, 0, "b dispatch: postponed: the native broker runs older, not the installed build: agentbus broker restart")
	if h, _ := st.Hold("b", "dispatch", "new"); !h.Since.Equal(autoNow) || !strings.Contains(h.Reason, "older") {
		t.Errorf("since the first postponement, with the last reason: %+v", h)
	}
	if len(w.r.ran) != 0 {
		t.Errorf("ran %v", w.r.ran)
	}
	w.broker, w.asked = "new", 0
	st = w.pass(t, 0)
	if len(w.r.restarts()) != 3 || w.asked != 1 {
		t.Errorf("restarted %v, the broker asked %d times, want 3 and once", w.r.restarts(), w.asked)
	}
	if len(st.Services) != 0 {
		t.Errorf("entries of services on the installed build: %+v", st.Services)
	}
}

// A project whose broker cannot be told, or that cannot be read, is in work; an
// interrupted update stops the step.
func TestServicesPassFailsClosed(t *testing.T) {
	boom := errors.New("refused")
	w := newServicesWorld(t)
	w.d.Native = func(string) (bool, error) { return false, boom }
	w.pass(t, 0, "a dispatch: postponed: cannot be read: refused")
	w.d.Native = func(string) (bool, error) { return false, nil }
	w.d.Judge = func(_ context.Context, p string) (Judged, error) {
		if p == "a" {
			return Judged{}, boom
		}
		return Judged{Now: autoNow}, nil
	}
	w.pass(t, 0, "a dispatch: postponed: cannot be read: refused", "b dispatch: restarted")
	w.d.Running = func(context.Context) ([]Service, error) { return nil, boom }
	w.pass(t, 1, "the services cannot be read: refused")
	if got := w.r.restarts(); len(got) != 1 {
		t.Errorf("restarted %v, want b's alone", got)
	}
}

// A failed restart is kept, holds no other service, and is not tried again before
// another install.
func TestServicesPassTriesOncePerBuild(t *testing.T) {
	w := newServicesWorld(t)
	w.r.fail = "restart dispatch"
	st := w.pass(t, 1, "a dispatch: failed: a dispatch: restart failed (exit 1): no unit", "a missions: restarted on new")
	if h, _ := st.Hold("b", "dispatch", "new"); h.State != ServiceFailed {
		t.Errorf("kept %+v", h)
	}
	w.r.ran = nil
	w.pass(t, 0, "a dispatch: failed: ")
	if got := w.r.restarts(); len(got) != 0 {
		t.Errorf("tried again for the same build: %v", got)
	}
	w.r.fail, w.d.Build = "", "newer"
	w.r.move = func(p, k string) {
		for i, s := range w.services {
			if s.Project == p && s.Kind == k {
				w.services[i].Build = "newer"
			}
		}
	}
	if st := w.pass(t, 0); len(st.Services) != 0 || len(w.r.restarts()) != 4 {
		t.Errorf("another install: restarted %v, kept %+v", w.r.restarts(), st.Services)
	}
}

// Every tick runs the step first, whatever updates.auto and the window say.
func TestLoopTickRunsTheServices(t *testing.T) {
	for _, auto := range []string{"", "notify", "install"} {
		var order []string
		var log bytes.Buffer
		l := Loop{Now: func() time.Time { return at(28, 12, 0) }, Auto: func() string { return auto }, Window: func() string { return "03:00-05:00" },
			State:    func() AutoState { return AutoState{} },
			Pass:     func(context.Context, bool) int { order = append(order, "pass"); return 0 },
			Services: func(context.Context) int { order = append(order, "services"); return 1 }, Log: &log}
		l.Tick(context.Background())
		l.Tick(context.Background())
		n := 0
		for _, o := range order {
			if o == "services" {
				n++
			}
		}
		if n != 2 || order[0] != "services" || !strings.Contains(log.String(), "update --services: exit 1") {
			t.Errorf("updates.auto = %q: %v, log %q", auto, order, log.String())
		}
	}
}
