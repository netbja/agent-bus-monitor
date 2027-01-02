package external_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
)

// gated is a project as an external agent reaches it: each request goes through Check as
// it would come from the wire.
type gated struct {
	broker.Broker
	a external.Agent
}

func (g gated) check(ctx context.Context, r wire.Request) (wire.Request, error) {
	line, err := r.Line()
	if err != nil {
		return r, err
	}
	if r, err = wire.Parse(line[:len(line)-1]); err != nil {
		return r, err
	}
	return external.Check(ctx, g.Broker, g.a, r)
}

func (g gated) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	r, err := g.check(ctx, wire.Request{Op: wire.OpApply, Apply: &c})
	if err != nil {
		return broker.Applied{}, err
	}
	return g.Broker.Apply(ctx, *r.Apply)
}

func (g gated) Take(ctx context.Context, t broker.TakeRequest) (*broker.Taken, error) {
	r, err := g.check(ctx, wire.Request{Op: wire.OpTake, Take: &t})
	if err != nil {
		return nil, err
	}
	return g.Broker.Take(ctx, *r.Take)
}

func (g gated) Ack(ctx context.Context, a broker.AckRequest) error {
	r, err := g.check(ctx, wire.Request{Op: wire.OpAck, Ack: &a})
	if err != nil {
		return err
	}
	return g.Broker.Ack(ctx, *r.Ack)
}

// project is a new one: as the team has it, and as timon does.
func project(t *testing.T, right external.Right) (team, timon *bus.Bus, raw gated) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.db")
	if err := sqlitebroker.Create(path, "demo"); err != nil {
		t.Fatal(err)
	}
	k, err := sqlitebroker.Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { k.Close() })
	raw = gated{k, external.Agent{Name: "timon", Projects: []string{"demo"}, Right: right}}
	open := func(k broker.Broker) *bus.Bus {
		b, err := bus.OpenNative(k, "demo", "test")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return open(k), open(raw), raw
}

func question() []bus.AskQuestion {
	return []bus.AskQuestion{{ID: "q1", Header: "h", Question: "Which one?", Options: []bus.AskOption{{Label: "a"}, {Label: "b"}}}}
}

// What agentbus sends for an external agent's everyday acts passes.
func TestTakingPart(t *testing.T) {
	ctx := t.Context()
	team, timon, _ := project(t, external.TakePart)
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	_, err := timon.Status(ctx, "timon", "working", "x", bus.AgentIdent{})
	must("status", err)
	_, err = timon.Status(ctx, "timon", "idle", "", bus.AgentIdent{})
	must("a second status", err)
	_, err = timon.Report(ctx, "timon", "report", "done")
	must("report", err)
	long := "first line\nsecond line " + strings.Repeat("and more ", 100)
	_, err = timon.ReportActions(ctx, "timon", bus.ReportNote, long, []string{"timon"}, bus.NeedsAnswer, "t9", []bus.ReportAction{{Kind: bus.ActionOpen, Arg: "#12"}})
	must("a whole report", err)
	_, err = timon.ReportNotice(ctx, "timon", "timon", "1-1", "see it", bus.NeedsRead)
	must("its notice to an agent", err)
	_, err = timon.Notify(ctx, "timon", "note")
	must("notify", err)
	_, err = timon.Cmd(ctx, "timon", "master", bus.CmdDirective, "", "hello")
	must("cmd", err)
	_, err = team.Cmd(ctx, "master", "timon", bus.CmdDirective, "", "do this")
	must("master's cmd", err)
	n, err := timon.DrainCmd(ctx, "timon", "c1", time.Hour, func(bus.Event) error { return nil })
	if must("drain", err); n != 2 {
		t.Errorf("%d messages drained", n)
	}
	_, err = team.Request(ctx, "t1", "master", "timon", "", "a task", 0)
	must("master's request", err)
	must("accept", timon.AcceptRequest(ctx, "t1", "timon"))
	must("block", timon.BlockRequest(ctx, "t1", "timon", "waiting"))
	must("accept again", timon.AcceptRequest(ctx, "t1", "timon"))
	_, err = timon.CompleteRequest(ctx, "t1", "timon", "finished")
	must("done", err)
	_, err = timon.Request(ctx, "t2", "timon", "coder", "", "my brief", time.Hour)
	must("its request", err)
	_, err = timon.AddIdea(ctx, bus.IdeaDef{Title: "an idea", By: "timon", Request: "0123456789abcdef"})
	must("idea", err)
	id, _, err := timon.Ask(ctx, bus.AskDef{From: "timon", Title: "choose", Questions: question()}, "")
	must("ask", err)
	_, _, err = team.Answer(ctx, id, "q1", "charlie", "a", "")
	must("the person's answer", err)
	more := bus.AskDef{From: "timon", Title: "choose", Questions: append(question(), bus.AskQuestion{ID: "q2", Header: "h", Question: "And?", Options: question()[0].Options})}
	id, _, err = timon.Ask(ctx, more, "")
	must("another ask", err)
	_, _, err = team.Answer(ctx, id, "q1", "charlie", "b", "")
	must("half an answer", err)
	id, _, err = timon.Ask(ctx, more, id)
	must("replace, the person's answer carried", err)
	_, err = timon.WithdrawQuestion(ctx, "timon", id, "q2", "told elsewhere")
	must("withdraw a question", err)
	id, _, err = timon.Ask(ctx, bus.AskDef{From: "timon", Title: "last", Questions: question()}, "")
	must("a last ask", err)
	must("withdraw", timon.Withdraw(ctx, "timon", id))
}

// What is another's, the person's first, is refused, by the client's own calls or by
// requests written by hand.
func TestNeverAnother(t *testing.T) {
	ctx := t.Context()
	team, timon, raw := project(t, external.TakePart)
	ask, _, err := team.Ask(ctx, bus.AskDef{From: "coder", Title: "coder's", Questions: question()}, "")
	if err != nil {
		t.Fatal(err)
	}
	own, _, err := timon.Ask(ctx, bus.AskDef{From: "timon", Title: "its own", Questions: question()}, "")
	if err != nil {
		t.Fatal(err)
	}
	idea, err := team.AddIdea(ctx, bus.IdeaDef{Title: "x", By: "coder"})
	if err != nil {
		t.Fatal(err)
	}
	for task, to := range map[string]string{"theirs": "coder", "its": "timon"} {
		if _, err := team.Request(ctx, task, "master", to, "", "work", 0); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := raw.Get(ctx, broker.All("board"))
	if err != nil {
		t.Fatal(err)
	}
	// its request, with one field of it changed
	changed := func(path ...any) broker.Text {
		var v map[string]any
		d := json.NewDecoder(strings.NewReader(entries.Found[0].Fields["its"]))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		o := v
		if len(path) == 3 {
			o = v["request"].(map[string]any)
		}
		o[path[len(path)-2].(string)] = path[len(path)-1]
		out, _ := json.Marshal(v)
		return broker.T(string(out))
	}
	activity := broker.AppendOptions{Keep: broker.KeepActivity}
	say := func(more ...broker.Pair) broker.Write {
		return broker.Append("cmd", activity, append([]broker.Pair{broker.F("target", "master"), broker.F("type", "reply"), broker.F("command", "x")}, more...)...)
	}
	me := broker.F("from", "timon")
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, broker.ErrDenied) {
			t.Errorf("%s: %v, wanted denied", what, err)
		}
	}
	apply := func(what string, w ...broker.Write) {
		t.Helper()
		_, err := raw.Apply(ctx, broker.Change{Writes: w})
		refused(what, err)
	}

	_, err = timon.Cmd(ctx, "master", "coder", bus.CmdDirective, "", "x")
	refused("a message as master", err)
	_, err = timon.Cmd(ctx, "timon", "coder", bus.CmdChallenge, "", "x")
	refused("a challenge", err)
	_, err = timon.AppendVerdict(ctx, bus.Verdict{Reviewer: "timon", Author: "coder", Decision: "approve", Subject: "s"})
	refused("a verdict", err)
	_, err = timon.Status(ctx, "coder", "idle", "", bus.AgentIdent{})
	refused("another's status", err)
	_, err = timon.Report(ctx, "coder", "report", "x")
	refused("another's report", err)
	_, _, err = timon.Answer(ctx, ask, "q1", "charlie", "a", "")
	refused("an answer to another's ask", err)
	_, _, err = timon.Answer(ctx, own, "q1", "charlie", "a", "")
	refused("an answer to its own", err)
	refused("a decision on an idea", timon.SetIdeaState(ctx, idea, "to discuss", "decided", "charlie"))
	refused("another's request", timon.AcceptRequest(ctx, "theirs", "coder"))

	apply("human", say(me, broker.F("human", "yes")))
	apply("typed", say(me, broker.F("typed", "yes")))
	apply("said", say(me, broker.F("said", "yes")))
	apply("no author", say())
	apply("two authors", say(me, broker.F("from", "master")))
	apply("an author known later", say(broker.Pair{Name: "from", Value: broker.Now()}))
	apply("a journal cut to one entry", broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepLast, Last: 1}, me))
	apply("the journal emptied", broker.Empty("cmd"))
	apply("an entry removed", broker.RemoveEntry("cmd", "1-1"))
	apply("another's place", broker.MoveReader("cmd", "coder", "9-9"))
	apply("another's reader dropped", broker.DropReader("cmd", "coder"))
	apply("another's lease", broker.Drop("receiver:coder"))
	apply("a lease for ever", broker.Set("receiver:timon", broker.T("x"), 0))
	apply("the board dropped", broker.Drop("board"))
	apply("a request removed", broker.Remove("board", "its"))
	for _, k := range external.Closed {
		k = strings.ReplaceAll(k, "*", "timon")
		apply("put "+k, broker.Put(broker.Key(k), broker.T("a"), broker.T("b")))
		apply("set "+k, broker.Set(broker.Key(k), broker.T("b"), time.Minute))
	}
	apply("an unknown record", broker.Set("new", broker.T("x"), 0))
	apply("one good write and a bad one", say(me), broker.Set("plan", broker.T("x"), 0))

	state := func(s string) broker.Write { return broker.Put("agents", broker.T("timon"), broker.T(s)) }
	apply("a process", state(`{"state":"idle","ts":1,"pid":1234}`))
	apply("a process in capitals", state(`{"state":"idle","ts":1,"PID":1234}`))
	apply("a terminal", state(`{"state":"idle","ts":1,"pane":"x"}`))
	apply("no JSON", state(`idle`))

	put := func(task string, v broker.Text) broker.Write { return broker.Put("board", broker.T(task), v) }
	apply("another's author", put("its", changed("request", "from", "charlie")))
	apply("a priority", put("its", changed("request", "priority", "high")))
	apply("a merge", put("its", changed("request", "merged", map[string]any{"sha": "x"})))
	apply("a process that accepts", put("its", changed("request", "accepted_by", map[string]any{"pid": 12})))
	apply("another owner", put("its", changed("owner", "coder")))
	apply("the name twice", put("its", broker.T(strings.Replace(entries.Found[0].Fields["its"], `"request":{`, `"request":{"From":"charlie",`, 1))))
	apply("another's", put("theirs", broker.T(entries.Found[0].Fields["its"])))
	apply("a new request of another", put("new", broker.T(entries.Found[0].Fields["its"])))
	apply("a new request with a priority", put("new", broker.T(`{"owner":"coder","state":"requested","request":{"from":"timon","target":"coder","priority":"high"}}`)))
	apply("a new one accepted already", put("new", broker.T(`{"owner":"coder","state":"accepted","request":{"from":"timon","target":"coder"}}`)))
	apply("a task without a request", put("new", broker.T(`{"owner":"timon","state":"working"}`)))

	ref := func(s string) broker.Text { return broker.Join(broker.Ref(0), broker.T(s)) }
	apply("a new ask with an answer", say(me), broker.Put("asks", ref(""), broker.T(`{"from":"timon"}`)),
		broker.Put("asks", ref("|a|q1"), broker.T(`{"choice":"a","by":"charlie","at":1}`)))
	apply("a new ask of another", say(me), broker.Put("asks", ref(""), broker.T(`{"from":"master"}`)))
	apply("an ask to install", say(me), broker.Put("asks", ref(""), broker.T(`{"from":"timon","questions":[{"id":"q","install":{"tool":"x"}}]}`)))
	apply("its ask called answered", broker.Put("asks", broker.T(own+"|s"), broker.T("answered")))
	apply("another's ask withdrawn", broker.Put("asks", broker.T(ask+"|s"), broker.T("withdrawn")))
	apply("another's ask made to expire", broker.Put("asks", broker.T(ask+"|e"), broker.T("1")))
	apply("another's ask removed", broker.Remove("asks", ask))
	apply("another's idea", broker.Put("ideas", broker.T(idea), broker.T(`{"by":"timon"}`)))
	apply("an idea decided", broker.Add("ideas", "seq", 1), broker.Put("ideas", broker.Join(broker.T("i"), broker.Ref(0), broker.T("|s")), broker.T("decided")))

	_, err = raw.Take(ctx, broker.TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "x"})
	refused("another's message", err)
	refused("another's confirmation", raw.Ack(ctx, broker.AckRequest{Journal: "cmd", Reader: "coder", ID: "1-1"}))
	refused("a write with a confirmation", raw.Ack(ctx, broker.AckRequest{Journal: "cmd", Reader: "timon", ID: "1-1", Change: broker.Change{Writes: []broker.Write{broker.Drop("plan")}}}))
	for _, op := range []wire.Op{wire.OpExport, wire.OpSave, wire.OpProjects, wire.OpCreate, wire.OpDelete, wire.OpPart, wire.OpRestore, wire.OpInspect, wire.OpWatch, "later"} {
		_, err := external.Check(ctx, raw.Broker, raw.a, wire.Request{Op: op})
		refused(string(op), err)
	}

	// One thing is judged, another would be done.
	bad := broker.Change{Writes: []broker.Write{broker.Drop("plan")}}
	good := broker.AckRequest{Journal: "cmd", Reader: "timon", ID: "1-1"}
	take := broker.TakeRequest{Journal: "cmd", Reader: "timon", Consumer: "x"}
	for name, r := range map[string]wire.Request{
		"a write behind a confirmation": {Op: wire.OpApply, Apply: &bad, Ack: &good},
		"a write behind a take":         {Op: wire.OpApply, Apply: &bad, Take: &take},
		"a confirmation behind a write": {Op: wire.OpAck, Ack: &broker.AckRequest{Journal: "cmd", Reader: "coder", ID: "1-1"}, Apply: &broker.Change{}},
		"a write called a confirmation": {Op: wire.OpAck, Apply: &bad},
		"a confirmation called a write": {Op: wire.OpApply, Ack: &good},
		"a write with nothing to write": {Op: wire.OpApply},
		"a take called a confirmation":  {Op: wire.OpAck, Take: &take},
	} {
		_, err := external.Check(ctx, raw.Broker, raw.a, r)
		refused(name, err)
	}
}

// A request that changes between the check and the write is not written over.
func TestWhatWasCheckedIsHeld(t *testing.T) {
	ctx := t.Context()
	team, _, raw := project(t, external.TakePart)
	if _, err := team.Request(ctx, "t1", "master", "timon", "", "work", 0); err != nil {
		t.Fatal(err)
	}
	got, err := raw.Get(ctx, broker.Fields("board", "t1"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := external.Check(ctx, raw.Broker, raw.a, wire.Request{Op: wire.OpApply, Apply: &broker.Change{Writes: []broker.Write{broker.Put("board", broker.T("t1"), broker.T(got.Found[0].Fields["t1"]))}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Broker.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Remove("board", "t1")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Broker.Apply(ctx, *r.Apply); !errors.Is(err, broker.ErrConflict) {
		t.Errorf("%v, wanted a conflict", err)
	}
}

func TestReadOnly(t *testing.T) {
	ctx := t.Context()
	_, timon, raw := project(t, external.Read)
	if _, err := timon.Asks(ctx); err != nil {
		t.Errorf("reading: %v", err)
	}
	if _, err := timon.Notify(ctx, "timon", "x"); !errors.Is(err, broker.ErrDenied) {
		t.Errorf("a notice: %v", err)
	}
	if _, err := raw.Take(ctx, broker.TakeRequest{Journal: "cmd", Reader: "timon", Consumer: "x"}); !errors.Is(err, broker.ErrDenied) {
		t.Errorf("a take: %v", err)
	}
}

// An answer stays with the question the person read.
func TestAnAnswerStaysWithItsQuestion(t *testing.T) {
	ctx := t.Context()
	team, timon, raw := project(t, external.TakePart)
	q := func(text string) []bus.AskQuestion {
		return []bus.AskQuestion{{ID: "q1", Header: "h", Question: text, Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}},
			{ID: "q2", Header: "h", Question: "And?", Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}
	}
	id, _, err := timon.Ask(ctx, bus.AskDef{From: "timon", Title: "t", Questions: q("Do you like tea?")}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := team.Answer(ctx, id, "q1", "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	got, err := raw.Get(ctx, broker.All("asks"))
	if err != nil {
		t.Fatal(err)
	}
	yes := got.Found[0].Fields[id+"|a|q1"]
	if yes == "" {
		t.Fatal("no answer to carry")
	}
	ref := func(s string) broker.Text { return broker.Join(broker.Ref(0), broker.T(s)) }
	say := broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepActivity}, broker.F("from", "timon"), broker.F("target", "people"), broker.F("type", "ask"))
	def := func(qs []bus.AskQuestion) broker.Write {
		b, _ := json.Marshal(bus.AskDef{From: "timon", Title: "t", Questions: qs})
		return broker.Put("asks", ref(""), broker.T(string(b)))
	}
	carry := broker.Put("asks", ref("|a|q1"), broker.T(yes))
	same := q("Do you like tea?")
	relabelled := q("Do you like tea?")
	relabelled[0].Options[0].Label = "sure"
	twice := append(q("Do you like tea?"), q("May I delete the database?")[0])
	for name, ws := range map[string][]broker.Write{
		"another question":             {say, def(q("May I delete the database?")), carry},
		"other labels":                 {say, def(relabelled), carry},
		"another header":               {say, def(append([]bus.AskQuestion{{ID: "q1", Header: "other", Question: same[0].Question, Options: same[0].Options}}, same[1])), carry},
		"one id for two questions":     {say, def(twice), carry},
		"the question put twice":       {say, def(same), carry, def(q("May I delete the database?"))},
		"no question":                  {say, carry},
		"an open question as answered": {say, def(same), carry, broker.Put("asks", ref("|s"), broker.T("answered"))},
		"questions it does not ask":    {say, def(same), broker.Put("asks", ref("|q"), broker.T("q1"))},
	} {
		if _, err := raw.Apply(ctx, broker.Change{Writes: ws}); !errors.Is(err, broker.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := raw.Apply(ctx, broker.Change{Writes: []broker.Write{say, def(same), carry, broker.Put("asks", ref("|q"), broker.T("q1,q2")), broker.Put("asks", ref("|s"), broker.T("open"))}}); err != nil {
		t.Errorf("the same question: %v", err)
	}
}

// A request goes with its message, or the board of the whole team no longer reads.
func TestANewRequestHasItsMessage(t *testing.T) {
	ctx := t.Context()
	team, _, raw := project(t, external.TakePart)
	msg := func(ps ...broker.Pair) broker.Write {
		return broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepActivity}, append([]broker.Pair{broker.F("from", "timon"), broker.F("type", "directive")}, ps...)...)
	}
	good := msg(broker.F("target", "coder"), broker.F("task", "t1"))
	entry := func(id, more string) broker.Text {
		head, tail := `{"owner":"coder","state":"requested","updated":1,"request":{"from":"timon","target":"coder","delivery":"queued","created_at":1`, more+`}}`
		if id == "ref" {
			return broker.Join(broker.T(head+`,"id":`), broker.Quoted(broker.Ref(0)), broker.T(`,"thread":`), broker.Quoted(broker.Ref(0)), broker.T(tail))
		}
		return broker.T(head + id + tail)
	}
	put := func(task string, v broker.Text) broker.Write { return broker.Put("board", broker.T(task), v) }
	for name, ws := range map[string][]broker.Write{
		"no id":                     {good, put("t1", entry(``, ``))},
		"an id that is none":        {good, put("t1", entry(`,"id":"junk","thread":"junk"`, ``))},
		"an id written by hand":     {good, put("t1", entry(`,"id":"1-0","thread":"1-0"`, ``))},
		"no message":                {put("t1", entry(`,"id":"1-0","thread":"1-0"`, ``))},
		"a message to another":      {msg(broker.F("target", "master"), broker.F("task", "t1")), put("t1", entry("ref", ``))},
		"a message of another task": {msg(broker.F("target", "coder"), broker.F("task", "t2")), put("t1", entry("ref", ``))},
		"a message of no task":      {msg(broker.F("target", "coder")), put("t1", entry("ref", ``))},
		"another thread":            {msg(broker.F("target", "coder"), broker.F("task", "t1"), broker.F("ref", "9-9")), put("t1", entry("ref", ``))},
		"a retro":                   {good, put("t1", entry("ref", `,"retro_of":"t0"`))},
		"a field that is no number": {good, put("t1", entry("ref", `,"expires_at":"soon"`))},
		"paths that are no list":    {good, put("t1", entry("ref", `,"paths":"cmd/**"`))},
		"a name with an escape":     {msg(broker.F("target", "coder"), broker.F("task", "t\x1b[2J")), put("t\x1b[2J", entry("ref", ``))},
	} {
		if _, err := raw.Apply(ctx, broker.Change{Writes: ws}); !errors.Is(err, broker.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := raw.Apply(ctx, broker.Change{Writes: []broker.Write{good, put("t1", entry("ref", ``))}}); err != nil {
		t.Errorf("a request with its message: %v", err)
	}
	if b, err := team.Board(ctx); err != nil || len(b) != 1 {
		t.Errorf("the board: %v, %v", b, err)
	}
}

// What an external agent needs of the person is an ask.
func TestNeedsAreForAgents(t *testing.T) {
	ctx := t.Context()
	team, timon, _ := project(t, external.TakePart)
	if _, err := team.Status(ctx, "master", "idle", "", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	if _, err := timon.ReportNeeds(ctx, "timon", bus.ReportNote, "x", []string{"master"}, bus.NeedsAnswer); err != nil {
		t.Errorf("to an agent: %v", err)
	}
	if _, err := timon.ReportNeeds(ctx, "timon", bus.ReportNote, "x", []string{"master", "charlie"}, bus.NeedsAnswer); !errors.Is(err, broker.ErrDenied) {
		t.Errorf("a report to the person: %v", err)
	}
	if _, err := timon.ReportNotice(ctx, "timon", "charlie", "1-1", "x", bus.NeedsAnswer); !errors.Is(err, broker.ErrDenied) {
		t.Errorf("a notice to the person: %v", err)
	}
	if _, err := timon.ReportNotice(ctx, "timon", "charlie", "1-1", "x", ""); err != nil {
		t.Errorf("a message with no need: %v", err)
	}
}

// recorded keeps each change that the client sends.
type recorded struct {
	gated
	changes *[]broker.Change
}

func (r recorded) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	*r.changes = append(*r.changes, c)
	return r.gated.Apply(ctx, c)
}

// A field written in another form than the client's is the same field to the broker: each
// is refused, whatever the record, so that no rule judges one form and misses another.
func TestAFieldHasOneForm(t *testing.T) {
	ctx := t.Context()
	team, _, raw := project(t, external.TakePart)
	var changes []broker.Change
	timon, err := bus.OpenNative(recorded{raw, &changes}, "demo", "test")
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = timon.Status(ctx, "timon", "idle", "", bus.AgentIdent{})
	must(err)
	_, err = timon.Request(ctx, "t2", "timon", "coder", "", "my brief", time.Hour)
	must(err)
	_, err = timon.AddIdea(ctx, bus.IdeaDef{Title: "an idea", By: "timon", Request: "0123456789abcdef"})
	must(err)
	id, _, err := timon.Ask(ctx, bus.AskDef{From: "timon", Title: "choose", Questions: question()}, "")
	must(err)
	_, _, err = timon.Ask(ctx, bus.AskDef{From: "timon", Title: "choose", Questions: question()}, id)
	must(err)
	_, err = team.Request(ctx, "t1", "master", "timon", "", "a task", 0)
	must(err)
	must(timon.AcceptRequest(ctx, "t1", "timon"))

	empty, now := broker.Part{}, broker.Now()[0]
	tried := 0
	for _, c := range changes {
		for i, w := range c.Writes {
			if w.Kind != broker.WritePut && w.Kind != broker.WriteRemove {
				continue
			}
			f, last := w.Field, w.Field[len(w.Field)-1]
			hidden, added := slices.Clone(f), slices.Clone(f)
			hidden[0].Text, hidden[0].Kind = "i", broker.PartSeconds
			added[len(added)-1].Add++
			for name, form := range map[string]broker.Text{
				"an empty part last":     append(slices.Clone(f), empty),
				"an empty part first":    append(broker.Text{empty}, f...),
				"no part":                {},
				"its last part twice":    append(slices.Clone(f), last),
				"a time after it":        append(slices.Clone(f), now),
				"a text beside its kind": hidden,
				"a number beside it":     added,
			} {
				bad := broker.Change{Writes: slices.Clone(c.Writes)}
				bad.Writes[i].Field = form
				if _, err := raw.Apply(ctx, bad); !errors.Is(err, broker.ErrDenied) {
					t.Errorf("%s %v, %s: %v", w.Key, f, name, err)
				}
				tried++
			}
		}
	}
	if tried < 100 {
		t.Errorf("only %d forms tried", tried)
	}
}

// foureyes' case at cfca2bc9: a second ask, put under the same id in another form.
func TestNoSecondAskUnderTheSameID(t *testing.T) {
	ctx := t.Context()
	team, timon, raw := project(t, external.TakePart)
	def := func(from, title string, q bus.AskQuestion) broker.Text {
		b, _ := json.Marshal(bus.AskDef{From: from, Title: title, Questions: []bus.AskQuestion{q}})
		return broker.T(string(b))
	}
	ask := func(text string) bus.AskQuestion {
		return bus.AskQuestion{ID: "q1", Header: "h", Question: text, Context: "about tea", Options: []bus.AskOption{{Label: "yes", Description: "a cup"}, {Label: "no"}}}
	}
	tea := ask("Do you like tea?")
	more := bus.AskDef{From: "timon", Title: "t", Questions: []bus.AskQuestion{tea, {ID: "q2", Header: "h", Question: "And?", Options: tea.Options}}}
	id, _, err := timon.Ask(ctx, more, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := team.Answer(ctx, id, "q1", "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	got, err := raw.Get(ctx, broker.All("asks"))
	if err != nil {
		t.Fatal(err)
	}
	r := broker.Ref(0)
	put := func(f, v broker.Text) broker.Write { return broker.Put("asks", f, v) }
	part := func(s string) broker.Text { return broker.Join(r, broker.T(s)) }
	old := func(s string) broker.Text { return broker.T(id + s) }
	sayTo := func(typ, to string) broker.Write {
		return broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepActivity}, broker.F("from", "timon"), broker.F("target", to), broker.F("type", typ))
	}
	say := sayTo("ask", "people")
	good := put(r, def("timon", "t", tea))
	carry := put(part("|a|q1"), broker.T(got.Found[0].Fields[id+"|a|q1"]))
	db := put(r, def("timon", "t", ask("May I delete the production database?")))
	forged := def("coder", "t", ask("May I delete the production database?"))
	context, described := tea, tea
	context.Context = "about the production database"
	described.Options = []bus.AskOption{{Label: "yes", Description: "delete it"}, {Label: "no"}}
	named := func(id string) broker.Write { q := tea; q.ID = id; return put(r, def("timon", "t", q)) }
	if !bus.InstallQuestion("codeintel-x") || !bus.PromoteQuestion("promote-x") {
		t.Error("bus names these questions otherwise now")
	}
	cases := map[string][]broker.Write{
		"an empty part":                     {say, good, carry, put(broker.Text{r[0], {}}, forged)},
		"an empty part first":               {say, good, carry, put(broker.Text{{}, r[0]}, forged)},
		"the reference twice":               {say, good, carry, put(broker.Text{r[0], r[0]}, forged)},
		"the reference and a time":          {say, good, carry, put(broker.Text{r[0], broker.Now()[0]}, forged)},
		"the reference and seconds":         {say, good, carry, put(broker.Text{r[0], broker.Seconds()[0]}, forged)},
		"a time that says it is a field":    {say, good, carry, put(broker.Text{r[0], {Kind: broker.PartNow, Text: "|q"}}, broker.T("q1"))},
		"a field in two parts":              {say, good, put(broker.Text{r[0], {Text: "|"}, {Text: "q"}}, broker.T("q1"))},
		"another field":                     {say, good, put(part("|x"), broker.T("q1"))},
		"the same words, another context":   {say, put(r, def("timon", "t", context)), carry},
		"the same words, other effects":     {say, put(r, def("timon", "t", described)), carry},
		"the same words, another title":     {say, put(r, def("timon", "Delete the database", tea)), carry},
		"a promotion":                       {say, named("promote-0123456")},
		"an installation":                   {say, named("codeintel-x")},
		"a check of the plan":               {say, named("check-x")},
		"a question with no readable name":  {say, named("q 1")},
		"a message that is no ask":          {sayTo("directive", "people"), good},
		"an ask to an agent":                {sayTo("ask", "coder"), good},
		"a field of another kind":           {say, put(r, broker.T(`{"from":"timon","title":1,"questions":[{"id":"q1","header":"h","question":"x","options":[{"label":"a"}]}]}`))},
		"no option":                         {say, put(r, broker.T(`{"from":"timon","title":"t","questions":[{"id":"q1","header":"h","question":"x","options":[]}]}`))},
		"its end at another time":           {say, good, put(part("|e"), broker.T("soon"))},
		"an old ask in its open slot":       {put(broker.T("open:timon"), broker.T(id))},
		"another's in its open slot":        {put(broker.T("open:timon"), broker.T("1-1"))},
		"the next answer sent to another":   {say, db, put(old("|r"), r), put(old("|c"), broker.T("q1"))},
		"the same, the two apart":           {say, good, put(old("|c"), broker.T("q1"))},
		"a replacement made elsewhere":      {put(old("|r"), broker.T("1-1"))},
		"a question closed with an answer":  {put(old("|a|q2"), broker.T(`{"withdrawn":true,"by":"timon","at":1,"choice":"yes"}`))},
		"a question closed, not to be read": {put(old("|a|q2"), broker.T(`{"withdrawn":true,"by":"timon","at":"now"}`))},
	}
	for name, ws := range cases {
		if _, err := raw.Apply(ctx, broker.Change{Writes: ws}); !errors.Is(err, broker.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The same with what is right, or the cases above prove nothing.
	if _, err := raw.Apply(ctx, broker.Change{Writes: []broker.Write{say, good, carry, put(old("|r"), r), put(old("|c"), broker.T("q1")), put(old("|s"), broker.T("replaced")), put(part("|e"), broker.Later(7*24*time.Hour))}}); err != nil {
		t.Errorf("the same question: %v", err)
	}
	// Now over: its answer goes to no other ask, and it is replaced once.
	for name, ws := range map[string][]broker.Write{
		"an answer of an ask that is over": {say, good, carry},
		"replaced again":                   {say, db, put(old("|r"), r)},
	} {
		if _, err := raw.Apply(ctx, broker.Change{Writes: ws}); !errors.Is(err, broker.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	asks, err := team.Asks(ctx)
	if err != nil || len(asks) != 2 {
		t.Errorf("the asks: %v, %v", asks, err)
	}
	for _, a := range asks {
		if a.From != "timon" || a.Questions[0].Question != tea.Question {
			t.Errorf("an ask from %s: %q", a.From, a.Questions[0].Question)
		}
	}
}

// What an external agent writes reads back: one field of another kind would hide the record,
// and hold the team's limits and paths.
func TestWhatItWritesReadsBack(t *testing.T) {
	ctx := t.Context()
	team, timon, raw := project(t, external.TakePart)
	if _, err := team.Request(ctx, "t1", "master", "timon", "", "work", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := team.AddIdea(ctx, bus.IdeaDef{Title: "x", By: "coder", Request: "abcdefgh"}); err != nil {
		t.Fatal(err)
	}
	if err := timon.AcceptRequest(ctx, "t1", "timon"); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		got, err := raw.Get(ctx, broker.Fields("board", "t1"))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		d := json.NewDecoder(strings.NewReader(got.Found[0].Fields["t1"]))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	try := func(name string, ws ...broker.Write) {
		t.Helper()
		if _, err := raw.Apply(ctx, broker.Change{Writes: ws}); !errors.Is(err, broker.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	entry := func(change func(e, r map[string]any)) broker.Write {
		e := read()
		change(e, e["request"].(map[string]any))
		b, _ := json.Marshal(e)
		return broker.Put("board", broker.T("t1"), broker.T(string(b)))
	}
	for name, change := range map[string]func(e, r map[string]any){
		"a time in words":          func(e, _ map[string]any) { e["updated"] = "now" },
		"a time too large":         func(e, _ map[string]any) { e["updated"] = json.Number("1e99") },
		"an unknown state":         func(e, _ map[string]any) { e["state"] = "superseded" },
		"an unknown field":         func(e, _ map[string]any) { e["extra"] = "x" },
		"the owner gone":           func(e, _ map[string]any) { delete(e, "owner") },
		"its id gone":              func(_, r map[string]any) { delete(r, "id") },
		"an accept time in words":  func(_, r map[string]any) { r["accepted_at"] = "now" },
		"a reply that is no entry": func(_, r map[string]any) { r["response_id"] = "junk" },
		"steps that are none":      func(_, r map[string]any) { r["open_steps"] = []any{"x"} },
		"its delivery":             func(_, r map[string]any) { r["delivery"] = "x" },
		"a process":                func(_, r map[string]any) { r["accepted_by"] = map[string]any{"pid": 0} },
	} {
		try(name, entry(change))
	}
	if _, err := timon.CompleteRequest(ctx, "t1", "timon", "finished"); err != nil {
		t.Fatal(err)
	}
	try("one that is over, opened again", entry(func(e, _ map[string]any) { e["state"] = "accepted" }))

	say := broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepActivity}, broker.F("from", "timon"), broker.F("target", "coder"), broker.F("type", "directive"), broker.F("task", "t2"))
	try("a new request with a time in words", say, broker.Put("board", broker.T("t2"), broker.Join(
		broker.T(`{"owner":"coder","state":"requested","updated":"now","request":{"from":"timon","target":"coder","delivery":"queued","created_at":1,"id":`),
		broker.Quoted(broker.Ref(0)), broker.T(`,"thread":`), broker.Quoted(broker.Ref(0)), broker.T(`}}`))))
	try("a state that does not read", broker.Put("agents", broker.T("timon"), broker.T(`{"state":"idle","ts":"now"}`)))
	n := broker.Add("ideas", "seq", 1)
	idea := broker.Join(broker.T("i"), broker.Ref(0))
	try("an idea that does not read", n, broker.Put("ideas", idea, broker.T(`{"title":1,"by":"timon"}`)))
	try("the mark of another's idea", n, broker.Put("ideas", broker.T("req|abcdefgh"), broker.Join(idea, broker.T("|"), broker.Now())))
	try("the mark of another's idea removed", broker.Remove("ideas", "req|abcdefgh"))
	try("a mark for no idea of its own", broker.Put("ideas", broker.T("req|new"), broker.T("i1|9999999999999")))
	try("a need that nobody is named for", broker.Append("report", broker.AppendOptions{Keep: broker.KeepActivity}, broker.F("agent", "timon"), broker.F("needs", "answer"), broker.F("message", "x")))
	try("a need with no author", broker.Append("report", broker.AppendOptions{Keep: broker.KeepActivity}, broker.F("to", "timon"), broker.F("needs", "answer"), broker.F("message", "x")))
}
