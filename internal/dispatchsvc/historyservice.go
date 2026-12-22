package dispatchsvc

import (
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/history"
)

// serviceHistory is the dispatch service's archive chore (history spec):
// history.keep_days (0 = nothing archived, but the project still has its id
// and its archive to read) and history.max_mb, the files in the project's
// state directory.
func serviceHistory(getenv func(string) string, stateDir string) dispatch.HistoryConfig {
	if stateDir == "" {
		return dispatch.HistoryConfig{}
	}
	r := config.Machine(getenv)
	return dispatch.HistoryConfig{Dir: history.Dir(stateDir), KeepDays: max(r.Int("history.keep_days"), 0), MaxBytes: int64(r.Int("history.max_mb")) << 20}
}
