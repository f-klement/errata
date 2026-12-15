//go:build !unix

package pipewait

import "os"

// writerHolds has no way here to ask whether a process holds the pipe, and
// takes an output still being read every past the program's exit as held,
// as exec's WaitDelay did.
func writerHolds(*os.File) bool { return true }
