package quota

import (
	"slices"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// config cannot import quota (quota imports config): display.date_format's
// options are written there, and held equal to DateFormats here
// (config-closed-sets §3.3).
func TestDateFormatsAreTheOptions(t *testing.T) {
	k, ok := config.Lookup("display.date_format")
	if !ok {
		t.Fatal("display.date_format is not in the registry")
	}
	var got []string
	for _, o := range k.Choices() {
		got = append(got, o.Value)
	}
	if !slices.Equal(got, DateFormats) {
		t.Fatalf("display.date_format offers %v, quota.DateFormats is %v", got, DateFormats)
	}
}
