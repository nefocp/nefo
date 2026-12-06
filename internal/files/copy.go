package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

// Copy and move (cut and paste) of several items into a folder.
//
// Both ends must be in the same scope, as for Rename: a website's folder,
// or the rest of the server. Inside a website the copies belong to the
// website's user and keep their permission bits (never set-user-ID), and
// the copy reads nothing the website's user could not read itself: a
// planted hard link to /etc/shadow, or any file with several links that is
// not the website's own, is left out, and so are symbolic links whose
// target, from where the copy goes, would lead out of the website's
// folder. Outside websites the copy is exact (owners, modes, links), as cp
// -a would make it. Nothing is ever followed: links are copied as links.
//
// Moves are renames (renameat between the open folders); across disks the
// item is copied exactly and then removed.

// Conflict choices: what Paste does with an item whose name is taken in
// the destination folder.
const (
	ConflictSkip    = "skip"
	ConflictReplace = "replace" // the item that is there goes to the trash first
	ConflictRename  = "rename"  // keep both: the copy is named "name (1).ext"
)

const (
	maxPasteItems = 1000
	maxLeftOut    = 50 // names listed; the rest are only counted
)

// PasteOptions tells Paste what to do.
type PasteOptions struct {
	Move     bool
	Conflict string
}

// PasteResult sums up a copy or a move.
type PasteResult struct {
	Items    []string `json:"items"`   // the new paths
	Skipped  []string `json:"skipped"` // names left alone because they were taken
	Files    int      `json:"files"`
	Bytes    int64    `json:"bytes"`
	LeftOut  []string `json:"left_out"` // what was not copied (see the top of this file)
	LeftOutN int      `json:"left_out_n"`
}

func (r *PasteResult) leaveOut(p, why string, lg Logger) {
	r.LeftOutN++
	if len(r.LeftOut) < maxLeftOut {
		r.LeftOut = append(r.LeftOut, p)
		if lg != nil {
			lg.Logf("Left out %s: %s", p, why)
		}
	}
}

// pastePlan checks a copy or move and opens its ends. The caller closes
// the targets.
func (m *Manager) pastePlan(ctx context.Context, paths []string, dest string, o PasteOptions) (*target, []*target, error) {
	switch o.Conflict {
	case ConflictSkip, ConflictReplace, ConflictRename:
	default:
		return nil, nil, usererr.New("invalid_conflict", o.Conflict)
	}
	if len(paths) == 0 {
		return nil, nil, usererr.New("nothing_selected")
	}
	if len(paths) > maxPasteItems {
		return nil, nil, usererr.New("too_many_items", strconv.Itoa(maxPasteItems))
	}
	d, err := m.open(ctx, dest)
	if err != nil {
		return nil, nil, err
	}
	fail := func(srcs []*target, err error) (*target, []*target, error) {
		d.Close()
		for _, s := range srcs {
			s.Close()
		}
		return nil, nil, err
	}
	if fi, err := d.root.Stat(d.rel); err != nil {
		return fail(nil, mapErr(err, d.abs))
	} else if !fi.IsDir() {
		return fail(nil, usererr.New("not_a_folder", d.abs))
	}
	if m.inTrash(d.abs) {
		return fail(nil, usererr.New("path_protected", d.abs))
	}
	// In a website whose files are locked, the folder must be a writable one.
	if err := d.writable(true); err != nil {
		return fail(nil, err)
	}
	var srcs []*target
	seen := map[string]bool{}
	for _, p := range paths {
		s, err := m.open(ctx, p)
		if err != nil {
			return fail(srcs, err)
		}
		if seen[s.abs] {
			s.Close()
			continue
		}
		seen[s.abs] = true
		srcs = append(srcs, s)
		if s.scope.Root != d.scope.Root {
			return fail(srcs, usererr.New("cross_scope"))
		}
		if _, err := s.root.Lstat(s.rel); err != nil {
			return fail(srcs, mapErr(err, s.abs))
		}
		if s.rel == "." || d.abs == s.abs || strings.HasPrefix(d.abs, s.abs+"/") {
			return fail(srcs, usererr.New("paste_into_itself", s.abs))
		}
		if o.Move {
			if err := s.checkChangeable(); err != nil {
				return fail(srcs, err)
			}
			if err := s.writable(false); err != nil {
				return fail(srcs, err)
			}
			if m.inTrash(s.abs) || strings.HasPrefix(m.trashDir, s.abs+"/") {
				return fail(srcs, usererr.New("path_protected", s.abs))
			}
		}
	}
	return d, srcs, nil
}

// inTrash reports whether p is the trash folder or in it.
func (m *Manager) inTrash(p string) bool {
	return p == m.trashDir || strings.HasPrefix(p, m.trashDir+"/")
}

// CheckPaste returns the error a copy or move would get at once (before
// it starts as a job).
func (m *Manager) CheckPaste(ctx context.Context, paths []string, dest string, o PasteOptions) error {
	d, srcs, err := m.pastePlan(ctx, paths, dest, o)
	if err != nil {
		return err
	}
	d.Close()
	for _, s := range srcs {
		s.Close()
	}
	return nil
}

// Paste copies or moves the items paths into the folder dest.
func (m *Manager) Paste(ctx context.Context, paths []string, dest string, o PasteOptions, lg Logger) (*PasteResult, error) {
	d, srcs, err := m.pastePlan(ctx, paths, dest, o)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	defer func() {
		for _, s := range srcs {
			s.Close()
		}
	}()
	// Outside websites the folder may be reached through links (/lib on
	// systems where it leads to /usr/lib); inside one, it must be a real
	// folder all the way, as for extracting.
	var dr *os.Root
	if d.scope.Site == "" {
		dr, err = openDirFollow(d.root, d.rel)
	} else {
		dr, err = fsutil.OpenSubRoot(d.root, d.rel)
		if errors.Is(err, fsutil.ErrLink) {
			err = usererr.New("folder_is_link", d.abs)
		}
	}
	if err != nil {
		return nil, mapErr(err, d.abs)
	}
	defer dr.Close()
	dfi, err := dr.Stat(".")
	if err != nil {
		return nil, mapErr(err, d.abs)
	}
	if !o.Move {
		var need int64
		for _, s := range srcs {
			need += treeSize(s.root, s.rel)
		}
		if err := checkSpace(dr, need, d.abs); err != nil {
			return nil, err
		}
	}
	res := &PasteResult{Items: []string{}, Skipped: []string{}, LeftOut: []string{}}
	for _, s := range srcs {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		name := path.Base(s.rel)
		here := path.Dir(s.abs) == d.abs
		if o.Move && here {
			res.Skipped = append(res.Skipped, name)
			continue
		}
		newName := name
		if _, err := dr.Lstat(name); err == nil {
			switch {
			case here || o.Conflict == ConflictRename:
				// A copy into the folder it is in keeps both.
				if newName, err = freeName(dr, name); err != nil {
					return res, err
				}
			case o.Conflict == ConflictSkip:
				res.Skipped = append(res.Skipped, name)
				if lg != nil {
					lg.Logf("Skipped %s: %s already exists", name, path.Join(d.abs, name))
				}
				continue
			case o.Conflict == ConflictReplace:
				old := path.Join(d.abs, name)
				if strings.HasPrefix(s.abs, old+"/") {
					return res, usererr.New("paste_into_itself", s.abs)
				}
				if lg != nil {
					lg.Logf("Moving the existing %s to the trash", old)
				}
				if err := m.deleteOne(ctx, old, false); err != nil {
					return res, err
				}
			}
		}
		to := path.Join(d.abs, newName)
		if o.Move {
			err = m.moveItem(ctx, s, dr, dfi, newName, to, res, lg)
		} else {
			err = m.copyItem(ctx, s, d, dr, dfi, newName, res, lg)
		}
		if err != nil {
			return res, err
		}
		res.Items = append(res.Items, to)
	}
	if lg != nil {
		verb := "Copied"
		if o.Move {
			verb = "Moved"
		}
		lg.Logf("%s %d of %d items into %s", verb, len(res.Items), len(srcs), d.abs)
		if res.Files > 0 {
			lg.Logf("%d files written (%s)", res.Files, humanBytes(res.Bytes))
		}
		if res.LeftOutN > 0 {
			lg.Logf("%d items were left out", res.LeftOutN)
		}
	}
	return res, nil
}

// freeName returns "name (1).ext", "name (2).ext"… whichever is free in dir.
func freeName(dir *os.Root, name string) (string, error) {
	for i := 1; i < 1000; i++ {
		n := numberedName(name, i)
		if _, err := dir.Lstat(n); errors.Is(err, fs.ErrNotExist) {
			return n, nil
		}
	}
	return "", usererr.New("path_exists", name)
}

// checkSpace refuses a copy of need bytes into dir when its disk has less
// free space than that.
func checkSpace(dir *os.Root, need int64, abs string) error {
	f, err := dir.OpenFile(".", os.O_RDONLY|openDirectory, 0)
	if err != nil {
		return mapErr(err, abs)
	}
	defer f.Close()
	free, ok := freeSpace(f)
	if ok && need > free {
		return usererr.New("not_enough_space", humanBytes(need)+" / "+humanBytes(free))
	}
	return nil
}

// moveItem renames s into dr as newName; across disks it copies, then
// removes the original.
func (m *Manager) moveItem(ctx context.Context, s *target, dr *os.Root, dfi fs.FileInfo, newName, to string, res *PasteResult, lg Logger) error {
	if err := s.checkChangeable(); err != nil {
		return err
	}
	parent, err := openDir(s.root, path.Dir(s.rel))
	if err != nil {
		return mapErr(err, s.abs)
	}
	defer parent.Close()
	dst, err := dr.OpenFile(".", os.O_RDONLY|openDirectory, 0)
	if err != nil {
		return mapErr(err, to)
	}
	defer dst.Close()
	if _, err := dr.Lstat(newName); err == nil {
		return usererr.New("path_exists", to)
	}
	err = moveEntry(parent, path.Base(s.rel), dst, newName)
	if err == nil {
		if lg != nil {
			lg.Logf("Moved %s to %s", s.abs, to)
		}
		return nil
	}
	if !isCrossDevice(err) {
		return mapErr(err, s.abs)
	}
	// Another disk: an exact copy, then the original goes.
	if err := checkSpace(dr, treeSize(s.root, s.rel), to); err != nil {
		return err
	}
	if lg != nil {
		lg.Logf("%s is on another disk: copying it, then removing the original", s.abs)
	}
	c := &copier{ctx: ctx, uid: -1, gid: -1, exact: true, srcUID: -1, linkOK: func(string, string) bool { return true },
		dest: dfi, root: s.scope.Root, res: res, lg: lg}
	if err := c.item(s.root, s.rel, dr, newName); err != nil {
		if c.made {
			dr.RemoveAll(newName) // the part copied so far
		}
		return err
	}
	if res.LeftOutN > 0 {
		return fmt.Errorf("%d items of %s could not be copied, so it was not removed: %s", res.LeftOutN, s.abs, strings.Join(res.LeftOut, ", "))
	}
	if err := s.root.RemoveAll(s.rel); err != nil {
		return fmt.Errorf("%s was copied to %s but could not be removed: %w", s.abs, to, err)
	}
	return nil
}

// copyItem copies s into dr as newName.
func (m *Manager) copyItem(ctx context.Context, s, d *target, dr *os.Root, dfi fs.FileInfo, newName string, res *PasteResult, lg Logger) error {
	c := &copier{ctx: ctx, uid: d.scope.UID, gid: d.scope.GID, srcUID: -1, dest: dfi, root: d.scope.Root, res: res, lg: lg}
	if d.scope.Site == "" {
		// The server outside websites: an exact copy.
		c.uid, c.gid, c.exact = -1, -1, true
		c.linkOK = func(string, string) bool { return true }
	} else {
		// A website: what its user could read, links that stay inside.
		c.srcUID = d.scope.UID
		c.groups = userGroups(d.scope.UID)
		base := path.Join(d.rel, newName) // the copy, relative to the website's folder
		c.linkOK = func(rel, target string) bool { return linkInside(d.scope.Root, path.Join(base, rel), target) }
	}
	if lg != nil {
		lg.Logf("Copying %s to %s", s.abs, path.Join(d.abs, newName))
	}
	if err := c.item(s.root, s.rel, dr, newName); err != nil {
		if c.made {
			dr.RemoveAll(newName) // the part copied so far
		}
		return err
	}
	return nil
}

// linkInside reports whether a symbolic link at rel (relative to the
// folder root, whose absolute path is root) with this target points inside
// root, as written: an absolute target in root, or a relative one that
// does not climb out of it.
func linkInside(root, rel, target string) bool {
	if target == "" || strings.ContainsRune(target, 0) {
		return false
	}
	if path.IsAbs(target) {
		t := path.Clean(target)
		return root == "/" || t == root || strings.HasPrefix(t, root+"/")
	}
	p := path.Clean(path.Join(path.Dir(rel), target))
	return p != ".." && !strings.HasPrefix(p, "../")
}

// copier copies one item, recursively, never following a link.
type copier struct {
	ctx      context.Context
	uid, gid int  // owner of the copies (with exact, each keeps its own)
	exact    bool // keep owners and set-user-ID, set-group-ID and sticky bits
	// srcUID, if not -1, is the user whose rights decide what may be read
	// (a website's): a file it could not read, or reach, is left out, and so
	// is a file with several hard links that is not its own.
	srcUID int
	groups map[int]bool
	reach  map[string]bool
	// linkOK decides whether a link (rel from the copy's top) is copied.
	linkOK func(rel, target string) bool
	dest   fs.FileInfo // the destination folder: never copied into itself
	root   string      // the scope's folder, for the paths in the log
	made   bool        // the copy's top item was created (removed again on failure)
	res    *PasteResult
	lg     Logger
}

// show turns a path relative to the scope's folder into the absolute one.
func (c *copier) show(rel string) string { return path.Join(c.root, rel) }

// userGroups returns the groups of the account uid.
func userGroups(uid int) map[int]bool {
	out := map[int]bool{}
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return out
	}
	ids, _ := u.GroupIds()
	for _, s := range append(ids, u.Gid) {
		if g, err := strconv.Atoi(s); err == nil {
			out[g] = true
		}
	}
	return out
}

// may reports whether srcUID has the permission bit (4 read, 1 enter) on a
// file, as the kernel decides it.
func (c *copier) may(fi fs.FileInfo, bit fs.FileMode) bool {
	if c.srcUID < 0 {
		return true
	}
	owner, group := fsutil.Owner(fi)
	perm := fi.Mode().Perm()
	switch {
	case owner == c.srcUID:
		return true
	case c.groups[group]:
		return perm&(bit<<3) != 0
	}
	return perm&bit != 0
}

// readable reports whether the regular file fi may be copied.
func (c *copier) readable(fi fs.FileInfo) bool {
	if c.srcUID < 0 {
		return true
	}
	owner, _ := fsutil.Owner(fi)
	if st := statOf(fi); st.ok && st.nlink > 1 && owner != c.srcUID {
		return false
	}
	return c.may(fi, 4)
}

func (c *copier) mode(fi fs.FileInfo) fs.FileMode {
	if c.exact {
		return fileMode(fi)
	}
	return fi.Mode().Perm()
}

func (c *copier) owner(fi fs.FileInfo) (int, int) {
	if c.exact {
		return fsutil.Owner(fi)
	}
	return c.uid, c.gid
}

// item copies the item sp of src to the new name dn in the folder dst.
func (c *copier) item(src *os.Root, sp string, dst *os.Root, dn string) error {
	fi, err := src.Lstat(sp)
	if err != nil {
		return mapErr(err, sp)
	}
	switch {
	case fi.IsDir():
		return c.tree(src, sp, fi, dst, dn)
	case fi.Mode().IsRegular():
		if !c.readable(fi) {
			c.res.leaveOut(c.show(sp), "the website's user cannot read it", c.lg)
			return nil
		}
		return c.file(src, sp, dst, dn, c.show(sp))
	case fi.Mode()&fs.ModeSymlink != 0:
		return c.link(src, sp, dst, dn, ".", c.show(sp))
	}
	c.res.leaveOut(c.show(sp), "not a file, folder or link", c.lg)
	return nil
}

// tree copies the folder sp of src (fi) to the new folder dn of dst.
func (c *copier) tree(src *os.Root, sp string, fi fs.FileInfo, dst *os.Root, dn string) error {
	if fsutil.SameFile(fi, c.dest) {
		return usererr.New("paste_into_itself", c.show(sp))
	}
	if !c.may(fi, 1) {
		c.res.leaveOut(c.show(sp), "the website's user cannot open it", c.lg)
		return nil
	}
	if err := dst.Mkdir(dn, 0o700); err != nil {
		return mapErr(err, dn)
	}
	c.made = true
	top, err := fsutil.OpenSubRoot(dst, dn)
	if err != nil {
		return err
	}
	defer top.Close()
	from, err := fsutil.OpenSubRoot(src, sp)
	if err != nil {
		return mapErr(err, sp)
	}
	defer from.Close()
	tfi, err := top.Stat(".")
	if err != nil {
		return err
	}
	c.reach = map[string]bool{".": true}
	var dirs []string // folders whose times are set at the end
	err = fsutil.Walk(from, ".", func(p string, info fs.FileInfo) error {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		rel := c.show(path.Join(sp, p))
		switch {
		case p == ".":
			return c.setDir(top, ".", info)
		case info.IsDir():
			// Never into itself: the destination, or the copy being made.
			if fsutil.SameFile(info, c.dest) || fsutil.SameFile(info, tfi) {
				c.res.leaveOut(rel, "it is the destination", c.lg)
				return fs.SkipDir
			}
			if !c.reach[path.Dir(p)] || !c.may(info, 1) {
				c.res.leaveOut(rel, "the website's user cannot open it", c.lg)
				return fs.SkipDir
			}
			uid, gid := c.owner(info)
			if err := fsutil.MkdirOwned(top, p, 0o700, uid, gid); err != nil {
				if fsutil.Gone(err) {
					c.res.leaveOut(rel, "a link took its place", c.lg)
					return fs.SkipDir
				}
				return err
			}
			c.reach[p] = true
			dirs = append(dirs, p)
			return c.setDir(top, p, info)
		case info.Mode().IsRegular():
			if !c.reach[path.Dir(p)] || !c.readable(info) {
				c.res.leaveOut(rel, "the website's user cannot read it", c.lg)
				return nil
			}
			return c.file(from, p, top, p, rel)
		case info.Mode()&fs.ModeSymlink != 0:
			if !c.reach[path.Dir(p)] {
				c.res.leaveOut(rel, "the website's user cannot open its folder", c.lg)
				return nil
			}
			return c.link(from, p, top, p, p, rel)
		}
		c.res.leaveOut(rel, "not a file, folder or link", c.lg)
		return nil
	}, nil)
	if err != nil {
		return mapErr(err, c.show(sp))
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if info, err := from.Lstat(dirs[i]); err == nil && info.IsDir() {
			top.Chtimes(dirs[i], time.Time{}, info.ModTime())
		}
	}
	top.Chtimes(".", time.Time{}, fi.ModTime())
	return nil
}

// setDir gives the copied folder p of dst the mode and owner of info,
// through an open handle (a link swapped in is not followed).
func (c *copier) setDir(dst *os.Root, p string, info fs.FileInfo) error {
	f, fi, err := fsutil.OpenNoFollow(dst, p, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	if !fi.IsDir() {
		return usererr.New("path_exists", p)
	}
	uid, gid := c.owner(info)
	if uid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	return f.Chmod(c.mode(info))
}

// file copies the regular file sp of src to the new file dn of dst. What
// is opened must be the regular file checked; the copy is created new
// (O_EXCL: a name taken meanwhile, also by a link, is not written through).
func (c *copier) file(src *os.Root, sp string, dst *os.Root, dn, show string) error {
	in, fi, err := fsutil.OpenRegular(src, sp)
	if err != nil {
		if fsutil.Gone(err) || errors.Is(err, fsutil.ErrNotRegular) {
			c.res.leaveOut(show, "it changed while it was copied", c.lg)
			return nil
		}
		return mapErr(err, show)
	}
	defer in.Close()
	if !c.readable(fi) {
		c.res.leaveOut(show, "the website's user cannot read it", c.lg)
		return nil
	}
	out, err := dst.OpenFile(dn, os.O_WRONLY|os.O_CREATE|os.O_EXCL|fsutil.NonBlock, 0o600)
	if err != nil {
		return mapErr(err, show)
	}
	c.made = true
	n, err := io.Copy(out, in)
	uid, gid := c.owner(fi)
	if err == nil && uid >= 0 {
		err = out.Chown(uid, gid)
	}
	if err == nil {
		err = out.Chmod(c.mode(fi))
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		dst.Remove(dn)
		return err
	}
	dst.Chtimes(dn, time.Time{}, fi.ModTime())
	c.res.Files++
	c.res.Bytes += n
	if c.lg != nil && c.res.Files%1000 == 0 {
		c.lg.Logf("%d files copied (%s)", c.res.Files, humanBytes(c.res.Bytes))
	}
	return nil
}

// link copies the symbolic link sp of src as the link dn of dst, if its
// target is acceptable from rel (the copy's place below its top folder).
func (c *copier) link(src *os.Root, sp string, dst *os.Root, dn, rel, show string) error {
	target, err := src.Readlink(sp)
	if err != nil {
		if fsutil.Gone(err) {
			return nil
		}
		return mapErr(err, show)
	}
	if !c.linkOK(rel, target) {
		c.res.leaveOut(show, "a symbolic link that leads out of the website's folder", c.lg)
		return nil
	}
	if err := dst.Symlink(target, dn); err != nil {
		return mapErr(err, show)
	}
	fi, err := src.Lstat(sp)
	if err != nil {
		return nil
	}
	if uid, gid := c.owner(fi); uid >= 0 {
		return dst.Lchown(dn, uid, gid)
	}
	return nil
}
