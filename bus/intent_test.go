package bus

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// The intent field (status-summary §4.3): absent is "", note and question
// are themselves, any other value present (a typo, a future value, empty)
// is unknown, never "no intent". Context is kept only when it is
// <kind>:<id>; draft_by only when it is a name.
func TestParseEntryIntent(t *testing.T) {
	for _, c := range []struct {
		fields map[string]string
		want   string
	}{
		{map[string]string{}, ""},
		{map[string]string{"intent": "note"}, IntentNote},
		{map[string]string{"intent": "question"}, IntentQuestion},
		{map[string]string{"intent": "question_typo"}, IntentUnknown},
		{map[string]string{"intent": ""}, IntentUnknown},
		{map[string]string{"intent": "Note"}, IntentUnknown},
	} {
		if got := ParseEntry("p:cmd", "1-0", c.fields).Intent; got != c.want {
			t.Errorf("%v: %q, want %q", c.fields, got, c.want)
		}
	}
	for ctx, want := range map[string]string{
		"pr:841": "pr:841", "board:concierge-amend": "board:concierge-amend", "ask:1795808071208-0": "ask:1795808071208-0",
		"": "", "pr": "", ":841": "", "pr:": "", "PR:841": "", "pr:84 1": "", "pr:841\n": "", "pr:a:b": "",
	} {
		if got := ParseEntry("p:cmd", "1-0", map[string]string{"context": ctx}).Context; got != want {
			t.Errorf("context %q: %q, want %q", ctx, got, want)
		}
	}
	for by, want := range map[string]string{"master": "master", "": "", "Not A Name": ""} {
		if got := ParseEntry("p:cmd", "1-0", map[string]string{"draft_by": by}).DraftBy; got != want {
			t.Errorf("draft_by %q: %q", by, got)
		}
	}
}

// Actionable is true only for a typed entry with no intent field at all.
func TestActionable(t *testing.T) {
	for _, c := range []struct {
		fields map[string]string
		want   bool
	}{
		{map[string]string{"typed": "yes"}, true},
		{map[string]string{"typed": "yes", "human": "yes"}, true},
		{map[string]string{}, false},
		{map[string]string{"human": "yes"}, false},
		{map[string]string{"typed": "yes", "intent": "note"}, false},
		{map[string]string{"typed": "yes", "intent": "question"}, false},
		{map[string]string{"typed": "yes", "intent": "question_typo"}, false},
		{map[string]string{"typed": "yes", "intent": ""}, false},
	} {
		if got := ParseEntry("p:cmd", "1-0", c.fields).Actionable(); got != c.want {
			t.Errorf("%v: %v", c.fields, got)
		}
	}
}

// TypedCmdIntent: a question is a typed directive with intent=question; a
// note is typed, intent=note and wake=no; the context rides along; a bad
// intent or context writes nothing.
func TestTypedCmdIntent(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	read := func(id string) map[string]any {
		t.Helper()
		xs, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), id, id).Result()
		if err != nil || len(xs) != 1 {
			t.Fatalf("%s: %v %v", id, xs, err)
		}
		return xs[0].Values
	}
	q, err := b.TypedCmdIntent(ctx, "charlie", "master", "is it done?", IntentQuestion, "pr:841")
	if err != nil {
		t.Fatal(err)
	}
	f := read(q)
	if f["type"] != CmdDirective || f["typed"] != "yes" || f["human"] != "yes" || f["intent"] != "question" || f["context"] != "pr:841" || f["wake"] != nil {
		t.Fatalf("question: %v", f)
	}
	n, err := b.TypedCmdIntent(ctx, "charlie", "master", "fyi", IntentNote, "")
	if err != nil {
		t.Fatal(err)
	}
	f = read(n)
	if f["typed"] != "yes" || f["intent"] != "note" || f["wake"] != "no" || f["context"] != nil {
		t.Fatalf("note: %v", f)
	}
	d, err := b.TypedCmdIntent(ctx, "charlie", "master", "do it", "", "board:x")
	if err != nil {
		t.Fatal(err)
	}
	if f = read(d); f["intent"] != nil || f["context"] != "board:x" || f["typed"] != "yes" {
		t.Fatalf("directive: %v", f)
	}
	before, _ := b.r.XLen(ctx, StreamKey(b.project, "cmd")).Result()
	for _, bad := range [][2]string{{IntentUnknown, ""}, {"order", ""}, {"", "PR 841"}} {
		if _, err := b.TypedCmdIntent(ctx, "charlie", "master", "x", bad[0], bad[1]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if after, _ := b.r.XLen(ctx, StreamKey(b.project, "cmd")).Result(); after != before {
		t.Fatal("a refused send wrote")
	}
}

// TypedApproval refuses a typed reply that carries an intent, any value,
// an empty one included: only an Actionable entry approves.
func TestTypedApprovalRefusesAnIntent(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	for _, intent := range []string{"note", "question", "question_typo", ""} {
		id, _, err := b.Ask(ctx, AskDef{From: "master", Title: "Check", Questions: []AskQuestion{
			{ID: "check-1", Header: "Check", Question: "Does it pass?", Options: []AskOption{{Label: "passes"}, {Label: "fails"}}}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		f := map[string]any{"from": "charlie", "target": "master", "type": "reply", "ref": id, "command": "passes",
			"text_complete": "yes", "typed": "yes", "human": "yes", "qid": "check-1", "said": "passes", "intent": intent}
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: f}).Err(); err != nil {
			t.Fatal(err)
		}
		b.r.HDel(ctx, AsksKey(b.project), id, id+"|q", id+"|s") // the record gone: the entry alone decides
		if _, err := b.TypedApproval(ctx, id, "check-1", "passes"); err == nil {
			t.Errorf("intent %q: approved", intent)
		}
		delete(f, "intent")
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: f}).Err(); err != nil {
			t.Fatal(err)
		}
		if _, err := b.TypedApproval(ctx, id, "check-1", "passes"); err != nil {
			t.Errorf("intent %q, then a plain typed reply: %v", intent, err)
		}
	}
}

// No authority check reads Typed except through Actionable (status-summary
// §4.3): every non-test reader of .Typed is listed here with why it is not
// one (display, counting, the person's words). A new reader, or one more
// in a listed file, fails until it is reviewed: an authority check calls
// Actionable instead.
func TestTypedReadOnlyThroughActionable(t *testing.T) {
	allowed := map[string]int{
		"bus/intent.go":                       1, // Actionable itself
		"bus/stream.go":                       1, // the parse
		"bus/audit.go":                        3, // the audit line's own typed column (a string), written and validated twice
		"cmd/agentbus/subscribe.go":           1, // the subscribe JSON carries it
		"cmd/busmon/audit_page.go":            1, // display
		"cmd/busmon/tea_foryou.go":            1, // answeredByFollow: the person's typed directive to a report's sender, or chat reply on its message, closes its For you item and reminder; grants nothing
		"health/answerguard.go":               1, // counts a person's directive unanswered; grants nothing
		"internal/dispatchsvc/answerguard.go": 1, // copies it to the answer guard
		"personmem/source.go":                 1, // the person's words (person-memory §4.3.1)
		"personmem/store.go":                  1, // a quote must be the person's typed words, not an approval
	}
	re := regexp.MustCompile(`\.Typed\b`)
	found := map[string]int{}
	root := ".."
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".worktrees" || d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".release") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if n := len(re.FindAllIndex(b, -1)); n > 0 {
			rel, _ := filepath.Rel(root, p)
			found[filepath.ToSlash(rel)] = n
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for f, n := range found {
		if n > allowed[f] {
			t.Errorf("%s reads .Typed %d times (%d reviewed): an authority check must call Actionable", f, n, allowed[f])
		}
	}
	if found["bus/intent.go"] == 0 {
		t.Fatal("the walk found nothing: wrong root")
	}
}

// TypedReplyIntent is the chat's answer to the agent's newest message
// (busmon-future §8.3): a reply with the entry's id as ref, typed by the
// person, with the mode and the chip as TypedCmdIntent writes them. A ref
// that is no stream id, or a bad mode or chip, writes nothing.
func TestTypedReplyIntent(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	id, err := b.TypedReplyIntent(ctx, "charlie", "master", "yes, the 60", "1797369753533-0", "", "")
	if err != nil {
		t.Fatal(err)
	}
	xs, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), id, id).Result()
	if err != nil || len(xs) != 1 {
		t.Fatalf("%s: %v %v", id, xs, err)
	}
	f := xs[0].Values
	if f["type"] != CmdReply || f["ref"] != "1797369753533-0" || f["typed"] != "yes" || f["human"] != "yes" ||
		f["target"] != "master" || f["from"] != "charlie" || f["command"] != "yes, the 60" || f["intent"] != nil || f["qid"] != nil {
		t.Fatalf("reply: %v", f)
	}
	n, err := b.TypedReplyIntent(ctx, "charlie", "master", "fyi", "1797369753533-0", IntentNote, "pr:841")
	if err != nil {
		t.Fatal(err)
	}
	xs, _ = b.r.XRange(ctx, StreamKey(b.project, "cmd"), n, n).Result()
	if f = xs[0].Values; f["type"] != CmdReply || f["intent"] != "note" || f["wake"] != "no" || f["context"] != "pr:841" {
		t.Fatalf("note reply: %v", f)
	}
	before, _ := b.r.XLen(ctx, StreamKey(b.project, "cmd")).Result()
	for _, bad := range [][3]string{{"", "", ""}, {"ask:1-0", "", ""}, {"1-0 x", "", ""}, {"1-0", "order", ""}, {"1-0", "", "PR 841"}} {
		if _, err := b.TypedReplyIntent(ctx, "charlie", "master", "x", bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if after, _ := b.r.XLen(ctx, StreamKey(b.project, "cmd")).Result(); after != before {
		t.Fatal("a refused reply wrote")
	}
}
