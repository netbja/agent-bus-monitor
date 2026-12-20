package mission

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// claude-bp §5: request accept judges two requests' paths by their literal
// prefixes only (bus.PathPrefix, in the accept script). Over every pair of a
// pattern pool and a tree, that judgement is never "no overlap" where
// Overlap says overlap, and it is Overlap's prefix half exactly.
func TestAcceptOverlapNeverLooserThanOverlap(t *testing.T) {
	testredis.Configure(t)
	r, err := bus.Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	b, err := bus.Open(r, "t"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool := [][]string{
		{"cmd/busmon/**"}, {"cmd/busmon/new*.go"}, {"cmd/busmon/view.go"}, {"cmd/bus*"},
		{"cmd/a/*"}, {"cmd/b/*"}, {"*.md"}, {"README*"}, {"**/*.md"}, {"bus/requests.go"},
		{"bus/requests_test.go"}, {"docs/[ab].md"}, {"docs/?.md"}, {"docs/a.md", "cmd/b/*"},
	}
	tree := []string{"README.md", "cmd/busmon/view.go", "cmd/busmon/newx.go", "cmd/a/x", "docs/a.md", "bus/requests.go"}
	n := 0
	for _, a := range pool {
		for _, c := range pool {
			n++
			ta, tc := fmt.Sprintf("a%d", n), fmt.Sprintf("c%d", n)
			for _, s := range []struct {
				task, target string
				paths        []string
			}{{ta, "peer", a}, {tc, "other", c}} {
				if _, err := b.RequestPaths(ctx, s.task, "master", s.target, "do", 0, false, bus.Provenance{Own: "test"}, s.paths); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.AcceptRequestOpts(ctx, ta, "peer", bus.AcceptOpts{}); err != nil {
				t.Fatal(err)
			}
			err := b.AcceptRequestOpts(ctx, tc, "other", bus.AcceptOpts{})
			refused := errors.Is(err, bus.ErrRequestRefused) && strings.HasPrefix(err.Error(), "paths overlap ")
			if err != nil && !refused {
				t.Fatalf("%q / %q: %v", a, c, err)
			}
			if Overlap(a, c, tree) && !refused {
				t.Errorf("%q / %q: Overlap says overlap, accept passed", a, c)
			}
			if refused != Overlap(a, c, nil) {
				t.Errorf("%q / %q: accept refused %v, Overlap's prefix half %v", a, c, refused, Overlap(a, c, nil))
			}
			for _, task := range []string{ta, tc} { // done: no longer accepted
				if _, err := b.CompleteRequest(ctx, task, "master", "done"); err != nil && !errors.Is(err, bus.ErrRequestRefused) {
					t.Fatal(err)
				}
				if _, err := b.CompleteRequest(ctx, task, map[string]string{ta: "peer", tc: "other"}[task], "done"); err != nil && !errors.Is(err, bus.ErrRequestRefused) {
					t.Fatal(err)
				}
			}
		}
	}
}
