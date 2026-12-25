package health

import (
	"errors"
	"testing"
)

func TestEvaluateNativeBroker(t *testing.T) {
	down := errors.New("connection refused")
	for name, c := range map[string]struct {
		b    NativeBroker
		want Status
	}{
		"not used":           {NativeBroker{Err: down}, OK},
		"down":               {NativeBroker{Projects: 1, Err: down}, Fail},
		"up":                 {NativeBroker{Projects: 1, Build: "v0.98.0+abc", Ours: "v0.98.0+def"}, OK},
		"older":              {NativeBroker{Projects: 1, Build: "v0.97.0+abc", Ours: "v0.98.0+def"}, Warn},
		"newer":              {NativeBroker{Projects: 1, Build: "v0.99.0+abc", Ours: "v0.98.0+def"}, OK},
		"a developer's":      {NativeBroker{Projects: 1, Build: "dev+abc", Ours: "v0.98.0"}, OK},
		"up with no project": {NativeBroker{Build: "v0.98.0", Ours: "v0.98.0"}, OK},
	} {
		if got := EvaluateNativeBroker(c.b); got.Status != c.want || got.Detail == "" {
			t.Errorf("%s: %+v, want %s", name, got, c.want)
		}
	}
}
