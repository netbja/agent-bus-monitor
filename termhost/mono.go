package termhost

import (
	"math"

	"golang.org/x/sys/unix"
)

// InputMonoUnknown is an InputMono whose clock read failed: after every
// reading, so no idle proof rests on it (holder-drain-auto §3.1 C).
const InputMonoUnknown int64 = math.MaxInt64

// MonoMillis is this host's CLOCK_MONOTONIC in ms: the clock the holder
// stamps a terminal's input with and an agent's hook stamps its record with
// (holder-drain-auto §3.1 B, C). Both run on the host the holder hosts the
// terminal on, and the clock never steps with the wall clock.
func MonoMillis() (int64, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0, err
	}
	return ts.Nano() / 1e6, nil
}
