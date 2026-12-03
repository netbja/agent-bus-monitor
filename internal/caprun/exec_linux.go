package caprun

import (
	"strconv"
	"syscall"
	"unsafe"
)

// execLimited sets RLIMIT_AS (when limit) and execve's, both raw system
// calls on C strings built beforehand: nothing between them allocates. It
// returns only on a failure, with the step that failed.
//
// Two things syscall.Exec does are skipped (foureyes, step 2a):
//   - the runtime's exec lock, which stops it creating a thread during the
//     exec: the helper runs nothing else, and an execve that fails returns
//     here and is reported (run exits 126);
//   - restoring the RLIMIT_NOFILE soft limit Go raised at start (its
//     original is unexported): the capped command starts with its soft
//     open-file limit raised toward the hard one (1024 became 524287 here),
//     where an uncapped run gets the original. Go programs raise it
//     themselves; only an old select()-based program could tell.
func execLimited(c cExec, limit bool, lim *syscall.Rlimit) (string, error) {
	if limit {
		if _, _, e := syscall.RawSyscall6(syscall.SYS_PRLIMIT64, 0, syscall.RLIMIT_AS, uintptr(unsafe.Pointer(lim)), 0, 0, 0); e != 0 {
			return "memory limit", e
		}
	}
	_, _, e := syscall.RawSyscall(syscall.SYS_EXECVE, uintptr(unsafe.Pointer(c.cpath)), uintptr(unsafe.Pointer(&c.cargv[0])), uintptr(unsafe.Pointer(&c.cenvv[0])))
	return "exec", e
}

// shellLimit: on Linux, RLIMIT_AS is set by /bin/sh, then the command
// exec'd by it (busmon-caprun-flakes). Set here, after the helper's own
// prlimit, the Go runtime's other threads (sysmon, the scavenger, a GC
// worker) could map memory before the execve and fail on the cap: "fatal
// error: runtime: cannot allocate memory", and run exiting 2 or printing it
// beside the command's output (2 runs in 300 under no load). A raw prlimit
// does not stop those threads; a shell is one thread and maps nothing of its
// own between ulimit and exec.
const shellLimit = true

// shellPath is the shell that sets the limit.
const shellPath = "/bin/sh"

// shellScript sets RLIMIT_AS to $1 KiB (126 when refused, as the helper's
// own refusal), then execs the command "$@" as given: its PATH lookup is the
// helper's, in the same environment.
const shellScript = `ulimit -v "$1" || exit 126; shift; exec "$@"`

// limitedArgv is argv run under a RLIMIT_AS of n bytes (KiB, rounded down,
// at least 1) by the shell.
func limitedArgv(argv []string, n int64) []string {
	kb := max(n/1024, 1)
	return append([]string{"sh", "-c", shellScript, "agentbus-run", strconv.FormatInt(kb, 10)}, argv...)
}

// cgroupAttr starts the helper in the cgroup fd names (CLONE_INTO_CGROUP),
// in its own process group (tests replace it: a temp dir is no cgroup).
var cgroupAttr = func(fd int) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, UseCgroupFD: true, CgroupFD: fd}
}
