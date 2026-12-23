package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Ideas (ideas slice 1, architect's report 1794598756532-0): the project's
// ideas in the {p}:ideas hash, which live for months, unlike asks. Flat
// fields; every rule reads, decides here, then writes with one guarded
// broker.Apply, at the broker's time:
//
//	seq        the last number given: ids stay short, i12
//	<id>       the definition JSON {title, text, by, at, source}; never rewritten
//	<id>|s     the state: to discuss, decided, doing, later, dropped
//	<id>|log   the audit: a JSON list of {from, to, by, at}, the newest ideaLogMax
//
// An idea always starts at "to discuss", and anyone may add one. Only a
// person sets a state: the CLI refuses an agent's environment, and
// SetIdeaState refuses a name registered as an agent of the project or a reserved
// one. That is a guard against accidents and an audit, not a proof: agents
// run under the person's uid, so a deliberate `--as <person>` or a raw HSET
// is not stopped (docs/operator-notes.md, Ideas).

// The five states. No state is final: dropped can go back to discussion.
// Later (ideas-triage, the person's yes / later / no) is an idea kept for
// another time, neither decided nor dropped.
const (
	IdeaToDiscuss = "to discuss"
	IdeaDecided   = "decided"
	IdeaDoing     = "doing"
	IdeaLater     = "later"
	IdeaDropped   = "dropped"
)

// IdeaStates are the states in their order of life.
var IdeaStates = []string{IdeaToDiscuss, IdeaDecided, IdeaDoing, IdeaLater, IdeaDropped}

// Idea limits.
const (
	IdeaMaxTitle  = 100
	IdeaMaxText   = 2000
	IdeaMaxSource = 200
	ideaLogMax    = 50
)

// IdeasKey is the {p}:ideas hash.
func IdeasKey(project string) string { return project + ":ideas" }

// ParseIdeaState reads a state as typed: case and - or _ for the space do
// not matter, and "discuss" is "to discuss".
func ParseIdeaState(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ").Replace(s)))
	if s == "discuss" {
		return IdeaToDiscuss, true
	}
	for _, st := range IdeaStates {
		if s == st {
			return st, true
		}
	}
	return "", false
}

// reservedPeople are names a person may not set a state as: the bus's own
// senders and placeholders, never a person.
var reservedPeople = []string{"agentbus", "dispatch", "anonymous", "pilot", PeopleTarget, "conductor"}

// IdeaDef is what an idea is added with; At is set by the broker.
type IdeaDef struct {
	Title  string `json:"title"`
	Text   string `json:"text,omitempty"`
	By     string `json:"by"`
	At     int64  `json:"at"`
	Source string `json:"source,omitempty"` // where it came from: a file, a note, a thread
	// Request, when set, makes the add idempotent (reviewer-codex): a retry
	// with the same id, after a reply lost once the add was done, finds
	// the idea it made instead of making another. Never stored in the
	// definition; its field req|<id> lasts ideaRequestLife.
	Request string `json:"-"`
}

// ideaRequestLife keeps an add's request id this long: retries come within
// seconds, a day is plenty.
const ideaRequestLife = 24 * time.Hour

var ideaRequestRE = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidIdeaRequest: a request id is 8 to 64 letters, digits, - or _.
func ValidIdeaRequest(s string) bool { return ideaRequestRE.MatchString(s) }

// IdeaChange is one state change of the audit.
type IdeaChange struct {
	From string `json:"from"`
	To   string `json:"to"`
	By   string `json:"by"`
	At   int64  `json:"at"`
}

// Idea is one idea as read back.
type Idea struct {
	ID string `json:"id"`
	IdeaDef
	State string       `json:"state"`
	Log   []IdeaChange `json:"log"`
}

// SetBy is the last change's author and time ("", 0 before any).
func (i Idea) SetBy() (string, int64) {
	if len(i.Log) == 0 {
		return "", 0
	}
	l := i.Log[len(i.Log)-1]
	return l.By, l.At
}

// ValidateIdeaDef checks a definition against the limits.
func ValidateIdeaDef(d IdeaDef) error {
	if !ValidName(d.By) {
		return fmt.Errorf("invalid author %q", d.By)
	}
	if err := textField("title", d.Title, IdeaMaxTitle, true); err != nil {
		return err
	}
	if err := textField("text", d.Text, IdeaMaxText, false); err != nil {
		return err
	}
	if err := textField("source", d.Source, IdeaMaxSource, false); err != nil {
		return err
	}
	// No control character: one line for the title and the source, the
	// text may keep its newlines and tabs.
	for _, f := range []struct{ name, v, keep string }{{"title", d.Title, ""}, {"source", d.Source, ""}, {"text", d.Text, "\n\t"}} {
		if strings.ContainsFunc(f.v, func(r rune) bool {
			return (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) && !strings.ContainsRune(f.keep, r)
		}) {
			return fmt.Errorf("the %s holds a control character", f.name)
		}
	}
	return nil
}

// ErrIdeaRefused wraps a refusal of an idea rule; the message says why.
var ErrIdeaRefused = errors.New("idea refused")

// ideasRecord is IdeasKey as the broker names it.
const ideasRecord broker.Key = "ideas"

// AddIdea stores a new idea at "to discuss" and returns its id, or the id the
// same Request made within ideaRequestLife. The broker's floor (Redis 7.2,
// herdr-exit 6.3) has no field expiry, so req|<id> holds "<idea>|<ms>" and
// each add drops the older ones (ideas are few).
func (b *Bus) AddIdea(ctx context.Context, d IdeaDef) (string, error) {
	if err := ValidateIdeaDef(d); err != nil {
		return "", err
	}
	if d.Request != "" && !ValidIdeaRequest(d.Request) {
		return "", fmt.Errorf("invalid request id %q", d.Request)
	}
	def, err := broker.ObjectOf(d)
	if err != nil {
		return "", err
	}
	def["at"] = broker.Now()
	var id string
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(ideasRecord))
		if err != nil {
			return err
		}
		fields, oldest := got.Found[0].Fields, got.Time.Add(-ideaRequestLife).UnixMilli()
		req := "req|" + d.Request
		var c broker.Change
		for f, v := range fields {
			if !strings.HasPrefix(f, "req|") {
				continue
			}
			made, ms, _ := strings.Cut(v, "|")
			at, err := strconv.ParseInt(ms, 10, 64)
			switch old := err != nil || at < oldest; {
			case f == req && !old:
				id = made
				return nil
			case f != req && old:
				// As read: an older build may renew it before the write.
				c.Guards = append(c.Guards, broker.FieldIs(ideasRecord, f, v))
				c.Writes = append(c.Writes, broker.Remove(ideasRecord, f))
			}
		}
		number := len(c.Writes) // the writes after it are named after its result
		next := broker.Join(broker.T("i"), broker.Ref(number))
		c.Writes = append(c.Writes,
			broker.Add(ideasRecord, "seq", 1),
			broker.Put(ideasRecord, next, def.JSON()),
			broker.Put(ideasRecord, broker.Join(next, broker.T("|s")), broker.T(IdeaToDiscuss)))
		if d.Request != "" {
			c.Guards = append(c.Guards, broker.FieldWas(ideasRecord, req, fields))
			c.Writes = append(c.Writes, broker.Put(ideasRecord, broker.T(req), broker.Join(next, broker.T("|"), broker.Now())))
		}
		done, err := b.k.Apply(ctx, c)
		if err != nil {
			return err
		}
		id = "i" + done.Results[number]
		return nil
	})
	return id, err
}

// SetIdeaState moves idea id from expect to to, as the person by: refused
// unless the idea is in the expected state, and by a person.
func (b *Bus) SetIdeaState(ctx context.Context, id, expect, to, by string) error {
	if !ValidName(by) {
		return fmt.Errorf("%w: %q is not a valid name", ErrIdeaRefused, by)
	}
	from, ok1 := ParseIdeaState(expect)
	next, ok2 := ParseIdeaState(to)
	if !ok1 || !ok2 {
		return fmt.Errorf("%w: a state is one of %s", ErrIdeaRefused, strings.Join(IdeaStates, ", "))
	}
	if slices.Contains(reservedPeople, by) {
		return fmt.Errorf("%w: that name is the bus's own, not a person's", ErrIdeaRefused)
	}
	const agents broker.Key = "agents"
	state, log := id+"|s", id+"|log"
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(ideasRecord, id, state, log), broker.Fields(agents, by))
		if err != nil {
			return err
		}
		idea := got.Found[0].Fields
		if _, agent := got.Found[1].Fields[by]; agent {
			return fmt.Errorf("%w: that name is an agent of this project: only a person sets a state", ErrIdeaRefused)
		}
		def, ok1 := idea[id]
		now, ok2 := idea[state]
		switch {
		case !ok1 || !ok2:
			return fmt.Errorf("%w: no such idea", ErrIdeaRefused)
		case now != from:
			return fmt.Errorf("%w: the idea is now %q (someone else changed it): read it again", ErrIdeaRefused, now)
		case now == next:
			return fmt.Errorf("%w: the idea is already in that state", ErrIdeaRefused)
		}
		var d IdeaDef
		if err := json.Unmarshal([]byte(def), &d); err != nil {
			return fmt.Errorf("idea %s: %w", id, err)
		}
		changes, err := ideaLog(idea[log], from, next, by)
		if err != nil {
			return fmt.Errorf("idea %s: its log: %w", id, err)
		}
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{
				broker.FieldAbsent(agents, by),
				broker.FieldIs(ideasRecord, id, def),
				broker.FieldIs(ideasRecord, state, now),
				broker.FieldWas(ideasRecord, log, idea),
			},
			Writes: []broker.Write{
				broker.Put(ideasRecord, broker.T(state), broker.T(next)),
				broker.Put(ideasRecord, broker.T(log), changes),
				broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepActivity},
					broker.F("from", by), broker.F("target", PeopleTarget), broker.F("type", CmdReply),
					broker.F("command", "Idea "+id+" "+d.Title+": "+now+" → "+next),
					broker.F("wake", "no"), broker.F("human", "yes"), broker.F("text_complete", "yes")),
			},
		})
		return err
	})
}

// ideaLog is an idea's log with one more change, made at the broker's time,
// and the newest ideaLogMax kept.
func ideaLog(raw, from, to, by string) (broker.Text, error) {
	var old []json.RawMessage
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return nil, err
		}
	}
	old = old[max(len(old)+1-ideaLogMax, 0):]
	items := make([]broker.Text, 0, len(old)+1)
	for _, c := range old {
		items = append(items, broker.T(string(c)))
	}
	items = append(items, broker.Object{"from": broker.String(from), "to": broker.String(to), "by": broker.String(by), "at": broker.Now()}.JSON())
	return broker.Array(items...), nil
}

// Ideas reads every idea, in the order they were added.
func (b *Bus) Ideas(ctx context.Context) ([]Idea, error) {
	got, err := b.k.Get(ctx, broker.All(ideasRecord))
	if err != nil {
		return nil, err
	}
	raw := got.Found[0].Fields
	var out []Idea
	for f, v := range raw {
		if f == "seq" || strings.Contains(f, "|") {
			continue
		}
		it := Idea{ID: f, State: raw[f+"|s"]}
		if json.Unmarshal([]byte(v), &it.IdeaDef) != nil {
			continue
		}
		if l, ok := raw[f+"|log"]; ok {
			_ = json.Unmarshal([]byte(l), &it.Log)
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return ideaNum(out[i].ID) < ideaNum(out[j].ID) })
	return out, nil
}

func ideaNum(id string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "i"))
	if err != nil {
		return 1 << 30
	}
	return n
}
