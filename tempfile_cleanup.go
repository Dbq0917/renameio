//go:build !windows

package renameio

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// A temporary file is only considered abandoned after this long. This
	// avoids racing with a writer that has created its file but has not managed
	// to lock it yet.
	staleTempFileAge = time.Hour

	// Scanning a directory with thousands of entries is expensive. Limit
	// cleanup scans to at most once per interval and directory.
	tempFileCleanupInterval = time.Hour
)

type tempFileCleanupKey struct {
	root string
	dir  string
}

var (
	tempFileCleanupMu   sync.Mutex
	tempFileCleanupLast = make(map[tempFileCleanupKey]time.Time)
)

// cleanupOrphanedTempFiles removes temporary files for prefix in dir which are
// old enough to be considered abandoned and which are not locked by a writer.
//
// Cleanup is opportunistic: errors are ignored because failing to clean up an
// old temporary file must not prevent the requested write from succeeding.
func cleanupOrphanedTempFiles(root *os.Root, dir, prefix string, now time.Time) {
	rootName := ""
	if root != nil {
		rootName = root.Name()
	}
	key := tempFileCleanupKey{root: rootName, dir: filepath.Clean(dir)}
	tempFileCleanupMu.Lock()
	last, ok := tempFileCleanupLast[key]
	if ok && now.Sub(last) < tempFileCleanupInterval {
		tempFileCleanupMu.Unlock()
		return
	}
	tempFileCleanupLast[key] = now
	tempFileCleanupMu.Unlock()

	entries, err := readTempDir(root, dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !isTempFileName(entry.Name(), prefix) {
			continue
		}

		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) < staleTempFileAge {
			continue
		}

		removeOrphanedTempFile(root, dir, entry.Name(), now)
	}
}

func readTempDir(root *os.Root, dir string) ([]os.DirEntry, error) {
	if root == nil {
		return os.ReadDir(dir)
	}
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// removeOrphanedTempFile locks name before removing it. Temporary files are
// locked for the lifetime of the PendingFile, so failing to acquire the lock
// means that another process is still using the file.
func removeOrphanedTempFile(root *os.Root, dir, name string, now time.Time) {
	var f *os.File
	var err error
	if root == nil {
		f, err = os.Open(filepath.Join(dir, name))
	} else {
		f, err = root.Open(name)
	}
	if err != nil {
		return
	}
	defer f.Close()

	if !tryLockTempFile(f) {
		return
	}

	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || now.Sub(opened.ModTime()) < staleTempFileAge {
		return
	}

	var current os.FileInfo
	if root == nil {
		current, err = os.Lstat(filepath.Join(dir, name))
	} else {
		current, err = root.Lstat(name)
	}
	if err != nil || !os.SameFile(opened, current) {
		return
	}

	if root == nil {
		_ = os.Remove(filepath.Join(dir, name))
	} else {
		_ = root.Remove(name)
	}
}

func isTempFileName(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) || len(name) == len(prefix) {
		return false
	}
	suffix := name[len(prefix):]
	return isRandomSuffix(suffix)
}

func isRandomSuffix(suffix string) bool {
	if strings.HasPrefix(suffix, "-") {
		suffix = suffix[1:]
	}
	if suffix == "" {
		return false
	}
	_, err := strconv.ParseUint(suffix, 10, 64)
	return err == nil
}
