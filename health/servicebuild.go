package health

import (
	"fmt"
	"strings"
	"time"
)

// service-build (undelivered-role R3): a project's dispatch or missions service
// that runs another build than the installed one. The updater restarts it once
// the project is quiet; the check says why it has not, and wakes master when
// that lasts. It is no fault of the service, so it is not part of services,
// whose warning may make sentinel restart one.

// ServiceBuildLate is how long after the install master is woken.
const ServiceBuildLate = time.Hour

// ServiceBuildMark is the once-mark of a kind's wake; its episode is the
// installed build.
const ServiceBuildMark = "service-build:"

// OldService is a service that does not run the installed build.
type OldService struct {
	Kind   string
	Build  string // what it runs or last said, "" unknown
	Reason string // the updater's, "" when it has not tried
}

// ServiceBuildInput is what service-build judges from.
type ServiceBuildInput struct {
	Project     string
	ReadErr     string
	Paused      bool      // the project is paused or suspended: nobody is woken
	Installed   string    // the installed agentbus's build
	InstalledAt time.Time // its file's
	Now         time.Time // this host's, as the file's time is
	Old         []OldService
}

func (in ServiceBuildInput) text(s OldService, most int) string {
	build, reason := s.Build, s.Reason
	switch {
	case reason == "":
		reason = "the updater has not tried yet"
	case !SafeText(reason):
		reason = "its reason cannot be shown: agentbus update --services says it"
	}
	if build == "" {
		build = "an unknown build"
	}
	head := fmt.Sprintf("%s runs %s, the installed build is %s: ", s.Kind, build, in.Installed)
	tail := fmt.Sprintf(". Run: agentbus --project %s service restart %s", in.Project, s.Kind)
	if r, room := []rune(reason), most-len([]rune(head+tail)); len(r) > room {
		reason = string(r[:max(room-3, 0)]) + "..."
	}
	return head + reason + tail
}

// EvaluateServiceBuild warns while a service does not run the installed build.
func EvaluateServiceBuild(in ServiceBuildInput) Outcome {
	switch {
	case in.ReadErr != "":
		return Outcome{Status: Unknown, Detail: in.ReadErr}
	case len(in.Old) == 0:
		return Outcome{Status: OK, Detail: "every running service is on the installed build"}
	}
	var lines []string
	for _, s := range in.Old {
		lines = append(lines, in.text(s, detailMax/len(in.Old)-2))
	}
	return Outcome{Status: Warn, Detail: truncateDetail(strings.Join(lines, "; "))}
}

// ServiceBuildWakes are master's, once per service and installed build.
func ServiceBuildWakes(in ServiceBuildInput, master string) (out []StallWake) {
	if in.ReadErr != "" || in.Paused || in.Now.Sub(in.InstalledAt) < ServiceBuildLate {
		return nil
	}
	for _, s := range in.Old {
		out = append(out, StallWake{Mark: ServiceBuildMark + s.Kind, Episode: in.Installed, Target: master, Text: in.text(s, 2*detailMax)})
	}
	return out
}
