package agentcaller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/dispatch"
)

// look reads /proc/<pid>. Its status, its command line and its cgroup are there for
// every account; its environment and its executable are for who could trace it.
func look(pid int) (process, error) {
	p, err := lookProc("/proc/"+strconv.Itoa(pid)+"/", "/proc/self/status", os.ReadFile, os.Readlink)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		err = fmt.Errorf("pid %d: %w", pid, dispatch.ErrNoProcess)
	}
	return p, err
}

func lookProc(dir, self string, read func(string) ([]byte, error), link func(string) (string, error)) (p process, err error) {
	b, err := read(dir + "status")
	if err != nil {
		return p, err
	}
	uid, caps, err := standing(b)
	if err != nil {
		return p, err
	}
	if uid != os.Geteuid() {
		return p, errNotOurs
	}
	if b, err = read(dir + "cmdline"); err != nil {
		return p, err
	}
	p.args = words(b)
	if b, err = read(dir + "cgroup"); err != nil {
		return p, err
	}
	for line := range strings.Lines(string(b)) {
		if at, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			p.cgroup = at
		}
	}
	b, err = read(dir + "environ")
	if err == nil {
		p.env = words(b)
		p.exe, err = link(dir + "exe")
	}
	if !errors.Is(err, fs.ErrPermission) {
		return p, err
	}
	if b, err = read(self); err != nil {
		return p, err
	}
	_, ours, err := standing(b)
	p.hidden, p.desktop = true, fromDesktop(caps&^ours, p.cgroup, uid)
	return p, err
}

// fromDesktop is whether uid's desktop session started a process that has the
// capabilities more, and no other, above the broker's, in cgroup. pam_systemd gives
// CAP_WAKE_ALARM, that one alone, to who logs in at a seat and to the systemd --user it
// starts (pick_default_capability_ambient_set); all that runs there inherits it, and no
// account gives it to itself. Both run in the slice of the account (pam_systemd(8)). A
// service of systemd --user, as the broker is, does not get it (its main.c clears it).
func fromDesktop(more uint64, cgroup string, uid int) bool {
	return more == 1<<unix.CAP_WAKE_ALARM && strings.Contains(cgroup+"/", fmt.Sprintf("/user.slice/user-%d.slice/", uid))
}

// standing is the effective uid and the permitted capabilities in a status file.
func standing(status []byte) (uid int, caps uint64, err error) {
	uid = -1
	var capsErr error = errors.New("no CapPrm in its status")
	for line := range strings.Lines(string(status)) {
		k, v, _ := strings.Cut(line, ":")
		f := strings.Fields(v)
		switch {
		case k == "Uid" && len(f) == 4:
			if uid, err = strconv.Atoi(f[1]); err != nil {
				return uid, caps, err
			}
		case k == "CapPrm" && len(f) == 1:
			caps, capsErr = strconv.ParseUint(f[0], 16, 64)
		}
	}
	if uid < 0 {
		return uid, caps, errors.New("no Uid in its status")
	}
	return uid, caps, capsErr
}

func words(b []byte) []string {
	return strings.FieldsFunc(string(b), func(r rune) bool { return r == 0 })
}
