package agentcaller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// Only the uid in its status makes a process another account's: one that refuses to
// be looked at does not.
func TestLookProc(t *testing.T) {
	denied := &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission}
	status := func(uid int, caps string) string {
		return fmt.Sprintf("Name:\tx\nUid:\t%d\t%d\t%d\t%d\nCapPrm:\t%s\n", uid+1, uid, uid, uid, caps)
	}
	me := os.Geteuid()
	session := fmt.Sprintf("/user.slice/user-%d.slice/session-2.scope", me)
	files := map[string]string{"p/cmdline": "busmon\x00-p\x00x\x00", "p/cgroup": "1:name=systemd:/a\n0::" + session + "\n", "p/environ": "A=1\x00B=2\x00", "self": status(me, "0000000000000003")}
	for _, tt := range []struct {
		what, status string
		missing      string
		want         string // of the process, or the error
	}{
		{"all of it", status(me, "0"), "", "[busmon -p x] [A=1 B=2] " + session + " exe false false"},
		{"another's", status(me+1, "0"), "", errNotOurs.Error()},
		{"its environment", status(me, "3"), "p/environ", "[busmon -p x] [] " + session + "  true false"},
		{"the desktop's", status(me, "800000003"), "p/environ", "[busmon -p x] [] " + session + "  true true"},
		{"its executable", status(me, "1"), "p/exe", "[busmon -p x] [A=1 B=2] " + session + "  true false"},
		{"its command line", status(me, "0"), "p/cmdline", denied.Error()},
		{"its cgroup", status(me, "0"), "p/cgroup", denied.Error()},
		{"its status", "", "p/status", denied.Error()},
		{"no uid", "Name:\tx\nCapPrm:\t0\n", "", "no Uid"},
		{"no capabilities", fmt.Sprintf("Uid:\t%d\t%d\t%d\t%d\n", me, me, me, me), "", "no CapPrm"},
	} {
		read := func(name string) ([]byte, error) {
			switch {
			case name == tt.missing:
				return nil, denied
			case name == "p/status":
				return []byte(tt.status), nil
			}
			return []byte(files[name]), nil
		}
		link := func(name string) (string, error) {
			if name == tt.missing {
				return "", denied
			}
			return "exe", nil
		}
		p, err := lookProc("p/", "self", read, link)
		got := fmt.Sprintf("%v %v %s %s %v %v", p.args, p.env, p.cgroup, p.exe, p.hidden, p.desktop)
		if err != nil {
			got = err.Error()
			if errors.Is(err, errNotOurs) != (tt.what == "another's") {
				t.Errorf("%s: %v", tt.what, err)
			}
		}
		if !strings.Contains(got, tt.want) {
			t.Errorf("%s: %q", tt.what, got)
		}
	}
}

// The desktop's mark is its one capability, in the account's own slice: no other tells
// who started a process.
func TestFromDesktop(t *testing.T) {
	const alarm, nice = 1 << 35, 1 << 23
	for _, tt := range []struct {
		more   uint64
		cgroup string
		want   bool
	}{
		{alarm, "/user.slice/user-1000.slice/session-2.scope", true},
		{alarm, "/user.slice/user-1000.slice/user@1000.service/app.slice/kitty.scope", true},
		{alarm, "/user.slice/user-1000.slice", true},
		{0, "/user.slice/user-1000.slice/session-2.scope", false},
		{nice, "/user.slice/user-1000.slice/session-2.scope", false},
		{alarm | nice, "/user.slice/user-1000.slice/session-2.scope", false},
		{alarm, "/user.slice/user-10001.slice/session-2.scope", false},
		{alarm, "/user.slice/user-100.slice/session-2.scope", false},
		{alarm, "/system.slice/x.service", false},
		{alarm, "", false},
	} {
		if got := fromDesktop(tt.more, tt.cgroup, 1000); got != tt.want {
			t.Errorf("%x %s: %v", tt.more, tt.cgroup, got)
		}
	}
}
