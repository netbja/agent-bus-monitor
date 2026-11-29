package codeintel

import (
	"os/exec"
)

// procTable is every process's pid, parent and RSS, from ps (§6; ps gives
// KiB).
func procTable() ([]procRow, error) {
	out, err := exec.Command("/bin/ps", "-A", "-o", "pid=", "-o", "ppid=", "-o", "rss=").Output()
	if err != nil {
		return nil, err
	}
	return parsePS(string(out)), nil
}
