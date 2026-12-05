//go:build unix

package gitdeploy

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

// SocketGroup returns the numeric ID of HookSocketGroup, or -1 when the
// system has no such group.
func SocketGroup() int {
	g, err := user.LookupGroup(HookSocketGroup)
	if err != nil {
		return -1
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return -1
	}
	return gid
}

// ListenSocket creates the webhook listener's Unix socket at path. Its
// folder is made a folder of the panel's own user (root) that nobody else
// can write to, so nobody else can create or replace the socket. The
// socket gets mode 0660 with group gid (the web servers' workers), or 0666
// when gid is negative (no www-data group: then only the folder protects
// it, and a local user can send a webhook as anyone on the internet can).
func ListenSocket(path string, gid int) (net.Listener, error) {
	if err := ownDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	// A panel that was killed leaves its socket behind. Nobody else can
	// have put anything into the folder.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// With the panel's umask (077) only root can connect until here.
	mode := fs.FileMode(0o666)
	if gid >= 0 {
		mode = 0o660
		err = os.Chown(path, -1, gid)
	}
	if err == nil {
		err = os.Chmod(path, mode)
	}
	if err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// ownDir makes dir (in a folder only root can write to, such as /run) a
// folder of the current user, mode 0755.
func ownDir(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		// Not ours to keep: a link or a file there was put by root.
		if err := os.Remove(dir); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			return err
		}
		if fi, err = os.Lstat(dir); err != nil {
			return err
		}
	}
	uid := os.Geteuid()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != uid {
		if err := os.Lchown(dir, uid, -1); err != nil {
			return err
		}
	}
	// The umask took bits off a new folder; an old one may have more.
	if fi.Mode().Perm() != 0o755 {
		return os.Chmod(dir, 0o755)
	}
	return nil
}
