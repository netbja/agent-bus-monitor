package bus

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
)

// claude-bp §5: a request declares its paths at send; an accept is refused
// while another accepted request of the project declares paths whose literal
// prefixes may overlap, and a check-gated role's first accept is refused at
// board.coder_cap.

// sendPaths sends task to target with paths (nil: none declared).
func sendPaths(t *testing.T, b *Bus, ctx context.Context, task, target string, paths ...string) {
	t.Helper()
	if _, err := b.RequestPaths(ctx, task, "master", target, "do "+task, 0, false, Provenance{Own: "test"}, paths); err != nil {
		t.Fatalf("send %s: %v", task, err)
	}
}

func acceptPaths(b *Bus, ctx context.Context, task, agent string) error {
	return b.AcceptRequestOpts(ctx, task, agent, AcceptOpts{})
}

func TestPathPrefix(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"cmd/busmon/**", "cmd/busmon/"},
		{"bus/requests.go", "bus/requests.go"},
		{"**/*.md", ""},
		{"cmd/busmon/new*.go", "cmd/busmon/new"},
		{"docs/?.md", "docs/"},
		{"plan/[ab].go", "plan/"},
	} {
		if got := PathPrefix(c.in); got != c.want {
			t.Errorf("PathPrefix(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Send records the paths as given and their literal prefixes; a request
// without paths records neither.
func TestRequestPathsRecordsPathsAndPrefixes(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "cmd/busmon/**", "bus/requests.go")
	sendPaths(t, b, ctx, "y", "peer")
	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	x := board["x"].Request
	if !slices.Equal(x.Paths, []string{"cmd/busmon/**", "bus/requests.go"}) || !slices.Equal(x.Prefixes, []string{"cmd/busmon/", "bus/requests.go"}) {
		t.Fatalf("x: paths %q prefixes %q", x.Paths, x.Prefixes)
	}
	if y := board["y"].Request; y.Paths != nil || y.Prefixes != nil {
		t.Fatalf("y without paths: paths %q prefixes %q", y.Paths, y.Prefixes)
	}
	raw, _ := b.r.HGet(ctx, BoardKey(b.project), "y").Result()
	if strings.Contains(raw, "paths") || strings.Contains(raw, "prefixes") {
		t.Fatalf("y's entry carries paths: %s", raw)
	}
}

// A malformed path refuses the send, and nothing is written.
func TestRequestPathsRefusesABadPath(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	for _, bad := range [][]string{{""}, {" "}, {"/etc/passwd"}, {"../x"}, {"a/../b"}, {"a/[b"}, {"a\nb"}, {"a,b"}, {strings.Repeat("a", 201)}, slices.Repeat([]string{"a"}, 33)} {
		if _, err := b.RequestPaths(ctx, "z", "master", "peer", "do z", 0, false, Provenance{Own: "test"}, bad); err == nil {
			t.Errorf("%q: sent", bad)
		}
	}
	board, _ := b.Board(ctx)
	if _, ok := board["z"]; ok {
		t.Fatal("a refused send wrote the board")
	}
}

// Overlapping prefixes: refused, naming the other request and its holder;
// the refused one stays requested.
func TestAcceptRefusesOverlappingPaths(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "cmd/busmon/**")
	sendPaths(t, b, ctx, "y", "other", "docs/a.md", "cmd/busmon/view.go")
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatal(err)
	}
	err := acceptPaths(b, ctx, "y", "other")
	want := "paths overlap peer's accepted request x (cmd/busmon/view.go against cmd/busmon/**): wait for x, or narrow y's paths"
	if !errors.Is(err, ErrRequestRefused) || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	if s := stateOf(t, b, ctx, "y"); s != "requested" {
		t.Fatalf("y is %s after the refusal", s)
	}
}

// The same agent's own other accepted request counts too.
func TestAcceptRefusesOverlapWithTheAgentsOwn(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "bus/requests.go")
	sendPaths(t, b, ctx, "y", "peer", "bus/requests.go")
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "y", "peer"); !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "peer's accepted request x") {
		t.Fatalf("own overlap: %v", err)
	}
}

func TestAcceptPassesDisjointPaths(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "cmd/busmon/**")
	sendPaths(t, b, ctx, "y", "other", "bus/requests.go", "cmd/agentbus/requests.go")
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "y", "other"); err != nil {
		t.Fatalf("disjoint: %v", err)
	}
}

// The empty prefix (**/*.md) overlaps any declared paths, both ways.
func TestAcceptEmptyPrefixOverlapsAll(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "**/*.md")
	sendPaths(t, b, ctx, "y", "other", "bus/requests.go")
	sendPaths(t, b, ctx, "z", "third", "**")
	if err := acceptPaths(b, ctx, "y", "other"); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "x", "peer"); !errors.Is(err, ErrRequestRefused) {
		t.Fatalf("empty prefix accepted beside y: %v", err)
	}
	if _, err := b.CompleteRequest(ctx, "y", "other", "done"); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatalf("x alone: %v", err)
	}
	if err := acceptPaths(b, ctx, "z", "third"); !errors.Is(err, ErrRequestRefused) {
		t.Fatalf("** accepted beside **/*.md: %v", err)
	}
}

// No paths declared overlaps nothing: today's behaviour, both ways.
func TestAcceptWithoutPathsOverlapsNothing(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "**")
	sendPaths(t, b, ctx, "y", "other")
	if err := acceptPaths(b, ctx, "y", "other"); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatalf("x beside a request without paths: %v", err)
	}
	// A request older than the rule: no paths field at all.
	if _, err := b.Request(ctx, "w", "master", "fourth", "", "do w", 0); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "w", "fourth"); err != nil {
		t.Fatalf("w without paths: %v", err)
	}
}

// Only accepted requests count (§5: "another accepted request"); and a
// resume is never refused, even when an overlapping request was accepted
// meanwhile.
func TestAcceptOverlapOnlyAcceptedAndResumeNeverRefused(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	sendPaths(t, b, ctx, "x", "peer", "bus/**")
	sendPaths(t, b, ctx, "y", "other", "bus/requests.go")
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatal(err)
	}
	if err := b.ReviewRequest(ctx, "x", "peer", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := acceptPaths(b, ctx, "y", "other"); err != nil {
		t.Fatalf("x in review is not accepted: %v", err)
	}
	if err := acceptPaths(b, ctx, "x", "peer"); err != nil {
		t.Fatalf("resume refused: %v", err)
	}
}

// The check and the write are one script: two overlapping first accepts at
// once, exactly one passes.
func TestAcceptOverlapConcurrent(t *testing.T) {
	for range 10 {
		b := dialTest(t)
		ctx := context.Background()
		sendPaths(t, b, ctx, "x", "peer", "cmd/busmon/**")
		sendPaths(t, b, ctx, "y", "other", "cmd/busmon/keys.go")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, c := range [][2]string{{"x", "peer"}, {"y", "other"}} {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = acceptPaths(b, ctx, c[0], c[1]) }()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("both or neither passed: %v, %v", errs[0], errs[1])
		}
	}
}

// capWorld: four requests for gated roles and one for a role that is not.
func capWorld(t *testing.T) (*Bus, context.Context) {
	t.Helper()
	b := dialTest(t)
	ctx := context.Background()
	for _, r := range [][2]string{{"a", "coder"}, {"b", "coder"}, {"c", "coder2"}, {"d", "coder2"}, {"e", "architect"}, {"f", "architect"}} {
		sendPaths(t, b, ctx, r[0], r[1])
	}
	return b, ctx
}

var gated = AcceptOpts{CoderCap: 3, Gated: []string{"coder", "coder2"}}

// The 4th gated first accept is refused at 3, naming the three; a role that
// is not gated is neither counted nor refused.
func TestCoderCapRefusesTheFourth(t *testing.T) {
	b, ctx := capWorld(t)
	for _, r := range [][2]string{{"e", "architect"}, {"a", "coder"}, {"c", "coder2"}, {"b", "coder"}, {"f", "architect"}} {
		if err := b.AcceptRequestOpts(ctx, r[0], r[1], gated); err != nil {
			t.Fatalf("%s: %v", r[0], err)
		}
	}
	err := b.AcceptRequestOpts(ctx, "d", "coder2", gated)
	want := "coder cap reached (3 of 3 accepted by check-gated roles: a (coder), b (coder), c (coder2)): finish one, or mark it review (agentbus request review <task>) or blocked; then accept d"
	if !errors.Is(err, ErrRequestRefused) || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	if s := stateOf(t, b, ctx, "d"); s != "requested" {
		t.Fatalf("d is %s after the refusal", s)
	}
	if err := b.AcceptRequestOpts(ctx, "d", "coder2", AcceptOpts{CoderCap: 4, Gated: gated.Gated}); err != nil {
		t.Fatalf("cap 4: %v", err)
	}
}

func TestCoderCapZeroIsNoCap(t *testing.T) {
	b, ctx := capWorld(t)
	for _, r := range [][2]string{{"a", "coder"}, {"b", "coder"}, {"c", "coder2"}, {"d", "coder2"}} {
		if err := b.AcceptRequestOpts(ctx, r[0], r[1], AcceptOpts{Gated: gated.Gated}); err != nil {
			t.Fatalf("%s: %v", r[0], err)
		}
	}
}

// The person's high priority passes the cap, as it passes the WIP limit;
// a resume is never refused.
func TestCoderCapHighPriorityAndResume(t *testing.T) {
	b, ctx := capWorld(t)
	for _, r := range [][2]string{{"a", "coder"}, {"b", "coder"}, {"c", "coder2"}} {
		if err := b.AcceptRequestOpts(ctx, r[0], r[1], gated); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.ReviewRequest(ctx, "a", "coder", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetRequestPriority(ctx, "d", PriorityHigh, "person"); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequestOpts(ctx, "d", "coder2", gated); err != nil { // 2 of 3 now: passes anyway
		t.Fatal(err)
	}
	if err := b.AcceptRequestOpts(ctx, "a", "coder", gated); err != nil {
		t.Fatalf("resume at 3 of 3: %v", err)
	}
	sendPaths(t, b, ctx, "g", "coder")
	if err := b.AcceptRequestOpts(ctx, "g", "coder", gated); !errors.Is(err, ErrRequestRefused) {
		t.Fatalf("g at 4 of 3: %v", err)
	}
	if _, err := b.SetRequestPriority(ctx, "g", PriorityHigh, "person"); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequestOpts(ctx, "g", "coder", gated); err != nil {
		t.Fatalf("the person's high at 4 of 3: %v", err)
	}
}

// The cap is read in the script that writes: two gated first accepts at
// cap-1 at once, exactly one passes.
func TestCoderCapConcurrent(t *testing.T) {
	for range 10 {
		b, ctx := capWorld(t)
		for _, r := range [][2]string{{"a", "coder"}, {"c", "coder2"}} {
			if err := b.AcceptRequestOpts(ctx, r[0], r[1], gated); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, r := range [][2]string{{"b", "coder"}, {"d", "coder2"}} {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = b.AcceptRequestOpts(ctx, r[0], r[1], gated) }()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("both or neither passed: %v, %v", errs[0], errs[1])
		}
	}
}

// A malformed gated name or a negative cap is refused before the script.
func TestAcceptOptsValidated(t *testing.T) {
	b, ctx := capWorld(t)
	for _, o := range []AcceptOpts{{CoderCap: -1}, {CoderCap: 3, Gated: []string{"Bad Name"}}, {Limit: -1}} {
		if err := b.AcceptRequestOpts(ctx, "a", "coder", o); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	if s := stateOf(t, b, ctx, "a"); s != "requested" {
		t.Fatalf("a is %s", s)
	}
}

// reviewer-codex r1 F1: a board entry the script cannot decode is unknown,
// never "not accepted": the cap and the paths checks refuse the accept,
// naming it; an accept neither check applies to passes as before.
func TestAcceptRefusesOnAnUndecodableEntry(t *testing.T) {
	b, ctx := capWorld(t)
	sendPaths(t, b, ctx, "x", "coder", "bus/**")
	if err := b.r.HSet(ctx, BoardKey(b.project), "junk", "{not json").Err(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		task, agent string
		o           AcceptOpts
		want        string
	}{
		{"a", "coder", gated, "board entry junk unreadable: cannot count the coder cap; repair or drop it (agentbus board drop junk), then accept a"},
		{"x", "coder", AcceptOpts{}, "board entry junk unreadable: cannot judge x's paths; repair or drop it (agentbus board drop junk), then accept x"},
	} {
		err := b.AcceptRequestOpts(ctx, c.task, c.agent, c.o)
		if !errors.Is(err, ErrRequestRefused) || err.Error() != c.want {
			t.Errorf("%s: got %v, want %q", c.task, err, c.want)
		}
		if s := stateOf(t, b, ctx, c.task); s != "requested" {
			t.Errorf("%s is %s after the refusal", c.task, s)
		}
	}
	// Neither check applies: no paths, and an ungated accepter or no cap.
	if err := b.AcceptRequestOpts(ctx, "e", "architect", gated); err != nil {
		t.Fatalf("ungated, no paths: %v", err)
	}
	if err := b.AcceptRequestOpts(ctx, "b", "coder", AcceptOpts{}); err != nil {
		t.Fatalf("no cap, no paths: %v", err)
	}
}
