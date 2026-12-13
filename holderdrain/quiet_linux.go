package holderdrain

import (
	"os"
	"strconv"
)

// procConfigEnv is pid's CLAUDE_CONFIG_DIR, "" when unset, read from
// /proc/<pid>/environ; nothing else of the block is kept, logged or
// published (holder-drain-auto §3.1 E).
func procConfigEnv(pid int) (string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return "", err
	}
	return configEnvFrom(b), nil
}
