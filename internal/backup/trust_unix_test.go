//go:build unix

package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// A file swapped for a FIFO between the listing and the open is left out
// at once: a backup (which holds the backup lock) never waits on it.
func TestOpenRegularFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644)
	os.Symlink("/etc/hostname", filepath.Join(dir, "outside"))
	os.Symlink("file", filepath.Join(dir, "inside"))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for name, want := range map[string]bool{"pipe": false, "outside": false, "missing": false, "file": true, "inside": true} {
			f, ok, err := openRegular(root, name)
			if ok != want || err != nil {
				t.Errorf("%s: ok %v, %v", name, ok, err)
			}
			if f != nil {
				f.Close()
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("opening a FIFO waited for a writer")
	}
}

// A folder backup leaves FIFOs out without waiting on them.
func TestFolderBackupWithFIFO(t *testing.T) {
	m, _ := newTestManager(t)
	dir := filepath.Join(t.TempDir(), "data")
	makeTree(t, dir)
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := m.BackupFolder(ctx, dir, 0, false, testLog{t})
	if err != nil {
		t.Fatal(err)
	}
	if names := archiveNames(t, b.File); slices.Contains(names, "files/pipe") || !slices.Contains(names, "files/config.ini") {
		t.Fatalf("archive %v", names)
	}
}
