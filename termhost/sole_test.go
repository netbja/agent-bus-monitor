package termhost_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// recStarts records what reaches Start.
type recStarts struct {
	*fake.Host
	specs   []termhost.Spec
	lookErr error
}

func (r *recStarts) Start(ctx context.Context, s termhost.Spec) (termhost.Term, error) {
	r.specs = append(r.specs, s)
	return r.Host.Start(ctx, s)
}

func (r *recStarts) Look(ctx context.Context) (termhost.Look, error) {
	if r.lookErr != nil {
		return termhost.Look{}, r.lookErr
	}
	return r.Host.Look(ctx)
}

// dev-review D.6: a role is started only when every holder of the project
// said it has no live terminal of it, and then with sole.
func TestStartSole(t *testing.T) {
	ctx := context.Background()
	spec := termhost.Spec{Project: "demo", Name: "coder", Profile: "alt", ResumeSession: "s-1"}
	hung := termhost.SilentHolder{Socket: "/run/h-1.sock", Key: "0.1-aa", Why: "no answer within 3s"}

	t.Run("free: started with sole", func(t *testing.T) {
		h := &recStarts{Host: fake.New()}
		if _, err := h.Host.Start(ctx, termhost.Spec{Project: "demo", Name: "master"}); err != nil { // another role runs
			t.Fatal(err)
		}
		tm, err := termhost.StartSole(ctx, h, spec)
		if err != nil || !tm.Alive {
			t.Fatalf("%+v %v", tm, err)
		}
		want := spec
		want.Sole = true
		if len(h.specs) != 1 || h.specs[0] != want {
			t.Fatalf("started %+v, want %+v", h.specs, want)
		}
	})
	t.Run("a closed terminal of the role does not count", func(t *testing.T) {
		h := &recStarts{Host: fake.New()}
		old, _ := h.Host.Start(ctx, spec)
		_ = h.Close(ctx, old.ID)
		if _, err := termhost.StartSole(ctx, h, spec); err != nil || len(h.specs) != 1 {
			t.Fatalf("%v, starts %v", err, h.specs)
		}
	})
	t.Run("live: refused, the terminal named", func(t *testing.T) {
		h := &recStarts{Host: fake.New()}
		old, _ := h.Host.Start(ctx, spec)
		_, err := termhost.StartSole(ctx, h, spec)
		var live *termhost.RoleLiveError
		if !errors.Is(err, termhost.ErrRoleLive) || !errors.As(err, &live) || live.ID != old.ID || !strings.Contains(err.Error(), string(old.ID)) || len(h.specs) != 0 {
			t.Fatalf("%v, starts %v", err, h.specs)
		}
	})
	t.Run("a silent holder: unknown, named, never none", func(t *testing.T) {
		h := &recStarts{Host: fake.New()}
		h.SetSilent(hung)
		_, err := termhost.StartSole(ctx, h, spec)
		var un *termhost.HoldersUnknownError
		if !errors.Is(err, termhost.ErrHoldersUnknown) || !errors.As(err, &un) || len(un.Look.Silent) != 1 || !strings.Contains(err.Error(), hung.Socket) || len(h.specs) != 0 {
			t.Fatalf("%v, starts %v", err, h.specs)
		}
	})
	t.Run("live beside a silent holder: live, which is known", func(t *testing.T) {
		h := &recStarts{Host: fake.New()}
		h.SetSilent(hung)
		_, _ = h.Host.Start(ctx, spec)
		if _, err := termhost.StartSole(ctx, h, spec); !errors.Is(err, termhost.ErrRoleLive) || len(h.specs) != 0 {
			t.Fatalf("%v, starts %v", err, h.specs)
		}
	})
	t.Run("a look that failed: unknown", func(t *testing.T) {
		h := &recStarts{Host: fake.New(), lookErr: errors.New("permission denied")}
		if _, err := termhost.StartSole(ctx, h, spec); !errors.Is(err, termhost.ErrHoldersUnknown) || !strings.Contains(err.Error(), "permission denied") || len(h.specs) != 0 {
			t.Fatalf("%v, starts %v", err, h.specs)
		}
	})
}

// NotStarted: nothing was started, for one of the two reasons that are no
// failed start; any other error is one.
func TestNotStarted(t *testing.T) {
	for err, want := range map[error]bool{
		&termhost.RoleLiveError{Role: "docs", ID: "x/t1"}:       true,
		&termhost.HoldersUnknownError{}:                         true,
		fmt.Errorf("%w: denied", termhost.ErrHoldersUnknown):    true,
		fmt.Errorf("start docs: %w", &termhost.RoleLiveError{}): true,
		errors.New("no command for role docs"):                  false,
		nil:                                                     false,
	} {
		if got := termhost.NotStarted(err); got != want {
			t.Errorf("%v: %v", err, got)
		}
	}
}
