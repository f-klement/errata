//go:build unix

package extracttest

import (
	"syscall"
	"time"
)

// CPUTime is the CPU time the test process has used so far, user and
// system, which other processes on the node do not add to.
func CPUTime() time.Duration {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
