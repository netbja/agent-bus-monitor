package dispatchsvc

import (
	"context"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// fencedStarter is a holder whose start first passes the service's fence, as
// the last thing before the holder is asked: the strict look before it can
// take seconds, in which the lease or the role's intent may go.
type fencedStarter struct {
	termhost.SoleStarter
	fence func() error
}

func (f fencedStarter) Start(ctx context.Context, s termhost.Spec) (termhost.Term, error) {
	if err := f.fence(); err != nil {
		return termhost.Term{}, err
	}
	return f.SoleStarter.Start(ctx, s)
}
