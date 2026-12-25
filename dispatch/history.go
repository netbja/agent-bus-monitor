package dispatch

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/history"
)

// HistoryConfig is the archive chore (history spec, project-lifecycle §2):
// each project's archive under Dir, in a directory named by the project's
// id, its streams appended to day files every Every, within the lease only.
// An empty Dir turns it off. With KeepDays 0 the project still gets its id
// and its archive, with what an older build kept: nothing is appended,
// nothing pruned.
type HistoryConfig struct {
	Dir      string
	KeepDays int
	MaxBytes int64         // an archive's cap; 0 = none
	Every    time.Duration // 1 min when 0
	Budget   time.Duration // a pass's deadline, 5 s when 0
}

func (c HistoryConfig) on() bool { return c.Dir != "" }

// historyReadyBudget is the limit of one attempt to give the project its
// archive: an older build's 256 MB copies in a few seconds (§2.3).
const historyReadyBudget = time.Minute

// historyState is what the chore keeps between passes.
type historyState struct {
	w        *history.Writer
	prunedAt time.Time
	lastErr  map[string]string // op -> the last error logged, so each is logged once

	mu sync.Mutex
	st historyStatus
}

// historyStatus is what the history check reports: the first failed attempt
// since the last that succeeded.
type historyStatus struct {
	tried bool
	since time.Time // zero: the last attempt succeeded
	why   string
}

func (s *historyState) status() historyStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

// outcome judges it: nothing is archived while it fails, and cmd keeps about
// a day. The reason goes on the broker: an error names a file, never a line
// of it.
func (s historyStatus) outcome(now time.Time) health.Outcome {
	switch {
	case !s.tried:
		return health.Outcome{Status: health.Unknown, Detail: "not attempted yet"}
	case s.since.IsZero():
		return health.Outcome{Status: health.OK, Detail: "the project's archive is ready"}
	}
	o := health.Outcome{Status: health.Warn}
	if now.Sub(s.since) >= time.Hour {
		o.Status = health.Fail
	}
	why := s.why
	if strings.Contains(why, "NOPERM") {
		o.Reason = "acl"
		why = "the broker's rules do not let the dispatcher name the project: acl sync has not run"
	}
	if r := []rune(why); len(r) > 400 {
		why = string(r[:400]) + "…"
	}
	o.Detail = "nothing is archived since " + s.since.UTC().Format("Jan 2 15:04 UTC") + ": " + why
	if !health.SafeText(o.Detail) {
		o.Detail = "nothing is archived since " + s.since.UTC().Format("Jan 2 15:04 UTC") + ": the dispatcher's log has the error"
	}
	return o
}

func historyCheck(status func() historyStatus) HealthCheck {
	d, _ := health.ByID("history")
	return HealthCheck{Definition: d, Run: func(context.Context) (health.Outcome, error) {
		return status().outcome(time.Now()), nil
	}}
}

// projectBroker is the project the dispatcher holds, by its lease and its id:
// every read of its streams comes with both, so a dispatcher that slept
// through a delete and a new project reads nothing of the new one.
type projectBroker struct {
	b         *bus.Bus
	token, id string
}

func (p projectBroker) After(ctx context.Context, stream, after string, count int64) ([]history.Entry, error) {
	raw, err := p.b.HeldStreamAfter(ctx, p.token, p.id, stream, after, count)
	out := make([]history.Entry, 0, len(raw))
	for _, r := range raw {
		out = append(out, history.Entry{Stream: stream, ID: r.ID, F: r.Fields})
	}
	return out, err
}

func (p projectBroker) Oldest(ctx context.Context, stream string) (string, bool, error) {
	es, err := p.After(ctx, stream, "", 1)
	if err != nil || len(es) == 0 {
		return "", false, err
	}
	return es[0].ID, true, nil
}

func (p projectBroker) Live(ctx context.Context) (map[string]history.Live, error) {
	held, err := p.b.HeldStreams(ctx, p.token, p.id, history.Streams)
	if err != nil {
		return nil, err
	}
	out := make(map[string]history.Live, len(held))
	for s, h := range held {
		out[s] = history.Live(h)
	}
	return out, nil
}

func (p projectBroker) Still(ctx context.Context) error {
	id, err := p.b.HeldProjectID(ctx, p.token)
	if err == nil && id != p.id {
		err = bus.ErrOtherProject
	}
	return err
}

// historyLoop runs beside the reconciliation, never inside it: a slow disk
// never delays a wake.
func (l *loop) historyLoop(ctx context.Context) {
	every := l.cfg.History.Every
	if every <= 0 {
		every = time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		l.historyPass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// historyPass gives the project its archive, then archives once and, once a
// day, prunes, if this dispatcher holds the lease. A failure is logged once
// per kind, said by the history check, and skipped; the next pass resumes
// from the writer's positions.
func (l *loop) historyPass(ctx context.Context) {
	s := &l.history
	if s.lastErr == nil {
		s.lastErr = map[string]string{}
	}
	dir, id, err := l.archiveReady(ctx)
	// One outcome a pass: "ready" before an append that fails would start its
	// hour again, and log it again, at every pass.
	if err != nil || l.cfg.History.KeepDays <= 0 {
		l.historyTried(ctx, "history archive", err)
		return
	}
	if s.w == nil || s.w.ID != id { // positions, gaps and turn are one project's
		s.w, s.prunedAt = &history.Writer{Dir: dir, ID: id}, time.Time{}
	}
	l.historyTried(ctx, "history archive", l.archive(ctx, dir))
}

// archiveReady gives the project the lease names its id and its archive
// (project-lifecycle §2.2, steps 1 to 3), whatever history.keep_days says.
func (l *loop) archiveReady(ctx context.Context) (dir, id string, err error) {
	ctx, cancel := context.WithTimeout(ctx, historyReadyBudget)
	defer cancel()
	if id, err = l.b.HeldProjectID(ctx, l.token); err != nil {
		return "", "", err
	}
	if id == "" {
		if id, err = l.b.ClaimProjectID(ctx, l.token, bus.NewProjectID()); err != nil {
			return "", "", err
		}
	}
	// Its copy too (project-admin §2.3), for a project claimed before copies
	// were drawn. A refused write is said and tried again at each pass: whose
	// files these are waits for it, the archive does not.
	if _, err := l.b.DrawCopy(ctx, l.token, id, bus.NewProjectID()); errors.Is(err, bus.ErrNotHolder) || errors.Is(err, bus.ErrOtherProject) {
		return "", "", err
	} else if err == nil || ctx.Err() == nil {
		l.historyErr("the project's copy", err)
	}
	dir, made, err := history.Create(ctx, l.cfg.History.Dir, id, projectBroker{l.b, l.token, id})
	if made {
		l.history.w = nil // whatever it knew was of another directory
	}
	return dir, id, err
}

// ImportArchive copies to root/<id>/ what the streams of b's project, just
// restored under id, prove to be its own of the archive unpacked in from
// (history.Import, project-lifecycle §2.5). It holds the dispatch lease
// meanwhile, so no dispatcher starts on a project whose archive is half made:
// one that runs already is an error.
func ImportArchive(ctx context.Context, b *bus.Bus, root, from, id string) (history.Imported, error) {
	ctx, cancel := context.WithTimeout(ctx, historyReadyBudget)
	defer cancel()
	token := randomHex(8)
	switch ok, err := b.AcquireDispatch(ctx, token, historyReadyBudget); {
	case err != nil:
		return history.Imported{}, err
	case !ok:
		return history.Imported{}, errors.New("a dispatcher has the project's lease already")
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = b.ReleaseDispatch(ctx, token) // else it expires
	}()
	return history.Import(ctx, root, from, id, projectBroker{b, token, id})
}

// archive appends what the streams hold beyond the writer's positions, then
// prunes once a day.
func (l *loop) archive(ctx context.Context, dir string) error {
	c, s := l.cfg.History, &l.history
	budget := c.Budget
	if budget <= 0 {
		budget = 5 * time.Second
	}
	pctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	now, err := l.b.ServerTime(pctx)
	if err != nil {
		return err
	}
	if _, err := s.w.Pass(pctx, projectBroker{l.b, l.token, s.w.ID}, now.UnixMilli()); err != nil && !errors.Is(err, history.ErrLocked) {
		return err // ErrLocked: another writer has it this minute
	}
	if s.prunedAt.IsZero() || time.Since(s.prunedAt) >= 24*time.Hour {
		err := history.Prune(dir, c.KeepDays, c.MaxBytes, now)
		if errors.Is(err, history.ErrLocked) {
			return nil // another writer holds it: prune on a later pass
		}
		l.historyErr("history prune", err)
		s.prunedAt = time.Now()
	}
	return nil
}

// historyTried records what a pass gave, once a pass, for the history check
// and the log. A dispatcher that no longer serves this project has nothing to
// say of it.
func (l *loop) historyTried(ctx context.Context, op string, err error) {
	if errors.Is(err, bus.ErrNotHolder) || errors.Is(err, bus.ErrOtherProject) || err != nil && ctx.Err() != nil {
		return
	}
	l.historyErr(op, err)
	s := &l.history
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.tried = true
	if err == nil {
		s.st.since, s.st.why = time.Time{}, ""
		return
	}
	if s.st.since.IsZero() {
		s.st.since = time.Now()
	}
	s.st.why = err.Error()
}

// historyErr logs err once per op until the op succeeds again (err nil).
func (l *loop) historyErr(op string, err error) {
	s := &l.history
	if err == nil {
		delete(s.lastErr, op)
		return
	}
	if s.lastErr[op] == err.Error() {
		return
	}
	s.lastErr[op] = err.Error()
	l.logError("", op, err)
}
