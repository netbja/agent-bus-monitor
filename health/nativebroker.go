package health

import (
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker/wire"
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

// NativeWarnBytes is the size of a project's file, with the one a restore
// replaced, past which the person is told.
const NativeWarnBytes = 256 << 20

// NativeFile is what the broker says of one project's file.
type NativeFile struct {
	Project string
	Err     error // it does not say
	wire.Inspected
}

// EvaluateNativeFiles: fail for a file that is damaged or does not open, warn for a large one, with the
// records that make it so. Nothing is refused or dropped for size.
func EvaluateNativeFiles(files []NativeFile) Outcome {
	if len(files) == 0 {
		return Outcome{Status: OK, Detail: "no project is on the native broker"}
	}
	out := Outcome{Status: OK}
	rank := map[Status]int{OK: 0, Unknown: 1, Warn: 2, Fail: 3}
	worse := func(s Status) {
		if rank[s] > rank[out.Status] {
			out.Status = s
		}
	}
	var says []string
	var total int64
	for _, f := range files {
		size := f.Bytes + f.Kept
		total += size
		switch {
		case f.Err != nil:
			worse(Unknown)
			says = append(says, fmt.Sprintf("%s: %v", f.Project, f.Err))
		case f.Damage != "":
			worse(Fail)
			says = append(says, fmt.Sprintf("%s fails its check: %s", f.Project, f.Damage))
		case size > NativeWarnBytes:
			worse(Warn)
			var largest []string
			for _, r := range f.Largest {
				largest = append(largest, fmt.Sprintf("%s %s", r.Key, mib(r.Bytes)))
			}
			text := fmt.Sprintf("%s takes %s", f.Project, mib(size))
			if f.Kept > 0 {
				text += fmt.Sprintf(", %s of them the file a restore replaced", mib(f.Kept))
			}
			says = append(says, text+"; its largest records: "+strings.Join(largest, ", "))
		}
	}
	if len(says) == 0 {
		says = []string{fmt.Sprintf("%d projects, %s, no damage", len(files), mib(total))}
	}
	out.Detail = truncateDetail(strings.Join(says, "; "))
	return out
}

func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }
