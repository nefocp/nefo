package fsutil

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
)

// A website's folder (/var/www/<domain>) belongs to the site's user, so
// whatever is inside it can become a symbolic link, a FIFO or another file
// at any moment: through PHP, SFTP, the site's app, a Git deploy build or a
// cron job. /var/www itself is root's, so os.OpenRoot("/var/www/<domain>")
// is a safe starting point; any path below it that root resolves by name
// is not. The helpers here reach and change what is below such a folder
// through an os.Root (nothing can lead out of it, even under races), never
// follow a link where a file or folder is expected, never open a FIFO or
// device, and change owners and modes through an open handle of the very
// file that was checked.

var (
	// ErrLink is returned where a symbolic link stands in place of a file
	// or folder.
	ErrLink = errors.New("is a symbolic link")
	// ErrChanged is returned when an entry was replaced while it was being
	// opened.
	ErrChanged = errors.New("was replaced while it was opened")
	// ErrNotRegular is returned for a FIFO, device or socket where a file
	// or folder is expected (or a folder where a file is).
	ErrNotRegular = errors.New("is not a regular file")
	// ErrTooLarge is returned by ReadRegular for a file over its limit.
	ErrTooLarge = errors.New("is larger than expected")

	errTooDeep = errors.New("folders nested too deep")
)

// MaxWalkDepth bounds how deep Walk goes (it keeps no file open per level,
// but a path this long is no website's): a folder at this depth (one "/"
// fewer in its path) makes Walk fail unless fn skips it. A variable only
// for tests.
var MaxWalkDepth = 1000

// Gone reports whether err means an entry disappeared or was replaced
// while it was being reached (it is skipped rather than reported).
func Gone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, ErrChanged) ||
		errors.Is(err, ErrLink) || errors.Is(err, syscall.ELOOP) || IsEscape(err)
}

// IsEscape reports whether err is os.Root's refusal of a path that leads
// out of it (a link to /etc, say).
func IsEscape(err error) bool {
	return err != nil && strings.Contains(err.Error(), "path escapes from parent")
}

// OpenRootIn opens the folder rel (slash-separated, relative) below dir as
// an os.Root, reached inside an os.Root of dir without following any
// symbolic link on the way. dir must be a folder no unprivileged user can
// replace (a site's folder: /var/www is root's); rel is typically "public".
// A public folder that a site's user replaced with a link to /etc or to
// another site gets an error wrapping ErrLink, never the link's target.
func OpenRootIn(dir, rel string) (*os.Root, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return OpenSubRoot(r, rel)
}

// OpenSubRoot opens the folder rel inside root as a new os.Root, one path
// element at a time, refusing links: each element must be a real folder,
// and the folder opened must be the one that was checked.
func OpenSubRoot(root *os.Root, rel string) (*os.Root, error) {
	rel = path.Clean(strings.TrimPrefix(rel, "/"))
	if rel == "." || rel == "" {
		return root.OpenRoot(".")
	}
	if !fs.ValidPath(rel) {
		return nil, &fs.PathError{Op: "openroot", Path: rel, Err: fs.ErrInvalid}
	}
	cur := root
	defer func() {
		if cur != root {
			cur.Close()
		}
	}()
	for _, part := range strings.Split(rel, "/") {
		lst, err := cur.Lstat(part)
		if err != nil {
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: err}
		}
		switch {
		case lst.Mode()&fs.ModeSymlink != 0:
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: ErrLink}
		case !lst.IsDir():
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: syscall.ENOTDIR}
		}
		// A folder is opened with O_DIRECTORY first: a FIFO swapped in
		// meanwhile fails instead of blocking OpenRoot.
		f, err := cur.OpenFile(part, os.O_RDONLY|oDirectory|openNonBlock, 0)
		if err != nil {
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: err}
		}
		fi, err := f.Stat()
		f.Close()
		if err != nil || !sameFile(lst, fi) {
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: ErrChanged}
		}
		next, err := cur.OpenRoot(part)
		if err != nil {
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: err}
		}
		if st, err := next.Stat("."); err != nil || !sameFile(lst, st) {
			next.Close()
			return nil, &fs.PathError{Op: "openroot", Path: rel, Err: ErrChanged}
		}
		if cur != root {
			cur.Close()
		}
		cur = next
	}
	out := cur
	cur = root // nothing to close
	return out, nil
}

// OpenNoFollow opens the regular file or folder name inside root with flag
// (no O_CREATE), like root.OpenFile, except that a symbolic link as the
// last element is refused (os.Root follows links that stay inside it),
// anything but a regular file or folder is refused without being opened,
// a FIFO swapped in meanwhile cannot block the open, and the file opened
// is the one that was checked. Owner and mode changes made through the
// returned file reach that file and nothing else.
func OpenNoFollow(root *os.Root, name string, flag int) (*os.File, fs.FileInfo, error) {
	lst, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case lst.Mode()&fs.ModeSymlink != 0:
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: ErrLink}
	case lst.IsDir():
		flag |= oDirectory
	case !lst.Mode().IsRegular():
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: ErrNotRegular}
	}
	f, err := root.OpenFile(name, flag&^os.O_CREATE|openNonBlock, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !sameFile(lst, fi) || fi.Mode().Type() != lst.Mode().Type() {
		f.Close()
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: ErrChanged}
	}
	return f, fi, nil
}

// OpenRegular opens the regular file name inside root for reading (see
// OpenNoFollow): links, folders, FIFOs and devices are refused.
func OpenRegular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	f, fi, err := OpenNoFollow(root, name, os.O_RDONLY)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: ErrNotRegular}
	}
	return f, fi, nil
}

// ReadRegular reads the regular file name inside root (see OpenRegular),
// refusing one larger than limit bytes; it never reads more than that,
// even from a file that grows meanwhile.
func ReadRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	f, fi, err := OpenRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi.Size() > limit {
		return nil, &fs.PathError{Op: "read", Path: name, Err: ErrTooLarge}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, &fs.PathError{Op: "read", Path: name, Err: ErrTooLarge}
	}
	return b, nil
}

// ReadFileIn reads the regular file rel below dir (see OpenRootIn and
// ReadRegular): every folder on the way must be a real one.
func ReadFileIn(dir, rel string, limit int64) ([]byte, error) {
	r, err := OpenRootIn(dir, path.Dir(rel))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return ReadRegular(r, path.Base(rel), limit)
}

// WriteOwned writes data as the file name inside root: into a new file next
// to it, which gets perm and the owner uid:gid (uid -1 leaves root as the
// owner) through its open handle, then renamed into place. Whatever was at
// name (a link, a hard link to another file) is replaced, never written
// through.
func WriteOwned(root *os.Root, name string, data []byte, perm fs.FileMode, uid, gid int) error {
	tmp, f, err := createTemp(root, path.Dir(name))
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			root.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if uid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	done = true
	if err := root.Rename(tmp, name); err != nil {
		root.Remove(tmp)
		return err
	}
	return nil
}

// createTemp creates a new empty file with a random name in dir inside
// root.
func createTemp(root *os.Root, dir string) (string, *os.File, error) {
	var err error
	for range 100 {
		b := make([]byte, 8)
		rand.Read(b)
		name := path.Join(dir, ".nefo-tmp-"+hex.EncodeToString(b))
		var f *os.File
		f, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return name, f, nil
	}
	return "", nil, err
}

// MkdirOwned makes the folder name inside root, or takes the real folder
// that is already there (never a link: ErrLink), and gives it perm and the
// owner uid:gid (uid -1 leaves the owner) through an open handle, so a link
// swapped in after the mkdir cannot redirect the change.
func MkdirOwned(root *os.Root, name string, perm fs.FileMode, uid, gid int) error {
	if err := root.Mkdir(name, perm); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	f, fi, err := OpenNoFollow(root, name, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	if !fi.IsDir() {
		return &fs.PathError{Op: "mkdir", Path: name, Err: syscall.ENOTDIR}
	}
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if uid >= 0 {
		return f.Chown(uid, gid)
	}
	return nil
}

// WalkFunc is called by Walk with an entry's path (slash-separated,
// relative to root) and its Lstat information.
type WalkFunc func(p string, fi fs.FileInfo) error

// Walk calls fn for the folder dir inside root ("." for root itself) and
// everything below it, a folder before its content and names in lexical
// order, like fs.WalkDir, but:
//   - it never follows a symbolic link, not even one that stays in root;
//   - it opens a folder with O_DIRECTORY|O_NONBLOCK (a FIFO swapped in for
//     a folder cannot make it wait) and reads it only if it is the folder
//     fn was given, not something swapped in since;
//   - an entry that disappears or is replaced while it runs is left out.
//
// fn may return fs.SkipDir (for a folder: not its content; for anything
// else: the rest of its folder) or fs.SkipAll. post, if not nil, is called
// for each folder after its content, unless fn skipped it.
func Walk(root *os.Root, dir string, fn, post WalkFunc) error {
	fi, err := root.Lstat(dir)
	if err != nil {
		return err
	}
	err = walk(root, path.Clean(dir), fi, fn, post, 0)
	if err == fs.SkipDir || err == fs.SkipAll {
		return nil
	}
	return err
}

func walk(root *os.Root, p string, fi fs.FileInfo, fn, post WalkFunc, depth int) error {
	if err := fn(p, fi); err != nil || !fi.IsDir() {
		if err == fs.SkipDir && fi.IsDir() {
			return nil
		}
		return err
	}
	if depth >= MaxWalkDepth {
		return &fs.PathError{Op: "walk", Path: p, Err: errTooDeep}
	}
	names, err := readDirNames(root, p, fi)
	if err != nil {
		if Gone(err) {
			return nil
		}
		return err
	}
	for _, name := range names {
		q := path.Join(p, name)
		cfi, err := root.Lstat(q)
		if err != nil {
			if Gone(err) {
				continue
			}
			return err
		}
		if err := walk(root, q, cfi, fn, post, depth+1); err != nil {
			if err == fs.SkipDir {
				break
			}
			return err
		}
	}
	if post != nil {
		return post(p, fi)
	}
	return nil
}

// readDirNames returns the names in the folder p, sorted, if p is still
// the folder fi describes.
func readDirNames(root *os.Root, p string, fi fs.FileInfo) ([]string, error) {
	f, err := root.OpenFile(p, os.O_RDONLY|oDirectory|openNonBlock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !sameFile(fi, st) {
		return nil, &fs.PathError{Op: "readdir", Path: p, Err: ErrChanged}
	}
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}

// SameFile reports whether two FileInfos (from Lstat or Stat) are of the
// same file: the same device and inode.
func SameFile(a, b fs.FileInfo) bool { return sameFile(a, b) }

// ReadDirNames returns the names in the folder dir inside root, sorted. It
// opens dir with O_DIRECTORY|O_NONBLOCK, so a FIFO cannot make it wait.
func ReadDirNames(root *os.Root, dir string) ([]string, error) {
	f, err := root.OpenFile(dir, os.O_RDONLY|oDirectory|openNonBlock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}

// ChmodNoFollow sets the mode of the regular file or folder name inside
// root through an open handle (see OpenNoFollow): a link is refused, not
// followed.
func ChmodNoFollow(root *os.Root, name string, mode fs.FileMode) error {
	f, _, err := OpenNoFollow(root, name, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Chmod(mode)
}

// OpenRead opens name inside root for reading like root.Open (a link that
// stays inside root is followed, as a user browsing the folder expects),
// but without waiting on a FIFO, and only if what was opened is a regular
// file (checked on the open file: ErrNotRegular otherwise). The returned
// FileInfo is the open file's.
func OpenRead(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|openNonBlock, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: ErrNotRegular}
	}
	return f, fi, nil
}

// NonBlock is O_NONBLOCK where the system has it (0 elsewhere): opening a
// FIFO with it does not wait for the other end.
const NonBlock = openNonBlock
