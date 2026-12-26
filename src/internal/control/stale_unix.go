//go:build !windows

package control

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (a *App) removeStaleChildLocked() {
	data, err := os.ReadFile(a.pidPath)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		_ = os.Remove(a.pidPath)
		return
	}
	same := false
	if cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); err == nil {
		same = strings.Contains(string(cmdline), a.opts.SSServerPath)
	}
	if !same {
		_ = os.Remove(a.pidPath)
		return
	}
	a.logf("terminating stale owned ssserver pid=%d", pid)
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	_ = os.Remove(a.pidPath)
	_ = os.Remove(a.runtimePath)
}
