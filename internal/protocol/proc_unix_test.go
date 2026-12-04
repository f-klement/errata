//go:build unix

package protocol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A check that starts a background child and times out must not leave that
// child running: errata's timeout bounds the whole check. The timeout is
// 3 s, well before the child's 30 s sleep ends: at 200 ms, beside 200 busy
// loops at -cpu 1 under -race, it once killed the shell before the shell
// wrote the child's pid.
func TestRunTimeoutKillsChildren(t *testing.T) {
	dir := t.TempDir()
	c := sh("sleep 30 & echo $! > child.pid; wait")
	c.Timeout = 3 * time.Second
	Run(context.Background(), dir, c)

	raw, err := os.ReadFile(filepath.Join(dir, "child.pid"))
	if err != nil {
		t.Fatalf("the check did not record its child: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d still running after the check timed out", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
