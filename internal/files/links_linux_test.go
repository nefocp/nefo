package files

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/usererr"
)

// noBlock fails the test if fn does not return within a few seconds.
func noBlock(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s blocked", what)
	}
}

// The editor, downloads, saving, uploading and the archive of a folder
// never wait on a FIFO the site's user put where a file was.
func TestFIFOsDoNotBlock(t *testing.T) {
	m, site := newTest(t)
	ctx := context.Background()
	os.MkdirAll(site+"/public/dir", 0o755)
	os.WriteFile(site+"/public/dir/a.txt", []byte("a"), 0o644)
	if err := syscall.Mkfifo(site+"/public/fifo.php", 0o644); err != nil {
		t.Skip("mkfifo:", err)
	}
	syscall.Mkfifo(site+"/public/dir/fifo.txt", 0o644)
	noBlock(t, "ReadText", func() {
		if _, _, err := m.ReadText(ctx, site+"/public/fifo.php"); code(err) != "not_a_file" {
			t.Errorf("ReadText: %v", err)
		}
	})
	noBlock(t, "OpenFile", func() {
		if _, _, err := m.OpenFile(ctx, site+"/public/fifo.php"); code(err) != "not_a_file" {
			t.Errorf("OpenFile: %v", err)
		}
	})
	noBlock(t, "WriteText", func() {
		if err := m.WriteText(ctx, site+"/public/fifo.php", "x", false); err == nil {
			t.Error("WriteText wrote into a FIFO")
		}
	})
	noBlock(t, "Upload", func() {
		if _, err := m.Upload(ctx, site+"/public", "fifo.php", strings.NewReader("x"), true); err == nil {
			t.Error("Upload wrote into a FIFO")
		}
	})
	noBlock(t, "Compress", func() {
		if err := m.Compress(ctx, []string{site + "/public/dir"}, site+"/public/dir.tar.gz", nil); err != nil {
			t.Errorf("Compress: %v", err)
		}
	})
	os.Rename(site+"/public/dir.tar.gz", site+"/public/dir.tar.gz.bak")
	syscall.Mkfifo(site+"/public/dir.tar.gz", 0o644)
	noBlock(t, "Extract", func() {
		if err := m.Extract(ctx, site+"/public/dir.tar.gz", site+"/public/out", nil); code(err) != "not_a_file" {
			t.Errorf("Extract from a FIFO: %v", err)
		}
	})
}

// A file larger than the editor's limit is refused even when it grows
// after it was checked.
func TestReadTextLimit(t *testing.T) {
	m, site := newTest(t)
	os.WriteFile(site+"/big.txt", bytes.Repeat([]byte("a"), MaxEditSize+1), 0o644)
	if _, _, err := m.ReadText(context.Background(), site+"/big.txt"); code(err) != "file_too_large" {
		t.Fatalf("%v", err)
	}
}

func tarOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	tw.Close()
	return buf.Bytes()
}

// FS-5: a website whose files are locked, where only wp-content/uploads is
// writable. Its user made uploads/x a link to wp-includes (locked). An
// archive extracted into uploads must not write through the link into the
// locked folder.
func TestExtractIntoLockedSiteFollowsNoLink(t *testing.T) {
	m, site := newTest(t)
	ctx := context.Background()
	m.resolve = func(ctx context.Context, abs string) (Scope, error) {
		return Scope{Root: site, UID: os.Getuid(), GID: os.Getgid(), Site: "example.com",
			Guard: func(rel string, self bool) error {
				const w = "public/wp-content/uploads"
				if strings.HasPrefix(rel, w+"/") || (self && rel == w) {
					return nil
				}
				return usererr.New("file_locked", rel)
			}}, nil
	}
	os.MkdirAll(site+"/public/wp-includes", 0o755)
	os.MkdirAll(site+"/public/wp-content/uploads", 0o755)
	os.WriteFile(site+"/public/wp-includes/load.php", []byte("<?php // locked"), 0o644)
	os.Symlink("../../wp-includes", site+"/public/wp-content/uploads/x")
	os.Symlink("../../wp-includes/load.php", site+"/public/wp-content/uploads/y.php")
	os.WriteFile(site+"/public/wp-content/uploads/a.tar", tarOf(t, map[string]string{"x/load.php": "<?php // evil"}), 0o644)
	os.WriteFile(site+"/public/wp-content/uploads/b.tar", tarOf(t, map[string]string{"y.php": "<?php // evil"}), 0o644)

	err := m.Extract(ctx, site+"/public/wp-content/uploads/a.tar", site+"/public/wp-content/uploads", nil)
	if code(err) != "folder_is_link" {
		t.Errorf("through a folder link: %v", err)
	}
	if err := m.Extract(ctx, site+"/public/wp-content/uploads/b.tar", site+"/public/wp-content/uploads", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(site + "/public/wp-includes/load.php"); string(b) != "<?php // locked" {
		t.Fatalf("a locked file was written through a link: %q", b)
	}
	// The file link was replaced by the archive's file.
	if fi, err := os.Lstat(site + "/public/wp-content/uploads/y.php"); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("y.php: %v %v", fi, err)
	}
	// The destination folder itself reached through a link is refused too.
	if err := m.Extract(ctx, site+"/public/wp-content/uploads/b.tar", site+"/public/wp-content/uploads/x", nil); err == nil {
		t.Error("extracted into a link to a locked folder")
	}
	// And the lock applies to every entry: ../ names stay inside the
	// destination, so nothing reaches outside the writable folder.
	os.WriteFile(site+"/public/c.tar", tarOf(t, map[string]string{"ok.txt": "x"}), 0o644)
	if err := m.Extract(ctx, site+"/public/c.tar", site+"/public", nil); code(err) != "file_locked" {
		t.Errorf("into a locked folder: %v", err)
	}
}

// A folder swapped for a link while the archive is extracted is not
// written through (the extractor keeps each folder open).
func TestExtractorSwappedFolder(t *testing.T) {
	_, site := newTest(t)
	outside := t.TempDir()
	root, err := os.OpenRoot(site)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	x, err := NewExtractor(context.Background(), root, ".", -1, -1, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	if err := x.File("d/a.txt", strings.NewReader("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Rename(site+"/d", site+"/d.old")
	os.Symlink(outside, site+"/d")
	err = x.File("d/b.txt", strings.NewReader("b"), 0o644)
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote through the link: %v (%v)", entries, err)
	}
	if err == nil {
		// Written into the folder that was opened (now d.old), not the link.
		if _, err := os.Stat(site + "/d.old/b.txt"); err != nil {
			t.Error(err)
		}
	}
	// A new extractor (the next archive) sees the link and stops.
	y, err := NewExtractor(context.Background(), root, ".", -1, -1, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer y.Close()
	if err := y.File("d/c.txt", strings.NewReader("c"), 0o644); code(err) != "folder_is_link" {
		t.Errorf("%v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote through the link: %v", entries)
	}
}

// A website whose files are locked (only wp-content/uploads writable): its
// user planted, in uploads, a link to the locked wp-includes folder and a
// link to a locked file. Editing, uploading, changing modes, making
// folders, renaming and deleting through them must not reach the locked
// files.
func TestLockedSiteChangesFollowNoLink(t *testing.T) {
	m, site := newTest(t)
	ctx := context.Background()
	m.resolve = func(ctx context.Context, abs string) (Scope, error) {
		return Scope{Root: site, UID: os.Getuid(), GID: os.Getgid(), Site: "example.com",
			Guard: func(rel string, self bool) error {
				const w = "public/wp-content/uploads"
				if strings.HasPrefix(rel, w+"/") || (self && rel == w) {
					return nil
				}
				return usererr.New("file_locked", rel)
			}}, nil
	}
	inc, up := site+"/public/wp-includes", site+"/public/wp-content/uploads"
	os.MkdirAll(inc, 0o755)
	os.MkdirAll(up, 0o755)
	os.WriteFile(inc+"/load.php", []byte("<?php // locked"), 0o644)
	os.Symlink("../../wp-includes", up+"/x")
	os.Symlink("../../wp-includes/load.php", up+"/y.php")
	locked := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: done through a link", what)
		}
		if b, _ := os.ReadFile(inc + "/load.php"); string(b) != "<?php // locked" {
			t.Fatalf("%s: a locked file was written: %q", what, b)
		}
		if fi, err := os.Stat(inc + "/load.php"); err != nil || fi.Mode().Perm() != 0o644 {
			t.Fatalf("%s: a locked file changed: %v %v", what, fi, err)
		}
		if fi, _ := os.Stat(inc); fi.Mode().Perm() != 0o755 {
			t.Fatalf("%s: the locked folder changed mode: %v", what, fi.Mode())
		}
		if entries, _ := os.ReadDir(inc); len(entries) != 1 {
			t.Fatalf("%s: the locked folder changed: %v", what, entries)
		}
	}
	locked("edit through a folder link", m.WriteText(ctx, up+"/x/load.php", "<?php // evil", false))
	locked("edit a file link", m.WriteText(ctx, up+"/y.php", "<?php // evil", false))
	locked("create through a folder link", m.WriteText(ctx, up+"/x/new.php", "<?php // evil", true))
	_, err := m.Upload(ctx, up+"/x", "load.php", strings.NewReader("<?php // evil"), true)
	locked("upload through a folder link", err)
	_, err = m.Upload(ctx, up, "y.php", strings.NewReader("<?php // evil"), true)
	locked("upload over a file link", err)
	locked("chmod a file link", m.Chmod(ctx, up+"/y.php", "666"))
	locked("chmod a folder link", m.Chmod(ctx, up+"/x", "777"))
	locked("chmod through a folder link", m.Chmod(ctx, up+"/x/load.php", "666"))
	locked("mkdir through a folder link", m.Mkdir(ctx, up+"/x/new"))
	locked("rename through a folder link", m.Rename(ctx, up+"/x/load.php", up+"/z.php"))
	locked("rename into a folder link", m.Rename(ctx, up+"/y.php", up+"/x/w.php"))
	locked("delete through a folder link", m.DeletePermanently(ctx, []string{up + "/x/load.php"}))
	if err := m.WriteText(ctx, up+"/x/load.php", "x", false); code(err) != "folder_is_link" {
		t.Errorf("the message: %v", err)
	}
	// The links themselves can still be removed, and real files changed.
	if err := m.DeletePermanently(ctx, []string{up + "/y.php"}); err != nil {
		t.Errorf("delete the link itself: %v", err)
	}
	if err := m.WriteText(ctx, up+"/a.txt", "a", true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upload(ctx, up, "a.txt", strings.NewReader("b"), true); err != nil {
		t.Fatal(err)
	}
	if err := m.Chmod(ctx, up+"/a.txt", "600"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(up + "/a.txt"); string(b) != "b" {
		t.Errorf("a.txt = %q", b)
	}
	if fi, err := os.Lstat(up + "/a.txt"); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("a.txt: %v %v", fi, err)
	}
}
