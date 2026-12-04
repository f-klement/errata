//go:build !unix

package extracttest

import "time"

// started is when the test process started, as far as CPUTime knows.
var started = time.Now()

// CPUTime is the time since the test process started, where no CPU time
// of the process can be read.
func CPUTime() time.Duration {
	return time.Since(started)
}
