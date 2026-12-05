package agentcaller

import (
	"errors"
	"slices"
	"testing"
)

func TestAncestryProjects(t *testing.T) {
	listed := false
	all := func() ([]string, error) { listed = true; return []string{"a", "demo"}, nil }
	if got, err := ancestryProjects("rev:demo:reviewer-codex", all); err != nil || !slices.Equal(got, []string{"demo"}) || listed {
		t.Errorf("reviewer: %v %v listed=%v", got, err, listed)
	}
	if got, err := ancestryProjects("rev:demo:-", all); err != nil || !slices.Equal(got, []string{"demo"}) || listed {
		t.Errorf("anonymous reviewer: %v %v listed=%v", got, err, listed)
	}
	if got, err := ancestryProjects("agent", all); err != nil || !slices.Equal(got, []string{"a", "demo"}) || !listed {
		t.Errorf("agent: %v %v", got, err)
	}
	boom := errors.New("NOPERM")
	if _, err := ancestryProjects("", func() ([]string, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("a failed listing: %v", err)
	}
}
