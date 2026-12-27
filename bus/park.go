package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Parking (cleaning-up-agents §4, spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): an agent
// with nothing in hand declares it is leaving (ParkIntent); the dispatcher
// re-checks and stops it (FencedParkStop, then FencedParkDone once the
// process is gone), keeping its registration and consumer group, so it can
// resume its session on demand.

// ParkKey is the {p}:park hash: role → Park JSON. Like {p}:handoff it proves
// nothing about the project.
func ParkKey(project string) string { return project + ":park" }

const parkKey broker.Key = "park"

// Who parked an agent (§4.2): itself, the idle-park directive it answered,
// or a holder switch.
const (
	ParkBySelf   = "self"
	ParkByIdle   = "idle"
	ParkByHolder = "holder"
)

// Park is one park record: the session to resume and how (profile, client,
// the build it ran), its hand-off report, the process that parked, when
// (Redis TIME, ms) and by what. Stopping: the dispatcher's re-check held and
// it is closing the terminal; Parked: the process is gone.
type Park struct {
	Session  string `json:"session"`
	Profile  string `json:"profile"`
	Client   string `json:"client"`
	Build    string `json:"build"`
	Report   string `json:"report"`
	PID      int    `json:"pid"`
	PIDStart uint64 `json:"pid_start"`
	At       int64  `json:"at"`
	By       string `json:"by"`
	Stopping bool   `json:"stopping,omitempty"`
	Parked   bool   `json:"parked,omitempty"`
	// Tries marks each relaunch from this park (§5) not proved yet, by spaces:
	// the terminal it started, or "?<ms>.<nonce>", begun then with no terminal known
	// (FencedParkTry).
	Tries string `json:"tries,omitempty"`
}

// Names reports whether the record names snap's registration: the same
// process, pid and start time alike (§3, "a park record names this
// registration").
func (p Park) Names(snap AgentSnapshot) bool {
	return p.PID > 0 && p.PID == snap.PID && p.PIDStart == snap.PIDStart
}

var (
	// ErrParkMaster: master is the pilot and the escalation target (§4.1).
	ErrParkMaster = errors.New("park: master is never parked")
	// ErrParkNotOwnReport: the hand-off report does not exist, or another
	// agent wrote it (§4.2 check 4).
	ErrParkNotOwnReport = errors.New("park: the report is not one of this agent's")
	// ErrParkNotVerified: the caller is not the agent's verified process in
	// its proved session.
	ErrParkNotVerified = errors.New("park: not the agent's verified process and session")
	// ErrParkNoResume: no {p}:resume record of the proved session, so the
	// agent could not come back (§4.2 check 5).
	ErrParkNoResume = errors.New("park: no resume record of this session")
	// ErrParkRefused: a request accepted, or an actionable entry waiting
	// (§4.2 checks 1 and 2); the error names what.
	ErrParkRefused = errors.New("park: refused")
)

var buildPattern = regexp.MustCompile(`^[A-Za-z0-9._+-]{0,64}$`)

// ValidBuild: s is a build name a park record takes.
func ValidBuild(s string) bool { return buildPattern.MatchString(s) }

// parkReads are what heldFor judges of role: the board, where its reader of the
// cmd journal is, that journal and its state.
func parkReads(role string) []broker.Read {
	return []broker.Read{broker.All(boardKey), broker.Reader(cmdKey, role), broker.Span(cmdKey), broker.Tail(cmdKey)}
}

// heldFor is §4.2's checks 1 and 2 on what parkReads found at now: each request
// targeted at role that is accepted, the number of actionable entries it was handed
// and has not acknowledged, and those it has not read (addressed to it, not wake=no,
// inside the horizon; one handed out whose body was trimmed counts unless provably
// stale, as Obligation). guards hold while all of it stands: time alone only takes
// from what is held.
func heldFor(role string, found []broker.Found, now time.Time) (held []string, guards []broker.Guard) {
	board, reader, cmds := found[0], found[1], found[2].Span
	guards = []broker.Guard{broker.Unchanged(boardKey, board.Rev), broker.ReaderIs(cmdKey, role, reader.Rev), broker.Unchanged(cmdKey, found[3].Rev)}
	for _, task := range slices.Sorted(maps.Keys(board.Fields)) {
		e, _ := broker.ParseObject(board.Fields[task])
		if e.Obj("request").Str("target") == role && e.Str("state") == "accepted" {
			held = append(held, "request "+task+" is accepted")
		}
	}
	cutoff := now.UnixMilli() - DefaultHorizon.Milliseconds()
	fresh := func(id string) bool { ms, _ := splitID(id); return ms >= cutoff }
	waits, handed := map[string]bool{}, 0
	var unread []string
	for _, e := range cmds {
		waits[e.ID] = e.Fields["target"] == role && e.Fields["wake"] != "no"
		if waits[e.ID] && fresh(e.ID) && idLess(reader.Cursor, e.ID) {
			unread = append(unread, e.ID)
		}
	}
	for _, id := range reader.Pending {
		if actionable, kept := waits[id]; fresh(id) && (actionable || !kept) {
			handed++
		}
	}
	if handed > 0 {
		held = append(held, fmt.Sprintf("%d pending (delivered, not acknowledged)", handed))
	}
	if len(unread) > 0 {
		held = append(held, "unread "+strings.Join(unread, " "))
	}
	return held, guards
}

// ParkIntent records role's intent to park (§4.2), carried by its own
// hand-off report reportID, from who (the caller's ambient identity, as
// `status` reads it), in one change: only when the report is the agent's own,
// who is its stored verified process in its proved session, its {p}:resume
// record is that session, no request targeted at it is accepted and nothing
// actionable waits in its group. by is ParkBySelf, ParkByIdle or
// ParkByHolder; build names the binary it ran. A new intent replaces the
// last record.
func (b *Bus) ParkIntent(ctx context.Context, role, reportID string, who AgentIdent, by, build string) (Park, error) {
	switch {
	case !ValidName(role):
		return Park{}, fmt.Errorf("invalid agent %q", role)
	case role == ACLMaster:
		return Park{}, ErrParkMaster
	case !streamIDPattern.MatchString(reportID):
		return Park{}, fmt.Errorf("park: %q is not a report id", reportID)
	case by != ParkBySelf && by != ParkByIdle && by != ParkByHolder:
		return Park{}, fmt.Errorf("park: by %q is not self, idle or holder", by)
	case !buildPattern.MatchString(build):
		return Park{}, fmt.Errorf("park: %q is not a build name", build)
	case who.Client != "" && !ValidName(who.Client):
		return Park{}, fmt.Errorf("park: %q is not a client name", who.Client)
	case who.PID <= 0 || who.PIDStart == 0 || !ValidSessionID(who.Session):
		return Park{}, ErrParkNotVerified
	}
	p := Park{Session: who.Session, Client: who.Client, Build: build, Report: reportID, PID: who.PID, PIDStart: who.PIDStart, By: by}
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, append(parkReads(role), broker.Entries(reportKey, reportID), broker.Fields(agentsKey, role), broker.Fields(resumeKey, role))...)
		if err != nil {
			return err
		}
		report, registered, resume := got.Found[4].Entries[reportID], got.Found[5].Fields, got.Found[6].Fields
		if report.Fields["agent"] != role {
			return ErrParkNotOwnReport
		}
		if !isProcess(registered[role], who) {
			return ErrParkNotVerified
		}
		r := decoded(resume[role])
		profile, ok := r["profile"].(string)
		if r["session"] != who.Session || !ok || profile != "" && !ValidName(profile) {
			return ErrParkNoResume
		}
		held, guards := heldFor(role, got.Found, got.Time)
		if len(held) > 0 {
			return fmt.Errorf("%w: %s", ErrParkRefused, strings.Join(held, "; "))
		}
		p.Profile = profile
		rec, err := stamped(p)
		if err != nil {
			return err
		}
		done, err := b.k.Apply(ctx, broker.Change{
			Guards: append(guards, broker.EntryPresent(reportKey, reportID), broker.FieldWas(agentsKey, role, registered), broker.FieldWas(resumeKey, role, resume)),
			Writes: []broker.Write{broker.Put(parkKey, broker.T(role), rec.JSON())},
		})
		p.At = done.Time.UnixMilli()
		return err
	})
	if err != nil {
		return Park{}, err
	}
	return p, nil
}

// Parks is every park record, intents included; an unreadable field is
// skipped.
func (b *Bus) Parks(ctx context.Context) (map[string]Park, error) {
	rows, err := readRows[Park](ctx, b, parkKey)
	if err != nil {
		return nil, err
	}
	return named(rows), nil
}

// in is whether the record raw is p: the same process, parked at the same time.
func (p Park) in(raw map[string]any) bool {
	return raw["at"] == float64(p.At) && raw["pid"] == float64(p.PID) && raw["pid_start"] == float64(p.PIDStart)
}

// parkMark is role's park record raw with member set to true.
func parkMark(role, raw, member string) (broker.Write, error) {
	rec, err := broker.ParseObject(raw)
	if err != nil {
		return broker.Write{}, err
	}
	rec[member] = broker.T("true")
	return broker.Put(parkKey, broker.T(role), rec.JSON()), nil
}

// FencedParkStop is the dispatcher's re-check before it stops role (§4.3),
// while token holds the dispatch lease: for the intent p only, and only while
// its process is still the one registered, no request targeted at it is
// accepted and nothing actionable waits for it. Then the intent is marked
// stopping and it returns nothing held; otherwise the intent is dropped and
// it returns what came in (a stored intent other than p is left alone). A retry
// of a stopping intent (a failed close) re-checks all of it: anything come in
// since drops it (reviewer-codex, twice).
func (b *Bus) FencedParkStop(ctx context.Context, token, role string, p Park) ([]string, error) {
	if !ValidName(role) {
		return nil, fmt.Errorf("invalid agent %q", role)
	}
	var held []string
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, append(parkReads(role), broker.Value(dispatchKey), broker.Fields(parkKey, role), broker.Fields(agentsKey, role))...)
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[4], token) {
			return ErrNotHolder
		}
		raw, parked := got.Found[5].Fields[role]
		registered := got.Found[6].Fields
		rec := decoded(raw)
		switch {
		case !parked:
			held = []string{"no park intent"}
			return nil
		case !p.in(rec):
			held = []string{"another park intent"}
			return nil
		}
		var guards []broker.Guard
		if s := decoded(registered[role]); s["pid"] != float64(p.PID) || s["pid_start"] != float64(p.PIDStart) {
			held = []string{"another process is registered"}
		} else {
			held, guards = heldFor(role, got.Found, got.Time)
		}
		guards = append(guards, broker.FieldIs(parkKey, role, raw), broker.FieldWas(agentsKey, role, registered))
		write := broker.Remove(parkKey, role)
		if len(held) == 0 {
			if rec["stopping"] == true {
				return nil
			}
			if write, err = parkMark(role, raw, "stopping"); err != nil {
				return err
			}
		}
		return b.fenced(ctx, token, broker.Change{Guards: guards, Writes: []broker.Write{write}})
	})
	if err != nil {
		return nil, err
	}
	return held, nil
}

// ErrParkNotStopping: FencedParkDone found no stopping intent p.
var ErrParkNotStopping = errors.New("park: no such intent being stopped")

// FencedParkDone marks role's stopping intent p parked once its process is
// gone (§4.3), while token holds the dispatch lease.
func (b *Bus) FencedParkDone(ctx context.Context, token, role string, p Park) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid agent %q", role)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(parkKey, role))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		raw := got.Found[1].Fields[role]
		rec := decoded(raw)
		if !p.in(rec) || rec["stopping"] != true {
			return ErrParkNotStopping
		}
		if rec["parked"] == true {
			return nil
		}
		mark, err := parkMark(role, raw, "parked")
		if err != nil {
			return err
		}
		return b.fenced(ctx, token, broker.Change{Guards: []broker.Guard{broker.FieldIs(parkKey, role, raw)}, Writes: []broker.Write{mark}})
	})
}

// ParkedOf judges each agent of snaps against its park record (§3): parked
// when a stopping or parked record names its registration (a bare intent is
// not: the stop judges it, foureyes on cleaning-5a); unread when its record
// cannot be read, so a reader fails closed for that agent alone. An error:
// the records were not read at all (both nil). An unreadable record of a name
// not registered is no one's.
func (b *Bus) ParkedOf(ctx context.Context, snaps map[string]AgentSnapshot) (parked, unread map[string]bool, err error) {
	raw, err := b.fields(ctx, parkKey)
	if err != nil {
		return nil, nil, err
	}
	parked, unread = make(map[string]bool, len(snaps)), map[string]bool{}
	for n, s := range snaps {
		v, ok := raw[n]
		if !ok {
			continue
		}
		var p Park
		if json.Unmarshal([]byte(v), &p) != nil {
			unread[n] = true
			continue
		}
		parked[n] = p.Names(s) && (p.Stopping || p.Parked)
	}
	return parked, unread, nil
}

// ErrParkCorrupt: the record is there and is not one; every read says so.
var ErrParkCorrupt = errors.New("park: unreadable record")

// ParkOf is role's park record, nil when none; an unreadable one is
// ErrParkCorrupt.
func (b *Bus) ParkOf(ctx context.Context, role string) (*Park, error) {
	got, err := b.k.Get(ctx, broker.Fields(parkKey, role))
	if err != nil {
		return nil, err
	}
	raw, ok := got.Found[0].Fields[role]
	if !ok {
		return nil, nil
	}
	var p Park
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("%w of %s: %v", ErrParkCorrupt, role, err)
	}
	return &p, nil
}

// Leaving reports whether the record is an intent of snap's process the
// dispatcher has not finished stopping (§4.3): no wake line is typed to it.
// A parked record's process is gone (its wake is §5's).
func (p Park) Leaving(snap AgentSnapshot) bool { return p.Names(snap) && !p.Parked }

// tryPattern is a mark of Park.Tries: a terminal id, or "?<ms>.<nonce>".
var tryPattern = regexp.MustCompile(`^(\?[0-9]+\.[A-Za-z0-9]+|[A-Za-z0-9][A-Za-z0-9._+/:-]*)$`)

// ParkTryAt is the mark of the relaunch nonce begun at now (Redis TIME) whose
// terminal is not known: written before its holder is asked, so a dispatcher
// that dies there leaves it.
func ParkTryAt(now time.Time, nonce string) string {
	return "?" + strconv.FormatInt(now.UnixMilli(), 10) + "." + nonce
}

// FencedParkTry replaces the mark old by next ("" none) in the parked record
// p of role (Park.Tries), while token holds the dispatch lease. The marks are
// part of the record, whose other members stay as written: they go with it,
// and nothing else ages them out.
func (b *Bus) FencedParkTry(ctx context.Context, token, role string, p Park, old, next string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid agent %q", role)
	}
	if next != "" && !tryPattern.MatchString(next) {
		return fmt.Errorf("park: %q is not a terminal id", next)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(parkKey, role))
		if err != nil {
			return err
		}
		had := got.Found[0].Fields
		var now Park
		rec, err := broker.ParseObject(had[role])
		if err != nil || json.Unmarshal([]byte(had[role]), &now) != nil || !now.Parked ||
			now.At != p.At || now.PID != p.PID || now.PIDStart != p.PIDStart {
			return errors.New("park: no such parked record")
		}
		tries := slices.DeleteFunc(strings.Fields(now.Tries), func(t string) bool { return t == old || t == next })
		if next != "" {
			tries = append(tries, next)
		}
		if delete(rec, "tries"); len(tries) > 0 {
			rec["tries"] = broker.String(strings.Join(tries, " "))
		}
		return b.fenced(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.FieldWas(parkKey, role, had)},
			Writes: []broker.Write{broker.Put(parkKey, broker.T(role), rec.JSON())},
		})
	})
}

// ParkUnproved reports whether snap is what a relaunch of the agent parked by
// p, its record read after snap, left without its proof (§5.4): p still
// stands then, no wake line is typed to it, and only the proof or a person's
// own start of the role ends it. It is the registration in a terminal such a
// relaunch started; or, when a relaunch's terminal is not known, any whose own
// terminal the ledger does not show started otherwise since that relaunch.
func (b *Bus) ParkUnproved(ctx context.Context, role string, p Park, snap AgentSnapshot) (bool, error) {
	if !p.Parked || snap.PID == 0 || p.Names(snap) {
		return false, nil
	}
	unknown := int64(0) // when the newest relaunch of no known terminal began
	for _, t := range strings.Fields(p.Tries) {
		if t == snap.Pane {
			return true, nil
		}
		if at, ok := strings.CutPrefix(t, "?"); ok {
			ms, _, _ := strings.Cut(at, ".")
			n, _ := strconv.ParseInt(ms, 10, 64)
			unknown = max(unknown, n, 1)
		}
	}
	if unknown == 0 {
		return false, nil
	}
	if snap.Pane == "" { // no start names it
		return true, nil
	}
	evs, err := b.SwapLog(ctx, role, 0)
	if err != nil {
		return false, err
	}
	own := ParkWakePrefix(p.At)
	for _, e := range evs { // newest first, by the ledger's order and no clock
		switch e.Event {
		case SwapBegin:
			if e.Episode == ParkWakeEpisode(p.At, time.UnixMilli(unknown)) {
				return true, nil // what is older says nothing of that relaunch
			}
		case SwapRelaunched, SwapReloaded, SwapDone, SwapBack:
			if e.NewPane == snap.Pane && !strings.HasPrefix(e.Episode, own) {
				return false, nil
			}
		}
	}
	return true, nil
}
