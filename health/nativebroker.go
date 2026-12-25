package health

import (
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/buildinfo"
)

// NativeBroker is what this machine shows of its native broker.
type NativeBroker struct {
	Projects int   // it has
	Err      error // it does not answer
	Build    string
	Ours     string // the build that measures
}

// EvaluateNativeBroker: fail when a project of this machine is on the native
// broker and it does not answer; warn when it is older than this agentbus, and
// may lack what its clients ask.
func EvaluateNativeBroker(b NativeBroker) Outcome {
	release := func(build string) string { v, _, _ := strings.Cut(build, "+"); return v }
	switch {
	case b.Err != nil && b.Projects == 0:
		return Outcome{Status: OK, Detail: "not used on this machine"}
	case b.Err != nil:
		return Outcome{Status: Fail, Detail: truncateDetail(fmt.Sprintf("%d projects are on it and it does not answer: %v", b.Projects, b.Err))}
	case buildinfo.Newer(release(b.Ours), release(b.Build)):
		return Outcome{Status: Warn, Detail: fmt.Sprintf("it runs %s, older than this agentbus (%s)", b.Build, b.Ours)}
	}
	return Outcome{Status: OK, Detail: fmt.Sprintf("answers, build %s, %d projects", b.Build, b.Projects)}
}
