package codeintel

import (
	"os"
	"strconv"
	"strings"
)

// procTable is every process's pid, parent and RSS, from /proc (§6); a
// process gone while read is left out.
func procTable() ([]procRow, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	page := int64(os.Getpagesize())
	var rows []procRow
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name()
		st, err := os.ReadFile(dir + "/stat")
		if err != nil {
			continue
		}
		ppid, ok := statPPID(string(st))
		if !ok {
			continue
		}
		var rss int64
		if b, err := os.ReadFile(dir + "/statm"); err == nil {
			if m := strings.Fields(string(b)); len(m) >= 2 {
				pages, _ := strconv.ParseInt(m[1], 10, 64)
				rss = pages * page
			}
		}
		rows = append(rows, procRow{pid, ppid, rss})
	}
	return rows, nil
}
