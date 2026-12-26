package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/service"
)

// The projects of this host's native broker (native-broker §8.1), live on the
// Projects page and in the header's other: counter: the broker says which
// project changed, and busmon reads that one again, with the page's own counts.
// The projects on Redis are read as before (projects_admin.go, others.go).

const (
	// nativePause is the least time from one read of what changed to the next: a
	// busy project changes all the time.
	nativePause = 3 * time.Second
	// nativeRetry is how long after a failure the broker is asked again.
	nativeRetry = 10 * time.Second
	// nativeAll is how long a project that changes nothing keeps its numbers, which
	// time alone moves (an agent gone quiet); under othersFresh.
	nativeAll = 90 * time.Second
)

// errNoNative: no project of this host is on the native broker.
var errNoNative = errors.New("no project on the native broker")

// nativeSource is what busmon reads of the native broker.
type nativeSource struct {
	watch func(ctx context.Context, since int64, wait time.Duration) (wire.Changes, error) // client.Admin's; errNoNative
	facts func(ctx context.Context, project string) (adminFacts, error)                    // broker.ErrNoProject: deleted
	// counts reads one project's for you and at work, as adminSource's.
	counts func(ctx context.Context, project string) (workCounts, error)
}

// nativeRead is one project as last read.
type nativeRead struct {
	facts  adminFacts
	err    error       // why facts are none
	counts *workCounts // nil: not read (?)
	at     time.Time
}

// nativeProjects is what busmon knows of the native broker.
type nativeProjects struct {
	since int64     // the last answer's count
	allAt time.Time // when every project was last read: what time alone changes (an agent gone quiet)
	err   error     // why nothing is known; errNoNative is no failure
	reads map[string]nativeRead
}

func (n nativeProjects) has(project string) bool { _, ok := n.reads[project]; return ok }

type nativeTickMsg struct{}

// nativeMsg is an answer of the broker's, its projects read. all: they are every
// project it has.
type nativeMsg struct {
	reads map[string]nativeRead // but the deleted ones
	gone  []string
	until int64
	all   bool
	err   error
}

// nativeCmd waits for a change, at most until every project is due again, and
// reads the projects changed. nil without a source.
func (m Model) nativeCmd() tea.Cmd {
	src, known := m.cfg.native, m.native
	if src == nil {
		return nil
	}
	ctx := cmp.Or[context.Context](m.cfg.ctx, context.Background())
	return func() tea.Msg {
		since, wait := known.since, nativeAll-time.Since(known.allAt)
		if since == 0 || wait <= 0 {
			since, wait = 0, 0
		}
		c, err := src.watch(ctx, since, wait)
		if err != nil {
			return nativeMsg{err: err}
		}
		msg := src.read(ctx, c.Projects)
		msg.until, msg.all = c.Until, since == 0
		return msg
	}
}

// read reads projects, a few at a time, each part failing alone.
func (src nativeSource) read(ctx context.Context, projects []string) nativeMsg {
	msg := nativeMsg{reads: map[string]nativeRead{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, countsReadsAtOnce)
	for _, p := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			rc, cancel := context.WithTimeout(ctx, countsReadTimeout)
			defer cancel()
			r := nativeRead{at: time.Now()}
			r.facts, r.err = src.facts(rc, p)
			gone := errors.Is(r.err, broker.ErrNoProject)
			if r.err == nil {
				if n, err := src.counts(rc, p); err == nil {
					r.counts = &n
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if gone {
				msg.gone = append(msg.gone, p)
			} else {
				msg.reads[p] = r
			}
		}()
	}
	wg.Wait()
	return msg
}

// gotNative keeps what was read, shows it, and arms the next wait.
func (m *Model) gotNative(msg nativeMsg) tea.Cmd {
	n := nativeProjects{since: m.native.since, allAt: m.native.allAt, reads: map[string]nativeRead{}}
	switch {
	case msg.err != nil: // what was read may have changed since: every project is read again
		n = nativeProjects{err: msg.err}
	case msg.all:
		n.since, n.allAt, n.reads = msg.until, time.Now(), msg.reads
	default:
		n.since = msg.until
		for p, r := range m.native.reads {
			n.reads[p] = r
		}
		for p, r := range msg.reads {
			n.reads[p] = r
		}
		for _, p := range msg.gone {
			delete(n.reads, p)
		}
	}
	if m.others == nil {
		m.others = map[string]otherRead{}
	}
	for p := range m.native.reads {
		delete(m.others, p)
	}
	for p, r := range n.reads { // as readOtherCounts: a stopped project gets nothing new
		delete(m.others, p)
		if r.counts != nil && r.facts.dispatch {
			m.others[p] = otherRead{counts: *r.counts, at: r.at}
		}
	}
	m.native = n
	if p := m.projectsPageOpen(); p != nil && p.proj != nil {
		name := p.proj.rowName(p.sel)
		v := withNative(*p.proj, m.native)
		p.proj, p.dirty = &v, true
		p.selectRow(name)
	}
	m.refresh()
	after := nativePause
	switch {
	case errors.Is(msg.err, errNoNative):
		after = othersEvery
	case msg.err != nil:
		after = nativeRetry
	}
	return tea.Tick(after, func(time.Time) tea.Msg { return nativeTickMsg{} })
}

// withNative is the page with the native broker's projects as n knows them.
func withNative(v adminView, n nativeProjects) adminView {
	v.nativeErr = ""
	if n.err != nil && !errors.Is(n.err, errNoNative) {
		v.nativeErr = n.err.Error()
	}
	facts := make([]adminFacts, 0, len(v.facts)+len(n.reads))
	for _, f := range v.facts {
		if !n.has(f.sum.Project) { // the file decides (§9): what Redis has of it is of before
			facts = append(facts, f)
		}
	}
	for p, r := range n.reads {
		f := r.facts
		f.sum.Project, f.native = p, true
		if r.err != nil {
			f.unread = r.err.Error()
		}
		facts = append(facts, f)
	}
	was := map[string]adminRow{}
	for _, r := range v.rows {
		was[r.name] = r
	}
	v.rows = adminRows(facts, v.brokerErr == "", v.tmpls, v.svc, v.svcErr == "", v.terms, v.holderErr == "", v.open)
	for i := range v.rows {
		r := &v.rows[i]
		if r.native {
			r.counts, r.countsAt, r.countsLive = n.reads[r.name].counts, n.reads[r.name].at, true
		} else if w := was[r.name]; !w.native {
			r.counts, r.countsAt = w.counts, w.countsAt
		}
	}
	return v
}

// notFromHere refuses what on a project of the native broker: these keys reach
// Redis until the rules behind them are converted.
func (m *Model) notFromHere(project, what string) bool {
	if !m.native.has(project) {
		return false
	}
	m.ui.flash, m.ui.flashErr = project+" is on the native broker: busmon cannot "+what+" it yet", true
	return true
}

// realNativeSource is this host's native broker, asked only when a project's
// file is there. self is the person.
func realNativeSource(paths service.Paths, self string) *nativeSource {
	socket, build := wire.Socket(paths.BrokerDir()), holder.BuildID()
	admin := client.OpenAdmin(socket, build)
	return &nativeSource{
		watch: func(ctx context.Context, since int64, wait time.Duration) (wire.Changes, error) {
			if _, err := os.Stat(socket); err != nil {
				projects, perr := paths.BrokerProjects()
				switch {
				case perr != nil:
					return wire.Changes{}, perr
				case len(projects) == 0:
					return wire.Changes{}, errNoNative
				}
				return wire.Changes{}, errors.New("it does not run: agentbus broker start")
			}
			return admin.Watch(ctx, since, wait)
		},
		facts: func(ctx context.Context, p string) (adminFacts, error) {
			k := client.Open(socket, p, build)
			defer k.Close()
			f, err := bus.ReadNative(ctx, k, p)
			return adminFacts{sum: f.Summary, keys: f.Keys, pause: f.Pause, live: liveAgents(f.Agents, time.Now()),
				dispatch: f.Dispatch, conductor: f.Conductor}, err
		},
		counts: func(ctx context.Context, p string) (workCounts, error) {
			k := client.Open(socket, p, build)
			defer k.Close()
			b, err := bus.OpenNative(k, p, socket)
			if err != nil {
				return workCounts{}, err
			}
			return readProjectCounts(ctx, b, self, time.Now())
		},
	}
}

// nativeSourceFor is nil when this host's directories are unknown.
func nativeSourceFor(getenv func(string) string, self string) *nativeSource {
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return nil
	}
	return realNativeSource(paths, self)
}
