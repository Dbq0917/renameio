//go:build !windows && (android || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd)

package renameio

import (
	"errors"
	"os"
	"syscall"
)

// lockTempFile marks f as owned by the current writer. Failures are ignored so
// that writing still works on filesystems which do not support flock(2).
func lockTempFile(f *os.File) {
	_, _ = lockTempFileResult(f)
}

func tryLockTempFile(f *os.File) bool {
	locked, err := lockTempFileResult(f)
	return err == nil && locked
}

func lockTempFileResult(f *os.File) (bool, error) {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		default:
			return false, err
		}
	}
}
