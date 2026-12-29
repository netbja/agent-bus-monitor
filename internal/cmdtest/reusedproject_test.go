package cmdtest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// slowRead is a loaded host: each read of one stream waits for a
// connection first, and gives up when its context ends meanwhile, as go-redis
// does.
type slowRead struct {
	key string
	by  time.Duration
}

func (s slowRead) DialHook(next redis.DialHook) redis.DialHook { return next }
func (s slowRead) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (s slowRead) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "xread" && slices.Contains(cmd.Args(), any(s.key)) {
			select {
			case <-ctx.Done():
				cmd.SetErr(ctx.Err())
				return ctx.Err()
			case <-time.After(s.by):
			}
		}
		return next(ctx, cmd)
	}
}

// Dispatch ends once every stream is archived, not the first alone: the
// dispatcher archives cmd, then the others, and Roll drops what it left.
func TestDispatchWaitsForEveryStream(t *testing.T) {
	p := NewReusedProject(t)
	p.R.AddHook(slowRead{bus.StreamKey(p.Name, "report"), 200 * time.Millisecond})
	p.Dispatch(t)
	p.Roll(t)
	a, err := history.Open(context.Background(), p.HistoryDir(t), p.B.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	es, _, err := a.ReadDays(time.Now().Add(-48*time.Hour), time.Now().Add(24*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(es, func(e history.Entry) bool { return e.Stream == "report" }) {
		t.Error("the report is not in the archive, and rolled off its stream: lost")
	}
}
