package bus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

// code-intel §10, step 3b: an agent's install ask, the person's yes proven by
// busmon's key as the drain's is.

func TestInstallQID(t *testing.T) {
	a := InstallQID("demo", "laptop", "d1")
	if !strings.HasPrefix(a, "codeintel-") || len(a) != len("codeintel-")+16 || !ValidName(a) || !InstallQuestion(a) {
		t.Fatalf("qid %q: want codeintel-<16 hex>, a valid question id", a)
	}
	for name, other := range map[string]string{
		"another project": InstallQID("demo2", "laptop", "d1"),
		"another host":    InstallQID("demo", "laptop2", "d1"),
		"another digest":  InstallQID("demo", "laptop", "d2"),
		"a shifted field": InstallQID("demo", "lapto", "pd1"),
	} {
		if other == a {
			t.Errorf("%s: same qid %q", name, a)
		}
	}
	if InstallQID("demo", "laptop", "d1") != a {
		t.Error("not deterministic")
	}
	if InstallQuestion(DrainQID("demo", "b", "t")) {
		t.Error("a drain question is an install question")
	}
}

// The ask names each binary, the host and the directory, within the ask's
// limits: a long list ends with how many more.
func TestInstallAskDef(t *testing.T) {
	qid := InstallQID("demo", "laptop", "d1")
	def := InstallAskDef("coder", "laptop", "linux/amd64", "/home/c/.local/share/agentbus/code-intel/1/bin", qid,
		[]string{"gopls v0.24.0 go install golang.org/x/tools/gopls@v0.24.0 (toolchain go1.27.4) sha256 ab12"})
	if err := ValidateAskDef(def); err != nil {
		t.Fatalf("invalid def: %v", err)
	}
	q := def.Questions[0]
	if def.From != "coder" || q.ID != qid || len(q.Options) != 2 || q.Options[0].Label != InstallYes || q.Options[1].Label != InstallNo {
		t.Fatalf("def %+v", def)
	}
	for _, want := range []string{"laptop", "/home/c/.local/share/agentbus/code-intel/1/bin", "gopls v0.24.0", "sha256 ab12"} {
		if !strings.Contains(q.Context+q.Question, want) {
			t.Errorf("the ask lacks %q: %q", want, q.Context)
		}
	}
	var many []string
	for range 200 {
		many = append(many, strings.Repeat("x", 60))
	}
	long := InstallAskDef("coder", "laptop", "linux/amd64", "/d", qid, many)
	if err := ValidateAskDef(long); err != nil || utf8.RuneCountInString(long.Questions[0].Context) > askMaxContext || !strings.Contains(long.Questions[0].Context, "more (agentbus code-intel pins lists them)") {
		t.Fatalf("a long list: %v, %d runes", err, utf8.RuneCountInString(long.Questions[0].Context))
	}
}

// InstallAnswer: none, open, a No, an agent's forged yes (an answer and a
// typed-looking reply, no proof) refused, busmon's yes approved; a proof of
// another question or person is refused; with the ACL off nothing is proven.
func TestInstallAnswer(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	b.SetMergeACLCheck(func(context.Context) error { return nil })
	qid := InstallQID(b.project, "laptop", "d1")
	def := InstallAskDef("coder", "laptop", "linux/amd64", "/d", qid, []string{"gopls"})
	state := func() (string, string) {
		t.Helper()
		id, st, err := b.InstallAnswer(ctx, "coder", qid)
		if err != nil {
			t.Fatalf("InstallAnswer: %v", err)
		}
		return id, st
	}
	if id, st := state(); id != "" || st != "" {
		t.Fatalf("no ask: %q %q", id, st)
	}
	id, _, err := b.Ask(ctx, def, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, st := state(); got != id || st != InstallOpen {
		t.Fatalf("open: %q %q", got, st)
	}
	if _, _, err := b.Answer(ctx, id, qid, "charlie", InstallNo, ""); err != nil {
		t.Fatal(err)
	}
	if got, st := state(); got != id || st != InstallRefused {
		t.Fatalf("a No: %q %q", got, st)
	}
	// Withdrawn whole: nothing is asked any more.
	if w, _, err := b.Ask(ctx, def, ""); err != nil {
		t.Fatal(err)
	} else if err := b.Withdraw(ctx, "coder", w); err != nil {
		t.Fatal(err)
	}
	if got, st := state(); got != "" || st != "" {
		t.Fatalf("withdrawn: %q %q", got, st)
	}
	// The repro of the drain's F1: an agent answers yes under the person's name.
	id2, _, err := b.Ask(ctx, def, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Answer(ctx, id2, qid, "charlie", InstallYes, ""); err != nil {
		t.Fatal(err)
	}
	if _, st, err := b.InstallAnswer(ctx, "coder", qid); err == nil || st == InstallApproved || !strings.Contains(err.Error(), "no proof of the person's yes") {
		t.Fatalf("an agent's answer approved, or not said why: %q %v", st, err)
	}
	// A proof that names another question, or another person, proves nothing.
	for _, f := range []map[string]any{{"qid": "codeintel-0000000000000000", "choice": InstallYes, "by": "charlie"}, {"qid": qid, "choice": InstallYes, "by": "delta"}} {
		b.r.Del(ctx, InstallYesKey(b.project, id2))
		b.r.HSet(ctx, InstallYesKey(b.project, id2), f)
		if _, st, err := b.InstallAnswer(ctx, "coder", qid); err == nil || st == InstallApproved {
			t.Errorf("proof %v approved", f)
		}
	}
	// busmon's yes on a fresh ask: proven.
	id3, _, err := b.Ask(ctx, def, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.TypedInstallApproval(ctx, "charlie", id3, qid, InstallNo); err == nil {
		t.Error("a No written as a proof")
	}
	if _, _, err := b.TypedInstallApproval(ctx, "charlie", id3, DrainQID(b.project, "b", "t"), InstallYes); err == nil {
		t.Error("a proof for no install question")
	}
	if _, _, err := b.TypedInstallApproval(ctx, "charlie", id3, InstallQID(b.project, "other", "d1"), InstallYes); !errors.Is(err, ErrAskRefused) {
		t.Errorf("a proof for a question the ask does not hold: %v", err)
	}
	if n, _ := b.r.Exists(ctx, InstallYesKey(b.project, id3)).Result(); n != 0 {
		t.Fatal("a refused proof wrote the key")
	}
	if _, _, err := b.TypedInstallApproval(ctx, "charlie", id3, qid, InstallYes); err != nil {
		t.Fatal(err)
	}
	if got, st := state(); got != id3 || st != InstallApproved {
		t.Fatalf("busmon's yes: %q %q", got, st)
	}
	// Another agent's ask, the same question: not the caller's.
	if got, st, err := b.InstallAnswer(ctx, "coder2", qid); err != nil || got != "" || st != "" {
		t.Fatalf("another agent: %q %q %v", got, st, err)
	}
	// The ACL off: the yes is not proven, and busmon writes none.
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	if _, _, err := b.InstallAnswer(ctx, "coder", qid); !errors.Is(err, ErrInstallACLOff) {
		t.Fatalf("ACL off, the gate: %v", err)
	}
	id4, _, err := b.Ask(ctx, def, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.TypedInstallApproval(ctx, "charlie", id4, qid, InstallYes); !errors.Is(err, ErrInstallACLOff) {
		t.Fatalf("ACL off, busmon's yes: %v", err)
	}
}

// Under the broker ACL an agent, master, the dispatcher and an observer
// write no install proof, by HSET, by a script or by TypedInstallApproval;
// busmon's yes passes the gate an agent's CLI user reads.
func TestACLInstallYesIsThePersons(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *Bus {
		name := "aclinstallyes-" + role
		args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
		for _, r := range ACLRules(role) {
			args = append(args, r)
		}
		if err := b.r.Do(ctx, args...).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", name) })
		opt, err := redis.ParseURL(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
		if err != nil {
			t.Fatal(err)
		}
		opt.Username, opt.Password = name, "x"
		c := redis.NewClient(opt)
		t.Cleanup(func() { c.Close() })
		x, err := Open(OnRedis(c), p)
		if err != nil {
			t.Fatal(err)
		}
		x.SetMergeACLCheck(func(ctx context.Context) error {
			if who, err := x.r.Do(ctx, "ACL", "WHOAMI").Text(); err != nil || who == "default" {
				return ErrMergeACLOff
			}
			return nil
		})
		return x
	}
	qid := InstallQID(p, "laptop", "d1")
	def := InstallAskDef("coder", "laptop", "linux/amd64", "/d", qid, []string{"gopls"})
	id, _, err := as(ACLAgent).Ask(ctx, def, "")
	if err != nil {
		t.Fatal(err)
	}
	key := InstallYesKey(p, id)
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLObserver} {
		x := as(role)
		if err := x.r.Eval(ctx, "return redis.call('HSET', KEYS[1], 'qid', ARGV[1])", []string{key}, qid).Err(); !noperm(err) {
			t.Errorf("%s writes a proof by a script: %v", role, err)
		}
		if err := x.r.HSet(ctx, key, "qid", qid, "choice", InstallYes, "by", "charlie").Err(); !noperm(err) {
			t.Errorf("%s HSETs a proof: %v", role, err)
		}
	}
	if _, _, err := as(ACLAgent).TypedInstallApproval(ctx, "charlie", id, qid, InstallYes); !noperm(err) {
		t.Fatalf("an agent writes the person's install yes: %v", err)
	}
	if _, st, err := as(ACLAgent).InstallAnswer(ctx, "coder", qid); err != nil || st != InstallOpen {
		t.Fatalf("after the agent's refused yes: %q %v", st, err)
	}
	if _, _, err := as(ACLBusmon).TypedInstallApproval(ctx, "charlie", id, qid, InstallYes); err != nil {
		t.Fatalf("busmon's yes: %v", err)
	}
	if got, st, err := as(ACLAgent).InstallAnswer(ctx, "coder", qid); err != nil || got != id || st != InstallApproved {
		t.Fatalf("busmon's yes, read by the agent: %q %q %v", got, st, err)
	}
}

// The person's yes to an install ask has one writer, busmon's ask page.
func TestOnlyBusmonWritesInstallApprovals(t *testing.T) {
	if got := busmonOnlyCallers(t, "..", "TypedInstallApproval"); len(got) != 0 {
		t.Fatalf("only busmon writes the person's install yes; called from %v", got)
	}
	root := t.TempDir()
	p := filepath.Join(root, "cmd", "agentbus", "codeintelinstall.go")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("package main\nfunc f(b interface{ TypedInstallApproval() }) { b.TypedInstallApproval() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := busmonOnlyCallers(t, root, "TypedInstallApproval"); len(got) != 1 || got[0] != "cmd/agentbus/codeintelinstall.go" {
		t.Fatalf("a planted caller in agentbus: %v", got)
	}
}

// security F1 on code-intel-3b: an install question carries its target
// (host, platform, dir), busmon's input to recompute the question id; only
// an install question has one, each field one printable line.
func TestInstallTargetValidated(t *testing.T) {
	qid := InstallQID("demo", "laptop", "d1")
	def := InstallAskDef("coder", "laptop", "linux/amd64", "/home/c/bin", qid, []string{"gopls"})
	if tg := def.Questions[0].Install; tg == nil || *tg != (InstallTarget{Host: "laptop", Platform: "linux/amd64", Dir: "/home/c/bin"}) {
		t.Fatalf("target %+v", tg)
	}
	if err := ValidateAskDef(def); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*AskQuestion){
		"an install question with no target": func(q *AskQuestion) { q.Install = nil },
		"a target on another question":       func(q *AskQuestion) { q.ID = "q1" },
		"a newline in the dir":               func(q *AskQuestion) { q.Install = &InstallTarget{Host: "h", Platform: "p", Dir: "/d\n/e"} },
		"an escape in the host":              func(q *AskQuestion) { q.Install = &InstallTarget{Host: "h\x1b[2J", Platform: "p", Dir: "/d"} },
		"an empty platform":                  func(q *AskQuestion) { q.Install = &InstallTarget{Host: "h", Platform: " ", Dir: "/d"} },
		"a 201-character dir": func(q *AskQuestion) {
			q.Install = &InstallTarget{Host: "h", Platform: "p", Dir: strings.Repeat("d", 201)}
		},
	} {
		d := InstallAskDef("coder", "laptop", "linux/amd64", "/home/c/bin", qid, []string{"gopls"})
		mod(&d.Questions[0])
		if err := ValidateAskDef(d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
