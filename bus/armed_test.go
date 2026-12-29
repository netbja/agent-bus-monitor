package bus

import (
	"context"
	"time"
)

// Arm is the presence lease an older agentbus kept while it listened: nothing takes
// one today, and ArmedAgents still reads it.
func (b *Bus) Arm(ctx context.Context, agent, consumer string, ttl time.Duration) error {
	return b.r.Set(ctx, ArmedKey(b.project, agent), consumer, ttl).Err()
}

func (b *Bus) Disarm(ctx context.Context, agent string) error {
	return b.r.Del(ctx, ArmedKey(b.project, agent)).Err()
}
