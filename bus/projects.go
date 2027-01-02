// Cross-project discovery. Everything else in this package is scoped to one
// project through a *Bus; this file answers the question you have BEFORE you
// know a project name — "what is on this broker at all?" — which is why Projects
// is a package function taking a Conn rather than a *Bus method (Open
// already demands a valid project, so a method here would be a circle).
package bus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/netbja/agent-bus-monitor/broker"
)

// projectKinds are the key suffixes that prove a project exists on this broker.
// A key whose suffix is not in this set belongs to someone else (the broker can
// be shared) and is ignored.
//
// The two-colon keys need no special case: {p}:gate:{agent} and {p}:armed:{agent}
// split to a "project" that still contains a colon, which ValidName rejects.
var projectKinds = map[string]bool{
	"status": true, "report": true, "notify": true, "cmd": true,
	"agents": true, "usage": true, "budget": true, "verdicts": true, "pilot": true,
	"board": true, "dispatch": true, "conductor": true, "missionops": true, "services": true, "pause": true, "quota": true, "asks": true, "ideas": true, "retros": true,
	"resume": true,
	"events": true,
	"audit":  true,
}

// activityKinds are the streams whose newest entry dates a project.
var activityKinds = []string{"status", "report", "notify", "cmd"}

// ProjectSummary is one project's footprint on the broker, as `busmon --list`
// shows it. Agents counts every agent the project has ever seen (the :agents
// hash is never pruned), so a long-dead peer still counts; LastTS is what
// carries recency.
type ProjectSummary struct {
	Project string `json:"project"`
	Agents  int    `json:"agents"`
	Master  string `json:"master,omitempty"` // pilot-lease driver; "" when autonomous
	// MasterState is the registered master agent's (ACLMaster's name) declared state, "" when
	// no agent named master is registered (busmon -l's MASTER column).
	MasterState string `json:"master_state,omitempty"`
	LastTS      int64  `json:"last_ts"` // ms since epoch; 0 when nothing is dated
}

// Projects discovers every project of the host, on Redis and on the native broker,
// newest activity first. It is read-only and tolerates a shared broker: keys it
// does not recognise are skipped rather than guessed at.
func Projects(ctx context.Context, c *Conn) ([]ProjectSummary, error) {
	names, err := ProjectNames(ctx, c)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectSummary, 0, len(names))
	for _, name := range names {
		s, err := ProjectInfo(ctx, c, name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out = append(out, s)
	}
	sortProjects(out)
	return out, nil
}

// ProjectNames is every project with a footprint on Redis (a key of a kind in
// projectKinds) or a file of the native broker, sorted, each once: Projects'
// discovery without its rows. setup's acl on and rotation read it as the active
// projects (reviewer-acl-template-guard).
func ProjectNames(ctx context.Context, c *Conn) ([]string, error) {
	names, native, err := projectNames(ctx, c)
	names = append(names, native...)
	slices.Sort(names)
	return names, err
}

// projectNames are the projects on Redis and those on the native broker. What Redis
// still has of a native one is of before it moved, and is no project.
func projectNames(ctx context.Context, c *Conn) (onRedis, native []string, err error) {
	if native, err = c.native.projects(); err != nil {
		return nil, nil, err
	}
	if c.off {
		return nil, native, nil
	}
	if onRedis, err = scanProjects(ctx, c); err != nil {
		return nil, nil, err
	}
	return slices.DeleteFunc(onRedis, func(p string) bool { return slices.Contains(native, p) }), native, nil
}

// summary collects one project's row.
func (b *Bus) summary(ctx context.Context) (ProjectSummary, error) {
	s := ProjectSummary{Project: b.project}

	agents, err := b.Agents(ctx)
	if err != nil {
		return s, err
	}
	s.Agents = len(agents)
	if m, ok := agents[ACLMaster]; ok {
		s.MasterState = m.State
	}
	// The :agents hash outlives a `busmon --reset` (XTRIM empties the streams but
	// leaves the hash), so it dates a purged project that the streams no longer can.
	for _, a := range agents {
		if a.TS > s.LastTS {
			s.LastTS = a.TS
		}
	}

	ts, err := b.lastStreamTS(ctx)
	if err != nil {
		return s, err
	}
	if ts > s.LastTS {
		s.LastTS = ts
	}

	driver, err := b.PilotDriver(ctx)
	if err != nil {
		return s, err
	}
	s.Master = driver
	return s, nil
}

// lastStreamTS is the ms timestamp of the newest entry across the project's four
// activity streams, or 0 when they are all empty or trimmed away.
func (b *Bus) lastStreamTS(ctx context.Context) (int64, error) {
	var newest int64
	for _, kind := range activityKinds {
		last, err := b.newest(ctx, broker.Key(kind), 1)
		if err != nil {
			return 0, err
		}
		if len(last) > 0 {
			ms, _ := splitID(last[0].ID)
			newest = max(newest, ms)
		}
	}
	return newest, nil
}

// ProjectInfo returns one project's summary row, for callers that already know
// the name (e.g. showing what a delete is about to remove).
func ProjectInfo(ctx context.Context, c *Conn, project string) (ProjectSummary, error) {
	b, err := Open(c, project)
	if err != nil {
		return ProjectSummary{}, err
	}
	return b.summary(ctx)
}

// ProjectKeys lists every key belonging to project.
//
// The ValidName check is the load-bearing line of this file: the glob below is
// built from the caller's string, so without it `ProjectKeys(ctx, c, "*")` would
// match the entire keyspace — and DeleteProject would erase the broker. A valid
// name cannot contain a glob metacharacter.
//
// The trailing colon also makes the prefix exact: "demo:*" does not match
// "demo-2574:status", so deleting `demo` cannot take a sibling with it.
func ProjectKeys(ctx context.Context, c *Conn, project string) ([]string, error) {
	b, err := Open(c, project)
	if err != nil {
		return nil, err
	}
	if b.native {
		keys, err := b.Keys(ctx)
		slices.Sort(keys)
		return keys, err
	}
	return redisKeys(ctx, c, project)
}

// redisKeys are project's on Redis, a valid name, whatever its broker.
func redisKeys(ctx context.Context, c *Conn, project string) ([]string, error) {
	var out []string
	var cursor uint64
	for {
		keys, next, err := c.r.Scan(ctx, cursor, project+":*", 500).Result()
		if err != nil {
			return nil, err
		}
		out = append(out, keys...)
		if cursor = next; cursor == 0 {
			break
		}
	}
	sort.Strings(out)
	return out, nil
}

// DeleteProject removes every key a project owns and returns how many were
// deleted. This is a DEL, not the XTRIM of Bus.Purge: streams go with their
// consumer groups, and the agents/usage/budget/verdicts hashes, the pilot lease
// and every gate/armed lease go with them. Nothing about the project survives.
//
// Use Bus.Purge to clear a project's visible history while keeping it working;
// use this to retire the project itself.
func DeleteProject(ctx context.Context, c *Conn, project string) (int64, error) {
	b, err := Open(c, project)
	if err != nil {
		return 0, err
	}
	if b.native {
		keys, err := b.Keys(ctx)
		if err == nil {
			err = b.hides(ctx)
		}
		if err == nil {
			err = c.dropOld(ctx, project)
		}
		if err == nil {
			a := c.native.admin()
			defer a.Close()
			err = a.Delete(ctx, project)
		}
		if b.create != nil && errors.Is(err, broker.ErrNoProject) { // there was none
			err = nil
		}
		return int64(len(keys)), err
	}
	keys, err := ProjectKeys(ctx, c, project)
	if err != nil {
		return 0, err
	}
	if len(keys) == 0 {
		return 0, nil
	}
	return c.r.Del(ctx, keys...).Result()
}

// scanProjects SCANs the keyspace and returns the distinct project names it can
// attribute a key to. SCAN (not KEYS) because this runs against a live broker.
func scanProjects(ctx context.Context, c *Conn) ([]string, error) {
	seen := map[string]bool{}
	var cursor uint64
	for {
		keys, next, err := c.r.Scan(ctx, cursor, "*", 500).Result()
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			if project, ok := projectFromKey(k); ok {
				seen[project] = true
			}
		}
		if cursor = next; cursor == 0 {
			break
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	return names, nil
}

// projectFromKey maps a Redis key to the project owning it; ok is false when the
// key is not part of any project's footprint.
func projectFromKey(key string) (string, bool) {
	project, kind := splitStreamKey(key)
	if !projectKinds[kind] || !ValidName(project) {
		return "", false
	}
	return project, true
}

// sortProjects orders newest-activity first — the project you just left is the
// one you are most likely looking for — with the name as a stable tiebreak.
func sortProjects(list []ProjectSummary) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].LastTS != list[j].LastTS {
			return list[i].LastTS > list[j].LastTS
		}
		return list[i].Project < list[j].Project
	})
}

// HasKeysBesidesDispatch reports whether the project owns any key other than
// its dispatcher lease. A dispatcher that lost its lease asks this before it
// re-acquires: a project that still has keys lost the lease to a lapse
// (suspend, broker restart) and wants a dispatcher back; one with none was
// deleted, and re-acquiring would recreate it. {p}:observed does not count
// either: the dispatcher itself rewrites it every few seconds, so one write
// racing a delete must not make the project look alive (it expires anyway).
// {p}:mergequeue is the same: a cache the dispatcher rewrites. Nor does
// {p}:project-id or {p}:project-copy: the dispatcher writes them, so a claim
// racing a delete is no project to come back to.
func (b *Bus) HasKeysBesidesDispatch(ctx context.Context) (bool, error) {
	keys, err := b.Keys(ctx)
	if err != nil {
		return false, err
	}
	for _, k := range keys {
		if k != DispatchKey(b.project) && k != ObservedKey(b.project) && k != ContextKey(b.project) &&
			k != HealthKey(b.project) && k != HealthLogKey(b.project) &&
			k != HealthNotesKey(b.project) && k != HealthDailyKey(b.project) &&
			k != SessionsKey(b.project) && k != TokensKey(b.project) && k != TokenQuartersKey(b.project) && k != ArchiveIDKey(b.project) && k != ProjectIDKey(b.project) && k != ProjectCopyKey(b.project) && k != QuotaHistKey(b.project) &&
			k != HandoffKey(b.project) && k != NotifiedKey(b.project) && k != MergeQueueKey(b.project) &&
			k != MergeQueueDueKey(b.project) {
			return true, nil
		}
	}
	return false, nil
}
