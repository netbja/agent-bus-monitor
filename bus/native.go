package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A project on the native broker (native-broker design). The rules that go
// through package broker work there; the others still speak Redis, and fail with
// errRedisRule until each is converted. No project is on it before that is done.

// maybeAbsent reads a project that is not there as an empty one.
type maybeAbsent struct{ broker.Broker }

func (m maybeAbsent) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	s, err := m.Broker.Get(ctx, reads...)
	if errors.Is(err, broker.ErrNoProject) {
		return broker.Snapshot{Time: time.Now(), Found: make([]broker.Found, len(reads))}, nil
	}
	return s, err
}

func (m maybeAbsent) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	es, err := m.Broker.Read(ctx, r)
	if errors.Is(err, broker.ErrNoProject) && r.Wait == 0 {
		return nil, nil
	}
	return es, err
}

func (m maybeAbsent) List(ctx context.Context, prefix string) ([]broker.Record, error) {
	rs, err := m.Broker.List(ctx, prefix)
	if errors.Is(err, broker.ErrNoProject) {
		return nil, nil
	}
	return rs, err
}

// Native is whether the project is on the native broker: it is there as long as its
// file is, with or without keys.
func (b *Bus) Native() bool { return b.native }

// Keys are the project's, as ProjectKeys names them.
func (b *Bus) Keys(ctx context.Context) ([]string, error) {
	rs, err := b.k.List(ctx, "")
	var out []string
	for _, r := range rs {
		out = append(out, b.project+":"+string(r.Key))
	}
	return out, err
}

// LeaseHeld names the service's lease that is held, "" for none: whoever holds
// one is at work on the project.
func (b *Bus) LeaseHeld(ctx context.Context) (string, error) {
	leases := []broker.Key{dispatchKey, conductorKey}
	s, err := b.k.Get(ctx, broker.Value(leases[0]), broker.Value(leases[1]))
	if err != nil {
		return "", err
	}
	for i, k := range leases {
		if s.Found[i].Exists {
			return b.project + ":" + string(k), nil
		}
	}
	return "", nil
}

const (
	restoredRecord broker.Key = "restored"
	restoreField              = "restore" // of restoredRecord: which restore wrote it
)

// RestoredCopy is what a restore brings of a native project's copy.
type RestoredCopy struct {
	Kept    []string            // its keys that are brought back, sorted
	Dropped map[string]KeyClass // those that are not, but for the ones with an expiry
	ID      string              // the project's id, "" when it has none
	Restore string              // names this restore, for RestoredBy
}

// PrepareRestored takes out of k, a private copy of project, what a restore never
// brings back: what has an expiry, the copy's name (a restore draws its own) and,
// unless withRuntime, all that is no record (keyKinds). It notes where the
// journals end, as RestoreProject does (RestoredKey).
func PrepareRestored(ctx context.Context, k broker.Broker, project string, withRuntime bool) (RestoredCopy, error) {
	out := RestoredCopy{Dropped: map[string]KeyClass{}, Restore: NewProjectID()}
	all, err := k.Export(ctx)
	if err != nil {
		return out, err
	}
	var c broker.Change
	var tails []broker.Read
	for _, r := range all.Records {
		key := project + ":" + string(r.Key)
		class, _ := ClassOf(project, key)
		if r.Key == projectIDRecord && r.Expires { // no agentbus writes one; it would be dropped, and still named to Life
			return out, fmt.Errorf("the backup's project id: %w: it expires", ErrMalformedProjectID)
		}
		switch {
		case r.Expires || r.Key == projectCopyRecord:
		case class != KeyRecord && !withRuntime:
			out.Dropped[key] = class
		default:
			out.Kept = append(out.Kept, key)
			if r.Type == broker.TypeJournal {
				tails = append(tails, broker.Tail(r.Key))
			}
			continue
		}
		c.Writes = append(c.Writes, broker.Drop(r.Key))
	}
	s, err := k.Get(ctx, append(tails, broker.Value(projectIDRecord), broker.All(restoredRecord))...)
	if err != nil {
		return out, err
	}
	id, mark := s.Found[len(tails)], s.Found[len(tails)+1]
	if out.ID = id.Value; id.Exists && !projectIDForm.MatchString(out.ID) {
		return out, fmt.Errorf("the backup's project id: %w", ErrMalformedProjectID)
	}
	put := func(field, value string) {
		c.Writes = append(c.Writes, broker.Put(restoredRecord, broker.T(field), broker.T(value)))
	}
	if len(mark.Fields) == 0 { // one of an earlier restore stays
		put("at", strconv.FormatInt(s.Time.Unix(), 10))
		for i, t := range tails {
			if last := s.Found[i].Last; last != nil {
				put(project+":"+string(t.Key), last.ID)
			}
		}
	}
	put(restoreField, out.Restore)
	_, err = k.Apply(ctx, c)
	return out, err
}

// RestoredBy is whether restore, a RestoredCopy's, is the last one done.
func (b *Bus) RestoredBy(ctx context.Context, restore string) (bool, error) {
	s, err := b.k.Get(ctx, broker.All(restoredRecord))
	return err == nil && s.Found[0].Fields[restoreField] == restore, err
}

// NativeID is project's id on k, "" when it has none or one no dispatcher claims.
func NativeID(ctx context.Context, k broker.Broker) (string, error) {
	s, err := k.Get(ctx, broker.Value(projectIDRecord))
	if errors.Is(err, broker.ErrWrongType) {
		return "", nil
	}
	if err != nil || !projectIDForm.MatchString(s.Found[0].Value) {
		return "", err
	}
	return s.Found[0].Value, nil
}

// NativeFacts is a native project's row among the projects (busmon's page), as
// ProjectInfo, Pause, DispatchAlive and ConductorAlive read it on Redis.
type NativeFacts struct {
	Summary             ProjectSummary
	Keys                int
	Agents              map[string]AgentSnapshot
	Pause               *PauseRecord
	Dispatch, Conductor bool // whose lease is held
}

// ReadNative reads them at one instant, the keys' number apart.
// broker.ErrNoProject when k has no such project.
func ReadNative(ctx context.Context, k broker.Broker, project string) (NativeFacts, error) {
	f := NativeFacts{Summary: ProjectSummary{Project: project}}
	reads := []broker.Read{broker.Value(dispatchKey), broker.Value(conductorKey), broker.Value("pilot"), broker.Value(pauseKey), broker.All("agents")}
	first := len(reads)
	for _, kind := range activityKinds {
		reads = append(reads, broker.Tail(broker.Key(kind)))
	}
	s, err := k.Get(ctx, reads...)
	if err != nil {
		return f, err
	}
	rs, err := k.List(ctx, "")
	if err != nil {
		return f, err
	}
	f.Keys, f.Dispatch, f.Conductor, f.Summary.Master = len(rs), s.Found[0].Exists, s.Found[1].Exists, s.Found[2].Value
	if f.Pause, err = pauseOf(project, s.Found[3].Value); err != nil {
		return f, err
	}
	f.Agents = agentsOf(s.Found[4].Fields)
	f.Summary.Agents, f.Summary.MasterState = len(f.Agents), f.Agents[ACLMaster].State
	for _, a := range f.Agents {
		f.Summary.LastTS = max(f.Summary.LastTS, a.TS)
	}
	for _, found := range s.Found[first:] {
		if found.Last != nil {
			ms, _ := splitID(found.Last.ID)
			f.Summary.LastTS = max(f.Summary.LastTS, ms)
		}
	}
	return f, nil
}
