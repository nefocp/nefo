package files

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

// Owner changes inside a website's folder: give items to the website's user
// (or to root), and "fix ownership and permissions" of a whole website.
//
// The website's user can put symbolic links and hard links anywhere in its
// folder, so nothing here follows a link: the walk is fsutil.Walk (no link
// is entered), a link gets its own owner changed (lchown), and every file
// or folder is changed through an open handle of the very entry that was
// looked at (fsutil.OpenNoFollow). A regular file with several hard links
// that is not already the website's is left alone: it could be the same
// file as /etc/shadow or another website's file. FIFOs, sockets and devices
// are left alone too.

// Owners Chown can give items to.
const (
	OwnerSite = "site" // the website's user and group
	// OwnerRoot is root with the website's group, as the file lock does:
	// the website (its user, and the web server in its group) can still
	// read what the mode lets the group read, but not change it.
	OwnerRoot = "root"
)

const maxOwnerEntries = 2_000_000

// OwnerResult sums up an owner or permission change.
type OwnerResult struct {
	Entries  int      `json:"entries"` // looked at
	Changed  int      `json:"changed"`
	Skipped  []string `json:"skipped"` // left alone (hard links, special files), the first 50
	SkippedN int      `json:"skipped_n"`
}

func (r *OwnerResult) skip(p, why string, lg Logger) {
	r.SkippedN++
	if len(r.Skipped) < maxLeftOut {
		r.Skipped = append(r.Skipped, p)
		if lg != nil {
			lg.Logf("Left alone %s: %s", p, why)
		}
	}
}

// chownPlan checks an owner change and opens the items.
func (m *Manager) chownPlan(ctx context.Context, paths []string, owner string) ([]*target, error) {
	if owner != OwnerSite && owner != OwnerRoot {
		return nil, usererr.New("invalid_owner", owner)
	}
	if len(paths) == 0 {
		return nil, usererr.New("nothing_selected")
	}
	if len(paths) > maxPasteItems {
		return nil, usererr.New("too_many_items", "1000")
	}
	var ts []*target
	fail := func(err error) ([]*target, error) {
		for _, t := range ts {
			t.Close()
		}
		return nil, err
	}
	for _, p := range paths {
		t, err := m.open(ctx, p)
		if err != nil {
			return fail(err)
		}
		ts = append(ts, t)
		if t.scope.Site == "" {
			return fail(usererr.New("owner_outside_site", t.abs))
		}
		if ts[0].scope.Root != t.scope.Root {
			return fail(usererr.New("cross_scope"))
		}
		if err := t.checkChangeable(); err != nil {
			return fail(err)
		}
		if err := t.writable(true); err != nil {
			return fail(err)
		}
		if _, err := t.root.Lstat(t.rel); err != nil {
			return fail(mapErr(err, t.abs))
		}
	}
	return ts, nil
}

// CheckChown returns the error Chown would get at once.
func (m *Manager) CheckChown(ctx context.Context, paths []string, owner string) error {
	ts, err := m.chownPlan(ctx, paths, owner)
	for _, t := range ts {
		t.Close()
	}
	return err
}

// Chown gives items of a website's folder (with recursive, also what is in
// the folders among them) to the website's user and group, or to root.
// Their permissions stay as they are.
func (m *Manager) Chown(ctx context.Context, paths []string, owner string, recursive bool, lg Logger) (*OwnerResult, error) {
	ts, err := m.chownPlan(ctx, paths, owner)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, t := range ts {
			t.Close()
		}
	}()
	res := &OwnerResult{Skipped: []string{}}
	for _, t := range ts {
		uid, gid := t.scope.UID, t.scope.GID
		if owner == OwnerRoot {
			uid = 0
		}
		ch := &chowner{root: t.root, base: t.scope.Root, siteUID: t.scope.UID, res: res, lg: lg}
		fi, err := t.root.Lstat(t.rel)
		if err != nil {
			return res, mapErr(err, t.abs)
		}
		if !recursive || !fi.IsDir() {
			res.Entries++
			if err := ch.one(t.rel, uid, gid, nil); err != nil {
				return res, err
			}
			continue
		}
		err = fsutil.Walk(t.root, t.rel, func(p string, fi fs.FileInfo) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if res.Entries++; res.Entries > maxOwnerEntries {
				return usererr.New("too_many_items", "2000000")
			}
			return ch.one(p, uid, gid, nil)
		}, nil)
		if err != nil {
			return res, mapErr(err, t.abs)
		}
	}
	if lg != nil {
		lg.Logf("%d of %d items changed", res.Changed, res.Entries)
	}
	return res, nil
}

// chowner changes owners (and modes) inside one website's folder.
type chowner struct {
	root    *os.Root
	base    string // the website's folder, for the log
	siteUID int
	res     *OwnerResult
	lg      Logger
}

// one gives the entry p to uid:gid and, if mode is set, decides its mode
// from what it was. Links are changed themselves; regular files and
// folders through an open handle of the entry looked at.
func (c *chowner) one(p string, uid, gid int, mode func(fi fs.FileInfo, owned bool) fs.FileMode) error {
	show := path.Join(c.base, p)
	lst, err := c.root.Lstat(p)
	if err != nil {
		if fsutil.Gone(err) {
			return nil
		}
		return mapErr(err, show)
	}
	if lst.Mode()&fs.ModeSymlink != 0 {
		if u, g := fsutil.Owner(lst); u == uid && g == gid {
			return nil
		}
		if err := c.root.Lchown(p, uid, gid); err != nil && !fsutil.Gone(err) {
			return mapErr(err, show)
		}
		c.res.Changed++
		return nil
	}
	f, fi, err := fsutil.OpenNoFollow(c.root, p, os.O_RDONLY)
	if err != nil {
		if errors.Is(err, fsutil.ErrNotRegular) {
			c.res.skip(show, "not a file or folder", c.lg)
			return nil
		}
		if fsutil.Gone(err) {
			return nil
		}
		return mapErr(err, show)
	}
	defer f.Close()
	u, g := fsutil.Owner(fi)
	if st := statOf(fi); fi.Mode().IsRegular() && st.ok && st.nlink > 1 && u != c.siteUID {
		c.res.skip(show, "a file with several hard links that is not the website's", c.lg)
		return nil
	}
	changed := false
	if u != uid || g != gid {
		// For a file this also clears set-user-ID and set-group-ID bits.
		if err := f.Chown(uid, gid); err != nil {
			return mapErr(err, show)
		}
		changed = true
	}
	if mode != nil {
		want := mode(fi, u == c.siteUID)
		// Read again: chown may have cleared bits.
		if now, err := f.Stat(); err == nil && fileMode(now) != want {
			if err := f.Chmod(want); err != nil {
				return mapErr(err, show)
			}
			changed = true
		}
	}
	if changed {
		c.res.Changed++
		if c.lg != nil && c.res.Changed%5000 == 0 {
			c.lg.Logf("%d items changed", c.res.Changed)
		}
	}
	return nil
}

// FixOptions adjusts FixPermissions.
type FixOptions struct {
	// Keep are folders (relative to the website's folder) left as they
	// are, with their content: the data of an old Docker app, which belongs
	// to the container's own user.
	Keep []string
}

// FixPermissions gives everything in the website's folder that holds p to
// the website's user and group, and sets the permissions the panel gives
// a website's files (see fixMode). Nothing outside the folder is touched.
func (m *Manager) FixPermissions(ctx context.Context, p string, o FixOptions, lg Logger) (*OwnerResult, error) {
	t, err := m.open(ctx, p)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	if t.scope.Site == "" {
		return nil, usererr.New("owner_outside_site", t.abs)
	}
	keep := map[string]bool{}
	for _, k := range o.Keep {
		keep[path.Clean(k)] = true
	}
	res := &OwnerResult{Skipped: []string{}}
	ch := &chowner{root: t.root, base: t.scope.Root, siteUID: t.scope.UID, res: res, lg: lg}
	if lg != nil {
		lg.Logf("Giving the files of %s to its user and setting their permissions", t.scope.Site)
	}
	err = fsutil.Walk(t.root, ".", func(rel string, fi fs.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if keep[rel] {
			if lg != nil {
				lg.Logf("Left as it is: %s", path.Join(t.scope.Root, rel))
			}
			return fs.SkipDir
		}
		if res.Entries++; res.Entries > maxOwnerEntries {
			return usererr.New("too_many_items", "2000000")
		}
		return ch.one(rel, t.scope.UID, t.scope.GID, func(fi fs.FileInfo, owned bool) fs.FileMode {
			return fixMode(rel, fi.IsDir(), fi.Mode(), owned)
		})
	}, nil)
	if lg != nil {
		lg.Logf("%d of %d items changed", res.Changed, res.Entries)
		if res.SkippedN > 0 {
			lg.Logf("%d items were left alone", res.SkippedN)
		}
	}
	if err != nil {
		return res, mapErr(err, t.abs)
	}
	return res, nil
}

// fixMode returns the permissions "fix ownership and permissions" gives
// the entry rel of a website's folder (a folder if dir), whose mode is old;
// owned tells whether it already belonged to the website's user.
//
// They follow how the panel makes a website (hosting/sites.go) and how its
// user's programs write files (umask 027: SFTP, Git deploys, app installs):
//   - the website's folder, public and logs 0750, tmp 0700;
//   - other folders 0750: the owner reads, writes and enters, the web server
//     (the website's group) reads and enters;
//   - files 0640, or 0750 for programs (the owner could run them);
//   - nobody else gets anything, and nobody but the owner writes;
//   - files that only their owner can read stay so when the website's user
//     made them so (wp-config.php and .env, which hold passwords, always);
//     a folder only its owner can enter too (.ssh);
//   - the owner's own bits are kept beyond reading (and entering): a file
//     or folder it made read-only stays read-only (Drupal's settings.php
//     and sites/default);
//   - set-user-ID, set-group-ID (on files) and sticky bits go; a folder
//     keeps set-group-ID (Moodle's data folder uses it).
func fixMode(rel string, dir bool, old fs.FileMode, owned bool) fs.FileMode {
	perm := old.Perm()
	u, g := perm>>6&7, perm>>3&7
	if dir {
		switch rel {
		case ".", "public", "logs":
			return 0o750
		case "tmp":
			return 0o700
		}
		u |= 5
		gr := fs.FileMode(5)
		if owned && g&5 == 0 {
			gr = 0
		}
		mode := u<<6 | gr<<3
		if old&fs.ModeSetgid != 0 && gr != 0 {
			mode |= fs.ModeSetgid
		}
		return mode
	}
	u |= 4
	private := (owned && perm&0o044 == 0) || secretFile(path.Base(rel))
	var gr fs.FileMode
	if !private {
		gr = 4 | u&1
	}
	return u<<6 | gr<<3
}

// secretFile names files that hold passwords and are only for their owner.
func secretFile(name string) bool {
	return name == "wp-config.php" || name == ".env"
}
