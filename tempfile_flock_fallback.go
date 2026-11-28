//go:build !windows && !android && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd

package renameio

import "os"

func lockTempFile(f *os.File) {}

// Without flock support, cleanup relies on the age threshold to avoid removing
// a file which is still being written.
func tryLockTempFile(f *os.File) bool {
	return true
}
