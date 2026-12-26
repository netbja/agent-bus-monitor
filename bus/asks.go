package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Asks (v0.14, spec specs/2026-10-16-asks-and-readable-text-design.md
// §11): an agent's structured questions to a person, in the {p}:asks hash.
// Flat fields, every write guarded on the whole record as read (changeAsks), so
// an answer, a replacement and a withdrawal never interleave:
//
//	<id>          the definition (from, title, questions) — never an answer
//	<id>|q        question ids, comma separated
//	<id>|s        open | answered | replaced | withdrawn
//	<id>|a|<qid>  the answer (JSON: choice or text, by, at)
//	<id>|r        replaced_by
//	<id>|c        question ids carried to the replacement
//	<id>|e        expiry (ms), set when the ask leaves open
//	open:<agent>  the agent's open ask id
//
// The id is the stream id of the ask's cmd entry (type=ask, target=people,
// wake=no, no ref); each answer is a reply cmd (ref = the ask id) that wakes
// the agent like any directive.

// CmdAsk is the cmd type announcing an ask.
const CmdAsk = "ask"

// PeopleTarget is the target of an ask entry: not an agent, never a consumer
// group, never woken.
const PeopleTarget = "people"

// SystemSender is agentbus's own name on an ask (first-run-trust: the
// folder-trust reminder of agentbus up), never an agent's: an ask takes its
// sender's one open-ask slot, so a reminder asked from an agent would block
// its own asks. A person's answer to its ask is replied to people with
// wake=no: nobody is woken, no group or wake is owed to "agentbus"
// (foureyes). No role may take the name (rolecfg).
const SystemSender = "agentbus"

// askRetention: a closed ask stays readable this long.
const askRetention = 7 * 24 * time.Hour

// AsksKey is the {p}:asks hash.
func AsksKey(project string) string { return project + ":asks" }

const asksKey broker.Key = "asks"

// AskOption is one choice.
type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// AskQuestion is one question's definition.
type AskQuestion struct {
	ID       string      `json:"id"`
	Header   string      `json:"header"`
	Question string      `json:"question"`
	Context  string      `json:"context,omitempty"`
	Options  []AskOption `json:"options"`
	// Install is a code-intel install question's target (code-intel §10,
	// step 3b, security F1): busmon recomputes the question id from it and
	// its own pins, and draws the binaries from those pins, never from the
	// context. Only on an install question.
	Install *InstallTarget `json:"install,omitempty"`
}

// AskDef is what an agent asks: only these fields are ever stored from it.
type AskDef struct {
	From      string        `json:"from"`
	Title     string        `json:"title"`
	Task      string        `json:"task,omitempty"` // the plan task it is about (v0.22); never matched in text
	Questions []AskQuestion `json:"questions"`
}

// AskAnswer is a person's answer to one question.
type AskAnswer struct {
	Choice string `json:"choice,omitempty"`
	Text   string `json:"text,omitempty"`
	By     string `json:"by"`
	At     int64  `json:"at"`
	// Withdrawn (v0.15.1): the asking agent closed this question itself,
	// because the person answered it elsewhere (Text says where).
	Withdrawn bool `json:"withdrawn,omitempty"`
}

// Value is the answer as one line: the chosen label or the free text.
func (a AskAnswer) Value() string {
	if a.Withdrawn {
		return "withdrawn by " + a.By + ": " + a.Text
	}
	if a.Choice != "" {
		return a.Choice
	}
	return a.Text
}

// AskQuestionState is a question with its answer, if any.
type AskQuestionState struct {
	AskQuestion
	Answer *AskAnswer `json:"answer,omitempty"`
}

// Ask is one ask as read back.
type Ask struct {
	ID         string             `json:"id"`
	From       string             `json:"from"`
	Title      string             `json:"title"`
	Task       string             `json:"task,omitempty"`
	State      string             `json:"state"`
	ReplacedBy string             `json:"replaced_by,omitempty"`
	CreatedAt  int64              `json:"created_at"`
	Questions  []AskQuestionState `json:"questions"`
}

// Open counts the unanswered questions of an open ask (0 otherwise).
func (a Ask) Open() int {
	if a.State != "open" {
		return 0
	}
	n := 0
	for _, q := range a.Questions {
		if q.Answer == nil {
			n++
		}
	}
	return n
}

// Ask limits (spec §3).
const (
	AskMaxQuestions   = 6
	AskMaxOptions     = 6
	askMaxHeader      = 16
	askMaxLabel       = 60
	askMaxQuestion    = 300
	askMaxDescription = 300
	askMaxContext     = 2000
	askMaxTitle       = 100
)

// ValidateAskDef checks a definition against the limits.
func ValidateAskDef(d AskDef) error {
	if !ValidName(d.From) {
		return fmt.Errorf("invalid agent %q", d.From)
	}
	if err := textField("title", d.Title, askMaxTitle, true); err != nil {
		return err
	}
	if d.Task != "" && !ValidName(d.Task) {
		return fmt.Errorf("task %q must match %s", d.Task, nameRE.String())
	}
	if len(d.Questions) == 0 || len(d.Questions) > AskMaxQuestions {
		return fmt.Errorf("an ask has 1 to %d questions, not %d", AskMaxQuestions, len(d.Questions))
	}
	seen := map[string]bool{}
	for i, q := range d.Questions {
		where := fmt.Sprintf("question %d", i+1)
		if !ValidName(q.ID) {
			return fmt.Errorf("%s: id %q must match %s", where, q.ID, nameRE.String())
		}
		if seen[q.ID] {
			return fmt.Errorf("%s: id %q is used twice", where, q.ID)
		}
		seen[q.ID] = true
		for _, f := range []struct {
			name, v  string
			max      int
			required bool
		}{{"header", q.Header, askMaxHeader, true}, {"question", q.Question, askMaxQuestion, true}, {"context", q.Context, askMaxContext, false}} {
			if err := textField(where+" "+f.name, f.v, f.max, f.required); err != nil {
				return err
			}
		}
		if q.Install != nil || InstallQuestion(q.ID) {
			if err := validateInstallTarget(q); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		}
		if len(q.Options) == 0 || len(q.Options) > AskMaxOptions {
			return fmt.Errorf("%s: 1 to %d options, not %d", where, AskMaxOptions, len(q.Options))
		}
		rec, labels := 0, map[string]bool{}
		for j, o := range q.Options {
			ow := fmt.Sprintf("%s option %d", where, j+1)
			if err := textField(ow+" label", o.Label, askMaxLabel, true); err != nil {
				return err
			}
			if labels[o.Label] {
				return fmt.Errorf("%s: label %q is used twice", ow, o.Label)
			}
			labels[o.Label] = true
			if err := textField(ow+" description", o.Description, askMaxDescription, false); err != nil {
				return err
			}
			if o.Recommended {
				rec++
			}
		}
		if rec > 1 {
			return fmt.Errorf("%s: at most one recommended option", where)
		}
	}
	return nil
}

func textField(name, v string, max int, required bool) error {
	if strings.TrimSpace(v) == "" {
		if required {
			return fmt.Errorf("%s is empty", name)
		}
		return nil
	}
	if n := len([]rune(v)); n > max {
		return fmt.Errorf("%s is %d characters, at most %d", name, n, max)
	}
	return ValidateText(v, max)
}

// SameQuestion: a carried question keeps its header, question and labels. It
// is the rule the bus follows replaced_by by, and busmon follows it the same.
func SameQuestion(a, b AskQuestion) bool {
	if a.Header != b.Header || a.Question != b.Question || len(a.Options) != len(b.Options) {
		return false
	}
	for i := range a.Options {
		if a.Options[i].Label != b.Options[i].Label {
			return false
		}
	}
	return true
}

// askRows is the {p}:asks hash as read.
type askRows map[string]string

// def is ask id's definition.
func (a askRows) def(id string) (AskDef, error) {
	var d AskDef
	raw, ok := a[id]
	if !ok {
		return d, askRefused(askGoneWhy)
	}
	err := json.Unmarshal([]byte(raw), &d)
	return d, err
}

// answer is what ask id holds for question qid, false when it is not answered.
func (a askRows) answer(id, qid string) (ans AskAnswer, answered bool, err error) {
	raw, ok := a[id+"|a|"+qid]
	if !ok {
		return ans, false, nil
	}
	if err := json.Unmarshal([]byte(raw), &ans); err != nil {
		return ans, false, fmt.Errorf("the answer to %s %s cannot be read: %w", id, qid, err)
	}
	return ans, true, nil
}

// open is agent's open ask, "" when it has none.
func (a askRows) open(agent string) string {
	if id := a["open:"+agent]; a[id+"|s"] == "open" {
		return id
	}
	return ""
}

// names is the comma-separated field f.
func (a askRows) names(f string) []string {
	return strings.FieldsFunc(a[f], func(r rune) bool { return r == ',' })
}

// openBut is how many questions of ask id are still open, qid's aside.
func (a askRows) openBut(id, qid string) (n int) {
	for _, q := range a.names(id + "|q") {
		if _, answered := a[id+"|a|"+q]; !answered && q != qid {
			n++
		}
	}
	return n
}

// answerable is nil when question qid of ask id is there and still open.
func (a askRows) answerable(id, qid string) error {
	if !slices.Contains(a.names(id+"|q"), qid) {
		return askRefused(askNoQuestionWhy)
	}
	if _, answered := a[id+"|a|"+qid]; answered {
		return askRefused(askAnsweredWhy)
	}
	return nil
}

// expired is the fields of the asks whose expiry is before now, and the first
// expiry of the others, 0 when they have none.
func (a askRows) expired(now int64) (out []string, next int64) {
	for f := range a {
		id, _, _ := strings.Cut(f, "|")
		at, err := strconv.ParseInt(a[id+"|e"], 10, 64)
		switch {
		case err != nil:
		case at < now:
			out = append(out, f)
		case next == 0 || at < next:
			next = at
		}
	}
	return out, next
}

// askOf reads what the asks hold of ask id, and of its question qid.
func (b *Bus) askOf(ctx context.Context, id, qid string) (askRows, error) {
	got, err := b.k.Get(ctx, broker.Fields(asksKey, id, id+"|s", id+"|a|"+qid))
	if err != nil {
		return nil, err
	}
	return got.Found[0].Fields, nil
}

// changeAsks applies what rule adds to a change decided on the asks as read, while
// they stay so and none more expires. Those whose expiry has passed are left out of what rule sees, and
// removed with what it writes; a rule that refuses writes nothing.
func (b *Bus) changeAsks(ctx context.Context, rule func(a askRows, c *broker.Change) error) (done broker.Applied, err error) {
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(asksKey))
		if err != nil {
			return err
		}
		a := askRows(got.Found[0].Fields)
		c := broker.Change{Guards: []broker.Guard{broker.Unchanged(asksKey, got.Found[0].Rev)}}
		gone, next := a.expired(got.Time.UnixMilli())
		if next > 0 {
			c.Guards = append(c.Guards, broker.NotAfter(time.UnixMilli(next)))
		}
		for _, f := range gone {
			delete(a, f)
			c.Writes = append(c.Writes, broker.Remove(asksKey, f))
		}
		if err := rule(a, &c); err != nil {
			return err
		}
		done, err = b.k.Apply(ctx, c)
		return err
	})
	return done, err
}

// putAsk sets field f, "" for its definition, of the ask id.
func putAsk(id broker.Text, f string, v broker.Text) broker.Write {
	return broker.Put(asksKey, broker.Join(id, broker.T(f)), v)
}

// endAsk ends the ask id in state: it stays readable for askRetention.
func endAsk(id broker.Text, state string) []broker.Write {
	return []broker.Write{putAsk(id, "|s", broker.T(state)), putAsk(id, "|e", broker.Later(askRetention))}
}

// closeSlot leaves agent with no open ask.
func closeSlot(agent string) broker.Write { return broker.Remove(asksKey, "open:"+agent) }

// askEntry is an entry of the cmd stream on an ask.
func askEntry(entry ...broker.Pair) broker.Write {
	return broker.Append(cmdKey, broker.AppendOptions{Keep: broker.KeepActivity}, entry...)
}

// Why an ask is refused.
const (
	askOpenWhy       = "this agent already has an open ask (replace it with --replace)" // its author's one slot is taken
	askNotOpenWhy    = "the ask to replace or withdraw is not this agent's open ask"
	askReplacedWhy   = "the ask was replaced and this question changed"
	askGoneWhy       = "no such ask"
	askAnsweredWhy   = "this question is already answered"
	askNoQuestionWhy = "no such question in this ask"
	askWithdrawnWhy  = "the ask was withdrawn"
	askNotYoursWhy   = "the ask is not this agent's"
	askNoPromotion   = "not master's open promotion (master proposed another, or none is open)"
)

// ErrAskRefused wraps a refusal of a rule on the asks (already answered,
// replaced, another ask open, …); the message says which.
var ErrAskRefused = errors.New("ask refused")

func askRefused(why string) error { return fmt.Errorf("%w: %s", ErrAskRefused, why) }

// Ask stores an agent's questions; with replaces, it supersedes that open
// ask, carrying the answers of unchanged questions. It returns the ask id and
// its state (open, or answered when every question was carried answered).
func (b *Bus) Ask(ctx context.Context, def AskDef, replaces string) (string, string, error) {
	return b.ask(ctx, def, func(askRows) string { return replaces })
}

// ask is Ask; replaced says which ask it supersedes, "" none, from the asks as read.
func (b *Bus) ask(ctx context.Context, def AskDef, replaced func(askRows) string) (id, state string, err error) {
	if err := ValidateAskDef(def); err != nil {
		return "", "", err
	}
	raw, _ := json.Marshal(def)
	ids := make([]string, len(def.Questions))
	for i, q := range def.Questions {
		ids[i] = q.ID
	}
	entry := 0
	done, err := b.changeAsks(ctx, func(a askRows, c *broker.Change) error {
		replaces := replaced(a)
		var carried []string
		if replaces != "" {
			old, err := a.def(replaces)
			if err != nil {
				return err
			}
			byID := map[string]AskQuestion{}
			for _, q := range old.Questions {
				byID[q.ID] = q
			}
			for _, q := range def.Questions {
				if o, ok := byID[q.ID]; ok {
					if !SameQuestion(o, q) {
						return fmt.Errorf("question %q changed wording: give it a new id", q.ID)
					}
					carried = append(carried, q.ID)
				}
			}
		}
		if open := a.open(def.From); replaces == "" && open != "" {
			return askRefused(askOpenWhy)
		} else if open != replaces {
			return askRefused(askNotOpenWhy)
		}
		entry = len(c.Writes)
		id := broker.Ref(entry)
		c.Writes = append(c.Writes, askEntry(broker.F("from", def.From), broker.F("target", PeopleTarget), broker.F("type", CmdAsk),
			broker.F("command", def.Title), broker.F("wake", "no"), broker.F("text_complete", "yes")),
			putAsk(id, "", broker.T(string(raw))), putAsk(id, "|q", broker.T(strings.Join(ids, ","))))
		left := len(ids)
		for _, q := range carried {
			if v, answered := a[replaces+"|a|"+q]; answered {
				c.Writes = append(c.Writes, putAsk(id, "|a|"+q, broker.T(v)))
				left--
			}
		}
		if replaces != "" {
			old := broker.T(replaces)
			c.Writes = append(append(c.Writes, endAsk(old, "replaced")...), putAsk(old, "|r", id), putAsk(old, "|c", broker.T(strings.Join(carried, ","))))
		}
		if state = "open"; left == 0 {
			state = "answered"
			c.Writes = append(append(c.Writes, endAsk(id, state)...), closeSlot(def.From))
			return nil
		}
		c.Writes = append(c.Writes, putAsk(id, "|s", broker.T(state)), broker.Put(asksKey, broker.T("open:"+def.From), id))
		return nil
	})
	if err != nil {
		return "", "", err
	}
	return done.Results[entry], state, nil
}

func (b *Bus) askDef(ctx context.Context, id string) (AskDef, error) {
	got, err := b.k.Get(ctx, broker.Fields(asksKey, id))
	if err != nil {
		return AskDef{}, err
	}
	return askRows(got.Found[0].Fields).def(id)
}

// proof is what goes with a person's yes that must be proven: a record only busmon
// writes (DrainYesKey…), in the same change as the answer, so that no answer lands
// between them.
type proof struct {
	key    broker.Key
	digest string // the retro yes: of the question shown (retro-peer §6.4)
	// sha is a promotion's: master's open record must name this ask and this sha as
	// the answer is written.
	sha string
}

// Answer records a person's answer to one question and sends it to the agent
// as a reply (ref = the ask id), in one change. choice must be an option
// label; otherwise text is the free answer. It returns the ask id answered
// (the replacement when the ask was replaced) and the questions still open.
func (b *Bus) Answer(ctx context.Context, askID, qid, by, choice, text string) (string, int, error) {
	return b.answer(ctx, askID, qid, by, choice, text, nil)
}

// answer is Answer; with a proof, it is for the ask named alone, never its
// replacement.
func (b *Bus) answer(ctx context.Context, askID, qid, by, choice, text string, p *proof) (id string, left int, err error) {
	if !ValidName(by) {
		return "", 0, fmt.Errorf("invalid person %q", by)
	}
	if PromoteQuestion(qid) && (p == nil || p.sha == "") { // a promotion is answered only with its proof (busmon-future §6.3, foureyes F1)
		return "", 0, askRefused("a promotion is answered only by the person's typed yes in busmon's promotion dialog")
	}
	_, err = b.changeAsks(ctx, func(a askRows, c *broker.Change) error {
		def, err := a.def(askID)
		if err != nil {
			return err
		}
		ans, reply, err := def.answered(qid, by, choice, text)
		if err != nil {
			return err
		}
		id = askID
		if a[id+"|s"] == "replaced" {
			if !slices.Contains(a.names(id+"|c"), qid) {
				return askRefused(askReplacedWhy)
			}
			id = a[id+"|r"]
		}
		if s := a[id+"|s"]; s != "open" {
			why, known := map[string]string{"": askGoneWhy, "answered": askAnsweredWhy, "replaced": askReplacedWhy, "withdrawn": askWithdrawnWhy}[s]
			if !known {
				why = s
			}
			return askRefused(why)
		}
		if err := a.answerable(id, qid); err != nil {
			return err
		}
		if p != nil {
			if id != askID {
				return askRefused(askReplacedWhy)
			}
			if err := b.prove(ctx, *p, askID, qid, ans, c); err != nil {
				return err
			}
		}
		o, err := stamped(ans)
		if err != nil {
			return err
		}
		if left = a.openBut(id, qid); left > 0 {
			reply += fmt.Sprintf(" (%d question(s) still open)", left)
		}
		entry := []broker.Pair{broker.F("from", by), broker.F("target", def.From), broker.F("type", CmdReply), broker.F("ref", id), broker.F("command", reply),
			broker.F("human", "yes"), broker.F("typed", "yes"), broker.F("said", ans.Value()), broker.F("qid", qid), broker.F("text_complete", "yes")}
		switch def.From {
		case SystemSender, UpdaterSender: // agentbus's own ask, the updater's drain ask: nobody to wake; the updater reads the answer on its tick (quiet-update-drain §4)
			entry[1] = broker.F("target", PeopleTarget)
			entry = append(entry, broker.F("wake", "no"))
		case RetroSender: // a retro's answers go to master, woken, who routes it (retro §4, §6)
			entry[1] = broker.F("target", RetroAnswerTo)
		}
		c.Writes = append(c.Writes, putAsk(broker.T(id), "|a|"+qid, o.JSON()), askEntry(entry...))
		if left == 0 {
			c.Writes = append(c.Writes, endAsk(broker.T(id), "answered")...)
			if a["open:"+def.From] == id {
				c.Writes = append(c.Writes, closeSlot(def.From))
			}
		}
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	// The audit line (audit step 2): the person's typed answer; the question
	// named, never the answer's text.
	b.AuditAfter(ctx, AuditEntry{Action: "answer", Actor: by, Human: "yes", Typed: "yes", Target: "ask " + askID, Ref: id, Outcome: AuditOK, Detail: "question " + qid})
	return id, left, nil
}

// answered is by's answer to question qid, and the reply that says it.
func (d AskDef) answered(qid, by, choice, text string) (a AskAnswer, reply string, err error) {
	var q *AskQuestion
	for i := range d.Questions {
		if d.Questions[i].ID == qid {
			q = &d.Questions[i]
		}
	}
	if q == nil {
		return a, "", askRefused(askNoQuestionWhy)
	}
	a.By = by
	switch {
	case choice != "":
		if !slices.ContainsFunc(q.Options, func(o AskOption) bool { return o.Label == choice }) {
			return a, "", fmt.Errorf("%q is not an option of %q", choice, q.Header)
		}
		a.Choice = choice
	case strings.TrimSpace(text) != "":
		a.Text = strings.TrimSpace(text)
	default:
		return a, "", fmt.Errorf("an answer is an option or some text")
	}
	reply = fmt.Sprintf("Answer to %q: %s", q.Header, a.Value())
	// answer may add " (N question(s) still open)": the whole line must fit
	return a, reply, ValidateText(reply+fmt.Sprintf(" (%d question(s) still open)", AskMaxQuestions), CmdMaxRunes)
}

// prove adds to c the proof p of the answer a, and what it needs.
func (b *Bus) prove(ctx context.Context, p proof, askID, qid string, a AskAnswer, c *broker.Change) error {
	put := func(f string, v broker.Text) { c.Writes = append(c.Writes, broker.Put(p.key, broker.T(f), v)) }
	put("qid", broker.T(qid))
	put("choice", broker.T(a.Choice))
	put("by", broker.T(a.By))
	put("at", broker.Now())
	if p.digest != "" {
		put("digest", broker.T(p.digest))
	}
	if p.sha != "" {
		open, err := b.fields(ctx, promoteOpenKey)
		if err != nil {
			return err
		}
		if open["ask"] != askID || open["sha"] != p.sha {
			return askRefused(askNoPromotion)
		}
		c.Guards = append(c.Guards, broker.FieldIs(promoteOpenKey, "ask", askID), broker.FieldIs(promoteOpenKey, "sha", p.sha))
		put("sha", broker.T(p.sha))
	}
	c.Writes = append(c.Writes, broker.Expire(p.key, askRetention))
	return nil
}

// ownOpen is nil when id is agent's open ask.
func (a askRows) ownOpen(agent, id string) error {
	switch {
	case a[id+"|s"] != "open":
		return askRefused(askNotOpenWhy)
	case a["open:"+agent] != id:
		return askRefused(askNotYoursWhy)
	}
	return nil
}

// Withdraw closes an agent's own open ask.
func (b *Bus) Withdraw(ctx context.Context, agent, askID string) error {
	_, err := b.changeAsks(ctx, func(a askRows, c *broker.Change) error {
		if err := a.ownOpen(agent, askID); err != nil {
			return err
		}
		c.Writes = append(append(c.Writes, endAsk(broker.T(askID), "withdrawn")...), closeSlot(agent))
		return nil
	})
	return err
}

// WithdrawQuestion closes one question of agent's open ask (v0.15.1 §11.4):
// the person answered it elsewhere, note says where. The ask's thread keeps its
// trace, a wake=no reply to people. It returns how many questions stay open; the
// ask ends with the last one, "answered" if any has a person's answer, else
// "withdrawn".
func (b *Bus) WithdrawQuestion(ctx context.Context, agent, askID, qid, note string) (left int, err error) {
	if err := ValidateText(note, CmdMaxRunes); err != nil {
		return 0, err
	}
	closed, err := stamped(AskAnswer{Withdrawn: true, By: agent, Text: note})
	if err != nil {
		return 0, err
	}
	_, err = b.changeAsks(ctx, func(a askRows, c *broker.Change) error {
		if err := a.ownOpen(agent, askID); err != nil {
			return err
		}
		if err := a.answerable(askID, qid); err != nil {
			return err
		}
		c.Writes = append(c.Writes, putAsk(broker.T(askID), "|a|"+qid, closed.JSON()),
			askEntry(broker.F("from", agent), broker.F("target", PeopleTarget), broker.F("type", CmdReply), broker.F("ref", askID),
				broker.F("command", "Question "+qid+" closed: "+note), broker.F("wake", "no"), broker.F("text_complete", "yes")))
		if left = a.openBut(askID, qid); left > 0 {
			return nil
		}
		state := "withdrawn"
		for _, q := range a.names(askID + "|q") {
			if ans, answered, err := a.answer(askID, q); err != nil {
				return err
			} else if answered && !ans.Withdrawn {
				state = "answered"
			}
		}
		c.Writes = append(append(c.Writes, endAsk(broker.T(askID), state)...), closeSlot(agent))
		return nil
	})
	if err != nil {
		return 0, err
	}
	return left, nil
}

// Asks reads every ask, oldest first, without those whose expiry has passed.
func (b *Bus) Asks(ctx context.Context) ([]Ask, error) {
	got, err := b.k.Get(ctx, broker.All(asksKey))
	if err != nil {
		return nil, err
	}
	all := askRows(got.Found[0].Fields)
	gone, _ := all.expired(got.Time.UnixMilli())
	for _, f := range gone {
		delete(all, f)
	}
	var out []Ask
	for f := range all {
		if strings.Contains(f, "|") || strings.HasPrefix(f, "open:") {
			continue
		}
		d, err := all.def(f)
		if err != nil {
			continue
		}
		ms, _ := splitID(f)
		a := Ask{ID: f, From: d.From, Title: d.Title, Task: d.Task, State: all[f+"|s"], ReplacedBy: all[f+"|r"], CreatedAt: ms}
		for _, q := range d.Questions {
			qs := AskQuestionState{AskQuestion: q}
			if ans, answered, err := all.answer(f, q.ID); err == nil && answered {
				qs.Answer = &ans
			}
			a.Questions = append(a.Questions, qs)
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return idLess(out[i].ID, out[j].ID) })
	return out, nil
}
