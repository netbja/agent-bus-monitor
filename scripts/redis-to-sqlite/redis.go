package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/bus"
)

// page is how many entries are asked of Redis at a time, so that a long journal
// never holds it for the others.
const page = 1000

// readRedis reads all of name's records. It only reads. Each record is read at an
// instant of its own, a journal in several.
func readRedis(ctx context.Context, r *redis.Client, name string) (project, error) {
	keys, err := bus.ProjectKeys(ctx, r, name)
	if err != nil {
		return nil, err
	}
	out := project{}
	for _, full := range keys {
		k := broker.Key(strings.TrimPrefix(full, name+":"))
		rec, err := readRecord(ctx, r, full)
		if errors.Is(err, errGone) {
			continue
		}
		if err == nil && !k.Valid() {
			err = errors.New("the native broker takes no such key")
		}
		if err == nil {
			err = rec.check()
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", full, err)
		}
		out[k] = rec
	}
	return out, nil
}

// errGone: the key's time ran out, or it was deleted, since the keys were listed.
var errGone = errors.New("gone")

func readRecord(ctx context.Context, r *redis.Client, key string) (*record, error) {
	pipe := r.Pipeline()
	typed := pipe.Type(ctx, key)
	expires := pipe.PExpireTime(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	rec := &record{}
	switch at := expires.Val(); at {
	case -2:
		return nil, errGone
	case -1:
	default:
		rec.expires = at.Milliseconds()
	}
	var err error
	switch typed.Val() {
	case "string":
		rec.kind = broker.TypeValue
		if rec.value, err = r.Get(ctx, key).Result(); errors.Is(err, redis.Nil) {
			return nil, errGone
		}
		return rec, err
	case "hash":
		rec.kind = broker.TypeMap
		rec.fields, err = r.HGetAll(ctx, key).Result()
	case "set":
		rec.kind, rec.fields = broker.TypeSet, map[string]string{}
		var members []string
		members, err = r.SMembers(ctx, key).Result()
		for _, m := range members {
			rec.fields[m] = ""
		}
	case "zset":
		rec.kind, rec.fields = broker.TypeDated, map[string]string{}
		var members []redis.Z
		members, err = r.ZRangeWithScores(ctx, key, 0, -1).Result()
		for _, m := range members {
			if m.Score != math.Trunc(m.Score) || m.Score < 0 || m.Score > 1<<53 {
				return nil, fmt.Errorf("a member's score is %v, which is no time", m.Score)
			}
			rec.fields[fmt.Sprint(m.Member)] = strconv.FormatInt(int64(m.Score), 10)
		}
	case "list":
		rec.kind = broker.TypeList
		rec.items, err = r.LRange(ctx, key, 0, -1).Result()
	case "stream":
		rec.kind = broker.TypeJournal
		return rec, rec.readJournal(ctx, r, key)
	case "none":
		return nil, errGone
	default:
		return nil, fmt.Errorf("its type is %s, which the native broker does not have", typed.Val())
	}
	if err == nil && len(rec.fields)+len(rec.items) == 0 {
		return nil, errGone
	}
	return rec, err
}

func (rec *record) readJournal(ctx context.Context, r *redis.Client, key string) error {
	info, err := r.XInfoStream(ctx, key).Result()
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return errGone
		}
		return err
	}
	if rec.last, err = parseID(info.LastGeneratedID); err != nil {
		return err
	}
	for from := "-"; ; {
		// Not XRangeN: it merges the fields that have the same name.
		msgs, err := r.Do(ctx, "XRANGE", key, from, info.LastGeneratedID, "COUNT", page).Slice()
		if err != nil {
			return err
		}
		last := ""
		for _, m := range msgs {
			e, err := parseEntry(m)
			if err != nil {
				return err
			}
			rec.entries = append(rec.entries, e)
			last = fmt.Sprintf("%d-%d", e.id.ms, e.id.n)
		}
		if len(msgs) < page {
			break
		}
		from = "(" + last
	}
	groups, err := r.XInfoGroups(ctx, key).Result()
	if err != nil {
		return err
	}
	for _, g := range groups {
		at, err := parseID(g.LastDeliveredID)
		if err != nil {
			return err
		}
		if rec.readers == nil {
			rec.readers = map[string]id{}
		}
		rec.readers[g.Name] = at
		if err := rec.readPending(ctx, r, key, g.Name); err != nil {
			return fmt.Errorf("reader %s: %w", g.Name, err)
		}
	}
	rec.sortPending()
	return nil
}

// parseEntry reads one entry of an XRANGE answer: its id, then names and values
// by turns. The native broker holds a name once, so one given twice is refused.
func parseEntry(m any) (entry, error) {
	pair, _ := m.([]any)
	if len(pair) != 2 {
		return entry{}, fmt.Errorf("an entry that Redis gives as %v", m)
	}
	name := fmt.Sprint(pair[0])
	at, err := parseID(name)
	if err != nil {
		return entry{}, err
	}
	flat, ok := pair[1].([]any)
	if !ok || len(flat)%2 != 0 {
		return entry{}, fmt.Errorf("entry %s: its fields cannot be read", name)
	}
	e := entry{id: at, fields: make(map[string]string, len(flat)/2)}
	for i := 0; i < len(flat); i += 2 {
		f := fmt.Sprint(flat[i])
		if _, twice := e.fields[f]; twice {
			return entry{}, fmt.Errorf("entry %s has the field %q twice, which the native broker does not hold", name, f)
		}
		e.fields[f] = fmt.Sprint(flat[i+1])
	}
	return e, nil
}

func (rec *record) readPending(ctx context.Context, r *redis.Client, key, reader string) error {
	for from := "-"; ; {
		pipe := r.Pipeline()
		now := pipe.Time(ctx)
		cmd := pipe.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: key, Group: reader, Start: from, End: "+", Count: page})
		if _, err := pipe.Exec(ctx); err != nil {
			return err
		}
		got := cmd.Val()
		for _, p := range got {
			at, err := parseID(p.ID)
			if err != nil {
				return err
			}
			rec.pending = append(rec.pending, pending{reader: reader, consumer: p.Consumer, id: at, attempt: p.RetryCount,
				since: now.Val().UnixMilli() - p.Idle.Milliseconds()})
		}
		if len(got) < page {
			return nil
		}
		from = "(" + got[len(got)-1].ID
	}
}

// check refuses what the native broker would not take of a client.
func (rec *record) check() error {
	texts := append([]string{rec.value}, rec.items...)
	add := func(m map[string]string) {
		for k, v := range m {
			texts = append(texts, k, v)
		}
	}
	add(rec.fields)
	for _, e := range rec.entries {
		add(e.fields)
	}
	for reader := range rec.readers {
		texts = append(texts, reader)
	}
	for _, t := range texts {
		if !utf8.ValidString(t) {
			return errors.New("it holds a text that is not UTF-8")
		}
	}
	return nil
}

func parseID(s string) (id, error) {
	ms, n, ok := strings.Cut(s, "-")
	a, err1 := strconv.ParseUint(ms, 10, 63)
	b, err2 := strconv.ParseUint(n, 10, 63)
	if !ok || err1 != nil || err2 != nil {
		return id{}, fmt.Errorf("%q is no entry id the native broker takes", s)
	}
	return id{int64(a), int64(b)}, nil
}
