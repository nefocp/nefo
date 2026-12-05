//go:build linux

package hosting

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
)

// The file lock as root against a site's user who swaps what is in its
// folder (FS-1): nothing outside the site's folder may change.

const (
	tSiteUID = 20101
	tSiteGID = 20101
	tLockGID = 20102
)

func needRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("changes owners: run as root (in Docker)")
	}
}

// lockSite makes a site folder owned by the site's user, and a file outside
// it (a stand-in for /etc/shadow: root's, 0600).
func lockSite(t *testing.T) (site, outside string) {
	t.Helper()
	base := t.TempDir()
	os.Chmod(base, 0o755)
	site, outside = filepath.Join(base, "site"), filepath.Join(base, "etc")
	for _, d := range []string{"public/d", "public/wp-content/uploads", "tmp", "logs"} {
		os.MkdirAll(filepath.Join(site, d), 0o750)
	}
	for _, f := range []string{"public/index.php", "public/d/shadow", "public/gone.php"} {
		os.WriteFile(filepath.Join(site, f), []byte("<?php"), 0o644)
	}
	filepath.Walk(site, func(p string, _ os.FileInfo, _ error) error {
		return os.Lchown(p, tSiteUID, tSiteGID)
	})
	os.MkdirAll(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "shadow"), []byte("root:x"), 0o600)
	return site, outside
}

func ownerMode(t *testing.T, p string) (int, int, os.FileMode) {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	u, g := fsutil.Owner(fi)
	return u, g, fi.Mode()
}

func runLock(t *testing.T, site string) (int, error) {
	t.Helper()
	r, err := os.OpenRoot(site)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	dirs, _ := writableDirs(r, []string{"public/wp-content/uploads"}, tSiteUID, tSiteGID, true)
	return lockWalk(context.Background(), r, site, dirs, lockIDs{tSiteUID, tSiteGID, tLockGID}, bufio.NewWriter(io.Discard))
}

func TestLockSwapForLinkOutside(t *testing.T) {
	needRoot(t)
	site, outside := lockSite(t)
	defer func() { lockStep = nil }()
	// Right before the lock changes public/d/shadow, the site's user swaps
	// public/d for a link to the outside folder (renameat2 RENAME_EXCHANGE
	// in a real attack: the old code then chowned and chmodded the
	// outside file through the link).
	lockStep = func(rel string) {
		if rel == "public/d/shadow" {
			os.Rename(filepath.Join(site, "public/d"), filepath.Join(site, "public/d.old"))
			os.Symlink(outside, filepath.Join(site, "public/d"))
		}
	}
	if _, err := runLock(t, site); err != nil {
		t.Fatal(err)
	}
	if u, g, m := ownerMode(t, filepath.Join(outside, "shadow")); u != 0 || g != 0 || m.Perm() != 0o600 {
		t.Fatalf("the file outside the site changed: %d:%d %v", u, g, m)
	}
	if u, g, m := ownerMode(t, outside); u != 0 || g != 0 || m.Perm() != 0o700 {
		t.Fatalf("the folder outside the site changed: %d:%d %v", u, g, m)
	}
	// The rest is locked.
	if u, g, _ := ownerMode(t, filepath.Join(site, "public/index.php")); u != 0 || g != tSiteGID {
		t.Errorf("index.php %d:%d", u, g)
	}
	if u, _, _ := ownerMode(t, filepath.Join(site, "public/wp-content/uploads")); u != tSiteUID {
		t.Errorf("the writable folder was locked")
	}
}

// A file that disappears while the lock runs is skipped; the lock does not
// fail (it used to, unlocking everything and staying off).
func TestLockSkipsVanishedEntries(t *testing.T) {
	needRoot(t)
	site, _ := lockSite(t)
	defer func() { lockStep = nil }()
	lockStep = func(rel string) {
		if rel == "public/gone.php" {
			os.Remove(filepath.Join(site, "public/gone.php"))
		}
	}
	if _, err := runLock(t, site); err != nil {
		t.Fatalf("a vanished file made the lock fail: %v", err)
	}
	if u, _, _ := ownerMode(t, filepath.Join(site, "public/index.php")); u != 0 {
		t.Error("not locked")
	}
}

// FIFOs and links to devices are left alone; nothing blocks.
func TestLockAndPHPFilesIgnoreFIFOs(t *testing.T) {
	needRoot(t)
	site, _ := lockSite(t)
	syscall.Mkfifo(filepath.Join(site, "public/wait.php"), 0o644)
	os.Lchown(filepath.Join(site, "public/wait.php"), tSiteUID, tSiteGID)
	os.Symlink("/dev/zero", filepath.Join(site, "public/zero.php"))
	os.Lchown(filepath.Join(site, "public/zero.php"), tSiteUID, tSiteGID)
	done := make(chan error, 1)
	go func() {
		_, err := runLock(t, site)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the lock blocked")
	}
	if u, _, _ := ownerMode(t, filepath.Join(site, "public/wait.php")); u != tSiteUID {
		t.Error("a FIFO was changed")
	}
	// The daily check of the PHP files reads neither.
	m := newTestManager(t)
	m.paths.WWW = filepath.Dir(site)
	go func() {
		files, _, err := m.phpFiles(context.Background(), &store.Site{Domain: filepath.Base(site)})
		if err == nil && (files["public/wait.php"] != "" || files["public/zero.php"] != "" || files["public/index.php"] == "") {
			err = fmt.Errorf("hashed %v", files)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the PHP files check blocked")
	}
}

// Unlocking with a link swapped in changes nothing outside either.
func TestUnlockSwapForLinkOutside(t *testing.T) {
	needRoot(t)
	site, outside := lockSite(t)
	if _, err := runLock(t, site); err != nil {
		t.Fatal(err)
	}
	defer func() { lockStep = nil }()
	os.Chown(filepath.Join(outside, "shadow"), 0, tSiteGID) // as if root's file were in the site's group
	lockStep = func(rel string) {
		if rel == "public/d/shadow" {
			os.Rename(filepath.Join(site, "public/d"), filepath.Join(site, "public/d.old"))
			os.Symlink(outside, filepath.Join(site, "public/d"))
		}
	}
	r, _ := os.OpenRoot(site)
	defer r.Close()
	if err := unlockWalk(r, map[string]bool{"tmp": true, "logs": true}, map[string]lockEntry{}, lockIDs{tSiteUID, tSiteGID, tLockGID}, true); err != nil {
		t.Fatal(err)
	}
	if u, _, m := ownerMode(t, filepath.Join(outside, "shadow")); u != 0 || m.Perm() != 0o600 {
		t.Fatalf("the file outside the site changed: %d %v", u, m)
	}
	if u, _, _ := ownerMode(t, filepath.Join(site, "public/index.php")); u != tSiteUID {
		t.Error("not unlocked")
	}
}

// A writable folder to create, whose name is already a link to a folder
// outside the site, is not created there or given to the site's user.
func TestWritableDirsRefusesPlantedLink(t *testing.T) {
	needRoot(t)
	site, outside := lockSite(t)
	os.RemoveAll(filepath.Join(site, "public/wp-content/uploads"))
	os.Symlink(outside, filepath.Join(site, "public/wp-content/uploads"))
	r, _ := os.OpenRoot(site)
	defer r.Close()
	dirs, missing := writableDirs(r, []string{"public/wp-content/uploads"}, tSiteUID, tSiteGID, true)
	if dirs["public/wp-content/uploads"] || len(missing) != 1 {
		t.Errorf("%v %v", dirs, missing)
	}
	if u, _, m := ownerMode(t, outside); u != 0 || m.Perm() != 0o700 {
		t.Fatalf("the folder outside changed: %d %v", u, m)
	}
}
