//go:build unix

package pipewait

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// writerHolds reports whether a process still holds the pipe that r reads
// open for writing: poll reports POLLHUP on a pipe once its last writer is
// gone, data still unread or not, and reads nothing from it, so a copy
// reading r loses no byte to the question. A closed r is no longer read,
// and nothing holds it that Run waits on.
//
// Between its fork and its exec a child this process starts holds a copy
// of every pipe this process has open, the output of every other run in
// flight among them, and lets go of it at the exec. The question is asked
// holding syscall.ForkLock for reading. On Linux Go holds that lock for
// writing from the fork until the child's exec has begun (the child is a
// vfork), so no such copy is open while the question is asked, but for the
// moment inside the exec before it closes them. Elsewhere, on darwin among
// them, Go lets go of the lock once fork returns in the parent, so the
// lock narrows nothing: a sibling between its fork and its exec at the
// moment Run asks makes an output that has ended read as held, and a
// program that exited 0 ends with exec.ErrWaitDelay, as when exec's
// WaitDelay judged it.
func writerHolds(r *os.File) bool {
	rc, err := r.SyscallConn()
	if err != nil {
		return false
	}
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	hup := true
	// ask is a variable so that the check of Control's error is a block of
	// its own, which coverage, and so the mutation test, can see.
	ask := func(fd uintptr) { hup = hungUp(int(fd)) }
	if rc.Control(ask) != nil {
		return false
	}
	return !hup
}

// hungUp polls fd once without waiting and reports whether its writers are
// all gone. A poll that fails, as on a closed fd, reads as hung up: there
// is nothing left to wait on.
func hungUp(fd int) bool {
	p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}} //nolint:gosec // an open fd, which Linux keeps below fs.nr_open, at most 2^30
	for {
		_, err := unix.Poll(p, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err != nil || p[0].Revents&(unix.POLLHUP|unix.POLLNVAL|unix.POLLERR) != 0
	}
}
