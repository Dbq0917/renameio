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
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSymlink(t *testing.T) {
	d := t.TempDir()

	want := []byte("Hello World")
	if err := os.WriteFile(filepath.Join(d, "hello.txt"), want, 0644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := Symlink("hello.txt", filepath.Join(d, "hi.txt")); err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Join(d, "hi.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("unexpected content: got %q, want %q", string(got), string(want))
		}
	}
}

func TestSymlinkRoot(t *testing.T) {
	tmp := t.TempDir()
	root, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	want := []byte("Hello World")
	if err := root.WriteFile("hello.txt", want, 0644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := SymlinkRoot(root, "hello.txt", "hi.txt"); err != nil {
			t.Fatal(err)
		}

		got, err := root.ReadFile("hi.txt")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("unexpected content: got %q, want %q", string(got), string(want))
		}
	}
}

func TestWriteFileFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	const (
		oldContent = "old"
		newContent = "new"
	)

	for _, version := range []string{"v1", "v2"} {
		if err := os.Mkdir(filepath.Join(dir, version), 0755); err != nil {
			t.Fatal(err)
		}
	}
	v1Target := filepath.Join(dir, "v1", "config")
	if err := os.WriteFile(v1Target, []byte(oldContent), 0644); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "config")
	if err := os.Symlink(filepath.Join("v1", "config"), link); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile(link, []byte(newContent), 0600); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%q was replaced with a regular file", link)
	}
	got, err := os.ReadFile(v1Target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != newContent {
		t.Fatalf("target content = %q, want %q", got, newContent)
	}
	targetInfo, err := os.Stat(v1Target)
	if err != nil {
		t.Fatal(err)
	}
	if perm := targetInfo.Mode() & os.ModePerm; perm != 0644 {
		t.Fatalf("symlink target permissions = %04o, want 0644", perm)
	}

	v2Target := filepath.Join(dir, "v2", "config")
	if err := os.WriteFile(v2Target, []byte(oldContent), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("v2", "config"), link); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(link, []byte(newContent), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(v1Target); err != nil {
		t.Fatal(err)
	} else if string(got) != newContent {
		t.Fatalf("v1 target content = %q, want %q", got, newContent)
	}
	if got, err := os.ReadFile(v2Target); err != nil {
		t.Fatal(err)
	} else if string(got) != newContent {
		t.Fatalf("v2 target content = %q, want %q", got, newContent)
	}
}

func TestWriteFileFollowsSymlinkChain(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink("middle", filepath.Join(dir, "first")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "middle")); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile(filepath.Join(dir, "first"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "middle"} {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%q was replaced with a regular file", name)
		}
	}
	if got, err := os.ReadFile(target); err != nil {
		t.Fatal(err)
	} else if string(got) != "new" {
		t.Fatalf("target content = %q, want %q", got, "new")
	}
}

func TestWriteFileFollowsSymlinkBelowSymlinkedDirectory(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(real, "config")
	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "config"), filepath.Join(real, "sub", "link")); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "alias", "sub", "link")
	if err := WriteFile(link, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%q was replaced with a regular file", link)
	}
	if got, err := os.ReadFile(target); err != nil {
		t.Fatal(err)
	} else if string(got) != "new" {
		t.Fatalf("target content = %q, want %q", got, "new")
	}
	if _, err := os.Stat(filepath.Join(dir, "config")); !os.IsNotExist(err) {
		t.Fatalf("relative symlink target was resolved against the wrong directory: %v", err)
	}
}

func TestPendingFileSymlinkTempDir(t *testing.T) {
	linkDir := t.TempDir()
	targetDir := filepath.Join(t.TempDir(), "versions", "v1")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targetDir, "config")
	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "config")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	pf, err := NewPendingFile(link, WithTempDir(linkDir))
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Cleanup()
	if got, want := filepath.Dir(pf.Name()), targetDir; got != want {
		t.Fatalf("temporary file directory = %q, want %q", got, want)
	}
}

func TestWriteFileFollowsDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}

	const wantPerm os.FileMode = 0o640
	if err := WriteFile(link, []byte("new"), wantPerm, IgnoreUmask()); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%q was replaced with a regular file", link)
	}
	got, err := os.ReadFile(link)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new" {
		t.Fatalf("content = %q, want %q", got, "new")
	}
	fi, err = os.Stat(filepath.Join(dir, "target"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode() & os.ModePerm; perm != wantPerm {
		t.Fatalf("target permissions = %04o, want %04o", perm, wantPerm)
	}
}

func TestWriteFileSymlinkLoop(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("b", filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile(filepath.Join(dir, "a"), []byte("new"), 0644); err == nil {
		t.Fatal("WriteFile() unexpectedly succeeded")
	}
}

func TestWriteFileFollowsSymlinkRoot(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "versions", "v1"), 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tmp, "versions", "v1", "config")
	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Symlink(filepath.Join("versions", "v1", "config"), "config"); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile("config", []byte("new"), 0600, WithRoot(root)); err != nil {
		t.Fatal(err)
	}
	fi, err := root.Lstat("config")
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced with a regular file")
	}
	if got, err := root.ReadFile("config"); err != nil {
		t.Fatal(err)
	} else if string(got) != "new" {
		t.Fatalf("content = %q, want %q", got, "new")
	}
	fi, err = root.Stat("config")
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode() & os.ModePerm; perm != 0644 {
		t.Fatalf("target permissions = %04o, want 0644", perm)
	}
}

func TestWriteFileSymlinkEscapesRoot(t *testing.T) {
	tmp := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	relative, err := filepath.Rel(tmp, outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(relative, "escape"); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile("escape", []byte("new"), 0644, WithRoot(root)); err == nil {
		t.Fatal("WriteFile() unexpectedly succeeded")
	}
	if got, err := os.ReadFile(outside); err != nil {
		t.Fatal(err)
	} else if string(got) != "outside" {
		t.Fatalf("outside file content = %q, want %q", got, "outside")
	}
	if fi, err := root.Lstat("escape"); err != nil {
		t.Fatal(err)
	} else if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("escaping symlink was replaced with a regular file")
	}

	if err := root.Symlink(outside, "absolute"); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile("absolute", []byte("new"), 0644, WithRoot(root)); err == nil {
		t.Fatal("WriteFile() unexpectedly followed an absolute symlink")
	}
}
