package backup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// Folder backups keep any folder of the server, such as /etc/nginx,
// /etc/apache2, /usr/local/lsws or /opt/app, in the same archive format as
// websites: the folder's content is under files/, with owners, modes and
// symbolic links. The folder itself is the entry files/.

// systemFolders are never backed up or restored, nor any folder inside or
// containing them.
var systemFolders = []string{"/proc", "/sys", "/dev", "/run"}

// defaultDataDir is the panel's data folder unless configured otherwise
// (see ProtectFolders).
const defaultDataDir = "/var/lib/nefo"

// panelFolders are the panel's other folders. /var/lib/panel-sftp holds bind
// mounts of website folders, which a restore must never delete through.
var panelFolders = []string{"/var/lib/panel-sftp", "/var/lib/panel-acme", "/var/lib/panel-quarantine"}

// ProtectFolders adds folders, such as the panel's data folder, that folder
// backups must not include or restore over.
func (m *Manager) ProtectFolders(dirs ...string) {
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if abs, err := filepath.Abs(d); err == nil {
			m.protected = append(m.protected, abs)
		}
	}
}

// BackupFolder backs up a folder of the server.
func (m *Manager) BackupFolder(ctx context.Context, dir string, scheduleID int64, remote bool, lg Logger) (*store.Backup, error) {
	if err := m.CheckTarget(ctx, KindFolder, dir); err != nil {
		return nil, err
	}
	man := manifest{Format: 1, Kind: KindFolder, Path: dir}
	return m.make(ctx, KindFolder, dir, man, scheduleID, remote, lg, func(tw *tar.Writer) error {
		root, err := openFolder(dir, false, lg)
		if err != nil {
			return err
		}
		defer root.Close()
		lg.Logf("Packing %s", dir)
		n, err := addFolderTree(ctx, tw, root, "files")
		if err != nil {
			return err
		}
		lg.Logf("%d files packed", n)
		return nil
	})
}

// validFolderPath checks the form of a folder path: absolute and clean.
func validFolderPath(p string) error {
	if p == "" || len(p) > 1024 || !filepath.IsAbs(p) || filepath.Clean(p) != p ||
		strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return usererr.New("invalid_folder", p)
	}
	return nil
}

// checkFolder refuses the root of the file system, the system's virtual
// folders and the panel's own folders, and any folder inside or containing
// one of them, also when reached through a symbolic link.
func (m *Manager) checkFolder(p string) error {
	if err := validFolderPath(p); err != nil {
		return err
	}
	paths := []string{p}
	if real, err := filepath.EvalSymlinks(p); err == nil && real != p {
		paths = append(paths, real)
	}
	for _, q := range paths {
		if filepath.Dir(q) == q {
			return usererr.New("folder_protected", p)
		}
		for _, d := range m.protected {
			if within(q, d) || within(d, q) {
				return usererr.New("folder_protected", p)
			}
		}
	}
	return nil
}

// Opening a folder without following links
//
// A folder to back up or restore is opened from / one part at a time, and
// a symbolic link on the way is followed only when nobody but root could
// have made or changed it: a link owned by root, in a folder that only
// root can write to (/lib on systems with a merged /usr). Any other link,
// such as one a website's user puts in place of a folder below its
// website before a restore, is refused, so a restore never empties and
// fills another folder (/etc/profile.d) than the one named, and a backup
// never reads one. Each part is opened with os.Root and checked to be the
// folder that was looked at, so swapping it meanwhile is noticed too.

// folderOwner returns a file's owner, -1 where the platform has none;
// tests replace it.
var folderOwner = func(fi fs.FileInfo) int {
	uid, _ := fsutil.Owner(fi)
	return uid
}

// rootOnly reports whether only root can create, remove or replace the
// entries of a folder: it is root's and nobody else may write to it, or
// it is sticky (/tmp), where only an entry's owner may replace it.
func rootOnly(dir string) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || folderOwner(fi) != 0 {
		return false
	}
	return fi.Mode().Perm()&0o022 == 0 || fi.Mode()&fs.ModeSticky != 0
}

// resolveFolder returns dir with its symbolic links resolved, refusing
// (folder_link) a link that someone else than root could have made or
// changed. The part of the path that does not exist is kept as it is.
func resolveFolder(dir string) (string, error) {
	if runtime.GOOS == "windows" {
		return dir, nil
	}
	resolved := "/"
	rest := strings.Split(strings.Trim(dir, "/"), "/")
	for links := 0; len(rest) > 0; {
		c := rest[0]
		rest = rest[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, c)
		fi, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			return filepath.Join(append([]string{next}, rest...)...), nil
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			resolved = next
			continue
		}
		if links++; links > 40 {
			return "", usererr.New("folder_link", dir)
		}
		if folderOwner(fi) != 0 || !rootOnly(resolved) {
			return "", usererr.New("folder_link", dir)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(target, "/") {
			resolved = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return resolved, nil
}

// openFolder opens dir (see resolveFolder) one part at a time, never
// following a link. With create, missing parts are made: parents with mode
// 0755 (as a package would), the folder itself private (a restore then
// gives it the backup's owner and mode).
func openFolder(dir string, create bool, lg Logger) (*os.Root, error) {
	real, err := resolveFolder(dir)
	if err != nil {
		return nil, err
	}
	if real != dir && lg != nil {
		lg.Logf("%s is %s (through symbolic links that only root can change)", dir, real)
	}
	vol := filepath.VolumeName(real)
	root, err := os.OpenRoot(vol + string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	sep := string(filepath.Separator)
	parts := strings.Split(strings.Trim(real[len(vol):], sep), sep)
	at := vol
	for i, c := range parts {
		if c == "" {
			continue
		}
		at += sep + c
		last := i == len(parts)-1
		fi, err := root.Lstat(c)
		made := false
		if errors.Is(err, fs.ErrNotExist) && create {
			if last && lg != nil {
				lg.Logf("Creating %s", dir)
			}
			mode := os.FileMode(0o755)
			if last {
				mode = 0o700
			}
			if err = root.Mkdir(c, mode); err == nil || errors.Is(err, fs.ErrExist) {
				made = err == nil && !last
				fi, err = root.Lstat(c)
			}
		}
		if err != nil {
			root.Close()
			if errors.Is(err, fs.ErrNotExist) {
				return nil, usererr.New("folder_missing", dir)
			}
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			root.Close()
			return nil, usererr.New("folder_link", dir)
		}
		if !fi.IsDir() {
			root.Close()
			return nil, fmt.Errorf("%s is not a folder", at)
		}
		next, err := root.OpenRoot(c)
		root.Close()
		if err != nil {
			return nil, err
		}
		if got, err := next.Stat("."); err != nil || (runtime.GOOS != "windows" && !os.SameFile(fi, got)) {
			next.Close()
			return nil, fmt.Errorf("%s changed while it was opened: try again", at)
		}
		if made {
			next.Chmod(".", 0o755) // the panel's umask made it private
		}
		root = next
	}
	return root, nil
}

// within reports whether p is dir or inside it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// storageDir names the folder that holds a target's backups, on this
// server and in remote storage. A folder path becomes a readable slug plus
// a short hash, so that /a/b_c and /a_b/c do not share a folder.
func storageDir(kind, target string) string {
	if kind != KindFolder {
		return target
	}
	sum := sha256.Sum256([]byte(target))
	return folderSlug(target) + "-" + hex.EncodeToString(sum[:4])
}

// fileBase starts the name of a backup file.
func fileBase(kind, target string) string {
	if kind == KindFolder {
		return folderSlug(target)
	}
	return target
}

// folderSlug turns a path into a file name: its last 60 characters, with
// anything but letters, digits, dots and dashes replaced by underscores.
func folderSlug(p string) string {
	var b strings.Builder
	for _, r := range strings.Trim(filepath.ToSlash(p), "/") {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	if len(s) > 60 {
		s = s[len(s)-60:]
	}
	if s = strings.Trim(s, "._"); s != "" {
		return s
	}
	return "folder"
}

// Names of the panel's temporary folders while it restores a folder. Left
// over after a crash, they are not backed up.
const (
	restoreStagePrefix = ".panel-restore-"
	restoreOldPrefix   = ".panel-old-"
)

func isRestoreLeftover(name string) bool {
	return strings.HasPrefix(name, restoreStagePrefix) || strings.HasPrefix(name, restoreOldPrefix)
}

// addFolderTree adds root and its content under prefix/, with owners,
// modes and symbolic links. Sockets, pipes and devices are left out.
func addFolderTree(ctx context.Context, tw *tar.Writer, root *os.Root, prefix string) (int, error) {
	return addFolderTreeFiltered(ctx, tw, root, prefix, nil)
}

// addFolderTreeFiltered is addFolderTree leaving out the paths (relative,
// with slashes) for which skip returns true.
func addFolderTreeFiltered(ctx context.Context, tw *tar.Writer, root *os.Root, prefix string, skip func(string) bool) (int, error) {
	count := 0
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p != "." && ((!strings.Contains(p, "/") && isRestoreLeftover(p)) || (skip != nil && skip(p))) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			if link, err = root.Readlink(p); err != nil {
				return err
			}
		case !fi.IsDir() && !fi.Mode().IsRegular():
			return nil
		}
		hdr, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		hdr.Name = prefix + "/"
		if p != "." {
			hdr.Name += p
			if fi.IsDir() {
				hdr.Name += "/"
			}
		}
		hdr.AccessTime, hdr.ChangeTime = time.Time{}, time.Time{}
		if !fi.Mode().IsRegular() {
			return tw.WriteHeader(hdr)
		}
		src, ok, err := openRegular(root, p)
		if err != nil || !ok {
			return err // something else than a file is there now: left out
		}
		defer src.Close()
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		// A file that grows while it is read must not overflow its header.
		n, err := io.Copy(tw, io.LimitReader(src, fi.Size()))
		if err == nil && n < fi.Size() {
			_, err = io.CopyN(tw, zeros{}, fi.Size()-n) // it shrank: pad
		}
		count++
		return err
	})
	return count, err
}

// openRegular opens a file to back up inside root without waiting on a
// FIFO; ok is false (and nothing open) when it is not a regular file any
// more: a website's user may swap a file for a FIFO, a link or nothing
// between the listing and the open, and such an entry is left out. (A
// link is followed only inside root, which os.Root ensures.)
func openRegular(root *os.Root, p string) (f *os.File, ok bool, err error) {
	f, err = root.OpenFile(p, os.O_RDONLY|openFlags, 0)
	if err != nil {
		if fi, lerr := root.Lstat(p); errors.Is(lerr, fs.ErrNotExist) || (lerr == nil && !fi.Mode().IsRegular()) {
			return nil, false, nil
		}
		return nil, false, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, false, err
	}
	return f, true, nil
}

// restoreFolder puts a folder back where it was. The backup is first
// written to a temporary folder inside it; only when that worked is the
// current content replaced, so a broken backup leaves the folder as it was.
// A backup found on a storage gives no root owners, setuid or setgid bits
// or links out of the folder (see treeRules).
func (m *Manager) restoreFolder(ctx context.Context, b *store.Backup, man manifest, tr *tar.Reader, found bool, lg Logger) error {
	dir := b.Target
	if man.Kind != KindFolder || man.Path != dir {
		return fmt.Errorf("the archive is not a backup of %s", dir)
	}
	if err := m.checkFolder(dir); err != nil {
		return err
	}
	root, err := openFolder(dir, true, lg)
	if err != nil {
		return err
	}
	defer root.Close()
	rules := treeRules{}
	if found {
		rules = untrustedRules(root, dir)
	}
	return restoreTree(ctx, root, dir, tr, lg, rules, nil)
}

// treeRules are what a restore takes from an archive besides the files'
// content: by default everything it holds (owners, modes with setuid and
// setgid, symbolic links), as the panel made it.
type treeRules struct {
	// untrusted (a backup found on a storage): root as owner or group
	// becomes the folder's own (uid, gid), and setuid and setgid bits are
	// dropped. With linksInside, symbolic links that point out of the
	// folder are left out too.
	untrusted   bool
	linksInside bool
	uid, gid    int
	dir         string // the folder, with slashes, for absolute link targets
	// skip leaves an entry (relative to the folder, with slashes) out, with
	// what is inside it.
	skip func(rel string) bool
	// strict names the entries that must be a real folder or file: a link
	// or anything else there refuses the archive.
	strict func(rel string) bool
	// keepTop keeps the folder's own owner and mode rather than the
	// archive's.
	keepTop bool
}

// untrustedRules are the rules for a backup found on a storage, restored
// into root (dir).
func untrustedRules(root *os.Root, dir string) treeRules {
	r := treeRules{untrusted: true, linksInside: true, dir: filepath.ToSlash(dir)}
	if fi, err := root.Stat("."); err == nil {
		r.uid, r.gid = fsutil.Owner(fi)
	}
	if r.uid < 0 {
		r.uid, r.gid = 0, 0
	}
	return r
}

// attrs is hdr as the rules let it be restored.
func (r treeRules) attrs(hdr *tar.Header) *tar.Header {
	if !r.untrusted {
		return hdr
	}
	h := *hdr
	if h.Uid == 0 {
		h.Uid = r.uid
	}
	if h.Gid == 0 {
		h.Gid = r.gid
	}
	h.Mode &^= 0o6000 // setuid, setgid
	return &h
}

// linkInside reports whether a link whose target is t stays in the folder:
// an absolute target inside it, or a relative one, with no ".." in either
// (after a ".." the kernel follows links that the text does not show).
func (r treeRules) linkInside(t string) bool {
	if t == "" || strings.Contains("/"+t+"/", "/../") {
		return false
	}
	if strings.HasPrefix(t, "/") {
		return t == r.dir || strings.HasPrefix(t, strings.TrimSuffix(r.dir, "/")+"/")
	}
	return true
}

// restoreTree puts the files/ entries of an archive into the folder root
// (dir), replacing its content only once everything was unpacked. Other
// entries go to other (nil: ignored).
func restoreTree(ctx context.Context, root *os.Root, dir string, tr *tar.Reader, lg Logger, rules treeRules, other func(name string, r io.Reader) error) error {
	stage := restoreStagePrefix + randomHex(4)
	if err := root.Mkdir(stage, 0o700); err != nil {
		return err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			root.RemoveAll(stage)
		}
	}()

	lg.Logf("Unpacking the backup next to the current files")
	var top *tar.Header
	var dirs []*tar.Header
	var outside []string // links left out
	count := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read backup: %w", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := path.Clean(hdr.Name)
		if name == "files" {
			if hdr.Typeflag == tar.TypeDir {
				top = hdr
			}
			continue
		}
		rel, ok := strings.CutPrefix(name, "files/")
		if !ok {
			if other != nil && hdr.Typeflag == tar.TypeReg {
				if err := other(name, tr); err != nil {
					return err
				}
			}
			continue
		}
		if !fs.ValidPath(rel) {
			return fmt.Errorf("the backup contains an invalid name %q", hdr.Name)
		}
		if rules.skip != nil && rules.skip(rel) {
			continue
		}
		if rules.strict != nil && rules.strict(rel) && hdr.Typeflag != tar.TypeDir && hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("the backup has a symbolic link or a special file at %s, where the panel expects a real "+
				"folder or file: it is refused", rel)
		}
		if hdr.Typeflag == tar.TypeSymlink && rules.linksInside && !rules.linkInside(hdr.Linkname) {
			outside = append(outside, rel+" -> "+hdr.Linkname)
			continue
		}
		hdr = rules.attrs(hdr)
		p := stage + "/" + rel
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(p, 0o700); err != nil {
				return err
			}
			h := *hdr
			h.Name = p
			dirs = append(dirs, &h)
			continue // modes and times once the folder is filled
		case tar.TypeReg:
			if err := root.MkdirAll(path.Dir(p), 0o700); err != nil {
				return err
			}
			f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if count++; count%1000 == 0 {
				lg.Logf("%d files restored", count)
			}
		case tar.TypeSymlink:
			if err := root.MkdirAll(path.Dir(p), 0o700); err != nil {
				return err
			}
			if err := root.Symlink(hdr.Linkname, p); err != nil {
				return err
			}
		default:
			continue
		}
		if err := setAttrs(root, p, hdr); err != nil {
			return err
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- { // deepest first, so times stick
		if err := setAttrs(root, dirs[i].Name, dirs[i]); err != nil {
			return err
		}
	}
	if len(outside) > 0 {
		shown := outside
		if len(shown) > 20 {
			shown = shown[:20]
		}
		lg.Logf("Left out %d symbolic links that point out of %s (the backup was found on a storage, so its links "+
			"are not trusted): %s", len(outside), dir, strings.Join(shown, ", "))
	}

	lg.Logf("Replacing the content of %s", dir)
	old := restoreOldPrefix + randomHex(4)
	if err := root.Mkdir(old, 0o700); err != nil {
		return err
	}
	current, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var moved []string
	for _, e := range current {
		if e.Name() == stage || e.Name() == old || (rules.skip != nil && rules.skip(e.Name())) {
			continue // what the archive may not bring stays as it is
		}
		if err := root.Rename(e.Name(), old+"/"+e.Name()); err != nil {
			for _, n := range moved { // put back what was moved
				root.Rename(old+"/"+n, n)
			}
			root.Remove(old)
			return fmt.Errorf("move the current files aside: %w", err)
		}
		moved = append(moved, e.Name())
	}
	restored, err := fs.ReadDir(root.FS(), stage)
	if err != nil {
		return err
	}
	keepStage = true
	for _, e := range restored {
		if err := root.Rename(stage+"/"+e.Name(), e.Name()); err != nil {
			return fmt.Errorf("move the restored files in place: %w (the previous files are in %s, the rest of the backup in %s)",
				err, filepath.Join(dir, old), filepath.Join(dir, stage))
		}
	}
	root.Remove(stage)
	if err := root.RemoveAll(old); err != nil {
		lg.Logf("Warning: could not remove the previous files in %s: %v", filepath.Join(dir, old), err)
	}
	if top != nil && !rules.keepTop {
		if err := setAttrs(root, ".", rules.attrs(top)); err != nil {
			return err
		}
	}
	lg.Logf("%d files restored", count)
	return nil
}

// setAttrs gives a restored entry its owner, mode and modification time.
func setAttrs(root *os.Root, p string, hdr *tar.Header) error {
	if runtime.GOOS != "windows" {
		if err := root.Lchown(p, hdr.Uid, hdr.Gid); err != nil {
			return err
		}
	}
	if hdr.Typeflag == tar.TypeSymlink {
		return nil
	}
	// After chown, which clears setuid and setgid.
	mode := hdr.FileInfo().Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if err := root.Chmod(p, mode); err != nil {
		return err
	}
	return root.Chtimes(p, hdr.ModTime, hdr.ModTime)
}
