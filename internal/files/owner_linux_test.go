package files

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

// These tests change owners: they run as root only (in a container).

const siteID = 12345 // the website's user and group in these tests

type ownerSetup struct {
	m                  *Manager
	site, outside, srv string
}

func newOwnerTest(t *testing.T) *ownerSetup {
	t.Helper()
	if os.Getuid() != 0 {
		t.Skip("changing owners needs root")
	}
	dir := t.TempDir()
	o := &ownerSetup{site: filepath.Join(dir, "example.com"), outside: filepath.Join(dir, "etc"), srv: filepath.Join(dir, "srv")}
	for _, d := range []string{o.site, o.outside, o.srv} {
		os.Mkdir(d, 0o755)
	}
	o.m = New(func(ctx context.Context, abs string) (Scope, error) {
		if abs == o.site || strings.HasPrefix(abs, o.site+"/") {
			return Scope{Root: o.site, UID: siteID, GID: siteID, Site: "example.com"}, nil
		}
		if abs == dir || strings.HasPrefix(abs, dir+"/") {
			return Scope{Root: dir, UID: 0, GID: 0}, nil
		}
		return Scope{}, usererr.New("outside_test_scope")
	})
	o.m.trashDir = filepath.Join(dir, "trash")
	return o
}

func mk(t *testing.T, p string, mode fs.FileMode, uid int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(filepath.Base(p)), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chown(p, uid, uid)
	os.Chmod(p, mode)
}

func mkdir(t *testing.T, p string, mode fs.FileMode, uid int) {
	t.Helper()
	os.MkdirAll(p, 0o700)
	os.Chown(p, uid, uid)
	os.Chmod(p, mode)
}

// ownerMode returns "uid:gid mode" of p (not following a link).
func ownerMode(t *testing.T, p string) (int, int, fs.FileMode) {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	u, g := fsutil.Owner(fi)
	return u, g, fileMode(fi)
}

func TestFixPermissions(t *testing.T) {
	o := newOwnerTest(t)
	s := o.site
	mkdir(t, s+"/public", 0o755, 0)
	mkdir(t, s+"/tmp", 0o777, 0)
	mkdir(t, s+"/public/wp-content/uploads", 0o777, siteID)
	mkdir(t, s+"/.ssh", 0o700, siteID)
	mk(t, s+"/public/index.php", 0o644, 0)
	mk(t, s+"/public/wp-config.php", 0o644, 0)
	mk(t, s+"/public/style.css", 0o600, 0)
	mk(t, s+"/public/run.sh", 0o4755, 0)
	mk(t, s+"/.ssh/id_ed25519", 0o600, siteID)
	mk(t, s+"/data/container.db", 0o600, 999) // an old Docker app's data: kept
	// What the website's user planted: links and a hard link to files outside.
	mk(t, o.outside+"/passwd", 0o644, 0)
	mk(t, o.outside+"/shadow", 0o640, 0)
	os.Symlink(o.outside+"/passwd", s+"/public/passwd-link")
	os.Symlink(o.outside, s+"/public/etc-dir")
	if err := os.Link(o.outside+"/shadow", s+"/public/shadow"); err != nil {
		t.Fatal(err)
	}

	lg := &testLog{}
	res, err := o.m.FixPermissions(context.Background(), s+"/public", FixOptions{Keep: []string{"data"}}, lg)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]fs.FileMode{
		".": 0o750, "public": 0o750, "tmp": 0o700, "public/wp-content/uploads": 0o750, ".ssh": 0o700,
		"public/index.php": 0o640, "public/wp-config.php": 0o600, "public/style.css": 0o640, "public/run.sh": 0o750,
		".ssh/id_ed25519": 0o600,
	} {
		u, g, mode := ownerMode(t, filepath.Join(s, p))
		if u != siteID || g != siteID || mode != want {
			t.Errorf("%s: %d:%d %v, want %v", p, u, g, mode, want)
		}
	}
	// Links are changed themselves; their targets and the hard-linked file
	// outside stay root's.
	if u, _, _ := ownerMode(t, s+"/public/passwd-link"); u != siteID {
		t.Errorf("the link itself: %d", u)
	}
	for p, want := range map[string]fs.FileMode{o.outside + "/passwd": 0o644, o.outside + "/shadow": 0o640, o.outside: 0o755} {
		if u, g, mode := ownerMode(t, p); u != 0 || g != 0 || mode != want {
			t.Errorf("outside the website, %s changed: %d:%d %v", p, u, g, mode)
		}
	}
	if u, _, _ := ownerMode(t, s+"/data/container.db"); u != 999 {
		t.Errorf("the kept folder changed: %d", u)
	}
	if res.SkippedN != 1 || res.Skipped[0] != s+"/public/shadow" {
		t.Errorf("skipped: %+v", res)
	}
}

func TestChownItems(t *testing.T) {
	o := newOwnerTest(t)
	s := o.site
	mk(t, s+"/public/a/b.txt", 0o644, 0)
	mk(t, o.outside+"/passwd", 0o644, 0)
	mk(t, o.outside+"/shadow", 0o640, 0)
	os.Symlink(o.outside+"/passwd", s+"/public/a/passwd-link")
	os.Link(o.outside+"/shadow", s+"/public/a/shadow")
	ctx := context.Background()
	if _, err := o.m.Chown(ctx, []string{s + "/public/a"}, OwnerSite, true, &testLog{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"public/a", "public/a/b.txt", "public/a/passwd-link"} {
		if u, _, _ := ownerMode(t, filepath.Join(s, p)); u != siteID {
			t.Errorf("%s: %d", p, u)
		}
	}
	if u, _, _ := ownerMode(t, o.outside+"/shadow"); u != 0 {
		t.Error("the hard-linked /etc/shadow was given to the website")
	}
	if u, _, _ := ownerMode(t, o.outside+"/passwd"); u != 0 {
		t.Error("a link was followed")
	}
	// And back to root, not recursively.
	if _, err := o.m.Chown(ctx, []string{s + "/public/a"}, OwnerRoot, false, &testLog{}); err != nil {
		t.Fatal(err)
	}
	if u, g, _ := ownerMode(t, s+"/public/a"); u != 0 || g != siteID {
		t.Errorf("not given back to root with the website's group: %d:%d", u, g)
	}
	if u, _, _ := ownerMode(t, s+"/public/a/b.txt"); u != siteID {
		t.Error("changed what is in the folder without recursive")
	}
	if err := o.m.CheckChown(ctx, []string{o.srv}, OwnerSite); code(err) != "owner_outside_site" {
		t.Errorf("outside websites: %v", err)
	}
	if err := o.m.CheckChown(ctx, []string{s}, OwnerRoot); code(err) != "path_protected" {
		t.Errorf("the website's folder: %v", err)
	}
	if err := o.m.CheckChown(ctx, []string{s + "/public/a"}, "nobody"); code(err) != "invalid_owner" {
		t.Errorf("owner: %v", err)
	}
}

// A copy in a website reads nothing its user could not: a hard link to a
// file of root (/etc/shadow), or root's private file, is left out.
func TestCopyAsRootLeavesOutWhatTheSiteCannotRead(t *testing.T) {
	o := newOwnerTest(t)
	s := o.site
	mkdir(t, s+"/public/d", 0o755, siteID)
	mk(t, s+"/public/d/ok.txt", 0o644, siteID)
	mk(t, s+"/public/d/root-readable.txt", 0o644, 0)
	mk(t, s+"/public/d/root-private.txt", 0o600, 0)
	mk(t, o.outside+"/shadow", 0o640, 0)
	os.Chown(o.outside+"/shadow", 0, 42)
	os.Link(o.outside+"/shadow", s+"/public/d/shadow")
	mk(t, o.outside+"/passwd", 0o644, 0)
	os.Link(o.outside+"/passwd", s+"/public/d/passwd")
	mkdir(t, s+"/copy", 0o755, siteID)
	res, err := o.m.Paste(context.Background(), []string{s + "/public/d", s + "/public/d/shadow"}, s+"/copy", PasteOptions{Conflict: ConflictSkip}, &testLog{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"d/shadow", "d/passwd", "d/root-private.txt", "shadow"} {
		if _, err := os.Lstat(s + "/copy/" + p); err == nil {
			t.Errorf("%s was copied", p)
		}
	}
	for _, p := range []string{"d", "d/ok.txt", "d/root-readable.txt"} {
		if u, g, _ := ownerMode(t, s+"/copy/"+p); u != siteID || g != siteID {
			t.Errorf("%s: %d:%d", p, u, g)
		}
	}
	if res.LeftOutN != 4 {
		t.Errorf("left out: %+v", res)
	}
	if st := statOf(mustLstat(t, o.outside+"/shadow")); st.nlink != 2 {
		t.Errorf("shadow links: %d", st.nlink)
	}
}

func mustLstat(t *testing.T, p string) fs.FileInfo {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}
