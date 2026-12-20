package bus

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

func provenanceOf(t *testing.T, b *Bus, task string) (string, string) {
	t.Helper()
	board, err := b.Board(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := board[task].Request
	if r == nil {
		t.Fatalf("%s: no request", task)
	}
	return r.Provenance, r.Reason
}

// status-summary §4.3: every request names where it comes from. --ref to a
// directive passes and is recorded ref:<id>, the request threaded on it;
// --ref to a question, a note or any entry with an intent (an unknown one,
// an empty one) is refused, and so is a reply whose thread's root has one;
// an id that is not an entry is refused, never read as "no intent".
func TestRequestFromRef(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	d, err := b.TypedCmd(ctx, "charlie", "master", "build the parser")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.RequestFrom(ctx, "t1", "master", "coder", "do it", 0, false, Provenance{Ref: d}); err != nil {
		t.Fatal(err)
	}
	if p, r := provenanceOf(t, b, "t1"); p != "ref:"+d || r != "" {
		t.Fatalf("%q %q", p, r)
	}
	board, _ := b.Board(ctx)
	if board["t1"].Request.Thread != d {
		t.Fatalf("not threaded on its ref: %q", board["t1"].Request.Thread)
	}

	q, _ := b.TypedCmdIntent(ctx, "charlie", "master", "is it done?", IntentQuestion, "")
	n, _ := b.TypedCmdIntent(ctx, "charlie", "master", "fyi", IntentNote, "")
	raw := func(fields map[string]any) string {
		t.Helper()
		f := map[string]any{"from": "charlie", "target": "master", "type": "directive", "command": "x", "text_complete": "yes", "human": "yes", "typed": "yes"}
		for k, v := range fields {
			f[k] = v
		}
		id, err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: f}).Result()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	typo := raw(map[string]any{"intent": "question_typo"})
	empty := raw(map[string]any{"intent": ""})
	reply := raw(map[string]any{"from": "master", "target": "charlie", "type": "reply", "ref": q, "human": "", "typed": ""})
	for name, c := range map[string]struct{ id, want string }{
		"question":       {q, q + " is a question from the person: it starts no tracked work; ask the person for a directive"},
		"note":           {n, n + " is a note from the person: it starts no tracked work; ask the person for a directive"},
		"unknown intent": {typo, typo + " carries an intent from the person: it starts no tracked work; ask the person for a directive"},
		"empty intent":   {empty, empty + " carries an intent from the person: it starts no tracked work; ask the person for a directive"},
		"thread root":    {reply, q + " is a question from the person: it starts no tracked work; ask the person for a directive"},
		"no such entry":  {"1-0", "1-0 cannot be read: give a directive's id, --plan, or --own"},
		"not an id":      {"thread", "thread cannot be read: give a directive's id, --plan, or --own"},
	} {
		_, err := b.RequestFrom(ctx, "t-"+strings.ReplaceAll(name, " ", "-"), "master", "coder", "x", 0, false, Provenance{Ref: c.id})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if board, _ := b.Board(ctx); len(board) != 1 {
		t.Fatalf("a refused request was written: %v", board)
	}
}

// The archive reads what the stream no longer holds, through the same
// check: an archived directive passes, an archived question is refused; an
// archive that fails is an error, never a pass.
func TestRequestFromRefArchive(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	arch := map[string]Event{
		"5-0": {ID: "5-0", Kind: "cmd", Type: "directive", From: "charlie", Typed: true},
		"6-0": {ID: "6-0", Kind: "cmd", Type: "directive", From: "charlie", Typed: true, Intent: IntentQuestion},
		"7-0": {ID: "7-0", Kind: "cmd", Type: "reply", From: "master", Ref: "6-0"},
	}
	b.SetEntryArchive(func(_ context.Context, id string) (Event, bool, error) { e, ok := arch[id]; return e, ok, nil })
	if _, err := b.RequestFrom(ctx, "a1", "master", "coder", "x", 0, false, Provenance{Ref: "5-0"}); err != nil {
		t.Fatalf("archived directive: %v", err)
	}
	for _, id := range []string{"6-0", "7-0"} {
		if _, err := b.RequestFrom(ctx, "a-"+id[:1], "master", "coder", "x", 0, false, Provenance{Ref: id}); err == nil || !strings.HasPrefix(err.Error(), "6-0 is a question") {
			t.Errorf("%s: %v", id, err)
		}
	}
	b.SetEntryArchive(func(context.Context, string) (Event, bool, error) { return Event{}, false, errors.New("disk") })
	if _, err := b.RequestFrom(ctx, "a3", "master", "coder", "x", 0, false, Provenance{Ref: "5-0"}); err == nil || !strings.Contains(err.Error(), "disk") {
		t.Fatalf("a failed archive read: %v", err)
	}
}

// --plan names a task of the loaded plan; no plan, or a task not in it, is
// refused. --own needs a one-line reason, recorded and shown. Exactly one
// of the three.
func TestRequestFromPlanAndOwn(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.RequestFrom(ctx, "p1", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err == nil || err.Error() != "no plan is loaded: --plan names a task of the person's adopted plan" {
		t.Fatalf("no plan: %v", err)
	}
	b.Status(ctx, "master", "idle", "x", AgentIdent{}) // LoadPlan wants the project on the broker
	if err := b.LoadPlan(ctx, "p.json", "c1", []byte(`{"tasks":[{"id":"parser"}]}`), []string{"parser"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RequestFrom(ctx, "p1", "master", "coder", "x", 0, false, Provenance{Plan: "lexer"}); err == nil || err.Error() != "lexer is not a task of the loaded plan" {
		t.Fatalf("not in the plan: %v", err)
	}
	if _, err := b.RequestFrom(ctx, "p1", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := provenanceOf(t, b, "p1"); p != "plan:parser" {
		t.Fatalf("plan: %q", p)
	}
	if _, err := b.RequestFrom(ctx, "o1", "master", "coder", "x", 0, false, Provenance{Own: "flaky test"}); err != nil {
		t.Fatal(err)
	}
	if p, r := provenanceOf(t, b, "o1"); p != "own" || r != "flaky test" {
		t.Fatalf("own: %q %q", p, r)
	}
	if _, err := b.RequestFrom(ctx, "x0", "master", "coder", "x", 0, false, Provenance{}); err == nil || !strings.HasPrefix(err.Error(), "a request names exactly one source") {
		t.Fatalf("none: %v", err)
	}
	for name, p := range map[string]Provenance{
		"two":             {Ref: "1-0", Own: "x"},
		"own blank":       {Own: "   "},
		"own two lines":   {Own: "a\nb"},
		"own too long":    {Own: strings.Repeat("x", OwnReasonMax+1)},
		"plan not a name": {Plan: "Not A Name"},
	} {
		if _, err := b.RequestFrom(ctx, "x1", "master", "coder", "x", 0, false, p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if board, _ := b.Board(ctx); len(board) != 2 {
		t.Fatalf("a refused request was written: %v", board)
	}
}

// A task's work is one request (plan-lifecycle §A1): a second --plan
// request for a task is refused while one is open, naming it; once that one
// is done, a new one is a rework and is sent.
func TestRequestFromPlanOneOpenRequest(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	b.Status(ctx, "master", "idle", "x", AgentIdent{})
	if err := b.LoadPlan(ctx, "p.json", "c1", []byte(`{"tasks":[{"id":"parser"},{"id":"lexer"}]}`), []string{"parser", "lexer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RequestFrom(ctx, "parser-1", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err != nil {
		t.Fatal(err)
	}
	want := "parser has request parser-1 open: add a step to it (request step), or close it first"
	if _, err := b.RequestFrom(ctx, "parser-2", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err == nil || err.Error() != want {
		t.Fatalf("a second while one is open: %v", err)
	}
	if _, err := b.RequestFrom(ctx, "lexer-1", "master", "coder", "x", 0, false, Provenance{Plan: "lexer"}); err != nil {
		t.Fatalf("another task's: %v", err)
	}
	if err := b.AcceptRequest(ctx, "parser-1", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RequestFrom(ctx, "parser-2", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err == nil || err.Error() != want {
		t.Fatalf("a second while one is accepted: %v", err)
	}
	if _, err := b.CompleteRequest(ctx, "parser-1", "coder", "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RequestFrom(ctx, "parser-2", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err != nil {
		t.Fatalf("the rework, the first done: %v", err)
	}
}

// The refusal is the publish script's, beside its write (reviewer-codex): a
// send that passed every check before it is still refused there.
func TestPlanOneOpenRequestIsAtomic(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	b.Status(ctx, "master", "idle", "x", AgentIdent{})
	if err := b.LoadPlan(ctx, "p.json", "c1", []byte(`{"tasks":[{"id":"parser"}]}`), []string{"parser"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RequestFrom(ctx, "parser-1", "master", "coder", "x", 0, false, Provenance{Plan: "parser"}); err != nil {
		t.Fatal(err)
	}
	_, err := b.requestProv(ctx, "parser-2", "master", "coder", "", "x", 0, false, "", false, "plan:parser", "", nil)
	if err == nil || err.Error() != "parser has request parser-1 open: add a step to it (request step), or close it first" {
		t.Fatalf("the script let it through: %v", err)
	}
	if board, _ := b.Board(ctx); len(board) != 1 {
		t.Fatalf("written anyway: %v", board)
	}
}
