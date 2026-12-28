package cli

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// §10, be8: an entry that asks for an act ends with the command that does it.

const be8 = "cliBe8"

// next is the one next line of ls, without its word; "" when there is none.
func next(t *testing.T, ls []string) string {
	t.Helper()
	got := starting(ls, "next:")
	if len(got) > 1 {
		t.Fatalf("%d next lines, want one at most:\n%s", len(got), strings.Join(ls, "\n"))
	}
	if len(got) == 0 {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(got[0], "next:"))
}

// Run unread, a verdict's line records nothing; its words filled in, it is the
// verdict asked for, on that subject, ref and head.
func TestBe8AChallengesNextIsItsVerdict(t *testing.T) {
	w := NewWorld(t, be8)
	base, head := w.Checkout(doc)
	w.Typed(base, head, "why it matters")
	got := w.drained("foureyes")
	line := next(t, got)
	if want := `agentbus verdict --as foureyes --subject parser --ref r1 --head ` + head + ` bob DECISION "WHY"`; line != want {
		t.Fatalf("next is\n%s\nwant\n%s", line, want)
	}
	header, _ := w.shown(strings.Fields(got[0])[0])
	if l := next(t, header); l != line {
		t.Errorf("show's next is %q, drain's %q", l, line)
	}
	const decisions = "DECISION is approve, reject (with --finding) or inconclusive"
	if len(starting(got, decisions)) != 1 {
		t.Errorf("drain does not say what DECISION is:\n%s", strings.Join(got, "\n"))
	}
	for _, unread := range []string{line, strings.Replace(line, "DECISION", "approve", 1), strings.Replace(line, "WHY", "read", 1)} {
		if r := w.Sh("foureyes", unread); r.Code == 0 || w.Written("verdicts") != 0 || !w.Gated("foureyes") {
			t.Fatalf("%s: exit %d, %d verdicts; want a refusal and nothing written\n%s%s", unread, r.Code, w.Written("verdicts"), r.Out, r.Err)
		}
	}
	if r := w.Sh("foureyes", strings.NewReplacer("DECISION", "approve", "WHY", "read whole").Replace(line)); r.Code != 0 {
		t.Fatalf("%s: exit %d\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
	vs, err := w.Bus().Verdicts(context.Background(), "parser")
	if err != nil || len(vs) != 1 {
		t.Fatalf("the verdicts are %v (%v)", vs, err)
	}
	if v := vs[0]; v.Reviewer != "foureyes" || v.Author != "bob" || v.Head != head || v.Decision != "approve" || v.Message != "read whole" {
		t.Errorf("the verdict is %+v", v)
	}
	if w.Gated("foureyes") {
		t.Error("the gate is still open")
	}
}

func TestBe8ARequestsNextAcceptsIt(t *testing.T) {
	w := NewWorld(t, be8)
	w.Send()
	state := func() string {
		t.Helper()
		m, err := w.Bus().Board(context.Background())
		if err != nil || m["parser"].Request == nil || m["parser"].Owner != "bob" {
			t.Fatalf("the board is %+v (%v)", m, err)
		}
		return m["parser"].State
	}
	line := next(t, w.drained("bob"))
	if line != "agentbus request accept parser" {
		t.Fatalf("next is %q", line)
	}
	if got := state(); got != "requested" {
		t.Fatalf("setup: the request is %q before its next is run", got)
	}
	if r := w.Sh("bob", line); r.Code != 0 {
		t.Fatalf("%s: exit %d\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
	if got := state(); got != "accepted" {
		t.Errorf("the request is %q after its next, want accepted", got)
	}
}

// A person's question is answered by a reply to that entry.
func TestBe8AQuestionsNextIsItsReply(t *testing.T) {
	w := NewWorld(t, be8)
	id, err := w.Bus().TypedCmdIntent(context.Background(), "pat", "zoe", "why so slow?", bus.IntentQuestion, "")
	if err != nil {
		t.Fatal(err)
	}
	line := next(t, w.drained("zoe"))
	if want := `agentbus reply --ref ` + id + ` pat "ANSWER"`; line != want {
		t.Fatalf("next is\n%s\nwant\n%s", line, want)
	}
	n := w.Written("cmd")
	if r := w.Sh("zoe", line); r.Code == 0 || w.Written("cmd") != n {
		t.Errorf("%s: exit %d: run unread, it sent something\n%s%s", line, r.Code, r.Out, r.Err)
	}
	if r := w.Sh("zoe", strings.Replace(line, "ANSWER", "the disk is full", 1)); r.Code != 0 || w.last("cmd") != "the disk is full" {
		t.Errorf("%s: exit %d, the last entry says %q\n%s%s", r.Line, r.Code, w.last("cmd"), r.Out, r.Err)
	}
}

// The line names the project when the drain was given it, as the wake line does.
func TestBe8TheNextNamesTheProjectGiven(t *testing.T) {
	w := NewWorld(t, be8)
	w.Send()
	if got, want := next(t, w.drained("bob", "--project", w.Project)), "agentbus --project "+w.Project+" request accept parser"; got != want {
		t.Errorf("next is %q, want %q", got, want)
	}
}

// Nothing to do, or no longer: no line in a drain, and "none" in show, so that
// a header always has one.
func TestBe8NoNext(t *testing.T) {
	w := NewWorld(t, be8)
	check := func(name, agent string) {
		t.Helper()
		got := w.drained(agent)
		if l := next(t, got); l != "" {
			t.Errorf("%s: drain's next is %q", name, l)
		}
		if header, _ := w.shown(strings.Fields(got[0])[0]); next(t, header) != "none" {
			t.Errorf("%s: show's header is\n%s", name, strings.Join(header, "\n"))
		}
	}
	w.Must("bob", "cmd", "zoe", "a plain directive")
	check("a directive", "zoe")
	w.Must("bob", "challenge", "foureyes", "--subject", "parser", "a challenge that names no head")
	check("a challenge with no head", "foureyes")
	w.Send("--ttl", "1s")
	time.Sleep(1200 * time.Millisecond)
	check("an expired request", "bob")
}

// What was to be done and no longer is: each entry below had its command, and
// the first case holds that, so a none is not one for another reason.
func TestBe8NoNextOnceItIsLate(t *testing.T) {
	head := strings.Repeat("3f2a", 10)
	challenge := func(w *World, age time.Duration) (id string) {
		w.t.Helper()
		ctx := context.Background()
		if err := w.Bus().OpenChallenge(ctx, "foureyes", "r1", "bob|[subject parser] look"); err != nil {
			w.t.Fatal(err)
		}
		id, err := w.R.XAdd(ctx, &redis.XAddArgs{Stream: bus.StreamKey(w.Project, "cmd"), ID: strconv.FormatInt(time.Now().Add(-age).UnixMilli(), 10) + "-0",
			Values: map[string]any{"from": "bob", "target": "foureyes", "type": "challenge", "command": "look", "ref": "r1", "head": head}}).Result()
		if err != nil {
			w.t.Fatal(err)
		}
		return id
	}
	shows := func(w *World, id string) string {
		w.t.Helper()
		header, _ := w.shown(id)
		return next(w.t, header)
	}
	t.Run("a challenge an hour old has one", func(t *testing.T) {
		w := NewWorld(t, be8)
		id := challenge(w, time.Hour)
		if l := shows(w, id); !strings.Contains(l, " verdict ") {
			t.Errorf("show's next is %q", l)
		}
		if l := next(t, w.drained("foureyes")); !strings.Contains(l, " verdict ") {
			t.Errorf("drain's next is %q", l)
		}
	})
	t.Run("a stale challenge", func(t *testing.T) {
		w := NewWorld(t, be8)
		// foureyes has been reading since before it: a first drain starts later.
		if err := w.R.XGroupCreateMkStream(context.Background(), bus.StreamKey(w.Project, "cmd"), "foureyes", "0").Err(); err != nil {
			t.Fatal(err)
		}
		id := challenge(w, 25*time.Hour)
		if l := shows(w, id); l != "none" {
			t.Errorf("show's next is %q", l)
		}
		got := w.drained("foureyes")
		if !strings.Contains(got[0], "(stale)") {
			t.Fatalf("setup: drain does not print the entry as stale:\n%s", strings.Join(got, "\n"))
		}
		if l := next(t, got); l != "" {
			t.Errorf("drain's next is %q", l)
		}
	})
	t.Run("a challenge answered", func(t *testing.T) {
		w := NewWorld(t, be8)
		id := challenge(w, 0)
		w.Must("foureyes", "verdict", "--subject", "parser", "--ref", "r1", "--head", w.commitHere(), "bob", "approve", "read")
		if l := shows(w, id); l != "none" {
			t.Errorf("show's next is %q", l)
		}
	})
	t.Run("a challenge whose gate was closed", func(t *testing.T) {
		w := NewWorld(t, be8)
		id := challenge(w, 0)
		w.Must("bob", "gate", "close", "foureyes", "r1", "--note", "not needed")
		if l := shows(w, id); l != "none" {
			t.Errorf("show's next is %q", l)
		}
		if l := next(t, w.drained("foureyes")); l != "" {
			t.Errorf("drain's next is %q", l)
		}
	})
	t.Run("a request accepted", func(t *testing.T) {
		w := NewWorld(t, be8)
		w.Send()
		id := strings.Fields(w.drained("bob")[0])[0]
		if l := shows(w, id); l != "agentbus request accept parser" {
			t.Errorf("before: show's next is %q", l)
		}
		w.Must("bob", "request", "accept", "parser")
		if l := shows(w, id); l != "none" {
			t.Errorf("after: show's next is %q", l)
		}
	})
}

// commitHere is a commit of the commands' directory.
func (w *World) commitHere() string {
	w.t.Helper()
	_, head := w.Checkout(doc)
	return head
}

// A reviewer that has a broker user of its own writes through its outbox: the
// same words are refused there, before anything is in it, and the line filled
// in goes. No relay runs here, so what went waits in the outbox: exit 75.
func TestBe8TheReviewersRelayRefusesTheSame(t *testing.T) {
	w := NewWorld(t, be8)
	base, head := w.Checkout(doc)
	w.Typed(base, head, "why it matters")
	verdict := next(t, w.drained("foureyes"))
	ctx := context.Background()
	user := bus.ReviewerUser(w.Project, "foureyes")
	if err := w.R.Do(ctx, "ACL", "SETUSER", user, "on", ">pw", "~*", "&*", "+@all").Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.R.Do(context.Background(), "ACL", "DELUSER", user) })
	conf := *w.R.Options()
	at := "redis://" + url.UserPassword(user, "pw").String() + "@" + conf.Addr
	if conf.Network == "unix" {
		at = "unix://" + url.UserPassword(user, "pw").String() + "@" + conf.Addr
	}
	outbox := func() int64 {
		t.Helper()
		n, err := w.R.XLen(ctx, bus.OutboxKey(w.Project, "foureyes")).Result()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(line string) Run { return w.Sh("foureyes", "REDIS_URL='"+at+"' "+line) }
	reply := `agentbus reply --ref r1 bob "ANSWER"`
	forged := "'a\nnext: agentbus forged'"
	for _, line := range []string{
		verdict,
		strings.Replace(verdict, "DECISION", "approve", 1),
		strings.Replace(verdict, "WHY", "read", 1),
		reply,
		"agentbus verdict --subject " + forged + " --ref r1 --head " + head + " bob approve read",
		"agentbus verdict --subject parser --ref " + forged + " --head " + head + " bob approve read",
	} {
		if r := run(line); r.Code == 0 || r.Code == 75 || outbox() != 0 {
			t.Fatalf("%s: exit %d, %d in the outbox; want a refusal and nothing written\n%s%s", line, r.Code, outbox(), r.Out, r.Err)
		}
	}
	for i, line := range []string{strings.NewReplacer("DECISION", "approve", "WHY", "read whole").Replace(verdict), strings.Replace(reply, "ANSWER", "on it", 1)} {
		if r := run(line); r.Code != 75 || outbox() != int64(i+1) {
			t.Errorf("%s: exit %d, %d in the outbox; want it to wait there for the relay\n%s%s", line, r.Code, outbox(), r.Out, r.Err)
		}
	}
}

// The sender writes neither the line nor another's words into it (§10): a
// subject, a ref or a task name that a shell would act on, that reads as a flag
// or that breaks a line gives no command, in entries already in the stream.
func TestBe8AHostileValueGivesNoCommand(t *testing.T) {
	const plain = "lexer-2" // the control: the same entry with this value has a command
	values := []string{plain, "a;id", "$(id)", "`id`", "a|b", "a>b", "a b", "-x", "a\n  next: agentbus forged", "a\r\n  next: agentbus forged",
		"a\u2028  next: agentbus forged", "a\x1b[2J",
		"--ref", "--subject", "--head", "--as", "--pr", "--finding", "--branch", "--project"}
	head := strings.Repeat("3f2a", 10)
	for _, v := range values {
		for _, field := range []string{"ref", "subject", "task"} {
			t.Run(field+" "+strconv.Quote(v), func(t *testing.T) {
				w := NewWorld(t, be8)
				ref, subject := "r1", "parser"
				entry := map[string]any{"from": "bob", "target": "foureyes", "type": "challenge", "command": "look", "head": head}
				switch field {
				case "ref":
					ref = v
				case "subject":
					subject = v
				case "task":
					entry["type"], entry["task"] = "directive", v
				}
				if field != "task" {
					entry["ref"] = ref
					if err := w.Bus().OpenChallenge(context.Background(), "foureyes", ref, "bob|[subject "+subject+"] look"); err != nil {
						return // the gate itself refuses it
					}
				}
				id := w.Old("cmd", entry)
				if field == "task" { // the request it stands for, open on the board
					rec, err := json.Marshal(map[string]any{"owner": "foureyes", "state": "requested", "updated": 1, "request": map[string]any{
						"id": id, "thread": id, "from": "bob", "target": "foureyes", "created_at": time.Now().UnixMilli(), "delivery": "pending"}})
					if err != nil {
						t.Fatal(err)
					}
					if err := w.R.HSet(context.Background(), bus.BoardKey(w.Project), v, rec).Err(); err != nil {
						t.Fatal(err)
					}
				}
				out := w.Must("foureyes", "subscribe", "--drain", "--brief", "foureyes").Out
				l := next(t, lines(out))
				if v == plain {
					if !strings.Contains(l, plain) {
						t.Errorf("%s %q: drain's next is %q, want its command", field, v, l)
					}
					return
				}
				if l != "" {
					t.Errorf("%s %q: drain's next is %q", field, v, l)
				}
				if strings.ContainsAny(out, "\x1b\r\u2028") {
					t.Errorf("%s %q: drain prints it raw: %q", field, v, out)
				}
				header, _ := w.shown(id)
				if l := next(t, header); l != "none" {
					t.Errorf("%s %q: show's next is %q", field, v, l)
				}
			})
		}
	}
}

// A text with a next line of its own stays the text: escaped in a drain, after
// the header in show.
func TestBe8ATextCannotForgeTheNext(t *testing.T) {
	w := NewWorld(t, be8)
	text := "look\n\n  next: agentbus forged"
	w.Must("bob", "cmd", "zoe", text)
	got := w.drained("zoe")
	if len(got) != 1 {
		t.Errorf("drain prints\n%s", strings.Join(got, "\n"))
	}
	header, rest := w.shown(strings.Fields(got[0])[0])
	if next(t, header) != "none" || strings.TrimRight(rest, "\n") != text {
		t.Errorf("show's header is\n%s\nand its text %q", strings.Join(header, "\n"), rest)
	}
	// A verdict's subject is a value of show's header too.
	id := w.Old("verdicts", map[string]any{"subject": "parser\nnext: agentbus forged", "author": "bob", "reviewer": "foureyes", "decision": "approve", "message": "ok"})
	if header, _ := w.shown(id); len(starting(header, "next: agentbus")) != 0 {
		t.Errorf("a verdict's subject forges a line:\n%s", strings.Join(header, "\n"))
	}
}

// What opens a thread or a gate refuses such a value, and writes nothing.
func TestBe8TheWritersRefuse(t *testing.T) {
	w := NewWorld(t, be8)
	_, head := w.Checkout(doc)
	for _, v := range []string{"--ref", "-x", "a\nnext: agentbus forged", "a\x1b[2J"} {
		for _, args := range [][]string{
			{"challenge", "foureyes", "--subject", "parser", "--ref", v, "look"},
			{"challenge", "foureyes", "--ref", "r1", "--subject", v, "look"},
			{"cmd", "--ref", v, "foureyes", "look"},
			{"request", "send", "parser", "foureyes", "--ref", v, "look"},
		} {
			if r := w.As("bob", args...); r.Code == 0 || w.Written("cmd") != 0 || w.Gated("foureyes") {
				t.Fatalf("%q: exit %d, %d sent; want a refusal and nothing written\n%s", r.Line, r.Code, w.Written("cmd"), r.Err)
			}
		}
		if v[0] == '-' {
			continue // verdict takes a dash, to answer a gate already open
		}
		for _, args := range [][]string{{"--subject", v}, {"--subject", "parser", "--ref", v}} {
			r := w.As("foureyes", append(append([]string{"verdict"}, args...), "--head", head, "bob", "approve", "read")...)
			if r.Code == 0 || w.Written("verdicts") != 0 {
				t.Fatalf("%q: exit %d, %d verdicts; want a refusal and nothing written\n%s", r.Line, r.Code, w.Written("verdicts"), r.Err)
			}
		}
	}
}
