//go:build !windows

package renameio

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func resetTempFileCleanup() {
	tempFileCleanupMu.Lock()
	defer tempFileCleanupMu.Unlock()
	tempFileCleanupLast = make(map[tempFileCleanupKey]time.Time)
}

func makeStale(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-2 * staleTempFileAge)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupStaleTempFiles(t *testing.T) {
	resetTempFileCleanup()

	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	stale := []string{
		filepath.Join(dir, ".target123"),
		filepath.Join(dir, ".target-456"),
	}
	recent := filepath.Join(dir, ".target789")
	unrelated := filepath.Join(dir, ".other123")
	notTemp := filepath.Join(dir, ".target-not-a-tempfile")

	for _, path := range append(stale, recent, unrelated, notTemp) {
		if err := os.WriteFile(path, []byte("temporary"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range stale {
		makeStale(t, path)
	}
	makeStale(t, unrelated)

	if err := WriteFile(target, []byte("target"), 0600, WithTempDir(dir)); err != nil {
		t.Fatal(err)
	}

	for _, path := range stale {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stale temporary file %q was not removed: %v", path, err)
		}
	}
	for _, path := range []string{recent, unrelated, notTemp} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("file %q should have been preserved: %v", path, err)
		}
	}
}

func TestCleanupDoesNotRemoveLockedTempFile(t *testing.T) {
	resetTempFileCleanup()

	dir := t.TempDir()
	active, err := openTempFile(dir, ".target", 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	makeStale(t, active.Name())

	cleanupOrphanedTempFiles(nil, dir, ".target", time.Now())
	if _, err := os.Stat(active.Name()); err != nil {
		t.Fatalf("locked temporary file was removed: %v", err)
	}

	if err := active.Close(); err != nil {
		t.Fatal(err)
	}
	makeStale(t, active.Name())
	resetTempFileCleanup()
	cleanupOrphanedTempFiles(nil, dir, ".target", time.Now())
	if _, err := os.Stat(active.Name()); !os.IsNotExist(err) {
		t.Fatalf("unlocked temporary file was not removed: %v", err)
	}
}

func TestCleanupIsThrottledPerDirectory(t *testing.T) {
	resetTempFileCleanup()

	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := WriteFile(target, []byte("first"), 0600, WithTempDir(dir)); err != nil {
		t.Fatal(err)
	}

	stale := filepath.Join(dir, ".target123")
	if err := os.WriteFile(stale, []byte("temporary"), 0600); err != nil {
		t.Fatal(err)
	}
	makeStale(t, stale)

	if err := WriteFile(target, []byte("second"), 0600, WithTempDir(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("cleanup scanned the directory again before the interval elapsed: %v", err)
	}

	resetTempFileCleanup()
	if err := WriteFile(target, []byte("third"), 0600, WithTempDir(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale temporary file was not removed after the interval: %v", err)
	}
}

func TestCleanupRoot(t *testing.T) {
	resetTempFileCleanup()

	tmp := t.TempDir()
	root, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	const stale = ".target123"
	if err := root.WriteFile(stale, []byte("temporary"), 0600); err != nil {
		t.Fatal(err)
	}
	makeStale(t, filepath.Join(tmp, stale))

	if err := WriteFile("target", []byte("target"), 0600, WithRoot(root)); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale temporary file was not removed through root: %v", err)
	}
}

func TestIsTempFileName(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		want         bool
	}{
		{name: ".target123", prefix: ".target", want: true},
		{name: ".target-123", prefix: ".target", want: true},
		{name: ".target0", prefix: ".target", want: true},
		{name: ".target", prefix: ".target", want: false},
		{name: ".target-", prefix: ".target", want: false},
		{name: ".targetabc", prefix: ".target", want: false},
		{name: ".other123", prefix: ".target", want: false},
	} {
		if got := isTempFileName(tc.name, tc.prefix); got != tc.want {
			t.Errorf("isTempFileName(%q, %q) = %v, want %v", tc.name, tc.prefix, got, tc.want)
		}
	}
}

func TestCleanupDoesNotRemoveTempFileLockedByAnotherProcess(t *testing.T) {
	if os.Getenv("RENAMEIO_CLEANUP_HELPER") == "1" {
		dir := os.Getenv("RENAMEIO_CLEANUP_DIR")
		f, err := openTempFile(dir, ".target", 0600)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(f.Name())
		select {}
	}

	resetTempFileCleanup()
	dir := t.TempDir()

	cmd := exec.Command(os.Args[0], "-test.run=^TestCleanupDoesNotRemoveTempFileLockedByAnotherProcess$")
	cmd.Env = append(os.Environ(),
		"RENAMEIO_CLEANUP_HELPER=1",
		"RENAMEIO_CLEANUP_DIR="+dir,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("reading temporary file name from helper: %v", err)
	}
	name := line[:len(line)-1]
	makeStale(t, name)

	cleanupOrphanedTempFiles(nil, dir, ".target", time.Now())
	if _, err := os.Stat(name); err != nil {
		t.Fatalf("temporary file locked by another process was removed: %v", err)
	}
}
