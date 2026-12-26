package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/health"
)

const healthLogMaxLen = 1000

// LegacyPassword is the historical default every install shared. It is public
// (it was in the README), so comparing a credential with it discloses nothing.
const LegacyPassword = "AgentBus2025!"

// LegacyPasswordInUse reports whether the credential Connect would use is the
// historical default: no password anywhere, or one equal to it in REDIS_URL,
// REDIS_PASSWORD or the password file. A file that cannot be read is not
// claimed as legacy. It never returns or logs a credential.
func LegacyPasswordInUse(getenv func(string) string) bool {
	if raw := getenv("REDIS_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.User == nil {
			return false
		}
		pw, _ := u.User.Password()
		return pw == LegacyPassword
	}
	pw, err := resolvePassword(getenv)
	return err == nil && pw == LegacyPassword
}

type CmdDeliveryGroup struct {
	Group    string
	Pending  int64
	OldestAt int64
	Lag      int64
}

// CmdDeliveryGroups reads only consumer-group metadata and pending IDs; it
// never reads command bodies.
func (b *Bus) CmdDeliveryGroups(ctx context.Context) ([]CmdDeliveryGroup, error) {
	stream := StreamKey(b.project, "cmd")
	groups, err := b.r.XInfoGroups(ctx, stream).Result()
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return nil, nil
		}
		return nil, err
	}
	out := make([]CmdDeliveryGroup, 0, len(groups))
	for _, group := range groups {
		row := CmdDeliveryGroup{Group: group.Name, Lag: group.Lag}
		pending, err := b.r.XPending(ctx, stream, group.Name).Result()
		if err != nil {
			return nil, err
		}
		row.Pending = pending.Count
		if pending.Count > 0 {
			row.OldestAt, _ = splitID(pending.Lower)
		}
		out = append(out, row)
	}
	return out, nil
}

var ErrProjectNotInstalled = errors.New("project services are not installed")

func HealthKey(project string) string      { return project + ":health" }
func HealthLogKey(project string) string   { return project + ":health:log" }
func HealthNotesKey(project string) string { return project + ":health:notes" }

const (
	healthKey      broker.Key = "health"
	healthLogKey   broker.Key = "health:log"
	healthNotesKey broker.Key = "health:notes"
	healthDailyKey broker.Key = "health:daily"
	miningKey      broker.Key = "mining"
)

// healthStep is one rule of the health loop: under the dispatch lease, in an
// installed project. decide is given what read found, whether a sentinel is
// registered and the broker's time; its change guards what it used of them, and
// one with no write is a rule with nothing to do.
func (b *Bus) healthStep(ctx context.Context, token string, read broker.Read, decide func(was broker.Found, sentinel bool, now time.Time) broker.Change) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(servicesKey, ServicesInstalledField), broker.Fields(agentsKey, "sentinel"), read)
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		if len(got.Found[1].Fields) == 0 {
			return ErrProjectNotInstalled
		}
		c := decide(got.Found[3], len(got.Found[2].Fields) > 0, got.Time)
		if len(c.Writes) == 0 {
			return nil
		}
		c.Guards = append(c.Guards, broker.FieldPresent(servicesKey, ServicesInstalledField))
		return b.fenced(ctx, token, c)
	})
}

// sentinelIs guards that a sentinel is registered, or that none is.
func sentinelIs(there bool) broker.Guard {
	if there {
		return broker.FieldPresent(agentsKey, "sentinel")
	}
	return broker.FieldAbsent(agentsKey, "sentinel")
}

func HealthDailyKey(project string) string { return project + ":health:daily" }

// FencedHealthPut stores one check and atomically logs/wakes on a status
// transition. A fail wake is published only when entering fail, never on a
// repeated observation of the same failure. The fail episode follows the last
// KNOWN status: fail, unknown (a failed read), fail is still one episode, so a
// flaky read never wakes sentinel twice.
func (b *Bus) FencedHealthPut(ctx context.Context, token, fallback string, rec health.Record) error {
	if !ValidName(fallback) {
		return fmt.Errorf("invalid health escalation recipient")
	}
	if _, ok := health.ByID(rec.ID); !ok {
		return fmt.Errorf("unknown health check")
	}
	if rec.Status != health.OK && rec.Status != health.Warn && rec.Status != health.Fail && rec.Status != health.Unknown {
		return fmt.Errorf("invalid health status")
	}
	if !health.SafeText(rec.Detail) {
		return fmt.Errorf("health detail contains unsafe text")
	}
	next, err := broker.ObjectOf(rec)
	if err != nil {
		return err
	}
	err = b.healthStep(ctx, token, broker.Fields(healthKey, rec.ID), func(was broker.Found, sentinel bool, _ time.Time) broker.Change {
		old, _ := broker.ParseObject(was.Fields[rec.ID])
		previous, since := old.Str("status"), old.Int("since")
		known := previous
		if old.Has("last_known") {
			known = old.Str("last_known")
		}
		changed, wake := previous != string(rec.Status), rec.Status == health.Fail && known != string(health.Fail)
		next["observed_at"], next["since"] = broker.Now(), broker.Int(since)
		if changed || since == 0 {
			next["since"] = broker.Now()
		}
		if rec.Status != health.Unknown {
			known = string(rec.Status)
		}
		next["last_known"] = broker.String(known)
		c := broker.Change{Guards: []broker.Guard{broker.FieldWas(healthKey, rec.ID, was.Fields)},
			Writes: []broker.Write{broker.Put(healthKey, broker.T(rec.ID), next.JSON())}}
		if !changed {
			return c
		}
		target := ""
		if wake {
			if target = fallback; sentinel {
				target = "sentinel"
			}
			c.Guards = append(c.Guards, sentinelIs(sentinel))
			c.Writes = append(c.Writes, appendCmd(cmdOf("dispatch", target, CmdDirective, "Health check "+rec.ID+" entered fail ("+rec.Fingerprint+
				"); inspect with agentbus --project "+b.project+" health detail "+rec.ID)...))
		}
		c.Writes = append(c.Writes, broker.Append(healthLogKey, broker.AppendOptions{Keep: broker.KeepActivity},
			broker.F("check", rec.ID), broker.F("previous", previous), broker.F("status", string(rec.Status)),
			broker.F("fingerprint", rec.Fingerprint), broker.F("target", target), broker.Pair{Name: "at", Value: broker.Now()}))
		return c
	})
	if errors.Is(err, broker.ErrWrongType) {
		return fmt.Errorf("health keys have unexpected types: %w", err)
	}
	return err
}

// FencedHealthDailyWake records a once-per-Redis-day mark and its directive
// atomically. The daily round is sentinel's alone: with none registered the day
// is marked and nobody is woken, for a daily directive would cost master tokens
// for nothing. target is kept for the signature.
func (b *Bus) FencedHealthDailyWake(ctx context.Context, token, target string) (bool, error) {
	if !ValidName(target) {
		return false, fmt.Errorf("invalid health escalation recipient")
	}
	sent := false
	err := b.healthStep(ctx, token, broker.Value(healthDailyKey), func(was broker.Found, sentinel bool, now time.Time) (c broker.Change) {
		const long = 24 * time.Hour
		day := now.UnixMilli() / long.Milliseconds()
		if sent = false; was.Value == strconv.FormatInt(day, 10) {
			return c
		}
		c.Guards = []broker.Guard{broker.ValueWas(healthDailyKey, was), sentinelIs(sentinel), broker.NotAfter(time.UnixMilli((day+1)*long.Milliseconds() - 1))}
		c.Writes = []broker.Write{broker.Set(healthDailyKey, broker.Int(day), 2*long)}
		if sent = sentinel; sent {
			c.Writes = append(c.Writes, appendCmd(cmdOf("dispatch", "sentinel", CmdDirective, "Daily health review; run agentbus --project "+b.project+" health")...))
		}
		return c
	})
	switch {
	case errors.Is(err, ErrNotHolder):
		return false, nil
	case errors.Is(err, broker.ErrWrongType):
		return false, fmt.Errorf("health keys have unexpected types: %w", err)
	}
	return sent && err == nil, err
}

// Health returns every well-formed current record. Unknown check ids are
// ignored so a newer writer remains readable by an older client.
func (b *Bus) Health(ctx context.Context) (map[string]health.Record, error) {
	raw, err := b.fields(ctx, healthKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]health.Record, len(raw))
	for id, value := range raw {
		var rec health.Record
		if json.Unmarshal([]byte(value), &rec) == nil && rec.ID == id {
			if _, ok := health.ByID(id); ok {
				out[id] = rec
			}
		}
	}
	return out, nil
}

// HealthNotes returns each well-formed annotation keyed by check id.
func (b *Bus) HealthNotes(ctx context.Context) (map[string]health.Note, error) {
	raw, err := b.fields(ctx, healthNotesKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]health.Note, len(raw))
	for id, value := range raw {
		var note health.Note
		if json.Unmarshal([]byte(value), &note) == nil && note.ID == id {
			out[id] = note
		}
	}
	return out, nil
}

// HealthTransitions returns events after afterID (or the newest limit events
// when empty), plus the retained history floor ID.
func (b *Bus) HealthTransitions(ctx context.Context, afterID string, limit int64) ([]health.Transition, string, error) {
	if limit <= 0 || limit > healthLogMaxLen {
		limit = healthLogMaxLen
	}
	floor, err := b.k.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: healthLogKey}, Limit: 1})
	if err != nil {
		return nil, "", err
	}
	floorID := ""
	if len(floor) > 0 {
		floorID = floor[0].ID
	}
	ask := broker.ReadRequest{Newest: healthLogKey, Limit: int(limit)}
	if afterID != "" {
		ask = broker.ReadRequest{After: []broker.From{{Journal: healthLogKey, ID: afterID}}, Limit: int(limit)}
	}
	rows, err := b.k.Read(ctx, ask)
	if err != nil {
		return nil, floorID, err
	}
	out := make([]health.Transition, 0, len(rows))
	for _, row := range rows {
		f := row.Fields
		at, _ := strconv.ParseInt(f["at"], 10, 64)
		out = append(out, health.Transition{ID: f["check"], Previous: health.Status(f["previous"]),
			Status: health.Status(f["status"]), Target: f["target"], At: at, Fingerprint: f["fingerprint"], StreamID: row.ID})
	}
	return out, floorID, nil
}

// healthAcceptField is where a person's accept of a check's warn lives in
// the notes hash: apart from the check's note (a sentinel note never
// replaces it), and invisible to HealthNotes, which keeps only fields named
// by their note's ID.
func healthAcceptField(id string) string { return "accept:" + id }

// PutHealthAccept stores the person's explicit accept of a check's current
// warn, with its reason (sentinel-warn-digest): the digest holds the warn
// back for health.AcceptFor, then reports it again. It changes no measured
// status. The time is Redis TIME.
func (b *Bus) PutHealthAccept(ctx context.Context, note health.Note) error {
	return b.putNote(ctx, healthAcceptField(note.ID), note)
}

// HealthAccepts is each check's accept, by check id.
func (b *Bus) HealthAccepts(ctx context.Context) (map[string]health.Note, error) {
	raw, err := b.fields(ctx, healthNotesKey)
	if err != nil {
		return nil, err
	}
	out := map[string]health.Note{}
	for field, value := range raw {
		id, ok := strings.CutPrefix(field, "accept:")
		var note health.Note
		if ok && json.Unmarshal([]byte(value), &note) == nil && note.ID == id {
			out[id] = note
		}
	}
	return out, nil
}

// PutHealthNote stores a bounded sentinel annotation separately from measured
// records. It has no ability to alter status or append transitions.
func (b *Bus) PutHealthNote(ctx context.Context, note health.Note) error {
	return b.putNote(ctx, note.ID, note)
}

func (b *Bus) putNote(ctx context.Context, field string, note health.Note) error {
	if _, ok := health.ByID(note.ID); !ok || !ValidName(note.Author) {
		return fmt.Errorf("invalid health note identity")
	}
	if !health.SafeText(note.Text) || strings.TrimSpace(note.Text) == "" {
		return fmt.Errorf("health note is empty or contains unsafe text")
	}
	v, err := stamped(note)
	if err != nil {
		return err
	}
	_, err = b.k.Apply(ctx, broker.Change{
		Guards: []broker.Guard{broker.FieldPresent(servicesKey, ServicesInstalledField)},
		Writes: []broker.Write{broker.Put(healthNotesKey, broker.T(field), v.JSON())},
	})
	switch {
	case errors.Is(err, broker.ErrConflict):
		return ErrProjectNotInstalled
	case errors.Is(err, broker.ErrWrongType):
		return fmt.Errorf("health note key has unexpected type: %w", err)
	}
	return err
}

// The mining wake (claude-bp §6): every mining.every_days days or
// mining.every_prs merged PRs, whichever first, one fixed directive to
// sentinel. {p}:mining is the window's start, Redis ms; the health loop
// reads it, counts the merges since (a forge read, -1 when unknown) and
// calls FencedMiningWake, which compares the start it read before it acts:
// a window moved since is stale, so one window sends once.
func MiningKey(project string) string { return project + ":mining" }

// What FencedMiningWake did.
const (
	MiningStarted    = "started"     // no window yet: started now, nothing sent
	MiningNotDue     = "not-due"     // neither trigger reached
	MiningNoSentinel = "no-sentinel" // due, but no sentinel registered: the window is kept
	MiningSent       = "sent"        // the directive sent, the window restarted
	MiningStale      = "stale"       // the window moved since the caller's read
)

// MiningDefaultPRs is the directive's --since when mining.every_prs is 0;
// MiningMaxPRs the largest window agentbus mine reads (mergequeue's
// MergedLastMax) and so the setting's bound (reviewer-codex r1 F1).
const (
	MiningDefaultPRs = 50
	MiningMaxPRs     = 500
)

// MiningStart is the mining window's start (Redis ms); has is false before
// the first window.
func (b *Bus) MiningStart(ctx context.Context) (start int64, has bool, err error) {
	got, err := b.k.Get(ctx, broker.Value(miningKey))
	if err != nil || !got.Found[0].Exists {
		return 0, false, err
	}
	start, err = strconv.ParseInt(got.Found[0].Value, 10, 64)
	if err != nil || start <= 0 {
		return 0, false, fmt.Errorf("the mining window's start is not a time")
	}
	return start, true, nil
}

// FencedMiningWake judges the window the caller read (start, has) with merged
// PRs since it (-1 unknown: only the days trigger), under the dispatch lease.
// The directive's text is fixed: no ledger or forge text goes into it.
func (b *Bus) FencedMiningWake(ctx context.Context, token string, start int64, has bool, merged, everyDays, everyPRs int) (string, error) {
	if everyDays < 0 || everyPRs < 0 || everyPRs > MiningMaxPRs {
		return "", fmt.Errorf("mining: every_days must be 0 or more, every_prs 0 to %d", MiningMaxPRs)
	}
	since := everyPRs
	if since == 0 {
		since = MiningDefaultPRs
	}
	text := fmt.Sprintf("Mine the last %d merged PRs: run agentbus --project %s mine --since %d", since, b.project, since)
	var did string
	err := b.healthStep(ctx, token, broker.Value(miningKey), func(was broker.Found, sentinel bool, now time.Time) (c broker.Change) {
		// Whole days gone by, for a setting times a day could overflow.
		days := everyDays > 0 && (now.UnixMilli()-start)/(24*time.Hour).Milliseconds() >= int64(everyDays)
		switch {
		case was.Exists != has || has && was.Value != strconv.FormatInt(start, 10):
			did = MiningStale
			return c
		case !has:
			did = MiningStarted
		case !days && (everyPRs == 0 || merged < everyPRs):
			did = MiningNotDue
			return c
		case !sentinel:
			did = MiningNoSentinel
			return c
		default:
			did = MiningSent
			c.Guards = append(c.Guards, sentinelIs(true))
			c.Writes = append(c.Writes, appendCmd(cmdOf("dispatch", "sentinel", CmdDirective, text)...))
		}
		c.Guards = append(c.Guards, broker.ValueWas(miningKey, was))
		c.Writes = append(c.Writes, broker.Set(miningKey, broker.Now(), 0))
		return c
	})
	if errors.Is(err, broker.ErrWrongType) {
		err = fmt.Errorf("mining keys have unexpected types: %w", err)
	}
	if err != nil {
		return "", err
	}
	return did, nil
}
