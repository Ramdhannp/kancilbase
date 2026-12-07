//go:build !windows

package devpg

import (
	"errors"
	"os"
	"syscall"
)

func isRoot() bool { return os.Geteuid() == 0 }

// processAlive sinyal 0 hanya memeriksa keberadaan proses; EPERM berarti ada tapi milik user lain.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
