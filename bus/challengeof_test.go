package bus_test

import (
	"context"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

func TestChallengeOf(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	if err := b.OpenChallenge(ctx, "foureyes", "dnco00000001", bus.FormatGateMeta("coder2", "s1", "review s1")); err != nil {
		t.Fatal(err)
	}
	g, ok, err := b.ChallengeOf(ctx, "foureyes", "dnco00000001")
	if err != nil || !ok || g.Challenger != "coder2" || g.Subject != "s1" {
		t.Errorf("open: %+v %v %v", g, ok, err)
	}
	if _, ok, err := b.ChallengeOf(ctx, "foureyes", "dnco00000002"); err != nil || ok {
		t.Errorf("missing: %v %v", ok, err)
	}
	if _, ok, err := b.ChallengeOf(ctx, "security", "dnco00000001"); err != nil || ok {
		t.Errorf("another reviewer's: %v %v", ok, err)
	}
}
