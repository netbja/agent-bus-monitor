package service

import "testing"

func TestInstalledBin(t *testing.T) {
	exe := func() (string, error) { return "/proc/exe", nil }
	for _, c := range []struct{ stamped, arg0, want string }{
		{"/bin/agentbus", "/repo/agentbus", "/bin/agentbus"}, // setup's build, whichever copy runs
		{"/bin/busmon", "x", "/bin/agentbus"},
		{"", "/home/p/bin/agentbus", "/home/p/bin/agentbus"}, // a developer build, as a unit names it
		{"", "agentbus", "/proc/exe"},
	} {
		if got := installedBin(c.stamped, c.arg0, exe); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
