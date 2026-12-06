// Package files is the panel's file manager.
//
// The panel runs as root, so every operation is done through an os.Root:
// paths cannot climb out with "..", and symlinks cannot point outside it.
// Inside a website's folder the root is that folder, so a hacked site that
// plants a symlink to /etc cannot trick the panel into touching system files,
// and new files belong to the site's user so its PHP can use them.
package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

const (
	// MaxEditSize is the largest file the editor opens.
	MaxEditSize = 2 << 20
	maxEntries  = 5000
)

// Scope is the folder an operation is confined to and who owns new files.
type Scope struct {
	Root string // absolute directory
	UID  int    // owner of new files and folders
	GID  int
	Site string // domain when Root is a website's folder
	// Guard, if set, refuses changes to a path (relative to Root): in a
	// website whose files are locked, only its writable folders change.
	// self allows the path to be such a folder itself, not only inside one.
	Guard func(rel string, self bool) error
}

// Resolver finds the scope of an absolute path.
type Resolver func(ctx context.Context, abs string) (Scope, error)

// Manager performs file operations.
type Manager struct {
	resolve  Resolver
	trashDir string
	trashMu  sync.Mutex // one trash change at a time
	sizeMu   sync.Mutex // one folder size calculation at a time
	mounts   string     // /proc/self/mountinfo: folder sizes leave out mount points
	// checkAddr decides which addresses downloads may connect to.
	checkAddr func(netip.AddrPort) error
}

// New returns a Manager.
func New(resolve Resolver) *Manager {
	return &Manager{resolve: resolve, trashDir: DefaultTrashDir, checkAddr: publicAddr, mounts: Mountinfo}
}

// ErrUnsupported is returned on systems other than Linux.
var ErrUnsupported = errors.New("the file manager needs Linux")

// protected are folders that must never be deleted, renamed or replaced.
var protected = map[string]bool{
	"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true, "/home": true, "/lib": true,
	"/lib64": true, "/opt": true, "/proc": true, "/root": true, "/run": true, "/sbin": true, "/srv": true,
	"/sys": true, "/tmp": true, "/usr": true, "/var": true, "/var/www": true, "/var/lib": true,
	"/var/lib/nefo": true, "/var/log": true, "/etc/nefo": true,
}

// Clean checks that p is an absolute path and returns it cleaned.
func Clean(p string) (string, error) {
	if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", usererr.New("invalid_path", p)
	}
	return path.Clean(p), nil
}

// target is a resolved path: an os.Root, the path relative to it and the scope.
type target struct {
	root  *os.Root
	rel   string
	abs   string
	scope Scope
}

func (t *target) Close() { t.root.Close() }

// writable applies the scope's Guard to the target (see Scope). In a
// website whose files are locked, the folders on the way to the target
// must also be real folders, and with self (the target is a folder the
// operation works in, or whose mode it changes) the target too: the
// website's user can make a link in a writable folder that points into a
// locked one, and the panel, as root, would change the locked files
// through it.
func (t *target) writable(self bool) error {
	if t.scope.Guard == nil {
		return nil
	}
	if err := t.scope.Guard(t.rel, self); err != nil {
		return err
	}
	return t.noLinks(self)
}

// noLinks refuses a target whose path, inside the scope, goes through a
// symbolic link; with final, the target itself must not be one either.
func (t *target) noLinks(final bool) error {
	parts := strings.Split(t.rel, "/")
	n := len(parts) - 1
	if final {
		n++
	}
	for i := 1; i <= n; i++ {
		rel := strings.Join(parts[:i], "/")
		fi, err := t.root.Lstat(rel)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return mapErr(err, t.abs)
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return usererr.New("folder_is_link", path.Join(t.scope.Root, rel))
		}
	}
	return nil
}

func (m *Manager) open(ctx context.Context, p string) (*target, error) {
	if runtime.GOOS != "linux" {
		return nil, ErrUnsupported
	}
	abs, err := Clean(p)
	if err != nil {
		return nil, err
	}
	scope, err := m.resolve(ctx, abs)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(scope.Root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, usererr.New("invalid_path", abs)
	}
	root, err := os.OpenRoot(scope.Root)
	if err != nil {
		return nil, err
	}
	return &target{root: root, rel: rel, abs: abs, scope: scope}, nil
}

// mapErr turns common file system errors into messages the UI translates.
func mapErr(err error, p string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return usererr.New("path_not_found", p)
	case errors.Is(err, fs.ErrExist):
		return usererr.New("path_exists", p)
	case errors.Is(err, fs.ErrPermission):
		return usererr.New("permission_denied", p)
	case strings.Contains(err.Error(), "escapes from parent"):
		return usererr.New("path_escapes", p)
	}
	return err
}

// Entry is one item of a folder listing.
type Entry struct {
	Name      string    `json:"name"`
	Type      string    `json:"type"` // dir, file, link or other
	Size      int64     `json:"size"`
	Mode      string    `json:"mode"`
	Owner     string    `json:"owner"`
	Group     string    `json:"group"`
	Modified  time.Time `json:"modified"`
	Target    string    `json:"target,omitempty"`
	TargetDir bool      `json:"target_dir,omitempty"`
}

// Listing is the content of a folder.
type Listing struct {
	Path      string  `json:"path"`
	Site      string  `json:"site,omitempty"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

func entryType(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "dir"
	case m.IsRegular():
		return "file"
	case m&fs.ModeSymlink != 0:
		return "link"
	}
	return "other"
}

// List returns the entries of a folder: folders first, then by name.
func (m *Manager) List(ctx context.Context, p string) (*Listing, error) {
	t, err := m.open(ctx, p)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	f, err := t.root.Open(t.rel)
	if err != nil {
		return nil, mapErr(err, t.abs)
	}
	defer f.Close()
	des, err := f.ReadDir(-1)
	if err != nil {
		return nil, mapErr(err, t.abs)
	}
	l := &Listing{Path: t.abs, Site: t.scope.Site, Entries: []Entry{}}
	if len(des) > maxEntries {
		des, l.Truncated = des[:maxEntries], true
	}
	names := newNameCache()
	for _, de := range des {
		rel := path.Join(t.rel, de.Name())
		fi, err := t.root.Lstat(rel)
		if err != nil {
			continue
		}
		uid, gid := fsutil.Owner(fi)
		e := Entry{
			Name:     de.Name(),
			Type:     entryType(fi.Mode()),
			Size:     fi.Size(),
			Mode:     fmt.Sprintf("%04o", fi.Mode().Perm()|specialBits(fi.Mode())),
			Owner:    names.user(uid),
			Group:    names.group(gid),
			Modified: fi.ModTime(),
		}
		if e.Type == "link" {
			e.Target, _ = t.root.Readlink(rel)
			if st, err := t.root.Stat(rel); err == nil {
				e.TargetDir = st.IsDir()
			}
		}
		l.Entries = append(l.Entries, e)
	}
	sort.Slice(l.Entries, func(i, j int) bool {
		a, b := l.Entries[i], l.Entries[j]
		ad, bd := a.Type == "dir" || a.TargetDir, b.Type == "dir" || b.TargetDir
		if ad != bd {
			return ad
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return l, nil
}

func specialBits(m fs.FileMode) fs.FileMode {
	var s fs.FileMode
	if m&fs.ModeSetuid != 0 {
		s |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		s |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		s |= 0o1000
	}
	return s
}

// ReadText returns the content of a text file for the editor.
func (m *Manager) ReadText(ctx context.Context, p string) (string, time.Time, error) {
	t, err := m.open(ctx, p)
	if err != nil {
		return "", time.Time{}, err
	}
	defer t.Close()
	// Checked on the open file, so a FIFO or a larger file swapped in after
	// a check cannot make the panel wait or read more than MaxEditSize.
	f, fi, err := fsutil.OpenRead(t.root, t.rel)
	if errors.Is(err, fsutil.ErrNotRegular) {
		return "", time.Time{}, usererr.New("not_a_file", t.abs)
	}
	if err != nil {
		return "", time.Time{}, mapErr(err, t.abs)
	}
	defer f.Close()
	if fi.Size() > MaxEditSize {
		return "", time.Time{}, usererr.New("file_too_large", t.abs)
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxEditSize+1))
	if err != nil {
		return "", time.Time{}, mapErr(err, t.abs)
	}
	if len(b) > MaxEditSize {
		return "", time.Time{}, usererr.New("file_too_large", t.abs)
	}
	if isBinary(b) {
		return "", time.Time{}, usererr.New("binary_file", t.abs)
	}
	return string(b), fi.ModTime(), nil
}

// isBinary reports whether b looks like a binary file: a NUL byte in the
// first 8 KB.
func isBinary(b []byte) bool {
	if len(b) > 8<<10 {
		b = b[:8<<10]
	}
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	return false
}

// WriteText saves a text file. An existing file keeps its mode and owner; a
// new one gets mode 0644 and the scope's owner.
func (m *Manager) WriteText(ctx context.Context, p, content string, create bool) error {
	if len(content) > MaxEditSize {
		return usererr.New("file_too_large", p)
	}
	t, err := m.open(ctx, p)
	if err != nil {
		return err
	}
	defer t.Close()
	if err := t.writable(false); err != nil {
		return err
	}
	fi, err := t.root.Lstat(t.rel)
	switch {
	case err == nil && create:
		return usererr.New("path_exists", t.abs)
	case err == nil && !fi.Mode().IsRegular():
		return usererr.New("not_a_file", t.abs)
	case err == nil:
		// The file opened must be the regular file checked (not a FIFO or
		// a link swapped in since): it keeps its mode and owner.
		f, _, err := fsutil.OpenNoFollow(t.root, t.rel, os.O_WRONLY)
		if errors.Is(err, fsutil.ErrNotRegular) || errors.Is(err, fsutil.ErrLink) || errors.Is(err, fsutil.ErrChanged) {
			return usererr.New("not_a_file", t.abs)
		}
		if err != nil {
			return mapErr(err, t.abs)
		}
		defer f.Close()
		if err := f.Truncate(0); err != nil {
			return mapErr(err, t.abs)
		}
		if _, err := f.WriteString(content); err != nil {
			return mapErr(err, t.abs)
		}
		return mapErr(f.Close(), t.abs)
	case !errors.Is(err, fs.ErrNotExist):
		return mapErr(err, t.abs)
	case !create:
		return usererr.New("path_not_found", t.abs)
	}
	f, err := t.root.OpenFile(t.rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return mapErr(err, t.abs)
	}
	_, err = f.WriteString(content)
	if err == nil {
		err = t.ownFile(f, 0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.root.Remove(t.rel)
		return mapErr(err, t.abs)
	}
	return nil
}

// ownFile sets the mode explicitly (the panel runs with umask 077) and gives
// a new item to the scope's owner, through the open file: never through a
// name that could be a link by then.
func (t *target) ownFile(f *os.File, mode fs.FileMode) error {
	if err := f.Chmod(mode); err != nil {
		return err
	}
	return f.Chown(t.scope.UID, t.scope.GID)
}

// Mkdir creates a folder.
func (m *Manager) Mkdir(ctx context.Context, p string) error {
	t, err := m.open(ctx, p)
	if err != nil {
		return err
	}
	defer t.Close()
	if err := t.writable(false); err != nil {
		return err
	}
	if err := t.root.Mkdir(t.rel, 0o755); err != nil {
		return mapErr(err, t.abs)
	}
	// The mode and owner go through the new folder itself, not its name.
	f, fi, err := fsutil.OpenNoFollow(t.root, t.rel, os.O_RDONLY)
	if err == nil && !fi.IsDir() {
		f.Close()
		err = fsutil.ErrChanged
	}
	if err != nil {
		return mapErr(err, t.abs)
	}
	defer f.Close()
	return t.ownFile(f, 0o755)
}

func (t *target) checkChangeable() error {
	if protected[t.abs] || t.rel == "." {
		return usererr.New("path_protected", t.abs)
	}
	return nil
}

// Rename moves or renames an item within the same scope.
func (m *Manager) Rename(ctx context.Context, from, to string) error {
	src, err := m.open(ctx, from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := m.open(ctx, to)
	if err != nil {
		return err
	}
	defer dst.Close()
	if src.scope.Root != dst.scope.Root {
		return usererr.New("cross_scope")
	}
	if err := src.checkChangeable(); err != nil {
		return err
	}
	if err := dst.checkChangeable(); err != nil {
		return err
	}
	if err := src.writable(false); err != nil {
		return err
	}
	if err := dst.writable(false); err != nil {
		return err
	}
	if _, err := src.root.Lstat(dst.rel); err == nil {
		return usererr.New("path_exists", dst.abs)
	}
	return mapErr(src.root.Rename(src.rel, dst.rel), src.abs)
}

// Delete moves files and folders to the trash, where they can be restored
// for 30 days. Items already inside the trash folder are deleted for good.
func (m *Manager) Delete(ctx context.Context, paths []string) error {
	for _, p := range paths {
		if err := m.deleteOne(ctx, p, false); err != nil {
			return err
		}
	}
	return nil
}

// DeletePermanently removes files and folders (with their content) at once,
// without going through the trash.
func (m *Manager) DeletePermanently(ctx context.Context, paths []string) error {
	for _, p := range paths {
		if err := m.deleteOne(ctx, p, true); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) deleteOne(ctx context.Context, p string, permanent bool) error {
	t, err := m.open(ctx, p)
	if err != nil {
		return err
	}
	defer t.Close()
	if err := t.checkChangeable(); err != nil {
		return err
	}
	if err := t.writable(false); err != nil {
		return err
	}
	// The trash folder itself, and the folders that hold it, stay.
	if t.abs == m.trashDir || strings.HasPrefix(m.trashDir, t.abs+"/") {
		return usererr.New("path_protected", t.abs)
	}
	if _, err := t.root.Lstat(t.rel); err != nil {
		return mapErr(err, p)
	}
	if permanent || strings.HasPrefix(t.abs, m.trashDir+"/") {
		return mapErr(t.root.RemoveAll(t.rel), p)
	}
	return m.trashItem(t)
}

// Chmod changes the permissions of an item. Only the usual permission bits
// (up to 0777) are accepted: no setuid.
func (m *Manager) Chmod(ctx context.Context, p, mode string) error {
	v, err := strconv.ParseUint(mode, 8, 32)
	if err != nil || v > 0o777 {
		return usererr.New("invalid_mode", mode)
	}
	t, err := m.open(ctx, p)
	if err != nil {
		return err
	}
	defer t.Close()
	if err := t.checkChangeable(); err != nil {
		return err
	}
	if err := t.writable(true); err != nil {
		return err
	}
	if t.scope.Guard != nil {
		// Through the file itself (a link swapped in is not followed).
		err := fsutil.ChmodNoFollow(t.root, t.rel, fs.FileMode(v))
		if errors.Is(err, fsutil.ErrLink) || errors.Is(err, fsutil.ErrChanged) || errors.Is(err, fsutil.ErrNotRegular) {
			return usererr.New("not_a_file", t.abs)
		}
		return mapErr(err, t.abs)
	}
	return mapErr(t.root.Chmod(t.rel, fs.FileMode(v)), t.abs)
}

// ValidName checks a single file name, such as an uploaded file's.
func ValidName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 &&
		!strings.ContainsAny(name, "/\x00")
}

// Upload writes r to a new file name in folder dir.
func (m *Manager) Upload(ctx context.Context, dir, name string, r io.Reader, overwrite bool) (int64, error) {
	if !ValidName(name) {
		return 0, usererr.New("invalid_name", name)
	}
	t, err := m.open(ctx, path.Join(dir, name))
	if err != nil {
		return 0, err
	}
	defer t.Close()
	if err := t.writable(false); err != nil {
		return 0, err
	}
	var f *os.File
	if fi, err := t.root.Lstat(t.rel); err == nil && overwrite {
		if !fi.Mode().IsRegular() {
			return 0, usererr.New("not_a_file", t.abs)
		}
		// The file checked is the one emptied and written: a link or a
		// FIFO swapped in since is neither followed nor waited on.
		f, _, err = fsutil.OpenNoFollow(t.root, t.rel, os.O_WRONLY)
		if errors.Is(err, fsutil.ErrNotRegular) || errors.Is(err, fsutil.ErrLink) || errors.Is(err, fsutil.ErrChanged) {
			return 0, usererr.New("not_a_file", t.abs)
		}
		if err == nil {
			if err = f.Truncate(0); err != nil {
				f.Close()
			}
		}
		if err != nil {
			return 0, mapErr(err, t.abs)
		}
	} else {
		// O_EXCL: a name taken meanwhile, by a link too, is not written
		// through. O_NONBLOCK: nothing can make the open wait.
		f, err = t.root.OpenFile(t.rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|fsutil.NonBlock, 0o644)
		if err != nil {
			return 0, mapErr(err, t.abs)
		}
	}
	n, err := io.Copy(f, r)
	if err == nil {
		err = t.ownFile(f, 0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.root.Remove(t.rel)
		return n, err
	}
	return n, nil
}

// OpenFile opens a regular file for download.
func (m *Manager) OpenFile(ctx context.Context, p string) (*os.File, fs.FileInfo, error) {
	t, err := m.open(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	defer t.Close()
	f, fi, err := fsutil.OpenRead(t.root, t.rel)
	if errors.Is(err, fsutil.ErrNotRegular) {
		return nil, nil, usererr.New("not_a_file", t.abs)
	}
	if err != nil {
		return nil, nil, mapErr(err, t.abs)
	}
	return f, fi, nil
}
