//go:build !linux

package runslot

// Going cannot tell without /proc/locks: a probe with a lock of its own would
// refuse a slot to a run that does not wait.
func Going(string) (held, waiting int, ok bool, err error) { return 0, 0, false, nil }
