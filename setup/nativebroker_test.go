package setup

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestUninstallRemovesTheNativeBroker(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		remove *fakeCmd // nil: running it fails the test
		exit   int
		says   string
	}{
		"installed":     {"broker: running, build v1, pid 7\nservice: active (systemd)\n", &fakeCmd{}, 0, "removed the native broker's service"},
		"not installed": {"broker: not running\nservice: not installed (systemd)\n", nil, 0, ""},
		"no manager":    {"broker: not running\nservice: none (no systemd)\n", nil, 0, ""},
		"refused":       {"broker: running, build v1, pid 7\nservice: active (systemd)\n", &fakeCmd{err: errors.New("busy")}, 1, ""},
	} {
		t.Run(name, func(t *testing.T) {
			in, out, f, _ := uninstallWorld(t)
			ab := in.Opt.BinDir + "/agentbus"
			f.cmds["docker compose stop"] = fakeCmd{}
			f.cmds[ab+" broker status"] = fakeCmd{out: c.status}
			if c.remove != nil {
				f.cmds[ab+" broker remove"] = *c.remove
			}
			if code := in.Uninstall(context.Background(), &Prompter{Yes: true}); code != c.exit {
				t.Fatalf("exit %d: %s", code, out.String())
			}
			if !strings.Contains(out.String(), c.says) || c.says == "" && strings.Contains(out.String(), "native") {
				t.Errorf("says %s", out.String())
			}
		})
	}
}
