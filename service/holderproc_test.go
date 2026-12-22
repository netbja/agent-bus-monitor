package service

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// dev-review D.6: a holder that gives no answer is named by its unit, the
// process its manager gives for it and the command that ends it. Naming it
// asks the manager and changes nothing.
func TestHolderProc(t *testing.T) {
	p := holderPaths(t)
	const key = "v1.2.3.0123456789"
	unit, label := HolderUnitName("demo", key), HolderLabel("demo", key)
	var ran []string
	answer := func(out string, err error) Runner {
		return func(args ...string) ([]byte, error) {
			ran = append(ran, strings.Join(args, " "))
			return []byte(out), err
		}
	}
	for _, c := range []struct {
		name string
		m    HolderDescriber
		want HolderProc
		bad  bool
	}{
		{"systemd", Systemd{Run: answer("LoadState=loaded\nActiveState=active\nSubState=running\nMainPID=4242\n", nil), Paths: p},
			HolderProc{Unit: unit, PID: 4242, Stop: "systemctl --user stop " + unit}, false},
		{"systemd, not running", Systemd{Run: answer("LoadState=loaded\nActiveState=inactive\nSubState=dead\nMainPID=0\n", nil), Paths: p},
			HolderProc{Unit: unit, Stop: "systemctl --user stop " + unit}, false},
		{"systemd, no answer", Systemd{Run: answer("", errors.New("no bus")), Paths: p},
			HolderProc{Unit: unit, Stop: "systemctl --user stop " + unit}, true},
		{"launchd", Launchd{Run: answer("\tstate = running\n\tpid = 77\n", nil), Paths: p, UID: 501},
			HolderProc{Unit: label, PID: 77, Stop: "launchctl bootout gui/501/" + label}, false},
	} {
		got, err := c.m.HolderProc("demo", key)
		if got != c.want || (err != nil) != c.bad {
			t.Errorf("%s: %+v %v, want %+v", c.name, got, err, c.want)
		}
	}
	for _, r := range ran {
		if w := strings.Fields(r); !slices.Contains(w, "show") && !slices.Contains(w, "print") {
			t.Errorf("naming a holder ran %q", r)
		}
	}
}
