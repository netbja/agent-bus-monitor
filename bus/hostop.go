package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The relay of host commands (herdr exit, spec docs/superpowers/specs/2026-11-10-herdr-exit-design.md
// §4.2, "Who may drive the holder"). The holder refuses Start, Close and
// Submit from inside an agent's terminal, so a host command run there (up,
// the pop, relaunch, reload, swap, suspend, resume, retire, holder drain)
// sends the dispatcher a host directive instead: a closed set of names on
// {p}:cmd, never argv or text. The dispatcher accepts it only within
// HostAcceptWindow of its entry id, by Redis TIME, in one fenced change
// that writes the accepted reply in the same step; it then runs the
// operation on one serial worker and ends it with one outcome reply. Each
// directive's state is kept in {p}:hostops, so an accepted operation the
// dispatcher never finished is reported at its next start, never run late.

// CmdHost is a host directive's cmd type.
const CmdHost = "host"

// HostTarget is the directive's target: the dispatch service.
const HostTarget = "dispatch"

// HostAcceptWindow: a directive is accepted only this soon after its entry
// id (Redis time), or never.
const HostAcceptWindow = 5 * time.Second

// The host operations, a closed set.
const (
	HostUp       = "up"
	HostPop      = "pop"
	HostRelaunch = "relaunch"
	HostReload   = "reload"
	HostSwap     = "swap"
	HostSuspend  = "suspend"
	HostResume   = "resume"
	HostRetire   = "retire"
	HostDrain    = "drain"
)

// hostOps: each op, and whether it names an agent (the others are the
// project's).
var hostOps = map[string]bool{
	HostUp: false, HostSuspend: false, HostResume: false, HostDrain: false,
	HostPop: true, HostRelaunch: true, HostReload: true, HostSwap: true, HostRetire: true,
}

// IsHostOp reports whether op is one of the set.
func IsHostOp(op string) bool { _, ok := hostOps[op]; return ok }

// HostOp is one host directive. ID is its entry id once written or read.
type HostOp struct {
	ID               string
	Op               string
	Agent            string // the role it acts on; "" for the project's ops
	Profile          string // swap and pop only: the profile asked for
	IgnoreBackground bool   // honoured only from master or the person (§4.3b), at run time
	Forget           bool   // retire only: --forget, the end of a done pop (foureyes on 10b)
	Episode          int64  // retire only, with Forget: the declaration the dispatcher judged (ms)
	Reason           string // retire only: one short line, recorded, never run
	From             string // who sent it: self-attested, as every bus entry
	State            string // UnfinishedHostOps only: HostAccepted or HostRunning
}

// Validate is the closed set: a known op, an agent exactly when the op
// takes one, a profile only for swap and pop, every name a ValidName.
func (o HostOp) Validate() error {
	takesAgent, ok := hostOps[o.Op]
	switch {
	case !ok:
		return fmt.Errorf("host: %q is not a host operation", o.Op)
	case !ValidName(o.From):
		return fmt.Errorf("host: invalid sender %q", o.From)
	case takesAgent && !ValidName(o.Agent):
		return fmt.Errorf("host: %s needs an agent, got %q", o.Op, o.Agent)
	case !takesAgent && o.Agent != "":
		return fmt.Errorf("host: %s takes no agent", o.Op)
	case o.Profile != "" && o.Op != HostSwap && o.Op != HostPop:
		return fmt.Errorf("host: only swap and pop take a profile")
	case o.Profile != "" && !ValidName(o.Profile):
		return fmt.Errorf("host: invalid profile %q", o.Profile)
	case (o.Forget || o.Episode != 0 || o.Reason != "") && o.Op != HostRetire:
		return fmt.Errorf("host: only retire takes --forget, --episode and --reason")
	case o.Forget != (o.Episode > 0) || o.Episode < 0:
		return fmt.Errorf("host: --forget needs --episode <ms>, and --episode needs --forget")
	case o.Reason != "":
		if strings.HasPrefix(o.Reason, "-") { // a value, never a flag of retire's (security S10b-4)
			return fmt.Errorf("host: a reason does not start with '-'")
		}
		if utf8.RuneCountInString(o.Reason) > HostReasonMax {
			return fmt.Errorf("host: a reason is at most %d characters", HostReasonMax)
		}
		if err := ValidateText(o.Reason, HostReasonMax); err != nil {
			return fmt.Errorf("host: reason: %v", err)
		}
		for _, r := range o.Reason {
			if unicode.IsControl(r) {
				return fmt.Errorf("host: a reason is one line of text, no control character")
			}
		}
	}
	return nil
}

// HostReasonMax caps a relayed retire's reason: a label for the ledger.
const HostReasonMax = 120

// describe is the directive's command field: built from validated names
// only, for a person reading the stream; never parsed.
func (o HostOp) describe() string {
	s := "host " + o.Op
	if o.Agent != "" {
		s += " " + o.Agent
	}
	if o.Profile != "" {
		s += " --profile " + o.Profile
	}
	if o.IgnoreBackground {
		s += " --ignore-background"
	}
	if o.Forget {
		s += " --forget --episode " + strconv.FormatInt(o.Episode, 10)
	}
	if o.Reason != "" {
		s += " --reason " + strconv.Quote(o.Reason)
	}
	return s
}

// SendHostOp writes a host directive (the command's side, from inside an
// agent's terminal): wake=no, the dispatch service reads it on its own.
func (b *Bus) SendHostOp(ctx context.Context, o HostOp) (string, error) {
	if err := o.Validate(); err != nil {
		return "", err
	}
	ib, forget, episode := "", "", ""
	if o.IgnoreBackground {
		ib = "yes"
	}
	if o.Forget {
		forget, episode = "yes", strconv.FormatInt(o.Episode, 10)
	}
	entry := append(cmdOf(o.From, HostTarget, CmdHost, o.describe()),
		broker.F("op", o.Op), broker.F("agent", o.Agent), broker.F("profile", o.Profile), broker.F("ignore_background", ib),
		broker.F("forget", forget), broker.F("episode", episode), broker.F("reason", o.Reason), broker.F("wake", "no"))
	return appended(b.k.Apply(ctx, broker.Change{Writes: []broker.Write{appendCmd(entry...)}}))
}

// HostOpsAfter reads the host directives written after id (the dispatcher's
// side, unvalidated: a directive outside the set is refused, not dropped),
// and the last entry id read, host or not.
func (b *Bus) HostOpsAfter(ctx context.Context, id string) ([]HostOp, string, error) {
	es, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: cmdKey, ID: id}}})
	if err != nil {
		return nil, id, err
	}
	var out []HostOp
	last := id
	for _, e := range es {
		last = e.ID
		f := e.Fields
		if f["type"] != CmdHost || f["target"] != HostTarget {
			continue
		}
		o := HostOp{ID: e.ID, Op: f["op"], Agent: f["agent"], Profile: f["profile"],
			IgnoreBackground: f["ignore_background"] == "yes", Forget: f["forget"] == "yes", Reason: f["reason"], From: f["from"]}
		if f["episode"] != "" {
			o.Episode, _ = strconv.ParseInt(f["episode"], 10, 64)
		}
		out = append(out, o)
	}
	return out, last, nil
}

// HostOpsKey is {p}:hostops: each directive's state, by its entry id.
func HostOpsKey(project string) string { return project + ":hostops" }

const hostOpsKey broker.Key = "hostops"

// The states FencedHostAccept returns, and a directive's states in
// {p}:hostops.
const (
	HostAccepted = "accepted"
	HostExpired  = "expired"
	HostSeen     = "seen"    // handled already: nothing written
	HostRunning  = "running" // its worker started it (it may have acted)
	HostRefused  = "refused"
	HostDone     = "done"
	HostFailed   = "failed"
	HostNotRun   = "not-run"
	HostUnknown  = "unknown" // the dispatcher stopped while running it: it may have run
)

// hostStep is one rule on directive id, under the dispatch lease: decide is given
// the record's field as read, which its change guards, and the broker's time. A
// change with no write is a rule with nothing to do.
func (b *Bus) hostStep(ctx context.Context, token, id string, decide func(was map[string]string, now time.Time) (broker.Change, error)) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(hostOpsKey, id))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		was := got.Found[1].Fields
		c, err := decide(was, got.Time)
		if err != nil || len(c.Writes) == 0 {
			return err
		}
		c.Guards = append(c.Guards, broker.FieldWas(hostOpsKey, id, was))
		return b.fenced(ctx, token, c)
	})
}

// putHostOp writes rec, directive id's record, in state from now.
func putHostOp(id string, rec broker.Object, state string) broker.Write {
	rec["state"], rec["at"] = broker.String(state), broker.Now()
	return broker.Put(hostOpsKey, broker.T(id), rec.JSON())
}

// hostReply is the dispatcher's answer to o.
func hostReply(o HostOp, text string, wake bool) broker.Write {
	entry := cmdAbout(o.ID, HostTarget, o.From, CmdReply, text)
	if !wake {
		entry = append(entry, broker.F("wake", "no"))
	}
	return appendCmd(entry...)
}

// hostRecord is what a reader needs of a directive's entry in {p}:hostops, which
// also has the time of its state (at).
type hostRecord struct {
	State string `json:"state"`
	Op    string `json:"op"`
	Agent string `json:"agent"`
	From  string `json:"from"`
}

// record is o's record, its state and time to come.
func (o HostOp) record() broker.Object {
	return broker.Object{"op": broker.String(o.Op), "agent": broker.String(o.Agent), "from": broker.String(o.From)}
}

// FencedHostAccept accepts o (validated by the caller) within window of its
// entry id, by Redis TIME: HostAccepted (reply written, record kept),
// HostExpired (reply written, nothing to run), HostRefused (its id ahead of
// the server clock: reply written, nothing to run) or HostSeen (handled
// before). An id more than a second ahead can only be an explicit one (security
// S10a-1). Only the lease holder writes, the record and the reply together.
func (b *Bus) FencedHostAccept(ctx context.Context, token string, o HostOp, window time.Duration) (string, error) {
	if !ValidName(o.From) {
		return "", fmt.Errorf("host: invalid sender %q", o.From)
	}
	var state string
	err := b.hostStep(ctx, token, o.ID, func(was map[string]string, now time.Time) (c broker.Change, err error) {
		if !hostID.MatchString(o.ID) {
			return c, fmt.Errorf("host: bad directive id")
		}
		if len(was) > 0 {
			state = HostSeen
			return c, nil
		}
		written, _ := splitID(o.ID)
		var text string
		switch age := now.UnixMilli() - written; {
		case age < -1000:
			state, text = HostRefused, "refused: the directive's id is ahead of the server clock"
		case age > window.Milliseconds():
			state, text = HostExpired, HostExpired
		default:
			state, text = HostAccepted, "accepted: queued; its outcome follows as a reply"
			c.Guards = []broker.Guard{broker.NotAfter(time.UnixMilli(written).Add(window))}
		}
		c.Writes = []broker.Write{putHostOp(o.ID, o.record(), state), hostReply(o, text, false)}
		return c, nil
	})
	if err != nil {
		return "", err
	}
	return state, nil
}

var hostID = regexp.MustCompile(`^\d+-\d+$`)

// hostClose ends directive o in state with a reply, which wakes its sender when
// wake. With onlyNew it closes only one never handled (a refusal before acceptance).
func (b *Bus) hostClose(ctx context.Context, token string, o HostOp, state, text string, wake, onlyNew bool) error {
	if !ValidName(o.From) {
		return fmt.Errorf("host: invalid sender %q", o.From)
	}
	if err := ValidateText(text, CmdMaxRunes); err != nil {
		return err
	}
	return b.hostStep(ctx, token, o.ID, func(was map[string]string, _ time.Time) (c broker.Change, err error) {
		raw, had := was[o.ID]
		if had && onlyNew {
			return c, nil
		}
		rec := o.record()
		if had {
			rec, err = broker.ParseObject(raw)
		}
		if err == nil {
			c.Writes = []broker.Write{putHostOp(o.ID, rec, state), hostReply(o, text, wake)}
		}
		return c, err
	})
}

// FencedHostRefuse answers a directive refused before acceptance (outside
// the set, or the command's own refusal) with "refused: <why>", once.
func (b *Bus) FencedHostRefuse(ctx context.Context, token string, o HostOp, why string) error {
	return b.hostClose(ctx, token, o, HostRefused, "refused: "+why, true, true)
}

// FencedHostOutcome ends an accepted operation: HostDone (a reply that does
// not wake), HostRefused or HostFailed at run time, HostNotRun (the
// dispatcher stopped before it started), HostUnknown (it stopped while the
// operation ran: it may have acted); all but HostDone wake the sender, who
// has something to do.
func (b *Bus) FencedHostOutcome(ctx context.Context, token string, o HostOp, state, text string) error {
	switch state {
	case HostDone, HostRefused, HostFailed, HostNotRun, HostUnknown:
	default:
		return fmt.Errorf("host: %q is not an outcome", state)
	}
	return b.hostClose(ctx, token, o, state, state+": "+text, state != HostDone, false)
}

// FencedHostRunning marks an accepted operation running, under the lease,
// before its worker runs it: a dispatcher without the lease runs nothing,
// and the next one can tell an operation that may have acted (running)
// from one that never started (accepted). Only an accepted one becomes running.
func (b *Bus) FencedHostRunning(ctx context.Context, token string, o HostOp) error {
	return b.hostStep(ctx, token, o.ID, func(was map[string]string, _ time.Time) (c broker.Change, err error) {
		raw, ok := was[o.ID]
		if !ok {
			return c, fmt.Errorf("host: no such operation")
		}
		rec, err := broker.ParseObject(raw)
		if st := rec.Str("state"); err == nil && st != HostAccepted {
			err = fmt.Errorf("host: the operation is %s, not accepted", st)
		}
		if err == nil {
			c.Writes = []broker.Write{putHostOp(o.ID, rec, HostRunning)}
		}
		return c, err
	})
}

// UnfinishedHostOps are the accepted or running directives with no
// outcome, oldest first, their State set: a dispatcher starting reports an
// accepted one as not run, a running one as unknown.
func (b *Bus) UnfinishedHostOps(ctx context.Context) ([]HostOp, error) {
	h, err := readRows[hostRecord](ctx, b, hostOpsKey)
	if err != nil {
		return nil, err
	}
	var out []HostOp
	for id, r := range h {
		if r.State == HostAccepted || r.State == HostRunning {
			out = append(out, HostOp{ID: id, Op: r.Op, Agent: r.Agent, From: r.From, State: r.State})
		}
	}
	sort.Slice(out, func(i, j int) bool { return idLess(out[i].ID, out[j].ID) })
	return out, nil
}

// HostReply is the dispatcher's first reply to directive id, addressed to
// to: its text, and whether there is one.
func (b *Bus) HostReply(ctx context.Context, id, to string) (string, bool, error) {
	es, err := b.k.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: cmdKey, First: id}})
	if err != nil {
		return "", false, err
	}
	for _, e := range es {
		f := e.Fields
		if f["type"] == CmdReply && f["ref"] == id && f["from"] == HostTarget && f["target"] == to {
			return f["command"], true, nil
		}
	}
	return "", false, nil
}

// HostWithdrawn is a directive its command gave up on before any reply.
const HostWithdrawn = "withdrawn"

// WithdrawHostOp is the command giving up (reviewer-codex): atomic against
// the dispatcher's accept, which finds a withdrawn directive handled (seen)
// and acts on nothing. false: the dispatcher handled it first, and its reply
// is on {p}:cmd (written in the same change). The command's own write, not
// fenced: it is not the dispatcher's.
func (b *Bus) WithdrawHostOp(ctx context.Context, o HostOp) (bool, error) {
	if !ValidName(o.From) {
		return false, fmt.Errorf("host: invalid sender %q", o.From)
	}
	_, err := b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.FieldAbsent(hostOpsKey, o.ID)}, Writes: []broker.Write{putHostOp(o.ID, o.record(), HostWithdrawn)}})
	if errors.Is(err, broker.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// HostOpsKeep is how long a finished directive's record is kept (security
// S10a-4): long past any re-read, the reader's cursor starting two windows
// back.
const HostOpsKeep = 24 * time.Hour

// FencedPruneHostOps deletes the finished records older than age (security
// S10a-4), and each unreadable one, under the lease; it returns how many went. An
// accepted or running record is kept, whatever its age, for the next sweep to report.
func (b *Bus) FencedPruneHostOps(ctx context.Context, token string, age time.Duration) (int, error) {
	n := 0
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.All(hostOpsKey))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		before := got.Time.UnixMilli() - age.Milliseconds()
		var c broker.Change
		for id, raw := range got.Found[1].Fields {
			var rec map[string]any // empty when it cannot be read
			_ = json.Unmarshal([]byte(raw), &rec)
			at, timed := rec["at"].(float64) // with no time it goes, whatever the age
			if st := rec["state"]; st == HostAccepted || st == HostRunning || timed && at >= float64(before) {
				continue
			}
			c.Guards = append(c.Guards, broker.FieldIs(hostOpsKey, id, raw))
			c.Writes = append(c.Writes, broker.Remove(hostOpsKey, id))
		}
		if n = len(c.Writes); n == 0 {
			return nil
		}
		return b.fenced(ctx, token, c)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
