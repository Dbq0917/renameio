// Copyright 2018 Google Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !windows

package renameio

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Default permissions for created files
const defaultPerm os.FileMode = 0o600

// maxSymlinkDepth is the maximum number of symbolic links followed while
// resolving a destination path.
const maxSymlinkDepth = 255

var errTooManySymlinks = errors.New("too many levels of symbolic links")

// nextrandom is a function generating a random number.
var nextrandom = rand.Int64

// openTempFile creates a randomly named file and returns an open handle. It is
// similar to os.CreateTemp except that the directory must be given, the file
// permissions can be controlled and patterns in the name are not supported.
// The name is always suffixed with a random number.
func openTempFile(dir, name string, perm os.FileMode) (*os.File, error) {
	prefix := filepath.Join(dir, name)

	for attempt := 0; ; {
		// Generate a reasonably random name which is unlikely to already
		// exist. O_EXCL ensures that existing files generate an error.
		name := prefix + strconv.FormatInt(nextrandom(), 10)

		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if !os.IsExist(err) {
			return f, err
		}

		if attempt++; attempt > 10000 {
			return nil, &os.PathError{
				Op:   "tempfile",
				Path: name,
				Err:  os.ErrExist,
			}
		}
	}
}

// openTempFileRoot creates a randomly named file in root and returns an open
// handle. It is similar to os.CreateTemp except that the directory must be
// given, the file permissions can be controlled and patterns in the name are
// not supported.  The name is always suffixed with a random number.
func openTempFileRoot(root *os.Root, name string, perm os.FileMode) (string, *os.File, error) {
	prefix := name

	for attempt := 0; ; {
		// Generate a reasonably random name which is unlikely to already
		// exist. O_EXCL ensures that existing files generate an error.
		name := prefix + strconv.FormatInt(nextrandom(), 10)

		f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if !os.IsExist(err) {
			return name, f, err
		}

		if attempt++; attempt > 10000 {
			return "", nil, &os.PathError{
				Op:   "tempfile",
				Path: name,
				Err:  os.ErrExist,
			}
		}
	}
}

// TempDir checks whether os.TempDir() can be used as a temporary directory for
// later atomically replacing files within dest. If no (os.TempDir() resides on
// a different mount point), dest is returned.
//
// Note that the returned value ceases to be valid once either os.TempDir()
// changes (e.g. on Linux, once the TMPDIR environment variable changes) or the
// file system is unmounted.
func TempDir(dest string) string {
	return tempDir("", filepath.Join(dest, "renameio-TempDir"))
}

func tempDir(dir, dest string) string {
	if dir != "" {
		return dir // caller-specified directory always wins
	}

	// Chose the destination directory as temporary directory so that we
	// definitely can rename the file, for which both temporary and destination
	// file need to point to the same mount point.
	fallback := filepath.Dir(dest)

	// The user might have overridden the os.TempDir() return value by setting
	// the TMPDIR environment variable.
	tmpdir := os.TempDir()

	testsrc, err := os.CreateTemp(tmpdir, "."+filepath.Base(dest))
	if err != nil {
		return fallback
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(testsrc.Name())
		}
	}()
	testsrc.Close()

	testdest, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest))
	if err != nil {
		return fallback
	}
	defer os.Remove(testdest.Name())
	testdest.Close()

	if err := os.Rename(testsrc.Name(), testdest.Name()); err != nil {
		return fallback
	}
	cleanup = false // testsrc no longer exists
	return tmpdir
}

// resolveDestination follows symbolic links starting at path and returns the
// final path which a rename would need to replace. Unlike filepath.EvalSymlinks,
// it also resolves dangling symbolic links: the returned path may not exist yet.
func resolveDestination(path string, root *os.Root) (string, bool, error) {
	var lstat func(string) (os.FileInfo, error)
	var readlink func(string) (string, error)
	if root != nil {
		lstat = root.Lstat
		readlink = root.Readlink
	} else {
		lstat = os.Lstat
		readlink = os.Readlink
	}

	resolved, pending := splitPath(path)
	followed := false
	for links := 0; len(pending) > 0; {
		component := pending[0]
		pending = pending[1:]
		switch component {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Join(resolved, component)
			continue
		}

		next := filepath.Join(resolved, component)
		fi, err := lstat(next)
		if err != nil {
			if !os.IsNotExist(err) {
				return "", false, err
			}
			for _, remaining := range pending {
				next = filepath.Join(next, remaining)
			}
			return next, followed, nil
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}

		if links++; links > maxSymlinkDepth {
			return "", false, &os.PathError{
				Op:   "readlink",
				Path: next,
				Err:  errTooManySymlinks,
			}
		}
		followed = true
		target, err := readlink(next)
		if err != nil {
			return "", false, err
		}
		if root != nil && filepath.IsAbs(target) {
			return "", false, &os.PathError{
				Op:   "readlink",
				Path: next,
				Err:  errors.New("symbolic link target escapes root"),
			}
		}

		var targetPath string
		if filepath.IsAbs(target) {
			targetPath = target
		} else {
			targetPath = filepath.Join(filepath.Dir(next), target)
		}
		base, targetComponents := splitPath(targetPath)
		resolved = base
		pending = append(targetComponents, pending...)
	}
	return resolved, followed, nil
}

// splitPath returns the base directory and the components of path. The
// components are resolved one at a time so that a symlink's relative target is
// interpreted relative to the symlink's real parent directory.
func splitPath(path string) (string, []string) {
	base := "."
	if filepath.IsAbs(path) {
		base = string(filepath.Separator)
		path = strings.TrimPrefix(path, base)
	}
	return base, strings.Split(path, string(filepath.Separator))
}

// PendingFile is a pending temporary file, waiting to replace the destination
// path in a call to CloseAtomicallyReplace.
type PendingFile struct {
	*os.File

	path           string
	done           bool
	closed         bool
	replaceOnClose bool
	root           *os.Root
	tmpname        string
}

// Cleanup is a no-op if CloseAtomicallyReplace succeeded, and otherwise closes
// and removes the temporary file.
//
// This method is not safe for concurrent use by multiple goroutines.
func (t *PendingFile) Cleanup() error {
	if t.done {
		return nil
	}
	// An error occurred. Close and remove the tempfile. Errors are returned for
	// reporting, there is nothing the caller can recover here.
	var closeErr error
	if !t.closed {
		closeErr = t.File.Close()
	}
	if t.root != nil {
		if err := t.root.Remove(t.tmpname); err != nil {
			return err
		}
	} else {
		if err := os.Remove(t.Name()); err != nil {
			return err
		}
	}
	t.done = true
	return closeErr
}

// CloseAtomicallyReplace closes the temporary file and atomically replaces
// the destination file with it, i.e., a concurrent open(2) call will either
// open the file previously located at the destination path (if any), or the
// just written file, but the file will always be present.
//
// This method is not safe for concurrent use by multiple goroutines.
func (t *PendingFile) CloseAtomicallyReplace() error {
	// Even on an ordered file system (e.g. ext4 with data=ordered) or file
	// systems with write barriers, we cannot skip the fsync(2) call as per
	// Theodore Ts'o (ext2/3/4 lead developer):
	//
	// > data=ordered only guarantees the avoidance of stale data (e.g., the previous
	// > contents of a data block showing up after a crash, where the previous data
	// > could be someone's love letters, medical records, etc.). Without the fsync(2)
	// > a zero-length file is a valid and possible outcome after the rename.
	if err := t.Sync(); err != nil {
		return err
	}
	t.closed = true
	if err := t.File.Close(); err != nil {
		return err
	}
	if t.root != nil {
		if err := t.root.Rename(t.tmpname, t.path); err != nil {
			return err
		}
	} else {
		if err := os.Rename(t.Name(), t.path); err != nil {
			return err
		}
	}
	t.done = true
	return nil
}

// Close closes the file. By default it just calls Close() on the underlying file. For PendingFiles created with
// WithReplaceOnClose it calls CloseAtomicallyReplace() instead.
func (t *PendingFile) Close() error {
	if t.replaceOnClose {
		return t.CloseAtomicallyReplace()
	}
	return t.File.Close()
}

// TempFile creates a temporary file destined to atomically creating or
// replacing the destination file at path.
//
// If dir is the empty string, TempDir(filepath.Base(path)) is used. If you are
// going to write a large number of files to the same file system, store the
// result of TempDir(filepath.Base(path)) and pass it instead of the empty
// string.
//
// The file's permissions will be 0600. You can change these by explicitly
// calling Chmod on the returned PendingFile.
func TempFile(dir, path string) (*PendingFile, error) {
	return NewPendingFile(path, WithTempDir(dir), WithStaticPermissions(defaultPerm))
}

type config struct {
	dir, path       string
	createPerm      os.FileMode
	attemptPermCopy bool
	ignoreUmask     bool
	chmod           *os.FileMode
	renameOnClose   bool
	root            *os.Root
}

// NewPendingFile creates a temporary file destined to atomically creating or
// replacing the destination file at path.
//
// TempDir(filepath.Base(path)) is used to store the temporary file. If you are
// going to write a large number of files to the same file system, use the
// result of TempDir(filepath.Base(path)) with the WithTempDir option.
//
// The file's permissions will be (0600 & ^umask). Use WithPermissions,
// IgnoreUmask, WithStaticPermissions and WithExistingPermissions to control
// them.
//
// If path is a symbolic link, the file it points to is replaced and the link
// is left intact. In that case the temporary file is created in the target's
// directory, ensuring that the rename stays within the same file system.
func NewPendingFile(path string, opts ...Option) (*PendingFile, error) {
	cfg := config{
		path:       path,
		createPerm: defaultPerm,
	}

	for _, o := range opts {
		o.apply(&cfg)
	}

	if cfg.ignoreUmask && cfg.chmod == nil {
		cfg.chmod = &cfg.createPerm
	}

	resolved, followed, err := resolveDestination(cfg.path, cfg.root)
	if err != nil {
		return nil, err
	}
	cfg.path = resolved

	if cfg.attemptPermCopy {
		var existing os.FileInfo
		var err error
		if cfg.root != nil {
			existing, err = cfg.root.Stat(cfg.path)
		} else {
			existing, err = os.Stat(cfg.path)
		}
		// Try to determine permissions from an existing file.
		if err == nil && existing.Mode().IsRegular() {
			perm := existing.Mode() & os.ModePerm
			cfg.chmod = &perm

			// Try to already create file with desired permissions; at worst
			// a chmod will be needed afterwards.
			cfg.createPerm = perm
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}

	var f *os.File
	var tmpname string
	prefix := "." + filepath.Base(cfg.path)
	if cfg.root != nil {
		tmpname, f, err = openTempFileRoot(cfg.root, filepath.Join(filepath.Dir(cfg.path), prefix), cfg.createPerm)
	} else {
		dir := cfg.dir
		if followed {
			// The temporary file must be on the same file system as the
			// resolved destination for the rename to stay atomic.
			dir = filepath.Dir(cfg.path)
		}
		f, err = openTempFile(tempDir(dir, cfg.path), prefix, cfg.createPerm)
	}
	if err != nil {
		return nil, err
	}

	if cfg.chmod != nil {
		if fi, err := f.Stat(); err != nil {
			return nil, err
		} else if fi.Mode()&os.ModePerm != *cfg.chmod {
			if err := f.Chmod(*cfg.chmod); err != nil {
				return nil, err
			}
		}
	}

	return &PendingFile{
		File:           f,
		path:           cfg.path,
		replaceOnClose: cfg.renameOnClose,
		root:           cfg.root,
		tmpname:        tmpname,
	}, nil
}

// Symlink wraps os.Symlink, replacing an existing symlink with the same name
// atomically (os.Symlink fails when newname already exists, at least on Linux).
func Symlink(oldname, newname string) error {
	// Fast path: if newname does not exist yet, we can skip the whole dance
	// below.
	if err := os.Symlink(oldname, newname); err == nil || !os.IsExist(err) {
		return err
	}

	// We need to use os.MkdirTemp, as we cannot overwrite a os.CreateTemp file,
	// and removing+symlinking creates a TOCTOU race.
	d, err := os.MkdirTemp(filepath.Dir(newname), "."+filepath.Base(newname))
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(d)
		}
	}()

	symlink := filepath.Join(d, "tmp.symlink")
	if err := os.Symlink(oldname, symlink); err != nil {
		return err
	}

	if err := os.Rename(symlink, newname); err != nil {
		return err
	}

	cleanup = false
	return os.RemoveAll(d)
}

// SymlinkRoot wraps os.Symlink, replacing an existing symlink with the same
// name atomically (os.Symlink fails when newname already exists, at least on
// Linux).
func SymlinkRoot(root *os.Root, oldname, newname string) error {
	// Fast path: if newname does not exist yet, we can skip the whole dance
	// below.
	if err := root.Symlink(oldname, newname); err == nil || !os.IsExist(err) {
		return err
	}

	// We need to use os.MkdirTemp, as we cannot overwrite a os.CreateTemp file,
	// and removing+symlinking creates a TOCTOU race.
	//
	// There is no os.Root-compatible os.MkdirTemp, so we use the path directly.
	d, err := os.MkdirTemp(root.Name(), "."+filepath.Base(newname))
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(d)
		}
	}()

	symlink := filepath.Join(filepath.Base(d), "tmp.symlink")
	if err := root.Symlink(oldname, symlink); err != nil {
		return err
	}

	if err := root.Rename(symlink, newname); err != nil {
		return err
	}

	cleanup = false
	return os.RemoveAll(d)
}
