package files

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/usererr"
)

// newTwoSites is newTest with two websites and the server around them.
func newTwoSites(t *testing.T) (*Manager, string, string, string) {
	t.Helper()
	m, site := newTest(t)
	base := filepath.Dir(site)
	other := filepath.Join(base, "other")
	server := filepath.Join(base, "srv")
	os.Mkdir(other, 0o755)
	os.Mkdir(server, 0o755)
	m.resolve = func(ctx context.Context, abs string) (Scope, error) {
		for _, s := range []struct{ root, site string }{{site, "example.com"}, {other, "other.com"}} {
			if abs == s.root || strings.HasPrefix(abs, s.root+"/") {
				return Scope{Root: s.root, UID: os.Getuid(), GID: os.Getgid(), Site: s.site}, nil
			}
		}
		if abs == base || strings.HasPrefix(abs, base+"/") {
			return Scope{Root: base, UID: os.Getuid(), GID: os.Getgid()}, nil
		}
		return Scope{}, usererr.New("outside_test_scope")
	}
	return m, site, other, server
}

func paste(m *Manager, dest string, o PasteOptions, paths ...string) (*PasteResult, error) {
	return m.Paste(context.Background(), paths, dest, o, &testLog{})
}

func TestCopyTreeInSite(t *testing.T) {
	m, site := newTest(t)
	src := site + "/public/theme"
	os.MkdirAll(src+"/css", 0o750)
	os.WriteFile(src+"/style.css", []byte("body{}"), 0o640)
	os.WriteFile(src+"/run.sh", []byte("#!/bin/sh"), 0o750)
	os.WriteFile(src+"/css/a.css", []byte("a"), 0o604)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(src+"/style.css", old, old)
	os.Symlink("style.css", src+"/inside-rel")              // stays inside: copied
	os.Symlink(site+"/public/index.php", src+"/inside-abs") // absolute inside: copied
	os.Symlink("../../../../../etc", src+"/out-rel")        // leaves the folder: left out
	os.Symlink("/etc/passwd", src+"/out-abs")               // leaves the folder: left out
	os.Symlink("../../../logs", src+"/css/up-but-inside")   // from public/theme/css → site/logs: inside
	syscall.Mkfifo(src+"/pipe", 0o644)                      // left out, never opened
	os.MkdirAll(site+"/backup", 0o755)

	res, err := paste(m, site+"/backup", PasteOptions{Conflict: ConflictSkip}, src)
	if err != nil {
		t.Fatal(err)
	}
	dst := site + "/backup/theme"
	if b, _ := os.ReadFile(dst + "/style.css"); string(b) != "body{}" {
		t.Fatalf("style.css: %q", b)
	}
	for p, want := range map[string]fs.FileMode{"style.css": 0o640, "run.sh": 0o750, "css/a.css": 0o604, "css": 0o750} {
		if fi, err := os.Lstat(dst + "/" + p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", p, fi.Mode(), err, want)
		}
	}
	if fi, _ := os.Stat(dst + "/style.css"); !fi.ModTime().Equal(old) {
		t.Errorf("mtime not kept: %v", fi.ModTime())
	}
	for _, l := range []string{"inside-rel", "inside-abs", "css/up-but-inside"} {
		if fi, err := os.Lstat(dst + "/" + l); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("link %s not copied as a link: %v", l, err)
		}
	}
	for _, l := range []string{"out-rel", "out-abs", "pipe"} {
		if _, err := os.Lstat(dst + "/" + l); err == nil {
			t.Errorf("%s was copied", l)
		}
	}
	if res.LeftOutN != 3 || res.Files != 3 || len(res.Items) != 1 {
		t.Errorf("result: %+v", res)
	}
}

func TestPasteConflicts(t *testing.T) {
	m, site := newTest(t)
	os.MkdirAll(site+"/a", 0o755)
	os.MkdirAll(site+"/b", 0o755)
	os.WriteFile(site+"/a/x.txt", []byte("new"), 0o644)
	os.WriteFile(site+"/b/x.txt", []byte("old"), 0o644)
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	res, err := paste(m, site+"/b", PasteOptions{Conflict: ConflictSkip}, site+"/a/x.txt")
	if err != nil || len(res.Skipped) != 1 || read(site+"/b/x.txt") != "old" {
		t.Fatalf("skip: %v %+v", err, res)
	}
	res, err = paste(m, site+"/b", PasteOptions{Conflict: ConflictRename}, site+"/a/x.txt")
	if err != nil || read(site+"/b/x (1).txt") != "new" || read(site+"/b/x.txt") != "old" {
		t.Fatalf("rename: %v %+v", err, res)
	}
	res, err = paste(m, site+"/b", PasteOptions{Conflict: ConflictReplace}, site+"/a/x.txt")
	if err != nil || read(site+"/b/x.txt") != "new" {
		t.Fatalf("replace: %v %+v", err, res)
	}
	l, err := m.ListTrash(context.Background(), site)
	if err != nil || l.Count != 1 || !strings.HasSuffix(l.Entries[0].Path, "/b/x.txt") {
		t.Fatalf("the replaced file is not in the trash: %v %+v", err, l)
	}
	// A copy into its own folder keeps both, whatever the choice.
	if _, err := paste(m, site+"/a", PasteOptions{Conflict: ConflictSkip}, site+"/a/x.txt"); err != nil || read(site+"/a/x (1).txt") != "new" {
		t.Fatalf("duplicate: %v", err)
	}
	// Into itself, or below itself: refused.
	if _, err := paste(m, site+"/a", PasteOptions{Conflict: ConflictSkip}, site+"/a"); code(err) != "paste_into_itself" {
		t.Errorf("into itself: %v", err)
	}
	os.MkdirAll(site+"/a/deeper", 0o755)
	if _, err := paste(m, site+"/a/deeper", PasteOptions{Conflict: ConflictSkip, Move: true}, site+"/a"); code(err) != "paste_into_itself" {
		t.Errorf("move below itself: %v", err)
	}
	if _, err := paste(m, site+"/b", PasteOptions{Conflict: "merge"}, site+"/a/x.txt"); code(err) != "invalid_conflict" {
		t.Errorf("conflict: %v", err)
	}
	if _, err := paste(m, site+"/a/x.txt", PasteOptions{Conflict: ConflictSkip}, site+"/b/x.txt"); code(err) != "not_a_folder" {
		t.Errorf("into a file: %v", err)
	}
}

func TestMoveInSite(t *testing.T) {
	m, site := newTest(t)
	os.MkdirAll(site+"/a/dir", 0o755)
	os.MkdirAll(site+"/b", 0o755)
	os.WriteFile(site+"/a/dir/f.txt", []byte("f"), 0o600)
	os.Symlink("/etc", site+"/a/etc-link")
	res, err := paste(m, site+"/b", PasteOptions{Move: true, Conflict: ConflictSkip}, site+"/a/dir", site+"/a/etc-link")
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if fi, err := os.Lstat(site + "/b/etc-link"); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link was not moved as a link: %v", err)
	}
	if fi, err := os.Stat(site + "/b/dir/f.txt"); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("moved file: %v", err)
	}
	if _, err := os.Lstat(site + "/a/dir"); err == nil {
		t.Error("the original is still there")
	}
	// The website's folder itself cannot be moved.
	if _, err := paste(m, site+"/b", PasteOptions{Move: true, Conflict: ConflictSkip}, site); code(err) != "path_protected" && code(err) != "paste_into_itself" {
		t.Errorf("site folder: %v", err)
	}
}

func TestPasteScopesAndLinks(t *testing.T) {
	m, site, other, server := newTwoSites(t)
	os.WriteFile(site+"/f.txt", []byte("f"), 0o644)
	os.WriteFile(server+"/s.txt", []byte("s"), 0o644)
	if _, err := paste(m, other, PasteOptions{Conflict: ConflictSkip}, site+"/f.txt"); code(err) != "cross_scope" {
		t.Errorf("site → other site: %v", err)
	}
	if _, err := paste(m, site, PasteOptions{Conflict: ConflictSkip}, server+"/s.txt"); code(err) != "cross_scope" {
		t.Errorf("server → site: %v", err)
	}
	// Outside websites the copy is exact, links as they are.
	os.MkdirAll(server+"/d", 0o755)
	os.Symlink("/etc/passwd", server+"/d/passwd-link")
	os.Mkdir(server+"/copies", 0o755)
	if _, err := paste(m, server+"/copies", PasteOptions{Conflict: ConflictSkip}, server+"/d"); err != nil {
		t.Fatal(err)
	}
	if tgt, err := os.Readlink(server + "/copies/d/passwd-link"); err != nil || tgt != "/etc/passwd" {
		t.Errorf("server link: %q %v", tgt, err)
	}
	// Inside a website the destination must be a real folder, not a link.
	os.MkdirAll(site+"/real", 0o755)
	os.Symlink("real", site+"/via-link")
	if _, err := paste(m, site+"/via-link", PasteOptions{Conflict: ConflictSkip}, site+"/f.txt"); code(err) != "folder_is_link" {
		t.Errorf("destination through a link: %v", err)
	}
	// A locked website: only its writable folders change.
	m.resolve = func(ctx context.Context, abs string) (Scope, error) {
		return Scope{Root: site, UID: os.Getuid(), GID: os.Getgid(), Site: "example.com", Guard: func(rel string, self bool) error {
			if rel == "real" && self || strings.HasPrefix(rel, "real/") {
				return nil
			}
			return usererr.New("path_locked", rel)
		}}, nil
	}
	if _, err := paste(m, site, PasteOptions{Conflict: ConflictSkip}, site+"/f.txt"); code(err) != "path_locked" {
		t.Errorf("locked destination: %v", err)
	}
	if _, err := paste(m, site+"/real", PasteOptions{Conflict: ConflictSkip}, site+"/f.txt"); err != nil {
		t.Errorf("writable destination: %v", err)
	}
	if _, err := paste(m, site+"/real", PasteOptions{Move: true, Conflict: ConflictRename}, site+"/f.txt"); code(err) != "path_locked" {
		t.Errorf("moving a locked file: %v", err)
	}
}

// What the website's user could not read is never copied for it: a file of
// another user with several hard links (a link to /etc/shadow, say), or a
// file closed to it.
func TestCopierReadable(t *testing.T) {
	c := &copier{srcUID: 1000, groups: map[int]bool{1000: true}}
	info := func(uid, gid uint32, nlink uint64, mode fs.FileMode) fs.FileInfo {
		return fakeInfo{mode: mode, st: &syscall.Stat_t{Uid: uid, Gid: gid, Nlink: nlink}}
	}
	for _, tc := range []struct {
		name string
		fi   fs.FileInfo
		want bool
	}{
		{"own file", info(1000, 1000, 1, 0o600), true},
		{"own file, hard links", info(1000, 1000, 2, 0o600), true},
		{"root's shadow, hard link", info(0, 42, 2, 0o640), false},
		{"root's passwd, hard link", info(0, 0, 2, 0o644), false},
		{"root's private file", info(0, 0, 1, 0o600), false},
		{"root's file the group reads", info(0, 1000, 1, 0o640), true},
		{"root's file everyone reads", info(0, 0, 1, 0o644), true},
	} {
		if got := c.readable(tc.fi); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	if !(&copier{srcUID: -1}).readable(info(0, 0, 3, 0o600)) {
		t.Error("outside websites everything is copied")
	}
}

type fakeInfo struct {
	mode fs.FileMode
	st   *syscall.Stat_t
}

func (f fakeInfo) Name() string       { return "f" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return f.st }

func TestLinkInside(t *testing.T) {
	root := "/var/www/example.com"
	for _, tc := range []struct {
		rel, target string
		want        bool
	}{
		{"public/a", "b", true},
		{"public/a", "../logs/x", true},
		{"public/a", "../../etc/passwd", false},
		{"public/a", "../../example.com/public", false}, // lexically out, even if it comes back
		{"a", "..", false},
		{"public/a", "/var/www/example.com/public/x", true},
		{"public/a", "/var/www/example.com", true},
		{"public/a", "/var/www/example.com.evil/x", false},
		{"public/a", "/etc", false},
		{"public/a", "", false},
	} {
		if got := linkInside(root, tc.rel, tc.target); got != tc.want {
			t.Errorf("%s → %s: %v", tc.rel, tc.target, got)
		}
	}
	if !linkInside("/", "x/y", "/etc/passwd") {
		t.Error("the server's root holds everything")
	}
}
