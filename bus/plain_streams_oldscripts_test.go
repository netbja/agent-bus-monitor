package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// The streams' reads, adds and trims as they were before the broker interface, plain
// commands, word for word but for their receiver, beside which plain_streams_test.go
// runs the rules of today.

func (b oldBus) add(ctx context.Context, kind string, fields map[string]string) (string, error) {
	values := anyMap(fields)
	return b.r.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamKey(b.project, kind),
		MaxLen: streamMaxLen,
		Approx: true,
		Values: values,
	}).Result()
}

func (b oldBus) addVoidingHandoff(ctx context.Context, kind, agent string, fields map[string]string) (string, error) {
	values := anyMap(fields)
	var add *redis.StringCmd
	_, err := b.r.TxPipelined(ctx, func(p redis.Pipeliner) error {
		add = p.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, kind), MaxLen: streamMaxLen, Approx: true, Values: values})
		p.HDel(ctx, HandoffKey(b.project), agent)
		return nil
	})
	if err != nil {
		return "", err
	}
	return add.Result()
}

func (b oldBus) AppendVerdict(ctx context.Context, v Verdict) (string, error) {
	if err := v.validate(); err != nil {
		return "", err
	}
	if err := CheckBody(ctx, CapVerdict, "verdict", v.Message, false); err != nil {
		return "", err
	}
	values := map[string]interface{}{}
	for k, val := range verdictValues(v) {
		values[k] = val
	}
	id, err := b.r.XAdd(ctx, &redis.XAddArgs{
		Stream: VerdictsKey(b.project),
		MaxLen: int64(verdictMaxLen()),
		Approx: true,
		Values: values,
	}).Result()
	if err != nil {
		return id, err
	}
	// The audit line (audit step 2): approve, reject or inconclusive, fixed parts only.
	detail := "on " + v.Author + "'s work"
	if v.Head != "" {
		detail += ", head " + v.Head[:8]
	}
	b.AuditAfter(ctx, AuditEntry{Action: v.Decision, Actor: v.Reviewer, Target: v.Subject, Ref: id, Outcome: AuditOK, Detail: detail})
	return id, nil
}

func (b oldBus) Verdicts(ctx context.Context, subject string) ([]Verdict, error) {
	msgs, err := b.r.XRange(ctx, VerdictsKey(b.project), "-", "+").Result()
	if err != nil {
		return nil, err
	}
	out := make([]Verdict, 0, len(msgs))
	for _, m := range msgs {
		f := toStringMap(m.Values)
		if subject != "" && f["subject"] != subject {
			continue
		}
		ms, _ := splitID(m.ID)
		out = append(out, Verdict{
			ID: m.ID, Subject: f["subject"], Author: f["author"],
			Reviewer: f["reviewer"], Decision: f["decision"],
			Message: f["message"], Full: f["full"], TextComplete: f["text_complete"], Ref: f["ref"], TS: ms,
			AuthorProvider: f["author_provider"], ReviewerProvider: f["reviewer_provider"], Head: f["head"],
			Findings: readFindings(f["findings"]),
		})
	}
	return out, nil
}

func (b oldBus) VerdictsAfter(ctx context.Context, after string, count int64) ([]Verdict, error) {
	start := "-"
	if after != "" {
		start = "(" + after
	}
	msgs, err := b.r.XRangeN(ctx, VerdictsKey(b.project), start, "+", count).Result()
	if err != nil {
		return nil, err
	}
	out := make([]Verdict, 0, len(msgs))
	for _, m := range msgs {
		f := toStringMap(m.Values)
		ms, _ := splitID(m.ID)
		out = append(out, Verdict{ID: m.ID, Subject: f["subject"], Author: f["author"], Reviewer: f["reviewer"],
			Decision: f["decision"], Message: f["message"], Ref: f["ref"], TS: ms, Head: f["head"],
			AuthorProvider: f["author_provider"], ReviewerProvider: f["reviewer_provider"], Findings: readFindings(f["findings"])})
	}
	return out, nil
}

func (b oldBus) VerdictsSince(ctx context.Context, ms int64, count int64) ([]Verdict, error) {
	return b.VerdictsAfter(ctx, strconv.FormatInt(ms-1, 10)+"-"+strconv.FormatUint(math.MaxUint64, 10), count)
}

func (b oldBus) Thread(ctx context.Context, threadID string) ([]Event, error) {
	key := StreamKey(b.project, "cmd")
	msgs, err := b.r.XRange(ctx, key, "-", "+").Result()
	if err != nil {
		return nil, err
	}
	bareMS := isAllDigits(threadID)
	out := make([]Event, 0, len(msgs))
	for _, m := range msgs {
		e := ParseEntry(key, m.ID, toStringMap(m.Values))
		if e.Ref == threadID || e.ID == threadID || (bareMS && strings.HasPrefix(e.ID, threadID+"-")) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (b oldBus) TailFrom(ctx context.Context, start map[string]string, kinds []string, fn func(Event)) error {
	if len(kinds) == 0 {
		return fmt.Errorf("tail: no stream kinds given")
	}
	keys := make([]string, len(kinds))
	ids := make(map[string]string, len(kinds))
	for i, k := range kinds {
		keys[i] = StreamKey(b.project, k)
		if id := start[keys[i]]; id != "" {
			ids[keys[i]] = id
		} else {
			ids[keys[i]] = "0"
		}
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res, err := b.r.XRead(ctx, &redis.XReadArgs{
			Streams: append(append([]string{}, keys...), idList(keys, ids)...),
			Block:   time.Second,
		}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				continue // block timeout, no new entries
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		for _, s := range res {
			for _, m := range s.Messages {
				ids[s.Stream] = m.ID
				fn(ParseEntry(s.Stream, m.ID, toStringMap(m.Values)))
			}
		}
	}
}

func (b oldBus) Recent(ctx context.Context, kinds []string, n int) ([]Event, map[string]string, error) {
	cursors := make(map[string]string, len(kinds))
	var all []Event
	for _, k := range kinds {
		key := StreamKey(b.project, k)
		msgs, err := b.r.XRevRangeN(ctx, key, "+", "-", int64(n)).Result()
		if err != nil {
			return nil, nil, err
		}
		if len(msgs) > 0 {
			cursors[key] = msgs[0].ID // XREVRANGE is newest-first, so [0] is this stream's latest
		}
		for _, m := range msgs {
			all = append(all, ParseEntry(key, m.ID, toStringMap(m.Values)))
		}
	}
	sort.Slice(all, func(i, j int) bool { return idLess(all[i].ID, all[j].ID) })
	if len(all) > n {
		all = all[len(all)-n:] // keep the n most recent across all streams
	}
	return all, cursors, nil
}

func (b oldBus) Reports(ctx context.Context, n int) ([]Event, error) {
	key := StreamKey(b.project, "report")
	msgs, err := b.r.XRevRangeN(ctx, key, "+", "-", int64(n)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- { // XREVRANGE is newest-first; yield oldest→newest
		out = append(out, ParseEntry(key, msgs[i].ID, toStringMap(msgs[i].Values)))
	}
	return out, nil
}

func (b oldBus) EntryByID(ctx context.Context, kind, id string) (Event, bool, error) {
	key := StreamKey(b.project, kind)
	msgs, err := b.r.XRange(ctx, key, id, id).Result()
	if err != nil || len(msgs) == 0 {
		return Event{}, false, err
	}
	return ParseEntry(key, msgs[0].ID, toStringMap(msgs[0].Values)), true, nil
}

func (b oldBus) Purge(ctx context.Context, kinds []string) (int64, error) {
	var total int64
	for _, k := range kinds {
		removed, err := b.r.XTrimMaxLen(ctx, StreamKey(b.project, k), 0).Result()
		if err != nil {
			return total, err
		}
		total += removed
	}
	return total, nil
}

func (b oldBus) CmdLag(ctx context.Context) (map[string]int64, error) {
	groups, err := b.r.XInfoGroups(ctx, StreamKey(b.project, "cmd")).Result()
	out := make(map[string]int64, len(groups))
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return out, nil // stream not created yet → no groups, no lag
		}
		return out, err
	}
	for _, g := range groups {
		out[g.Name] = g.Lag
	}
	return out, nil
}

func (b oldBus) RecentEvents(ctx context.Context, n int64) ([]TermEvent, error) {
	if n <= 0 {
		return nil, errors.New("events: n must be positive")
	}
	msgs, err := b.r.XRevRangeN(ctx, EventsKey(b.project), "+", "-", n).Result()
	if err != nil {
		return nil, err
	}
	out := make([]TermEvent, 0, len(msgs))
	for _, m := range msgs {
		v := toStringMap(m.Values)
		ms, _ := splitID(m.ID)
		out = append(out, TermEvent{ID: m.ID, At: time.UnixMilli(ms), Kind: v["kind"], Agent: v["agent"], Term: v["term"], By: v["by"], Detail: v["detail"]})
	}
	return out, nil
}

func (b oldBus) TaskFriction(ctx context.Context, task string) ([]FrictionSignal, error) {
	raw, err := b.r.HGet(ctx, BoardKey(b.project), task).Result()
	if errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("friction: unknown task %q", task)
	}
	if err != nil {
		return nil, err
	}
	var e BoardEntry
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return nil, fmt.Errorf("friction: task %q: %w", task, err)
	}
	r := e.Request
	if r == nil || r.AcceptedAt == 0 {
		return nil, nil
	}
	end := r.RespondedAt
	if end == 0 {
		now, err := b.r.Time(ctx).Result()
		if err != nil {
			return nil, err
		}
		end = now.UnixMilli()
	}
	owner := r.Target
	from, to := strconv.FormatInt(r.AcceptedAt, 10), strconv.FormatInt(end, 10)

	var out []FrictionSignal
	verdicts, err := b.r.XRange(ctx, VerdictsKey(b.project), from, to).Result()
	if err != nil {
		return nil, err
	}
	for _, m := range verdicts {
		v := toStringMap(m.Values)
		if v["decision"] == "reject" && v["author"] == owner && (v["subject"] == task || v["subject"] == "pr-"+task) {
			out = append(out, FrictionSignal{FrictionReject, m.ID, SignalVerdicts})
		}
	}
	cmds, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), from, to).Result()
	if err != nil {
		return nil, err
	}
	for _, m := range cmds {
		v := toStringMap(m.Values)
		switch {
		case isCIHandoff(v) && v["target"] == owner:
			out = append(out, FrictionSignal{FrictionCI, m.ID, SignalCmd})
		case v["type"] == CmdEscalation && v["agent"] == owner:
			out = append(out, FrictionSignal{FrictionStall, m.ID, SignalCmd})
		}
	}
	events, err := b.r.XRange(ctx, EventsKey(b.project), from, to).Result()
	if err != nil {
		return nil, err
	}
	for _, m := range events {
		v := toStringMap(m.Values)
		if (v["kind"] == EventBlocked || v["kind"] == EventWakeNotLanded) && v["agent"] == owner {
			out = append(out, FrictionSignal{FrictionStall, m.ID, SignalEvents})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return idLess(out[i].ID, out[j].ID) })
	return out, nil
}

func (b oldBus) boardRequest(ctx context.Context, task string) (BoardEntry, error) {
	var e BoardEntry
	raw, err := b.r.HGet(ctx, BoardKey(b.project), task).Result()
	if errors.Is(err, redis.Nil) {
		return e, fmt.Errorf("retro: unknown task %q", task)
	}
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Request == nil {
		return BoardEntry{}, fmt.Errorf("retro: task %q is not a tracked request", task)
	}
	return e, nil
}

func (b oldBus) FindRetro(ctx context.Context, task string) (name, owner string, err error) {
	all, err := b.r.HGetAll(ctx, BoardKey(b.project)).Result()
	if err != nil {
		return "", "", err
	}
	for n, raw := range all {
		var e BoardEntry
		if json.Unmarshal([]byte(raw), &e) == nil && e.Request != nil && e.Request.RetroOf == task && e.State != "done" {
			return n, e.Request.Target, nil
		}
	}
	return "", "", nil
}

func (b oldBus) SignalText(ctx context.Context, s FrictionSignal) (string, error) {
	var keys []string
	switch s.Stream {
	case SignalVerdicts:
		keys = []string{VerdictsKey(b.project)}
	case SignalCmd:
		keys = []string{StreamKey(b.project, "cmd")}
	case SignalEvents:
		keys = []string{EventsKey(b.project)}
	default:
		return "", nil
	}
	for _, k := range keys {
		msgs, err := b.r.XRange(ctx, k, s.ID, s.ID).Result()
		if err != nil {
			return "", err
		}
		if len(msgs) == 0 {
			continue
		}
		v := toStringMap(msgs[0].Values)
		switch {
		case s.Kind == FrictionReject:
			msg := v["full"]
			if msg == "" {
				msg = v["message"]
			}
			return fmt.Sprintf("%s rejected %s's %s: %s", v["reviewer"], v["author"], v["subject"], msg), nil
		case v["kind"] != "":
			return strings.TrimSpace(v["kind"] + " " + v["detail"]), nil
		default:
			return v["command"], nil
		}
	}
	return "", fmt.Errorf("%s %s: no longer in its stream", s.Kind, s.ID)
}

func (b oldBus) CmdDeliveryGroups(ctx context.Context) ([]CmdDeliveryGroup, error) {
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

func (b oldBus) GroupNames(ctx context.Context) ([]string, error) {
	groups, err := b.r.XInfoGroups(ctx, StreamKey(b.project, "cmd")).Result()
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.Name)
	}
	sort.Strings(names)
	return names, nil
}

func (b oldBus) CmdTargetsAndHumanSenders(ctx context.Context) (targets, humanSenders []string, err error) {
	msgs, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Result()
	if err != nil {
		return nil, nil, err
	}
	seenTargets, seenHumans := map[string]bool{}, map[string]bool{}
	for _, m := range msgs {
		t, _ := m.Values["target"].(string)
		if !SystemTarget(t) && ValidName(t) {
			seenTargets[t] = true
		}
		if m.Values["human"] == "yes" {
			from, _ := m.Values["from"].(string)
			if ValidName(from) {
				seenHumans[from] = true
			}
		}
	}
	if len(seenTargets) > 0 {
		targets = make([]string, 0, len(seenTargets))
		for name := range seenTargets {
			targets = append(targets, name)
		}
	}
	if len(seenHumans) > 0 {
		humanSenders = make([]string, 0, len(seenHumans))
		for name := range seenHumans {
			humanSenders = append(humanSenders, name)
		}
	}
	sort.Strings(targets)
	sort.Strings(humanSenders)
	return targets, humanSenders, nil
}

func (b oldBus) Obligation(ctx context.Context, agent string, horizon time.Duration) (Obligation, error) {
	var o Obligation
	if !ValidName(agent) {
		return o, fmt.Errorf("invalid agent %q", agent)
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return o, err
	}
	cutoff := now.UnixMilli() - horizon.Milliseconds()
	stream := StreamKey(b.project, "cmd")

	stale := func(id string) bool { ms, _ := splitID(id); return ms < cutoff }
	relevant := func(v map[string]interface{}) bool {
		f := toStringMap(v)
		return f["target"] == agent && f["wake"] != "no"
	}
	note := func(id string) {
		if o.OldestID == "" || idLess(id, o.OldestID) {
			o.OldestID = id
		}
		if o.HighID == "" || idLess(o.HighID, id) {
			o.HighID = id
		}
	}

	var groupInfo *redis.XInfoGroup
	groups, err := b.r.XInfoGroups(ctx, stream).Result()
	if err != nil && !strings.Contains(err.Error(), "no such key") {
		return o, err
	}
	for i := range groups {
		if groups[i].Name == agent {
			groupInfo = &groups[i]
		}
	}

	from := "-"
	if groupInfo != nil {
		o.GroupExists = true
		o.LastDelivered = groupInfo.LastDeliveredID
		from = "(" + groupInfo.LastDeliveredID

		// Pending entries: ids from XPENDING, bodies in one pipeline.
		pend, err := b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: agent, Start: "-", End: "+", Count: 1000}).Result()
		if err != nil {
			return o, err
		}
		o.PendingTotal = groupInfo.Pending
		if n := int64(len(pend)); n > o.PendingTotal {
			o.PendingTotal = n
		}
		pipe := b.r.Pipeline()
		cmds := make([]*redis.XMessageSliceCmd, len(pend))
		for i, p := range pend {
			cmds[i] = pipe.XRange(ctx, stream, p.ID, p.ID)
			o.PendingIDs = append(o.PendingIDs, p.ID)
		}
		if len(pend) > 0 {
			if _, err := pipe.Exec(ctx); err != nil {
				return o, err
			}
		}
		for i, p := range pend {
			msgs, _ := cmds[i].Result()
			if len(msgs) == 0 {
				// Trimmed body: unknowable, so it counts unless provably stale.
				if stale(p.ID) {
					o.Stale++
				} else {
					o.Pending++
					note(p.ID)
					o.Owed = append(o.Owed, OwedEntry{ID: p.ID})
				}
				continue
			}
			if !relevant(msgs[0].Values) {
				continue
			}
			if stale(p.ID) {
				o.Stale++
				continue
			}
			o.Pending++
			note(p.ID)
			o.Owed = append(o.Owed, owedOf(p.ID, toStringMap(msgs[0].Values)))
		}
	}

	msgs, err := b.r.XRange(ctx, stream, from, "+").Result()
	if err != nil && !strings.Contains(err.Error(), "no such key") {
		return o, err
	}
	for _, m := range msgs {
		if !relevant(m.Values) {
			continue
		}
		if stale(m.ID) {
			o.Stale++
			continue
		}
		o.Unread++
		note(m.ID)
		o.Owed = append(o.Owed, owedOf(m.ID, toStringMap(m.Values)))
	}
	sort.SliceStable(o.Owed, func(i, j int) bool { return idLess(o.Owed[i].ID, o.Owed[j].ID) })

	if groupInfo != nil {
		o.GapPossible = b.gapPossible(ctx, stream, groupInfo.LastDeliveredID)
	}
	return o, nil
}

func (b oldBus) gapPossible(ctx context.Context, stream, lastDelivered string) bool {
	info, err := b.r.XInfoStream(ctx, stream).Result()
	if err != nil || info.EntriesAdded <= info.Length {
		return false
	}
	if info.Length == 0 {
		return idLess(lastDelivered, info.LastGeneratedID)
	}
	return idLess(lastDelivered, info.FirstEntry.ID)
}

func (b oldBus) StreamLostBefore(ctx context.Context, kind string) (string, error) {
	info, err := b.r.XInfoStream(ctx, StreamKey(b.project, kind)).Result()
	switch {
	case err != nil && strings.Contains(err.Error(), "no such key"):
		return "", nil
	case err != nil:
		return "", err
	case info.EntriesAdded <= info.Length:
		return "", nil
	}
	lost := info.LastGeneratedID
	if info.Length > 0 {
		lost = info.FirstEntry.ID
	}
	if idLess(lost, info.MaxDeletedEntryID) {
		lost = info.MaxDeletedEntryID
	}
	return lost, nil
}

func (b oldBus) lastStreamTS(ctx context.Context) (int64, error) {
	var newest int64
	for _, kind := range activityKinds {
		msgs, err := b.r.XRevRangeN(ctx, StreamKey(b.project, kind), "+", "-", 1).Result()
		if err != nil {
			return 0, err
		}
		if len(msgs) == 0 {
			continue
		}
		if ms, _ := splitID(msgs[0].ID); ms > newest {
			newest = ms
		}
	}
	return newest, nil
}

func (b oldBus) hasProjectKind(ctx context.Context) (bool, error) {
	keys, err := ProjectKeys(ctx, OnRedis(b.r), b.project)
	if err != nil {
		return false, err
	}
	for _, k := range keys {
		if _, ok := projectFromKey(k); ok {
			return true, nil
		}
	}
	return false, nil
}

func idList(keys []string, ids map[string]string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = ids[k]
	}
	return out
}

// Keys is what hasProjectKind read, for a Redis project.
func (b oldBus) Keys(ctx context.Context) ([]string, error) {
	return ProjectKeys(ctx, OnRedis(b.r), b.project)
}

func anyMap(m map[string]string) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// toStringMap narrows redis stream field values (interface{}) to strings.
func toStringMap(v map[string]interface{}) map[string]string {
	out := make(map[string]string, len(v))
	for k, val := range v {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}
