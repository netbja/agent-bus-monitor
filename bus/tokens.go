package bus

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
)

// Tokens (spec docs/superpowers/specs/2026-10-28-tokens-dashboard-design.md):
// the dispatch service's history of who spent what. Three keys, every write
// fenced on the dispatch lease, none in projectKinds and all ignored by
// HasKeysBesidesDispatch, so none discovers or revives a project.

// SessionsKey is {p}:sessions: session id → SessionRecord JSON, the sessions
// an agent proved (IdentSession), kept 8 days, at most SessionsCap fields.
func SessionsKey(project string) string { return project + ":sessions" }

// TokensKey is {p}:tokens: "<day>|<agent>|<provider>" → TokenRow JSON, plus
// TokensMetaField; replaced whole by each pass.
func TokensKey(project string) string { return project + ":tokens" }

// TokenQuartersKey is {p}:tokens:q15: "<bucket start, Unix s>|<agent>|<provider>"
// -> TokenRow JSON, the last 24 hours in 15-minute buckets (usage overview
// PR1), plus TokensMetaField (TokenQuartersMeta); replaced whole by each
// tokens pass, beside {p}:tokens.
func TokenQuartersKey(project string) string { return project + ":tokens:q15" }

// QuotaHistKey is {p}:quota:hist: a stream of account-window readings
// (provider, window, pct, at), capped at QuotaHistMax.
func QuotaHistKey(project string) string { return project + ":quota:hist" }

const (
	sessionsKey      broker.Key = "sessions"
	tokensKey        broker.Key = "tokens"
	tokenQuartersKey broker.Key = "tokens:q15"
	quotaHistKey     broker.Key = "quota:hist"
)

const (
	SessionsKeep    int64 = 8 * 24 * 3600 * 1000 // ms a session is kept after its last proof
	SessionsCap           = 512
	QuotaHistMax          = redisbroker.ReadingEntries
	TokensMetaField       = "_meta"
)

// SessionRecord is one proved session: whose, on what, first and last seen
// (Redis TIME, ms).
type SessionRecord struct {
	Agent    string `json:"agent"`
	Provider string `json:"provider,omitempty"`
	Client   string `json:"client,omitempty"`
	First    int64  `json:"first"`
	Last     int64  `json:"last"`
}

// FencedRecordSessions records the proved sessions (session → its record's
// agent, provider, client) as seen now while token holds the dispatch lease: a
// known session keeps its First. Then the sessions last seen longer ago than
// SessionsKeep go, and beyond SessionsCap those seen the longest ago.
func (b *Bus) FencedRecordSessions(ctx context.Context, token string, recs map[string]SessionRecord) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(sessionsKey))
		if err != nil {
			return err
		}
		type seen struct {
			id   string
			last int64
		}
		var kept []seen
		var writes []broker.Write
		now, old := got.Time.UnixMilli(), got.Found[0].Fields
		for id, r := range recs {
			if id == "" || !ValidName(r.Agent) {
				continue
			}
			first := broker.Now()
			if was, _ := broker.ParseObject(old[id]); was.Int("first") > 0 {
				first = was["first"]
			}
			delete(old, id)
			kept = append(kept, seen{id, now})
			writes = append(writes, broker.Put(sessionsKey, broker.T(id), broker.Object{"agent": broker.String(r.Agent),
				"provider": broker.String(r.Provider), "client": broker.String(r.Client), "first": first, "last": broker.Now()}.JSON()))
		}
		for id, raw := range old {
			if was, _ := broker.ParseObject(raw); now-was.Int("last") > SessionsKeep {
				writes = append(writes, broker.Remove(sessionsKey, id))
			} else {
				kept = append(kept, seen{id, was.Int("last")})
			}
		}
		slices.SortFunc(kept, func(x, y seen) int { return cmp.Or(cmp.Compare(x.last, y.last), cmp.Compare(x.id, y.id)) })
		over := max(0, len(kept)-SessionsCap)
		for _, s := range kept[:over] {
			writes = append(writes, broker.Remove(sessionsKey, s.id))
		}
		guards := []broker.Guard{broker.Unchanged(sessionsKey, got.Found[0].Rev)}
		if over < len(kept) { // the oldest that stays must still be young enough at the write
			guards = append(guards, broker.NotAfter(time.UnixMilli(kept[over].last+SessionsKeep)))
		}
		return b.fenced(ctx, token, broker.Change{Guards: guards, Writes: writes})
	})
}

// Sessions reads {p}:sessions; a malformed record is skipped.
func (b *Bus) Sessions(ctx context.Context) (map[string]SessionRecord, error) {
	out, err := readRows[SessionRecord](ctx, b, sessionsKey)
	maps.DeleteFunc(out, func(_ string, r SessionRecord) bool { return r.Agent == "" })
	return out, err
}

// TokenRow is one day's tokens of one agent on one provider: In (input),
// Write (cache creation), Read (cache read), Out (output), N (requests).
type TokenRow struct {
	In    int64 `json:"in"`
	Write int64 `json:"write"`
	Read  int64 `json:"read"`
	Out   int64 `json:"out"`
	N     int64 `json:"n"`
}

// TokensMeta says how complete {p}:tokens is: partial until every file has
// been read once since the dispatcher started; At is Redis TIME (ms).
type TokensMeta struct {
	Partial bool  `json:"partial"`
	At      int64 `json:"at"`
}

// TokenKey is a {p}:tokens field.
func TokenKey(day, agent, provider string) string { return day + "|" + agent + "|" + provider }

// FencedPutTokens replaces {p}:tokens while token holds the dispatch lease.
func (b *Bus) FencedPutTokens(ctx context.Context, token string, rows map[string]TokenRow, partial bool) error {
	w, err := tokenRows(tokensKey, rows, TokensMeta{Partial: partial})
	if err != nil {
		return err
	}
	return b.fencedWrite(ctx, token, w...)
}

// tokenRows makes the map k rows and meta, at the broker's time.
func tokenRows(k broker.Key, rows map[string]TokenRow, meta any) ([]broker.Write, error) {
	w, err := putRows(k, rows)
	if err != nil {
		return nil, err
	}
	o, err := stamped(meta)
	return whole(k, append(w, broker.Put(k, broker.T(TokensMetaField), o.JSON())), 0), err
}

// Tokens reads {p}:tokens: the rows and the meta; ok false when the key is
// absent (no pass has written it yet).
func (b *Bus) Tokens(ctx context.Context) (rows map[string]TokenRow, meta TokensMeta, ok bool, err error) {
	return b.TokensOf(ctx, b.project)
}

// ProjectNames are the broker's projects (Projects), for a reader that shows
// them side by side (busmon's U page).
func (b *Bus) ProjectNames(ctx context.Context) ([]string, error) {
	ps, err := Projects(ctx, b.conn)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Project
	}
	return out, nil
}

// TokensOf reads another project's {p}:tokens on the same broker (read-only).
func (b *Bus) TokensOf(ctx context.Context, project string) (rows map[string]TokenRow, meta TokensMeta, ok bool, err error) {
	if !ValidName(project) {
		return nil, meta, false, fmt.Errorf("invalid project %q", project)
	}
	k, err := b.on(project)
	if err != nil {
		return nil, meta, false, err
	}
	raw, err := allOf(ctx, k, tokensKey)
	if err != nil || len(raw) == 0 {
		return nil, meta, false, err
	}
	_ = json.Unmarshal([]byte(raw[TokensMetaField]), &meta)
	delete(raw, TokensMetaField)
	return parseRows[TokenRow](raw), meta, true, nil
}

// TokenQuarterKey is a {p}:tokens:q15 field.
func TokenQuarterKey(start int64, agent, provider string) string {
	return strconv.FormatInt(start, 10) + "|" + agent + "|" + provider
}

// TokenQuartersMeta says what {p}:tokens:q15 covers: the 96 buckets from
// From (Unix s, Redis TIME's current bucket less 95) through the current
// one; Partial as in TokensMeta (a bucket of a partial pass is not a measured
// zero); At is Redis TIME (ms).
type TokenQuartersMeta struct {
	Partial bool  `json:"partial"`
	At      int64 `json:"at"`
	From    int64 `json:"from"`
}

// TokenQuarters is the number of buckets {p}:tokens:q15 keeps: 24 hours.
const TokenQuarters = 96

// FencedPutTokenQuarters replaces {p}:tokens:q15 while token holds the
// dispatch lease with those of rows whose bucket is in the window. The window is
// the broker's time's, still so at the write: no host clock decides what is kept.
func (b *Bus) FencedPutTokenQuarters(ctx context.Context, token string, rows map[string]TokenRow, partial bool) error {
	return broker.Retry(ctx, func() error {
		h, err := b.k.Hello(ctx)
		if err != nil {
			return err
		}
		cur := h.Time.Unix() - h.Time.Unix()%900
		from := cur - (TokenQuarters-1)*900
		in := map[string]TokenRow{}
		for k, r := range rows {
			start, _, ok := strings.Cut(k, "|")
			if s, err := strconv.ParseUint(start, 10, 63); ok && err == nil && int64(s) >= from {
				in[k] = r
			}
		}
		w, err := tokenRows(tokenQuartersKey, in, TokenQuartersMeta{Partial: partial, From: from})
		if err != nil {
			return err
		}
		return b.fenced(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.NotAfter(time.Unix(cur+900, 0).Add(-time.Millisecond))},
			Writes: w,
		})
	})
}

// TokenQuartersOf reads a project's {p}:tokens:q15 (read-only); ok false
// when the key is absent (no pass has written it yet). A meta absent or not
// parsing reads as partial.
func (b *Bus) TokenQuartersOf(ctx context.Context, project string) (rows map[string]TokenRow, meta TokenQuartersMeta, ok bool, err error) {
	if !ValidName(project) {
		return nil, meta, false, fmt.Errorf("invalid project %q", project)
	}
	k, err := b.on(project)
	if err != nil {
		return nil, meta, false, err
	}
	raw, err := allOf(ctx, k, tokenQuartersKey)
	if err != nil || len(raw) == 0 {
		return nil, meta, false, err
	}
	meta.Partial = true // no meta, or one that does not parse: every bucket a gap (security r1)
	var m TokenQuartersMeta
	if json.Unmarshal([]byte(raw[TokensMetaField]), &m) == nil {
		meta = m
	}
	delete(raw, TokensMetaField)
	return parseRows[TokenRow](raw), meta, true, nil
}

// QuotaSample is one account-window reading of the history.
type QuotaSample struct {
	Provider, Window string
	Pct              float64
	At               int64 // Redis TIME, ms
}

// FencedAddQuotaHist appends samples (their At is the broker's time).
func (b *Bus) FencedAddQuotaHist(ctx context.Context, token string, samples []QuotaSample) error {
	var writes []broker.Write
	for _, s := range samples {
		writes = append(writes, broker.Append(quotaHistKey, broker.AppendOptions{Keep: broker.KeepReadings},
			broker.F("provider", s.Provider), broker.F("window", s.Window), broker.F("pct", strconv.FormatFloat(s.Pct, 'f', -1, 64)),
			broker.Pair{Name: "at", Value: broker.Now()}))
	}
	return b.fencedWrite(ctx, token, writes...)
}

// QuotaHist reads the samples at or after since (Unix ms), oldest first.
func (b *Bus) QuotaHist(ctx context.Context, since int64) ([]QuotaSample, error) {
	got, err := b.k.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: quotaHistKey, First: fmt.Sprintf("%d-0", since)}})
	if err != nil {
		return nil, err
	}
	out := make([]QuotaSample, 0, len(got))
	for _, e := range got {
		f := e.Fields
		pct, err1 := strconv.ParseFloat(f["pct"], 64)
		at, err2 := strconv.ParseInt(f["at"], 10, 64)
		if err1 != nil || err2 != nil || f["provider"] == "" {
			continue
		}
		out = append(out, QuotaSample{Provider: f["provider"], Window: f["window"], Pct: pct, At: at})
	}
	return out, nil
}
