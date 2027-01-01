package agentcaller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/netbja/agent-bus-monitor/dispatch"
)

// look reads /proc/<pid>.
func look(pid int) (p process, err error) {
	dir := "/proc/" + strconv.Itoa(pid) + "/"
	read := func(name string) string {
		if err != nil {
			return ""
		}
		var b []byte
		b, err = os.ReadFile(dir + name)
		return string(b)
	}
	p.args = words(read("cmdline"))
	p.env = words(read("environ"))
	for line := range strings.Lines(read("cgroup")) {
		if at, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			p.cgroup = at
		}
	}
	if err == nil {
		p.exe, err = os.Readlink(dir + "exe")
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		err = errNotOurs
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ESRCH):
		err = fmt.Errorf("pid %d: %w", pid, dispatch.ErrNoProcess)
	}
	return p, err
}

func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == 0 })
}
