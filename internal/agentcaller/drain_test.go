package agentcaller

import (
	"context"
	"errors"
	"testing"
)

// RefuseDrain: each check refuses by itself, and the person passes them all.
func TestRefuseDrain(t *testing.T) {
	none := func(context.Context) (string, error) { return "", nil }
	for name, c := range map[string]struct {
		env      map[string]string
		ancestor func(context.Context) (string, error)
		refused  bool
	}{
		"the person":          {nil, none, false},
		"an agent's variable": {map[string]string{"AGENT_BUS_AGENT": "docs"}, none, true},
		"an agent's terminal": {map[string]string{"AGENTBUS_TERM_ID": "b1/t1"}, none, true},
		"an agent above":      {nil, func(context.Context) (string, error) { return "docs", nil }, true},
		"ancestry unreadable": {nil, func(context.Context) (string, error) { return "", errors.New("no broker") }, true},
	} {
		run := t.TempDir()
		env := func(k string) string {
			if k == "XDG_RUNTIME_DIR" {
				return run
			}
			return c.env[k]
		}
		why := RefuseDrain(t.Context(), env, c.ancestor, "agentbus holder drain demo")
		if (why != "") != c.refused {
			t.Errorf("%s: %q", name, why)
		}
	}
}
