package external

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// The records an agent that takes part may write, each under the rule of its case in
// gate.write. Every other one is closed: a test holds the two lists to the kinds that
// bus/ writes.
var (
	Open   = []string{"cmd", "status", "report", "notify", "agents", "handoff", "receiver:*", "board", "asks", "ideas"}
	Closed = []string{
		"verdicts", "retros", "retros:rejected", "plan", "plan:facts", "plan:ignore", "plan:unplanned", "plan:next", "plan:draft", "gate:*", "swaps",
		"health", "health:log", "health:notes", "quota:hist", "change:*", "missions:*", "checks", "resume", "park", "events", "selfrepair",
		"pophold", "autopop", "audit", "mergequeue:dropped", "onboarding:answers", "merge:used", "mergeyes:*", "guardyes:*", "drainyes:*", "installyes:*",
		"retroyes:*", "promote:open", "promoteyes:*", "promote:used", "modelyes:*", "modelfollow:*", "person", "rejected", "person:pinned",
		"project-id", "project-copy", "restored", "losable", "services", "wake:*", "checkback", "run", "held", "hostops", "quota", "pause", "fallback",
		"usage", "budget", "tokens", "tokens:q15", "archive-id", "sessions", "doctor", "pilot", "dispatch", "conductor", "armed:*", "outbox:*",
		"outbox:*:result", "inbox:*", "swap:*", "observed", "context", "health:daily", "notified", "mergequeue", "ci", "conflicts", "mergequeue:due",
		"mergequeue:said", "mergequeue:asked", "missionops", "missionops:results", "seen", "background:*", "bgtasks:*", "helpers", "ciuse:*", "reboot",
		"cihist", "mining",
	}
)

// Check is whether agent a may ask r of the project behind b: r itself, with the guards
// that hold what was read here, or the refusal. Requests are judged as they come, whoever
// wrote them: agentbus's own rules are in the client, which an agent need not use.
func Check(ctx context.Context, b broker.Broker, a Agent, r wire.Request) (wire.Request, error) {
	g := gate{ctx: ctx, b: b, a: a}
	switch r.Op {
	case wire.OpHello, wire.OpGet, wire.OpList, wire.OpRead:
		return r, nil
	case wire.OpTake, wire.OpAck, wire.OpApply:
		if a.Right != TakePart {
			return r, g.no("the person let it read only")
		}
	default:
		return r, g.no("%q is not for an external agent", r.Op)
	}
	// The broker does what Op names. Anything else in the request would be judged in its place.
	carried := 0
	for _, there := range []bool{r.Take != nil, r.Ack != nil, r.Apply != nil} {
		if there {
			carried++
		}
	}
	if carried != 1 {
		return r, g.no("a request that is not one thing")
	}
	switch {
	case r.Op == wire.OpTake && r.Take != nil:
		if r.Take.Journal != "cmd" || r.Take.Reader != a.Name {
			return r, g.no("it takes only its own messages")
		}
		return r, nil
	case r.Op == wire.OpAck && r.Ack != nil:
		if r.Ack.Journal != "cmd" || r.Ack.Reader != a.Name {
			return r, g.no("it confirms only its own messages")
		}
		ack := *r.Ack
		c, err := g.change(ack.Change)
		ack.Change, r.Ack = c, &ack
		return r, err
	case r.Op == wire.OpApply && r.Apply != nil:
		c, err := g.change(*r.Apply)
		r.Apply = &c
		return r, err
	}
	return r, g.no("%q without what it asks", r.Op)
}

type gate struct {
	ctx context.Context
	b   broker.Broker
	a   Agent

	asks   *broker.Found // as read for this change, nil before
	asksAt time.Time
}

func (g *gate) no(format string, a ...any) error {
	return &broker.Error{Kind: broker.ErrDenied, Text: fmt.Sprintf("broker: %s is an external agent: %s", g.a.Name, fmt.Sprintf(format, a...))}
}

// change is c with what its writes are judged on held by guards.
func (g *gate) change(c broker.Change) (broker.Change, error) {
	if err := c.Check(); err != nil { // the texts below are then known to be well made
		return c, err
	}
	c.Guards = slices.Clone(c.Guards)
	for _, w := range c.Writes {
		if !sound(w) {
			return c, g.no("a write of %s in a form agentbus never uses", w.Key)
		}
	}
	for _, w := range c.Writes {
		guards, err := g.write(c, w)
		if err != nil {
			return c, err
		}
		c.Guards = append(c.Guards, guards...)
	}
	return c, nil
}

// sound is whether w is written in the one form that broker.Join gives. A field has others,
// with an empty part, say, which the broker writes all the same: one rule below would know it
// and the next would not. A part holds nothing that its kind does not use.
func sound(w broker.Write) bool {
	texts := []broker.Text{w.Field, w.Value}
	for _, p := range w.Entry {
		texts = append(texts, p.Value)
	}
	for _, t := range texts {
		for _, p := range t {
			only := broker.Part{Kind: p.Kind}
			switch p.Kind {
			case broker.PartText:
				only.Text = p.Text
			case broker.PartNow:
				only.Add = p.Add
			case broker.PartRef:
				only.Ref = p.Ref
			}
			if p != only {
				return false
			}
		}
	}
	return slices.Equal(w.Field, broker.Join(w.Field))
}

func (g *gate) write(c broker.Change, w broker.Write) ([]broker.Guard, error) {
	self := g.a.Name
	field, named := plain(w.Field)
	switch w.Key {
	case "cmd":
		switch w.Kind {
		case broker.WriteAppend:
			return nil, g.entry(w, "from", self, "from", "target", "type", "ref", "command", "text_complete", "task", "expires_at", "wake", "needs")
		case broker.WriteOpenReader, broker.WriteMoveReader, broker.WriteSettle:
			if field == self {
				return nil, nil
			}
		}
		return nil, g.no("it touches only its own place in the messages")
	case "status":
		return nil, g.entry(w, "agent", self, "agent", "state", "message")
	case "report":
		return nil, g.entry(w, "agent", self, "agent", "kind", "message", "full", "text_complete", "to", "ref", "needs", "task", "actions")
	case "notify":
		return nil, g.entry(w, "from", self, "from", "message")
	case "agents":
		if w.Kind != broker.WritePut || !named || field != self {
			return nil, g.no("it declares only its own state")
		}
		o, err := object(w.Value, c.Writes)
		if err != nil {
			return nil, g.no("its state: %v", err)
		}
		// A process named here would be taken for the agent: the person's own shell, say.
		return nil, g.holds("its state", o, ownState)
	case "handoff":
		if w.Kind == broker.WriteRemove && field == self {
			return nil, nil
		}
		return nil, g.no("it has no terminal to hand off")
	case broker.Key("receiver:" + self):
		switch w.Kind {
		case broker.WriteDrop:
			return nil, nil
		case broker.WriteSet, broker.WriteExpire:
			if w.Expiry > 0 && w.Expiry <= 10*time.Minute {
				return nil, nil
			}
		}
		return nil, g.no("its lease must end by itself")
	case "board":
		if w.Kind != broker.WritePut || !named || field == "" {
			return nil, g.no("it sends requests and answers its own, nothing else on the board")
		}
		return g.request(c, field, w)
	case "asks":
		return g.ask(c, w)
	case "ideas":
		return nil, g.idea(c, w)
	}
	return nil, g.no("%s is not open to it", w.Key)
}

// entry checks an entry of an activity journal: of this agent, and with no field that
// says more of its author.
func (g *gate) entry(w broker.Write, author, self string, names ...string) error {
	if w.Kind != broker.WriteAppend {
		return g.no("it only adds to %s", w.Key)
	}
	if w.Append != (broker.AppendOptions{Keep: broker.KeepActivity}) {
		return g.no("%s keeps its entries as agentbus says", w.Key)
	}
	seen, said := map[string]bool{}, map[string]string{}
	for _, p := range w.Entry {
		if seen[p.Name] || !slices.Contains(names, p.Name) {
			return g.no("an entry of %s with %q", w.Key, p.Name)
		}
		seen[p.Name] = true
		v, ok := plain(p.Value)
		said[p.Name] = v
		switch {
		case !ok && p.Name != "ref" && p.Name != "expires_at":
			return g.no("an entry of %s whose %q is known only later", w.Key, p.Name)
		case p.Name == author && v != self:
			return g.no("it writes in its own name only, not as %q", v)
		case p.Name == "type" && !slices.Contains([]string{"directive", "reply", "blocked", "ask"}, v):
			return g.no("a message of type %q", v)
		case p.Name == "needs" && v != "answer" && v != "read":
			return g.no("a need of %q", v)
		case p.Name == "task" && !taskName.MatchString(v):
			return g.no("a task named %q", v)
		}
	}
	if !seen[author] {
		return g.no("an entry of %s that does not say who wrote it", w.Key)
	}
	if seen["needs"] {
		return g.fromAgents(said["to"] + "," + said["target"])
	}
	return nil
}

// fromAgents refuses a need put to anyone but an agent that has declared itself here. The
// person is none, and a report to nobody is for them: what an external agent wants of them
// is an ask.
func (g *gate) fromAgents(names string) error {
	to := strings.FieldsFunc(names, func(r rune) bool { return r == ',' })
	if len(to) == 0 {
		return g.no("what it needs of the person, it asks with agentbus ask")
	}
	got, err := g.b.Get(g.ctx, broker.Fields("agents", to...))
	if err != nil {
		return err
	}
	for _, name := range to {
		if _, there := got.Found[0].Fields[name]; !there {
			return g.no("%s is no agent here, and it may say what it needs to agents only: it asks the person with agentbus ask", name)
		}
	}
	return nil
}

// taskName is bus.ValidName's rule.
var taskName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// kind is what a field of a record may hold. bus reads each record into a struct: a value
// of another kind would make the record unreadable, and stop what reads them all.
type kind int

const (
	text  kind = iota
	whole      // a number an int64 holds
	yesNo
	texts
	entryID
	steps // OpenStep
)

var (
	wholeRE = regexp.MustCompile(`^(0|[1-9][0-9]{0,17})$`)
	idRE    = regexp.MustCompile(`^[0-9]{1,18}-[0-9]{1,18}$`)
)

func (k kind) holds(v any) bool {
	s, isText := v.(string)
	all := func(one func(any) bool) bool {
		l, is := v.([]any)
		return is && !slices.ContainsFunc(l, func(v any) bool { return !one(v) })
	}
	switch k {
	case text:
		return isText
	case whole:
		n, is := v.(json.Number)
		return is && wholeRE.MatchString(n.String())
	case yesNo:
		_, is := v.(bool)
		return is
	case texts:
		return all(text.holds)
	case entryID:
		return isText && idRE.MatchString(s)
	case steps:
		return all(func(v any) bool {
			o, _ := v.(map[string]any)
			for name, v := range o {
				if name != "branch" && name != "commit" || !text.holds(v) {
					return false
				}
			}
			return o["branch"] != nil
		})
	}
	return false
}

// holds refuses o when it has a field that may does not name, or that holds another kind.
func (g *gate) holds(what string, o map[string]any, may map[string]kind) error {
	for name, v := range o {
		k, there := may[name]
		if !there {
			return g.no("%s with %q", what, name)
		}
		if !k.holds(v) {
			return g.no("%s whose %q cannot be read", what, name)
		}
	}
	return nil
}

// What an external agent writes in each record, and nothing else.
var (
	ownState = map[string]kind{"state": text, "message": text, "ts": whole, "auto": text, "decl_ts": whole, "session": text, "client": text,
		"provider": text, "model": text, "client_fp": text, "claude_config_dir": text, "tier": text}
	newEntry   = map[string]kind{"owner": text, "state": text, "updated": whole}
	newRequest = map[string]kind{"id": text, "thread": text, "from": text, "target": text, "created_at": whole, "expires_at": whole, "delivery": text,
		"provenance": text, "reason": text, "paths": texts, "prefixes": texts}
	movedEntry   = map[string]kind{"state": text, "updated": whole}
	movedRequest = map[string]kind{"accepted_at": whole, "blocked_reason": text, "response_id": entryID, "responded_at": whole, "commit": text,
		"branch": text, "work_branch": text, "review_note": text, "review_base": text, "review_more": yesNo, "review_n": whole, "open_steps": steps,
		"closed_unaccepted": text, "reported_at": whole, "report_id": entryID}
	newAsk      = map[string]kind{"from": text, "title": text, "task": text}
	newQuestion = map[string]kind{"id": text, "header": text, "question": text, "context": text}
	newOption   = map[string]kind{"label": text, "description": text, "recommended": yesNo}
	withdrawal  = map[string]kind{"withdrawn": yesNo, "by": text, "text": text, "at": whole}
	newIdea     = map[string]kind{"title": text, "text": text, "by": text, "at": whole, "source": text}
)

// without is o less the field name.
func without(o map[string]any, name string) map[string]any {
	o = maps.Clone(o)
	delete(o, name)
	return o
}

// changed is the fields of next that are not as in old; gone, the name of one that next has
// lost though may does not name it.
func changed(old, next map[string]any, may map[string]kind) (diff map[string]any, gone string) {
	diff = map[string]any{}
	for name, v := range next {
		if was, there := old[name]; !there || !reflect.DeepEqual(was, v) {
			diff[name] = v
		}
	}
	for name := range old {
		_, there := next[name]
		if _, free := may[name]; !there && !free {
			gone = name
		}
	}
	return diff, gone
}

// request checks an entry of the board: a new request of this agent, or one from it or to
// it, which stays what it was.
func (g *gate) request(c broker.Change, task string, w broker.Write) ([]broker.Guard, error) {
	next, err := object(w.Value, c.Writes)
	if err != nil {
		return nil, g.no("the request %s: %v", task, err)
	}
	req, _ := next["request"].(map[string]any)
	if req == nil {
		return nil, g.no("%s on the board without a request", task)
	}
	got, err := g.b.Get(g.ctx, broker.Fields("board", task))
	if err != nil {
		return nil, err
	}
	was, there := got.Found[0].Fields[task]
	guard := []broker.Guard{broker.FieldWas("board", task, got.Found[0].Fields)}
	if !there {
		return guard, g.sent(c, task, w, next, req)
	}
	old, err := object(broker.T(was), nil)
	if err != nil {
		return nil, g.no("the request %s cannot be read: %v", task, err)
	}
	oldReq, _ := old["request"].(map[string]any)
	if oldReq == nil || oldReq["target"] != g.a.Name {
		return nil, g.no("%s is not a request to it", task)
	}
	// A process named here would be taken for the agent: the one there stays, or goes.
	by, had := oldReq["accepted_by"]
	if now, there := req["accepted_by"]; there && !(had && reflect.DeepEqual(by, now)) {
		return nil, g.no("it cannot name a process of this machine")
	}
	for _, part := range []struct {
		old, next map[string]any
		may       map[string]kind
	}{{without(old, "request"), without(next, "request"), movedEntry}, {without(oldReq, "accepted_by"), without(req, "accepted_by"), movedRequest}} {
		diff, gone := changed(part.old, part.next, part.may)
		if gone != "" {
			return nil, g.no("it cannot remove %q of %s", gone, task)
		}
		if err := g.holds("a change of "+task, diff, part.may); err != nil {
			return nil, err
		}
	}
	if was, now := old["state"], next["state"]; was != now {
		if was == "done" || was == "superseded" {
			return nil, g.no("%s is over", task)
		}
		if s, _ := now.(string); !slices.Contains([]string{"accepted", "blocked", "review", "done"}, s) {
			return nil, g.no("a request made %q", now)
		}
	}
	return guard, nil
}

// sent checks a request that this change makes: its message goes with it, and its id
// is that message's. One whose message is not there would stop every read of the board.
func (g *gate) sent(c broker.Change, task string, w broker.Write, next, req map[string]any) error {
	if !taskName.MatchString(task) {
		return g.no("a task named %q", task)
	}
	if req["from"] != g.a.Name {
		return g.no("it sends a request in its own name only")
	}
	if err := g.holds("a new request", without(next, "request"), newEntry); err != nil {
		return err
	}
	if err := g.holds("a new request", req, newRequest); err != nil {
		return err
	}
	if next["state"] != "requested" || next["owner"] != req["target"] || req["delivery"] != "queued" {
		return g.no("a new request is for its target to accept")
	}
	for i, m := range c.Writes {
		if m.Key != "cmd" || m.Kind != broker.WriteAppend || !refersTo(w.Value, c.Writes, i) {
			continue
		}
		said := map[string]string{}
		for _, p := range m.Entry {
			said[p.Name], _ = plain(p.Value)
		}
		if said["type"] != "directive" || said["target"] != req["target"] || said["task"] != task {
			break
		}
		if thread := req["thread"]; said["ref"] == "" && thread != req["id"] || said["ref"] != "" && thread != said["ref"] {
			break
		}
		return nil
	}
	return g.no("a new request without its message")
}

// refersTo is whether the request in v has for id that of the entry that write i adds. Read
// twice, with other ids each time: one written by hand stays the same.
func refersTo(v broker.Text, writes []broker.Write, i int) bool {
	for _, ms := range []string{"1", "2"} {
		o, err := objectAt(v, writes, ms)
		if err != nil {
			return false
		}
		if req, _ := o["request"].(map[string]any); req == nil || req["id"] != fmt.Sprintf("%s-%d", ms, i) {
			return false
		}
	}
	return true
}

// ask checks a field of the asks: of an ask of this agent, never with an answer the person
// did not give.
func (g *gate) ask(c broker.Change, w broker.Write) ([]broker.Guard, error) {
	if g.asks == nil {
		got, err := g.b.Get(g.ctx, broker.All("asks"))
		if err != nil {
			return nil, err
		}
		g.asks, g.asksAt = &got.Found[0], got.Time
	}
	rows := g.asks.Fields
	guard := []broker.Guard{broker.Unchanged("asks", g.asks.Rev)}
	field, named := plain(w.Field)
	slot := "open:" + g.a.Name
	id, part, _ := strings.Cut(field, "|")
	switch {
	case w.Kind == broker.WriteRemove && field == slot:
		return guard, nil
	case w.Kind == broker.WriteRemove && named: // one that is over, which agentbus clears as it goes
		if at, err := strconv.ParseInt(rows[id+"|e"], 10, 64); err == nil && at < g.asksAt.UnixMilli() {
			return guard, nil
		}
		return nil, g.no("it cannot remove an ask that is not over")
	case w.Kind != broker.WritePut:
	case named && field == slot:
		// The answers of the ask in this slot are those a new one may carry: it is never an old one.
		_, err := g.asked(c, w.Value)
		return guard, err
	case named && authorOf(rows[id]) == g.a.Name:
		v, ok := plain(w.Value)
		q, answer := strings.CutPrefix(part, "a|")
		switch {
		case part == "s" && ok && (v == "replaced" || v == "withdrawn" || v == "answered" && g.answered(rows, id)):
			return guard, nil
		case part == "e" && keptFor7Days(w.Value):
			return guard, nil
		case part == "r" && rows[id+"|s"] == "open" && rows[field] == "":
			_, err := g.asked(c, w.Value)
			return guard, err
		case part == "c" && ok && g.sameIn(c, rows, id, v):
			return guard, nil
		case part == "c":
			return nil, g.no("an answer to one question would go to another: give the questions of the new ask new ids")
		case answer && rows[field] == "" && rows[id+"|s"] == "open":
			o, err := object(w.Value, c.Writes)
			if err == nil && o["withdrawn"] == true && o["by"] == g.a.Name && g.holds("", o, withdrawal) == nil {
				return guard, nil
			}
			return nil, g.no("only the person answers %s", q)
		}
	case !named && w.Field[0].Kind == broker.PartRef: // a new ask, under the id of its message
		part, ok := plain(w.Field[1:])
		if !ok {
			break
		}
		asked, err := g.asked(c, w.Field[:1])
		if err != nil {
			return nil, err
		}
		v, ok := plain(w.Value)
		switch q, answer := strings.CutPrefix(part, "|a|"); {
		case part == "":
			return guard, nil
		case part == "|q":
			if ok && sameIDs(v, asked) {
				return guard, nil
			}
			return nil, g.no("an ask that does not say its questions")
		case part == "|s":
			if ok && (v == "open" || v == "answered" && g.allCarried(c, w.Field[0].Ref, asked)) {
				return guard, nil
			}
			return nil, g.no("its ask waits for the person")
		case part == "|e" && keptFor7Days(w.Value):
			return guard, nil
		case answer: // carried from the open ask it replaces
			was := rows[slot]
			if had, is := rows[was+"|a|"+q]; ok && is && had == v && rows[was+"|s"] == "open" && authorOf(rows[was]) == g.a.Name {
				if same := questionsOf(rows[was])[q]; same != "" && same == asked[q] {
					return guard, nil
				}
			}
			return nil, g.no("only the person answers %s: an answer stays with its question, title and context included", q)
		}
	}
	return nil, g.no("it asks its own questions, nothing else in the asks")
}

// keptFor7Days is bus's askRetention: when an ask that is over goes.
func keptFor7Days(v broker.Text) bool { return slices.Equal(v, broker.Later(7*24*time.Hour)) }

// sameIn is whether each question of the list ids is the same in ask id and in the new one
// that this change puts in its place: the person's answer to the first goes to the second.
func (g *gate) sameIn(c broker.Change, rows map[string]string, id, ids string) bool {
	i := slices.IndexFunc(c.Writes, func(w broker.Write) bool {
		f, named := plain(w.Field)
		return w.Key == "asks" && w.Kind == broker.WritePut && named && f == id+"|r"
	})
	if i < 0 {
		return false
	}
	next, err := g.asked(c, c.Writes[i].Value)
	if err != nil {
		return false
	}
	old := questionsOf(rows[id])
	for _, q := range strings.FieldsFunc(ids, func(r rune) bool { return r == ',' }) {
		if old[q] == "" || old[q] != next[q] {
			return false
		}
	}
	return true
}

// proven starts the ids of the questions whose answer agentbus acts on by itself: an
// installation, a promotion, a check of the plan.
var proven = []string{"codeintel-", "promote-", "check-"}

// asked is the new ask that this change puts under id, the reference to its message: each
// of its questions, as questionsOf gives them.
func (g *gate) asked(c broker.Change, id broker.Text) (map[string]string, error) {
	if len(id) != 1 || id[0].Kind != broker.PartRef {
		return nil, g.no("an ask that this change does not make")
	}
	m, said := c.Writes[id[0].Ref], map[string]string{}
	for _, p := range m.Entry {
		said[p.Name], _ = plain(p.Value)
	}
	if m.Key != "cmd" || m.Kind != broker.WriteAppend || said["type"] != "ask" || said["target"] != "people" {
		return nil, g.no("an ask without its message")
	}
	var def map[string]any
	for _, w := range c.Writes {
		if w.Key != "asks" || w.Kind != broker.WritePut || !slices.Equal(w.Field, id) {
			continue
		}
		raw, ok := plain(w.Value)
		o, err := object(broker.T(raw), nil)
		switch {
		case def != nil:
			return nil, g.no("an ask put twice")
		case !ok || err != nil || o["from"] != g.a.Name:
			return nil, g.no("it asks in its own name only")
		}
		def = o
	}
	qs, _ := def["questions"].([]any)
	if err := g.holds("an ask", without(def, "questions"), newAsk); err != nil {
		return nil, err
	}
	for _, q := range qs {
		q, _ := q.(map[string]any)
		if q["install"] != nil {
			return nil, g.no("it cannot ask to install a program")
		}
		if err := g.holds("a question", without(q, "options"), newQuestion); err != nil {
			return nil, err
		}
		id, _ := q["id"].(string)
		if !taskName.MatchString(id) || slices.ContainsFunc(proven, func(p string) bool { return strings.HasPrefix(id, p) }) {
			return nil, g.no("a question named %q", id)
		}
		options, _ := q["options"].([]any)
		for _, o := range options {
			o, _ := o.(map[string]any)
			if err := g.holds("an option", o, newOption); err != nil {
				return nil, err
			}
			if o["label"] == nil {
				return nil, g.no("an option without a label")
			}
		}
		if q["header"] == nil || q["question"] == nil || len(options) == 0 {
			return nil, g.no("a question that does not say what it asks")
		}
	}
	asked := questions(def)
	if len(qs) == 0 || len(asked) != len(qs) {
		return nil, g.no("an ask whose questions cannot be told apart")
	}
	return asked, nil
}

// questions are those of an ask, by id, each with all that the person reads with it. bus
// carries an answer when the header, the question and the labels are the same
// (bus.SameQuestion); "May I?" under another title or context is another question.
func questions(def map[string]any) map[string]string {
	out := map[string]string{}
	qs, _ := def["questions"].([]any)
	for _, q := range qs {
		m, _ := q.(map[string]any)
		if id, _ := m["id"].(string); id != "" {
			words, _ := json.Marshal([]any{def["title"], m})
			out[id] = string(words)
		}
	}
	return out
}

func questionsOf(raw string) map[string]string {
	def, err := object(broker.T(raw), nil)
	if err != nil {
		return nil
	}
	return questions(def)
}

func sameIDs(list string, asked map[string]string) bool {
	ids := strings.Split(list, ",")
	return len(ids) == len(asked) && !slices.ContainsFunc(ids, func(id string) bool { return asked[id] == "" })
}

// allCarried is whether c carries an answer to each question of the new ask of write ref;
// each is checked as it is met.
func (g *gate) allCarried(c broker.Change, ref int, asked map[string]string) bool {
	left := maps.Clone(asked)
	for _, w := range c.Writes {
		if w.Key == "asks" && w.Kind == broker.WritePut && len(w.Field) == 2 && w.Field[0].Kind == broker.PartRef && w.Field[0].Ref == ref {
			if q, is := strings.CutPrefix(w.Field[1].Text, "|a|"); is {
				delete(left, q)
			}
		}
	}
	return len(left) == 0
}

// answered is whether the person answered one question of the ask id.
func (g *gate) answered(rows map[string]string, id string) bool {
	for f, v := range rows {
		if strings.HasPrefix(f, id+"|a|") {
			if o, err := object(broker.T(v), nil); err == nil && o["withdrawn"] != true {
				return true
			}
		}
	}
	return false
}

func authorOf(def string) string {
	o, err := object(broker.T(def), nil)
	if err != nil {
		return ""
	}
	from, _ := o["from"].(string)
	return from
}

// idea checks a field of the ideas: of one this change adds, in this agent's name.
func (g *gate) idea(c broker.Change, w broker.Write) error {
	field, named := plain(w.Field)
	switch {
	case w.Kind == broker.WriteAdd && field == "seq" && w.N == 1:
		return nil
	case (w.Kind == broker.WriteRemove || w.Kind == broker.WritePut) && named && strings.HasPrefix(field, "req|"):
		// The mark of an add, so that a second try makes no second idea: a new one for the idea
		// added here, or one whose day has passed.
		if w.Kind == broker.WritePut && !(len(w.Value) == 4 && g.added(c, w.Value[:2]) && slices.Equal(w.Value[2:], broker.Join(broker.T("|"), broker.Now()))) {
			break
		}
		got, err := g.b.Get(g.ctx, broker.Fields("ideas", field))
		if err != nil {
			return err
		}
		mark, there := got.Found[0].Fields[field]
		_, ms, _ := strings.Cut(mark, "|")
		if at, err := strconv.ParseInt(ms, 10, 64); there && err == nil && at >= got.Time.Add(-24*time.Hour).UnixMilli() {
			return g.no("the mark of another's idea")
		}
		return nil
	case w.Kind == broker.WritePut && len(w.Field) == 2 && g.added(c, w.Field):
		o, err := object(w.Value, c.Writes)
		if err != nil || o["by"] != g.a.Name {
			return g.no("it adds an idea in its own name only")
		}
		return g.holds("an idea", o, newIdea)
	case w.Kind == broker.WritePut && len(w.Field) == 3 && g.added(c, w.Field[:2]) && w.Field[2] == broker.Part{Text: "|s"}:
		if v, ok := plain(w.Value); ok && v == "to discuss" {
			return nil
		}
		return g.no("only the person decides on an idea")
	}
	return g.no("it adds ideas, and changes none")
}

// added is whether id is that of an idea whose number this change takes.
func (g *gate) added(c broker.Change, id broker.Text) bool {
	return len(id) == 2 && id[0] == broker.Part{Text: "i"} && id[1].Kind == broker.PartRef &&
		c.Writes[id[1].Ref].Key == "ideas" && c.Writes[id[1].Ref].Kind == broker.WriteAdd
}

// plain is t's text, false when a part of it is known only at the write.
func plain(t broker.Text) (string, bool) {
	var b strings.Builder
	for _, p := range t {
		if p.Kind != broker.PartText {
			return "", false
		}
		b.WriteString(p.Text)
	}
	return b.String(), true
}

var fieldName = regexp.MustCompile(`^[a-z0-9_]+$`)

// object is the JSON object that t will be once the broker knows its parts, each of them
// standing here for a likely one. Go's readers match a name whatever its case and keep the
// last of two: a name in capitals or there twice would be read otherwise than here, so it
// is refused.
func object(t broker.Text, writes []broker.Write) (map[string]any, error) {
	return objectAt(t, writes, "1")
}

// objectAt is object when the entry of write i gets the id ms-i.
func objectAt(t broker.Text, writes []broker.Write, ms string) (map[string]any, error) {
	var s strings.Builder
	for _, p := range t {
		switch {
		case p.Kind == broker.PartText:
			s.WriteString(p.Text)
		case p.Kind == broker.PartRef && writes[p.Ref].Kind == broker.WriteAppend:
			fmt.Fprintf(&s, "%s-%d", ms, p.Ref)
		default:
			s.WriteString("1")
		}
	}
	d := json.NewDecoder(bytes.NewReader([]byte(s.String())))
	d.UseNumber()
	v, err := value(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	return o, nil
}

func value(d *json.Decoder, depth int) (any, error) {
	if depth > 20 {
		return nil, errors.New("JSON nested too deep")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		o := map[string]any{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			name, _ := k.(string)
			if _, twice := o[name]; twice || !fieldName.MatchString(name) {
				return nil, fmt.Errorf("the field %q", name)
			}
			if o[name], err = value(d, depth+1); err != nil {
				return nil, err
			}
		}
		_, err := d.Token()
		return o, err
	case json.Delim('['):
		l := []any{}
		for d.More() {
			v, err := value(d, depth+1)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		_, err := d.Token()
		return l, err
	}
	return t, nil
}
