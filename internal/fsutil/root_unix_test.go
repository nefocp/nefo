//go:build unix

package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// site makes a site folder with public/ and a folder outside it that a
// site's user would like the panel to touch.
func site(t *testing.T) (dir, outside string) {
	t.Helper()
	base := t.TempDir()
	dir, outside = filepath.Join(base, "site"), filepath.Join(base, "etc")
	put(t, filepath.Join(dir, "public", "index.php"), "<?php")
	put(t, filepath.Join(outside, "shadow"), "secret")
	if err := os.Chmod(filepath.Join(outside, "shadow"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, outside
}

func swapForLink(t *testing.T, name, target string) {
	t.Helper()
	if err := os.RemoveAll(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRootInRefusesLinks(t *testing.T) {
	dir, outside := site(t)
	r, err := OpenRootIn(dir, "public")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stat("index.php"); err != nil {
		t.Fatal(err)
	}
	r.Close()
	put(t, filepath.Join(dir, "other", "x"), "x")
	for _, target := range []string{outside, filepath.Join(dir, "other"), "other"} {
		swapForLink(t, filepath.Join(dir, "public"), target)
		if r, err := OpenRootIn(dir, "public"); !errors.Is(err, ErrLink) {
			if r != nil {
				r.Close()
			}
			t.Errorf("public -> %s: %v", target, err)
		}
	}
	// A link further down the path, too.
	os.Remove(filepath.Join(dir, "public"))
	os.MkdirAll(filepath.Join(dir, "public"), 0o755)
	os.Symlink(outside, filepath.Join(dir, "public", "sites"))
	if _, err := OpenRootIn(dir, "public/sites"); !errors.Is(err, ErrLink) {
		t.Errorf("public/sites -> outside: %v", err)
	}
	if _, err := OpenRootIn(dir, "../etc"); err == nil {
		t.Error("climbed out with ..")
	}
	if _, err := ReadFileIn(dir, "public/sites/shadow", 100); !errors.Is(err, ErrLink) {
		t.Errorf("ReadFileIn through a link: %v", err)
	}
}

func TestReadRegularRefusesSpecialFiles(t *testing.T) {
	dir, outside := site(t)
	r, err := os.OpenRoot(filepath.Join(dir, "public"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if b, err := ReadRegular(r, "index.php", 100); err != nil || string(b) != "<?php" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := ReadRegular(r, "index.php", 3); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limit: %v", err)
	}
	pub := filepath.Join(dir, "public")
	if err := syscall.Mkfifo(filepath.Join(pub, "fifo.php"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Symlink(filepath.Join(outside, "shadow"), filepath.Join(pub, "out.php"))
	os.Symlink("index.php", filepath.Join(pub, "in.php"))
	os.Symlink("/dev/zero", filepath.Join(pub, "zero.php"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := ReadRegular(r, "fifo.php", 100); !errors.Is(err, ErrNotRegular) {
			t.Errorf("FIFO: %v", err)
		}
		for _, n := range []string{"out.php", "in.php", "zero.php"} {
			if _, err := ReadRegular(r, n, 100); !errors.Is(err, ErrLink) {
				t.Errorf("%s: %v", n, err)
			}
		}
		if _, err := ReadRegular(r, ".", 100); !errors.Is(err, ErrNotRegular) {
			t.Errorf("folder: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
}

func TestWriteOwnedReplacesLinks(t *testing.T) {
	dir, outside := site(t)
	pub := filepath.Join(dir, "public")
	os.Symlink(filepath.Join(outside, "shadow"), filepath.Join(pub, "config.php"))
	r, _ := os.OpenRoot(pub)
	defer r.Close()
	if err := WriteOwned(r, "config.php", []byte("new"), 0o640, -1, -1); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "shadow")); string(b) != "secret" {
		t.Fatalf("wrote through the link: %q", b)
	}
	fi, err := os.Lstat(filepath.Join(pub, "config.php"))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o640 {
		t.Fatalf("%v %v", fi, err)
	}
	if entries, _ := os.ReadDir(pub); len(entries) != 2 {
		t.Errorf("temporary file left: %v", entries)
	}
}

func TestMkdirOwnedRefusesLinks(t *testing.T) {
	dir, outside := site(t)
	os.Chmod(outside, 0o700)
	os.Symlink(outside, filepath.Join(dir, "data"))
	r, _ := os.OpenRoot(dir)
	defer r.Close()
	if err := MkdirOwned(r, "data", 0o750, -1, -1); !errors.Is(err, ErrLink) {
		t.Fatalf("a link: %v", err)
	}
	if fi, _ := os.Stat(outside); fi.Mode().Perm() != 0o700 {
		t.Fatalf("the link's target changed: %v", fi.Mode())
	}
	if err := MkdirOwned(r, "new", 0o750, -1, -1); err != nil {
		t.Fatal(err)
	}
	if err := MkdirOwned(r, "new", 0o711, -1, -1); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "new")); !fi.IsDir() || fi.Mode().Perm() != 0o711 {
		t.Fatalf("%v", fi.Mode())
	}
}

func TestWalkFollowsNoLink(t *testing.T) {
	dir, outside := site(t)
	pub := filepath.Join(dir, "public")
	put(t, filepath.Join(pub, "a", "b.php"), "b")
	put(t, filepath.Join(pub, "own", "c.php"), "c")
	os.Symlink(outside, filepath.Join(pub, "etc"))
	os.Symlink("own", filepath.Join(pub, "inside"))
	syscall.Mkfifo(filepath.Join(pub, "a", "fifo"), 0o644)
	r, _ := os.OpenRoot(pub)
	defer r.Close()
	var seen, post []string
	err := Walk(r, ".", func(p string, fi fs.FileInfo) error {
		seen = append(seen, p)
		return nil
	}, func(p string, fi fs.FileInfo) error {
		post = append(post, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".", "a", "a/b.php", "a/fifo", "etc", "index.php", "inside", "own", "own/c.php"}
	if !slices.Equal(seen, want) {
		t.Errorf("seen %q, want %q", seen, want)
	}
	if !slices.Equal(post, []string{"a", "own", "."}) {
		t.Errorf("post %q", post)
	}
	// SkipDir on a folder and on a file.
	seen = nil
	Walk(r, ".", func(p string, fi fs.FileInfo) error {
		seen = append(seen, p)
		if p == "a" {
			return fs.SkipDir
		}
		if p == "index.php" {
			return fs.SkipDir // the rest of "."
		}
		return nil
	}, nil)
	if !slices.Equal(seen, []string{".", "a", "etc", "index.php"}) {
		t.Errorf("skip: %q", seen)
	}
	// A folder swapped for a link to another folder is not read.
	var got []string
	err = Walk(r, ".", func(p string, fi fs.FileInfo) error {
		got = append(got, p)
		if p == "a" {
			os.Rename(filepath.Join(pub, "a"), filepath.Join(pub, "a.old"))
			os.Symlink(outside, filepath.Join(pub, "a"))
		}
		return nil
	}, nil)
	if err != nil || slices.Contains(got, "a/shadow") || slices.Contains(got, "a/b.php") {
		t.Errorf("read a swapped folder: %q %v", got, err)
	}
}

// A copy for another user leaves out what that user cannot reach: files in
// a folder it cannot enter, even when the files themselves are readable.
func TestCopyTreeChecksFolderTraversal(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	put(t, filepath.Join(src, "open", "a.txt"), "a")
	put(t, filepath.Join(src, "closed", "inner", "b.txt"), "b")
	if err := os.Chmod(filepath.Join(src, "closed"), 0o700); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(src, "closed"), 0o755)
	st, err := copyPaths(t, src, dst, CopyOptions{UID: -1, SrcUID: os.Getuid() + 54321})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "open", "a.txt")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "closed", "inner", "b.txt")); err == nil {
		t.Error("copied a file from a folder the source user cannot enter")
	}
	if !slices.Contains(st.Skipped, "closed") {
		t.Errorf("skipped %q", st.Skipped)
	}
	// Its owner reaches it.
	dst2 := t.TempDir()
	if _, err := copyPaths(t, src, dst2, CopyOptions{UID: -1, SrcUID: os.Getuid()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst2, "closed", "inner", "b.txt")); err != nil {
		t.Error(err)
	}
}

// A destination folder swapped for a link is not written through.
func TestCopyTreeDestinationLink(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	outside := t.TempDir()
	put(t, filepath.Join(src, "wp-content", "x.php"), "x")
	os.Symlink(outside, filepath.Join(dst, "wp-content"))
	if _, err := copyPaths(t, src, dst, CopyOptions{UID: -1, SrcUID: -1, Mirror: true}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote through a link: %v", entries)
	}
}
