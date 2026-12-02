package termhost_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// security F1b (pane-close-f1b): a dead agent's terminal, named by the
// forgeable {p}:agents, is closed only when the host lists it as the
// project's terminal named for that role; its process is gone, so this name
// is the proof. Anything else, or a failed read, closes nothing.
func TestCloseOwn(t *testing.T) {
	ctx := context.Background()
	start := func(h *fake.Host, project, name string) termhost.TermID {
		t.Helper()
		tm, err := h.Start(ctx, termhost.Spec{Project: project, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return tm.ID
	}
	alive := func(h *fake.Host, id termhost.TermID) bool {
		t.Helper()
		for _, p := range []string{"demo", "other"} {
			ts, _ := h.List(ctx, p)
			for _, tm := range ts {
				if tm.ID == id {
					return tm.Alive
				}
			}
		}
		t.Fatalf("%s not listed", id)
		return false
	}

	h := fake.New()
	own := start(h, "demo", "coder")
	master := start(h, "demo", "master")
	other := start(h, "other", "coder")

	if err := termhost.CloseOwn(ctx, h, "demo", "coder", own); err != nil || alive(h, own) {
		t.Fatalf("its own terminal: err %v alive %v", err, alive(h, own))
	}
	// A terminal whose program already ended is still its own: closing it
	// again is the holder's business, never a refusal of ours.
	if err := termhost.CloseOwn(ctx, h, "demo", "coder", own); err != nil {
		t.Fatalf("its own ended terminal: %v", err)
	}
	for name, c := range map[string]struct {
		h    termhost.Closer
		id   termhost.TermID
		want string
	}{
		"another role's terminal":          {h, master, "named master"},
		"another project's terminal":       {h, other, "not on project demo's host"},
		"an unlisted terminal":             {h, "nope", "not on project demo's host"},
		"no terminal":                      {h, "", "no terminal"},
		"no host":                          {nil, own, "no host"},
		"an unreadable host":               {failingHost{h}, own, "could not be read"},
		"a host listing another project's": {otherListed{h}, other, "of project other"},
	} {
		err := termhost.CloseOwn(ctx, c.h, "demo", "coder", c.id)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "nothing closed") {
			t.Errorf("%s: %v, want %q and \"nothing closed\"", name, err, c.want)
		}
	}
	if !alive(h, master) || !alive(h, other) {
		t.Fatal("a refused close closed a terminal")
	}
}

type failingHost struct{ *fake.Host }

func (failingHost) List(context.Context, string) ([]termhost.Term, error) {
	return nil, errors.New("connection refused")
}

// otherListed lists project other's terminals whatever the project asked: a
// host that answers for the wrong project is refused on its own record.
type otherListed struct{ *fake.Host }

func (o otherListed) List(ctx context.Context, _ string) ([]termhost.Term, error) {
	return o.Host.List(ctx, "other")
}
