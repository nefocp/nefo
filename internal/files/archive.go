package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

// Logger receives progress messages for a job log.
type Logger interface {
	Logf(format string, args ...any)
}

const (
	maxExtractBytes   = 20 << 30 // refuse archive bombs
	maxExtractEntries = 500_000
)

// ArchiveFormat returns "zip", "tar.gz" or "tar" from a file name, or "".
func ArchiveFormat(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".zip"):
		return "zip"
	case strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(n, ".tar"):
		return "tar"
	}
	return ""
}

// Compress packs files and folders into a new .zip or .tar.gz archive. All
// paths must be in the same scope. Links and special files are skipped.
func (m *Manager) Compress(ctx context.Context, paths []string, dest string, lg Logger) error {
	if len(paths) == 0 {
		return usererr.New("nothing_selected")
	}
	format := ArchiveFormat(dest)
	if format != "zip" && format != "tar.gz" {
		return usererr.New("invalid_archive_name", dest)
	}
	out, err := m.open(ctx, dest)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := out.writable(false); err != nil {
		return err
	}
	var rels []string
	for _, p := range paths {
		t, err := m.open(ctx, p)
		if err != nil {
			return err
		}
		t.Close()
		if t.scope.Root != out.scope.Root {
			return usererr.New("cross_scope")
		}
		rels = append(rels, t.rel)
	}
	f, err := out.root.OpenFile(out.rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return mapErr(err, out.abs)
	}
	err = WriteArchive(ctx, out.root, rels, f, format, func(rel string) bool { return rel == out.rel }, lg)
	if err == nil {
		err = out.ownFile(f, 0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		out.root.Remove(out.rel)
		return err
	}
	return nil
}

// WriteArchive writes the items rels of root, recursively, to w as a zip or
// tar.gz archive. Each item is stored under its base name. skip leaves out
// paths (relative to root). It is also used by backups.
func WriteArchive(ctx context.Context, root *os.Root, rels []string, w io.Writer, format string, skip func(string) bool, lg Logger) error {
	var zw *zip.Writer
	var tw *tar.Writer
	var gz *gzip.Writer
	if format == "zip" {
		zw = zip.NewWriter(w)
	} else {
		gz = gzip.NewWriter(w)
		tw = tar.NewWriter(gz)
	}
	count := 0
	for _, rel := range rels {
		base := path.Dir(rel)
		// fsutil.Walk follows no link and opens no FIFO: a folder the site's
		// user swaps for a link while it is packed is left out.
		err := fsutil.Walk(root, rel, func(p string, fi fs.FileInfo) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if skip != nil && skip(p) {
				if fi.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			name := p
			if base != "." {
				name = strings.TrimPrefix(p, base+"/")
			}
			if name == "." || name == "" {
				return nil // the folder itself when rel is "."
			}
			switch {
			case fi.IsDir():
				if zw != nil {
					_, err := zw.CreateHeader(&zip.FileHeader{Name: name + "/", Modified: fi.ModTime()})
					return err
				}
				return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: int64(fi.Mode().Perm()), ModTime: fi.ModTime()})
			case fi.Mode().IsRegular():
				packed, err := addFile(root, p, name, zw, tw)
				if packed {
					count++
					if lg != nil && count%1000 == 0 {
						lg.Logf("%d files packed", count)
					}
				}
				return err
			}
			return nil // links, sockets, devices
		}, nil)
		if err != nil {
			return mapErr(err, rel)
		}
	}
	if zw != nil {
		if err := zw.Close(); err != nil {
			return err
		}
	} else {
		if err := tw.Close(); err != nil {
			return err
		}
		if err := gz.Close(); err != nil {
			return err
		}
	}
	if lg != nil {
		lg.Logf("%d files packed", count)
	}
	return nil
}

// addFile adds the regular file p of root to the archive under name. What
// is opened must still be a regular file (not a FIFO or link swapped in
// since the folder was read; such an entry is left out), and its size is
// taken from the open file.
func addFile(root *os.Root, p, name string, zw *zip.Writer, tw *tar.Writer) (bool, error) {
	src, fi, err := fsutil.OpenNoFollow(root, p, os.O_RDONLY)
	if err != nil {
		if fsutil.Gone(err) || errors.Is(err, fsutil.ErrNotRegular) {
			return false, nil
		}
		return false, err
	}
	defer src.Close()
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	var dst io.Writer
	if zw != nil {
		h, err := zip.FileInfoHeader(fi)
		if err != nil {
			return false, err
		}
		h.Name, h.Method = name, zip.Deflate
		if dst, err = zw.CreateHeader(h); err != nil {
			return false, err
		}
	} else {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: fi.Size(),
			Mode: int64(fi.Mode().Perm()), ModTime: fi.ModTime()}); err != nil {
			return false, err
		}
		dst = tw
	}
	// A file that grows while it is read must not overflow the tar header;
	// one that shrinks is padded with zeros.
	n, err := io.Copy(dst, io.LimitReader(src, fi.Size()))
	if err == nil && n < fi.Size() && tw != nil {
		_, err = io.CopyN(dst, zeros{}, fi.Size()-n)
	}
	return true, err
}

// zeros reads as an endless run of zero bytes.
type zeros struct{}

func (zeros) Read(b []byte) (int, error) {
	clear(b)
	return len(b), nil
}

// Extract unpacks a .zip, .tar.gz or .tar archive into folder dest, in the
// same scope. Existing files are overwritten. Links and special files in
// the archive are skipped, and files get normal permissions (0644, or 0755
// when executable) and the scope's owner.
func (m *Manager) Extract(ctx context.Context, archive, dest string, lg Logger) error {
	format := ArchiveFormat(archive)
	if format == "" {
		return usererr.New("not_an_archive", archive)
	}
	src, err := m.open(ctx, archive)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := m.open(ctx, dest)
	if err != nil {
		return err
	}
	defer dst.Close()
	if src.scope.Root != dst.scope.Root {
		return usererr.New("cross_scope")
	}
	if err := dst.writable(true); err != nil {
		return err
	}
	f, _, err := fsutil.OpenRead(src.root, src.rel)
	if errors.Is(err, fsutil.ErrNotRegular) {
		return usererr.New("not_a_file", src.abs)
	}
	if err != nil {
		return mapErr(err, src.abs)
	}
	defer f.Close()
	root, dir := dst.root, dst.rel
	if dst.scope.Site == "" {
		// Outside websites (the administrator's view of the whole
		// system), the destination may be reached through links, such as
		// /lib on systems where it leads to /usr/lib; below it, nothing is.
		r, err := openDirFollow(dst.root, dst.rel)
		if err != nil {
			return mapErr(err, dst.abs)
		}
		defer r.Close()
		root, dir = r, "."
	}
	x, err := NewExtractor(ctx, root, dir, dst.scope.UID, dst.scope.GID, false, lg)
	if err != nil {
		return err
	}
	defer x.Close()
	if dst.scope.Guard != nil {
		// A locked website: every folder and file the archive creates or
		// replaces must be in one of its writable folders.
		x.guard = func(rel string) error { return dst.scope.Guard(rel, false) }
	}
	err = extractArchive(f, format, x)
	if lg != nil {
		lg.Logf("%d files extracted", x.count)
	}
	return err
}

// openDirFollow opens the folder rel inside root as an os.Root, following
// links inside root, without waiting on a FIFO.
func openDirFollow(root *os.Root, rel string) (*os.Root, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|fsutil.NonBlock, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	f.Close()
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, usererr.New("path_exists", rel)
	}
	r, err := root.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	if st, err := r.Stat("."); err != nil || !fsutil.SameFile(fi, st) {
		r.Close()
		return nil, fsutil.ErrChanged
	}
	return r, nil
}

// ExtractTo unpacks an archive read from f into dir (relative to root). It
// is also used to restore backups.
func ExtractTo(ctx context.Context, f *os.File, format string, root *os.Root, dir string, uid, gid int, lg Logger) (int, error) {
	x, err := NewExtractor(ctx, root, dir, uid, gid, false, lg)
	if err != nil {
		return 0, err
	}
	defer x.Close()
	err = extractArchive(f, format, x)
	return x.count, err
}

// extractArchive writes the entries of the archive f into x.
func extractArchive(f *os.File, format string, x *Extractor) error {
	switch format {
	case "zip":
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		zr, err := zip.NewReader(f, fi.Size())
		if err != nil {
			return fmt.Errorf("read zip: %w", err)
		}
		for _, zf := range zr.File {
			mode := zf.Mode()
			switch {
			case mode.IsDir():
				err = x.Folder(zf.Name)
			case mode.IsRegular():
				var rc io.ReadCloser
				if rc, err = zf.Open(); err == nil {
					err = x.File(zf.Name, rc, mode)
					rc.Close()
				}
			}
			if err != nil {
				return err
			}
		}
	case "tar", "tar.gz":
		var r io.Reader = f
		if format == "tar.gz" {
			gz, err := gzip.NewReader(f)
			if err != nil {
				return fmt.Errorf("read gzip: %w", err)
			}
			defer gz.Close()
			r = gz
		}
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return fmt.Errorf("read tar: %w", err)
			}
			switch h.Typeflag {
			case tar.TypeDir:
				err = x.Folder(h.Name)
			case tar.TypeReg:
				err = x.File(h.Name, tr, fs.FileMode(h.Mode))
			}
			if err != nil {
				return err
			}
		}
	default:
		return usererr.New("not_an_archive")
	}
	return nil
}

// NewExtractor prepares to write archive entries into folder dir of root,
// owned by uid:gid. With keepModes, files keep their permission bits (never
// setuid or setgid); otherwise they get 0644, or 0755 when executable.
//
// Nothing below root is reached through a symbolic link: dir and every
// folder an entry goes into must be real folders (a link there stops the
// extraction with folder_is_link), each is opened and checked before
// anything is created in it, and a link, FIFO or file where an entry's file
// goes is replaced, never written through. Modes and owners are set through
// open handles.
func NewExtractor(ctx context.Context, root *os.Root, dir string, uid, gid int, keepModes bool, lg Logger) (*Extractor, error) {
	x := &Extractor{ctx: ctx, root: root, dir: path.Clean(dir), uid: uid, gid: gid, keepModes: keepModes, lg: lg}
	if _, err := x.openDir(x.dir); err != nil {
		return nil, err
	}
	return x, nil
}

// Extractor writes archive entries safely inside an os.Root.
type Extractor struct {
	keepModes bool
	ctx       context.Context
	root      *os.Root
	dir       string
	uid, gid  int
	lg        Logger
	count     int
	bytes     int64
	// guard, if set, is asked before anything is created or replaced at a
	// path (relative to root): the lock of a website.
	guard func(rel string) error
	// The folder the last entry went into, kept open.
	curRel  string
	curRoot *os.Root
}

// Count returns the number of files written so far.
func (x *Extractor) Count() int { return x.count }

// Close releases the folder the extractor keeps open.
func (x *Extractor) Close() {
	if x.curRoot != nil {
		x.curRoot.Close()
		x.curRoot, x.curRel = nil, ""
	}
}

// name turns an archive entry name into a path under x.dir, or "" to skip it.
func (x *Extractor) name(n string) string {
	n = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(n, "\\", "/")), "/")
	if n == "" || n == "." || !fs.ValidPath(n) {
		return ""
	}
	return path.Join(x.dir, n)
}

func (x *Extractor) Folder(n string) error {
	p := x.name(n)
	if p == "" {
		return nil
	}
	_, err := x.openDir(p)
	return err
}

func (x *Extractor) check(rel string) error {
	if x.guard == nil {
		return nil
	}
	return x.guard(rel)
}

// openDir returns the folder p (relative to root) as an os.Root, creating
// it and missing parents on the way, each with mode 0755 and the
// extractor's owner. Each part must be a real folder; each is opened as an
// os.Root of its own, so a part swapped for a link after it was checked
// cannot redirect what follows. (MkdirAll alone would also leave parents
// with the panel's umask 077 and owned by root.)
func (x *Extractor) openDir(p string) (*os.Root, error) {
	if x.curRoot != nil && x.curRel == p {
		return x.curRoot, nil
	}
	cur, err := x.root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if p != "." {
		parts := strings.Split(p, "/")
		for i, part := range parts {
			rel := strings.Join(parts[:i+1], "/")
			fi, err := cur.Lstat(part)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				err = x.mkdir(cur, part, rel)
			case err != nil:
			case fi.Mode()&fs.ModeSymlink != 0:
				err = usererr.New("folder_is_link", rel)
			case !fi.IsDir():
				err = usererr.New("path_exists", rel)
			}
			var next *os.Root
			if err == nil {
				next, err = fsutil.OpenSubRoot(cur, part)
				if errors.Is(err, fsutil.ErrLink) {
					err = usererr.New("folder_is_link", rel)
				}
			}
			cur.Close()
			if err != nil {
				return nil, mapErr(err, rel)
			}
			cur = next
		}
	}
	x.Close()
	x.curRel, x.curRoot = p, cur
	return cur, nil
}

// mkdir makes the folder name in dir (rel from root), mode 0755 and the
// extractor's owner, set through an open handle.
func (x *Extractor) mkdir(dir *os.Root, name, rel string) error {
	if err := x.check(rel); err != nil {
		return err
	}
	if err := dir.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	f, fi, err := fsutil.OpenNoFollow(dir, name, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	if !fi.IsDir() {
		return usererr.New("path_exists", rel)
	}
	if err := f.Chmod(0o755); err != nil {
		return err
	}
	return f.Chown(x.uid, x.gid)
}

func (x *Extractor) File(n string, r io.Reader, mode fs.FileMode) error {
	if err := x.ctx.Err(); err != nil {
		return err
	}
	p := x.name(n)
	if p == "" {
		return nil
	}
	x.count++
	if x.count > maxExtractEntries {
		return usererr.New("archive_too_large")
	}
	if err := x.check(p); err != nil {
		return err
	}
	dir, err := x.openDir(path.Dir(p))
	if err != nil {
		return err
	}
	base := path.Base(p)
	perm := fs.FileMode(0o644)
	if mode&0o111 != 0 {
		perm = 0o755
	}
	if x.keepModes {
		perm = mode.Perm() | 0o600 // the owner must keep access
	}
	// An existing file is replaced, as is a link or FIFO: removed first, so
	// the new file is created, never opened through whatever was there.
	if fi, err := dir.Lstat(base); err == nil {
		if fi.IsDir() {
			return usererr.New("path_exists", p)
		}
		if err := dir.Remove(base); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return mapErr(err, p)
		}
	}
	f, err := dir.OpenFile(base, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return mapErr(err, p)
	}
	n64, err := io.Copy(f, io.LimitReader(r, maxExtractBytes-x.bytes+1))
	x.bytes += n64
	if err == nil && x.bytes > maxExtractBytes {
		err = usererr.New("archive_too_large")
	}
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Chown(x.uid, x.gid)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if x.lg != nil && x.count%1000 == 0 {
		x.lg.Logf("%d files extracted", x.count)
	}
	return nil
}
