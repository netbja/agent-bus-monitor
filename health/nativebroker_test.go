package health

import (
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker/wire"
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

func TestEvaluateNativeFiles(t *testing.T) {
	small := NativeFile{Project: "small", Inspected: wire.Inspected{Bytes: 3 << 20}}
	large := NativeFile{Project: "large", Inspected: wire.Inspected{Bytes: 200 << 20, Kept: 100 << 20, Largest: []wire.Sized{{Key: "board", Bytes: 150 << 20}, {Key: "cmd", Bytes: 1 << 20}}}}
	damaged := NativeFile{Project: "hurt", Inspected: wire.Inspected{Damage: "row 3 missing"}}
	silent := NativeFile{Project: "silent", Err: errors.New("no broker answers")}
	for name, c := range map[string]struct {
		files []NativeFile
		want  Status
		says  []string
	}{
		"none":    {nil, OK, []string{"no project"}},
		"small":   {[]NativeFile{small, small}, OK, []string{"2 projects, 6.0 MiB"}},
		"large":   {[]NativeFile{large, small}, Warn, []string{"large takes 300.0 MiB", "100.0 MiB of them the file a restore replaced", "board 150.0 MiB, cmd 1.0 MiB"}},
		"silent":  {[]NativeFile{small, silent}, Unknown, []string{"silent: no broker answers"}},
		"damaged": {[]NativeFile{damaged, large, silent}, Fail, []string{"hurt fails its check: row 3 missing", "large takes"}},
	} {
		got := EvaluateNativeFiles(c.files)
		if got.Status != c.want {
			t.Errorf("%s: %+v, want %s", name, got, c.want)
		}
		for _, w := range c.says {
			if !strings.Contains(got.Detail, w) {
				t.Errorf("%s: %q lacks %q", name, got.Detail, w)
			}
		}
	}
}
