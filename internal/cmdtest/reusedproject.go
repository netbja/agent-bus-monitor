package cmdtest

import (
	"context"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/service"
)

// What a deleted project's people and agents wrote: no reader of a new
// project of the same name shows any of it (SEC-01).
const (
	OldDirective = "oldproject: the person's private words"
	OldReply     = "oldproject: master's private answer"
	OldReport    = "oldproject: a private report"
	NewDirective = "newproject: the first words"
)

// OldWords are the deleted project's texts.
var OldWords = []string{OldDirective, OldReply, OldReport}

// ReusedProject is one project name on the test broker and on this host's
// state directory (a temporary XDG_STATE_HOME): created, talked in, archived
// by the real dispatcher, deleted, and created again.
type ReusedProject struct {
	Name   string
	Person string
	B      *bus.Bus
	R      *redis.Client
	// The deleted project's ids: the person's directive, an answered ask and
	// the person's typed answer to it.
	DirectiveID, AskID, AnswerID string
}

// NewReusedProject creates the project and its conversation. The person is
// charlie, the agent master.
func NewReusedProject(t *testing.T) *ReusedProject {
	t.Helper()
	b, r := bustest.Open(t)
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	for _, k := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, t.TempDir())
	}
	p := &ReusedProject{Name: b.Project(), Person: "charlie", B: b, R: r}
	p.Create(t)
	ctx := context.Background()
	// An id is a stream's own: apart by a millisecond, no id is in two streams.
	apart := func() { time.Sleep(2 * time.Millisecond) }
	apart()
	id, err := b.TypedCmd(ctx, p.Person, "master", OldDirective)
	if err != nil {
		t.Fatal(err)
	}
	p.DirectiveID = id
	if _, err := b.Cmd(ctx, "master", p.Person, "reply", id, OldReply); err != nil {
		t.Fatal(err)
	}
	apart()
	if _, err := b.ReportTo(ctx, "master", bus.ReportNote, OldReport, []string{p.Person}); err != nil {
		t.Fatal(err)
	}
	apart()
	if p.AskID, _, err = b.Ask(ctx, bus.AskDef{From: "master", Title: "Adopt it?", Questions: []bus.AskQuestion{{
		ID: "q1", Header: "Adopt", Question: "Adopt it?", Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Answer(ctx, p.AskID, "q1", p.Person, "yes", ""); err != nil {
		t.Fatal(err)
	}
	if p.AnswerID, err = b.TypedApproval(ctx, p.AskID, "q1", "yes"); err != nil {
		t.Fatal(err)
	}
	return p
}

// Create is what `agentbus up` and a first agent leave on the broker.
func (p *ReusedProject) Create(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if err := p.B.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{service.Dispatch}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.B.Status(ctx, "master", "idle", "", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
}

// CreateAgain is a new project under the name, the person's first words in it.
func (p *ReusedProject) CreateAgain(t *testing.T) {
	t.Helper()
	if keys, err := bus.ProjectKeys(context.Background(), bus.OnRedis(p.R), p.Name); err != nil || len(keys) != 0 {
		t.Fatalf("the project is not deleted: %v %v", keys, err)
	}
	p.Create(t)
	if _, err := p.B.TypedCmd(context.Background(), p.Person, "master", NewDirective); err != nil {
		t.Fatal(err)
	}
}

// HistoryDir is the archive's directory on this host, as the dispatch
// service and the readers name it.
func (p *ReusedProject) HistoryDir(t *testing.T) string {
	t.Helper()
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return history.Dir(paths.StateDir(p.Name))
}

// Dispatch runs the project's dispatcher until it archived every stream
// entry in the project's own archive.
func (p *ReusedProject) Dispatch(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	last := map[string]string{} // each stream's newest entry
	for _, stream := range history.Streams {
		es, err := p.R.XRevRangeN(ctx, bus.StreamKey(p.Name, stream), "+", "-", 1).Result()
		if err != nil {
			t.Fatal(err)
		}
		if len(es) == 1 {
			last[stream] = es[0].ID
		}
	}
	if last["cmd"] == "" {
		t.Fatal("no cmd entry to archive")
	}
	dir := p.HistoryDir(t)
	// The dispatcher archives one stream after another: all of them, or a stop
	// between two leaves entries that Roll then drops for good.
	p.DispatchUntil(t, func() bool {
		a, openErr := history.Open(ctx, dir, p.B.ProjectID)
		es, _, err := a.ReadDays(time.Now().Add(-48*time.Hour), time.Now().Add(24*time.Hour), 0)
		if err != nil || openErr != nil {
			return false
		}
		for stream, id := range last {
			if !slices.ContainsFunc(es, func(e history.Entry) bool { return e.Stream == stream && e.ID == id }) {
				return false
			}
		}
		return true
	})
}

// DispatchUntil runs the project's dispatcher until ready says so, then stops it:
// its lease is released. Work done before it starts fails the test: the stop
// could come before its first pass, or before it has the lease, and what the
// test says of that dispatcher would be proved by none.
func (p *ReusedProject) DispatchUntil(t *testing.T, ready func() bool) {
	t.Helper()
	if ready() {
		t.Fatal("nothing is left for this dispatcher to do: write something first")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := p.HistoryDir(t)
	done := make(chan error, 1)
	rctx, stop := context.WithCancel(ctx)
	defer stop()
	// No agent has a terminal here: the runtime is never called.
	go func() {
		done <- dispatch.Run(rctx, p.B, struct{ dispatch.Runtime }{}, dispatch.Config{Log: io.Discard,
			History: dispatch.HistoryConfig{Dir: dir, KeepDays: 90, Every: 50 * time.Millisecond}})
	}()
	for !ready() {
		select {
		case err := <-done:
			t.Fatalf("the dispatcher ended before its work was done: %v", err)
		case <-ctx.Done():
			t.Fatal("the dispatcher did not do its work: nothing archived")
		case <-time.After(20 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatalf("dispatcher: %v", err)
	}
}

// Roll empties the streams the archive holds, as about a day of traffic
// does: what a reader still shows comes from the archive.
func (p *ReusedProject) Roll(t *testing.T) {
	t.Helper()
	for _, s := range []string{"cmd", "report"} {
		if err := p.R.XTrimMaxLen(context.Background(), bus.StreamKey(p.Name, s), 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
}
