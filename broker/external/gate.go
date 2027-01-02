package external

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	for i, w := range c.Writes {
		guards, err := g.write(c, i, w)
		if err != nil {
			return c, err
		}
		c.Guards = append(c.Guards, guards...)
	}
	return c, nil
}

func (g *gate) write(c broker.Change, i int, w broker.Write) ([]broker.Guard, error) {
	self := g.a.Name
	field, named := plain(w.Field)
	switch w.Key {
	case "cmd":
		switch w.Kind {
		case broker.WriteAppend:
			return nil, g.entry(w, "from", self, "from", "target", "type", "ref", "command", "text_complete", "task", "expires_at", "wake")
		case broker.WriteOpenReader, broker.WriteMoveReader, broker.WriteSettle:
			if field == self {
				return nil, nil
			}
		}
		return nil, g.no("it touches only its own place in the messages")
	case "status":
		return nil, g.entry(w, "agent", self, "agent", "state", "message")
	case "report":
		return nil, g.entry(w, "agent", self, "agent", "kind", "message", "text_complete", "to", "ref")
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
		for name := range o {
			if !slices.Contains([]string{"state", "message", "ts", "auto", "decl_ts", "session", "client", "provider", "model", "client_fp", "claude_config_dir", "tier"}, name) {
				return nil, g.no("it cannot declare %q", name)
			}
		}
		return nil, nil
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
		return g.ask(c, i, w)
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
	seen := map[string]bool{}
	for _, p := range w.Entry {
		if seen[p.Name] || !slices.Contains(names, p.Name) {
			return g.no("an entry of %s with %q", w.Key, p.Name)
		}
		seen[p.Name] = true
		v, ok := plain(p.Value)
		switch {
		case p.Name == author && (!ok || v != self):
			return g.no("it writes in its own name only, not as %q", v)
		case p.Name == "type" && !slices.Contains([]string{"directive", "reply", "blocked", "ask"}, v):
			return g.no("a message of type %q", v)
		}
	}
	if !seen[author] {
		return g.no("an entry of %s that does not say who wrote it", w.Key)
	}
	return nil
}

// kept are the fields of a request that say who asked what, or that others set.
var kept = []string{"id", "thread", "from", "target", "created_at", "expires_at", "provenance", "reason", "retro_of", "paths", "prefixes",
	"priority", "priority_by", "priority_at", "merged", "merged_steps", "closed_on_merge", "delivered", "reopened", "parallel", "abandoned_steps"}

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
	if p, ok := req["accepted_by"].(map[string]any); ok && !(p["pid"] == nil || p["pid"] == json.Number("0")) {
		return nil, g.no("it cannot name a process of this machine")
	}
	if !there {
		if req["from"] != g.a.Name {
			return nil, g.no("it sends a request in its own name only")
		}
		for _, name := range append([]string{"accepted_by", "accepted_at"}, kept[slices.Index(kept, "priority"):]...) {
			if _, has := req[name]; has {
				return nil, g.no("a new request with %q", name)
			}
		}
		if next["state"] != "requested" || next["owner"] != req["target"] {
			return nil, g.no("a new request is for its target to accept")
		}
		return guard, nil
	}
	old, err := object(broker.T(was), nil)
	if err != nil {
		return nil, g.no("the request %s cannot be read: %v", task, err)
	}
	oldReq, _ := old["request"].(map[string]any)
	if oldReq == nil || oldReq["target"] != g.a.Name {
		return nil, g.no("%s is not a request to it", task)
	}
	if !reflect.DeepEqual(old["owner"], next["owner"]) {
		return nil, g.no("it cannot give %s to another", task)
	}
	for _, name := range kept {
		if !reflect.DeepEqual(oldReq[name], req[name]) {
			return nil, g.no("it cannot change %q of %s", name, task)
		}
	}
	return guard, nil
}

// ask checks a field of the asks: of an ask of this agent, never with an answer the person
// did not give.
func (g *gate) ask(c broker.Change, i int, w broker.Write) ([]broker.Guard, error) {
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
	case w.Kind == broker.WriteRemove: // one that is over, which agentbus clears as it goes
		if at, err := strconv.ParseInt(rows[id+"|e"], 10, 64); err == nil && at < g.asksAt.UnixMilli() {
			return guard, nil
		}
		return nil, g.no("it cannot remove an ask that is not over")
	case w.Kind != broker.WritePut:
	case named && field == slot:
		return guard, nil
	case named && authorOf(rows[id]) == g.a.Name:
		v, ok := plain(w.Value)
		q, answer := strings.CutPrefix(part, "a|")
		switch {
		case part == "s" && ok && (v == "replaced" || v == "withdrawn" || v == "answered" && g.answered(rows, id)):
			return guard, nil
		case part == "e" || part == "r" || part == "c":
			return guard, nil
		case answer && rows[field] == "":
			o, err := object(w.Value, c.Writes)
			if err == nil && o["withdrawn"] == true && o["by"] == g.a.Name && o["choice"] == nil {
				return guard, nil
			}
			return nil, g.no("only the person answers %s", q)
		}
	case !named && len(w.Field) <= 2 && w.Field[0].Kind == broker.PartRef: // a new ask, under the id of its message
		if m := c.Writes[w.Field[0].Ref]; m.Key != "cmd" || m.Kind != broker.WriteAppend {
			return nil, g.no("an ask without its message")
		}
		part := ""
		if len(w.Field) == 2 {
			part = w.Field[1].Text
		}
		switch q, answer := strings.CutPrefix(part, "|a|"); {
		case part == "":
			if o, err := object(w.Value, c.Writes); err != nil || o["from"] != g.a.Name {
				return nil, g.no("it asks in its own name only")
			} else if qs, _ := o["questions"].([]any); slices.ContainsFunc(qs, func(q any) bool { m, _ := q.(map[string]any); return m["install"] != nil }) {
				return nil, g.no("it cannot ask to install a program")
			}
			return guard, nil
		case part == "|q" || part == "|s" || part == "|e":
			return guard, nil
		case answer: // carried from the ask it replaces
			v, ok := plain(w.Value)
			for f, had := range rows {
				if id, is := strings.CutSuffix(f, "|a|"+q); is && ok && had == v && authorOf(rows[id]) == g.a.Name {
					return guard, nil
				}
			}
			return nil, g.no("only the person answers %s", q)
		}
	}
	return nil, g.no("it asks its own questions, nothing else in the asks")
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
		return nil // the mark of an add, so that a second try makes no second idea
	case w.Kind == broker.WritePut && !named && (len(w.Field) == 2 || len(w.Field) == 3 && w.Field[2].Text == "|s") &&
		w.Field[0].Text == "i" && w.Field[1].Kind == broker.PartRef && c.Writes[w.Field[1].Ref].Key == "ideas":
		if len(w.Field) == 3 {
			if v, ok := plain(w.Value); ok && v == "to discuss" {
				return nil
			}
			return g.no("only the person decides on an idea")
		}
		if o, err := object(w.Value, c.Writes); err == nil && o["by"] == g.a.Name {
			return nil
		}
		return g.no("it adds an idea in its own name only")
	}
	return g.no("it adds ideas, and changes none")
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
	var s strings.Builder
	for _, p := range t {
		switch {
		case p.Kind == broker.PartText:
			s.WriteString(p.Text)
		case p.Kind == broker.PartRef && writes[p.Ref].Kind == broker.WriteAppend:
			s.WriteString("1-1")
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
