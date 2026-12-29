package bus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// DumpedKey is one key of a project's backup (spec "Redis"): its type, its
// class and the server's own DUMP payload.
type DumpedKey struct {
	Key   string
	Type  string
	Class KeyClass
	Dump  []byte
}

// ProjectDump is a project's keys read at one instant.
type ProjectDump struct {
	Keys     []DumpedKey
	ID       string        // the project's id as Keys hold it, "" with none a dispatcher claims
	Expiring []string      // keys skipped for having an expiry
	Exec     time.Duration // how long the server served nobody else
}

// keepDump: only a key with no expiry (PTTL -1) is kept. A key a millisecond
// from expiring (0) is skipped too, so no lease comes back persistent; -2 is a
// key gone since the SCAN.
func keepDump(pttl time.Duration) bool { return pttl == -1 }

// dumpID is the id a backup goes by: "" for none, and for a value no
// dispatcher claims, whatever its type. The keys are saved all the same.
func dumpID(id string, err error) (string, error) {
	if errors.Is(err, ErrMalformedProjectID) || errors.Is(err, broker.ErrWrongType) || redis.HasErrorPrefix(err, "WRONGTYPE") {
		return "", nil
	}
	return id, err
}

// DumpID is the id DumpProject would give now.
func (b *Bus) DumpID(ctx context.Context) (string, error) {
	pttl, err := b.r.PTTL(ctx, ProjectIDKey(b.project)).Result()
	if err != nil || !keepDump(pttl) {
		return "", err
	}
	return dumpID(b.ProjectID(ctx))
}

// DumpProject reads every key of project (ProjectKeys' exact prefix: a
// sibling is never read) in one MULTI of TYPE, PTTL and DUMP per key, so the
// keys are read at one instant and no write lands between two of them. A key
// created after the SCAN is not in it, but for the project's id: the archive
// it names is saved after, and only its own key lets a restore take it. One
// deleted after the SCAN is skipped.
func DumpProject(ctx context.Context, r *redis.Client, project string) (ProjectDump, error) {
	keys, err := ProjectKeys(ctx, r, project)
	if err != nil {
		return ProjectDump{}, err
	}
	var d ProjectDump
	if len(keys) == 0 {
		return d, nil
	}
	// The copy is of this broker alone (project-admin §2.3): in an archive, an
	// older build's restore would write it, and two brokers would show one.
	keys = slices.DeleteFunc(keys, func(k string) bool { return k == ProjectCopyKey(project) })
	idKey := ProjectIDKey(project)
	if !slices.Contains(keys, idKey) {
		keys = append(keys, idKey)
	}
	types := make([]*redis.StatusCmd, len(keys))
	ttls := make([]*redis.DurationCmd, len(keys))
	dumps := make([]*redis.StringCmd, len(keys))
	var idGet *redis.StringCmd
	start := time.Now()
	_, err = r.TxPipelined(ctx, func(p redis.Pipeliner) error {
		for i, k := range keys {
			types[i], ttls[i], dumps[i] = p.Type(ctx, k), p.PTTL(ctx, k), p.Dump(ctx, k)
		}
		idGet = p.Get(ctx, idKey)
		return nil
	})
	d.Exec = time.Since(start)
	// A key deleted since the SCAN DUMPs nil; the id's GET alone, the last, can
	// meet a key of another type.
	if err != nil && !errors.Is(err, redis.Nil) && !redis.HasErrorPrefix(err, "WRONGTYPE") {
		return ProjectDump{}, fmt.Errorf("dump %s: %w", project, err)
	}
	id, err := idGet.Result()
	if err == nil || errors.Is(err, redis.Nil) {
		id, err = projectIDOf(broker.Found{Exists: err == nil, Value: id})
	}
	id, err = dumpID(id, err)
	if err != nil {
		return ProjectDump{}, fmt.Errorf("dump %s: its id: %w", project, err)
	}
	for i, k := range keys {
		typ, pttl := types[i].Val(), ttls[i].Val()
		if typ == "none" || pttl == -2 {
			continue
		}
		if !keepDump(pttl) {
			d.Expiring = append(d.Expiring, k)
			continue
		}
		payload, err := dumps[i].Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return ProjectDump{}, fmt.Errorf("dump %s: %w", k, err)
		}
		if k == idKey {
			d.ID = id
		}
		class, _ := ClassOf(project, k)
		d.Keys = append(d.Keys, DumpedKey{Key: k, Type: typ, Class: class, Dump: []byte(payload)})
	}
	return d, nil
}
