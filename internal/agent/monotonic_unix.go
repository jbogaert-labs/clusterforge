//go:build linux || freebsd

package agent

import (
	"time"

	"golang.org/x/sys/unix"
)

// monotonicNow reads the monotonic clock of the kernel: the time since an
// arbitrary start that never jumps, and the clock systemd stamps the life
// of a unit with.
func monotonicNow() (time.Duration, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0, err
	}
	return time.Duration(ts.Nano()), nil
}
