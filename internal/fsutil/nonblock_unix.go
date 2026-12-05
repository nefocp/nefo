//go:build unix

package fsutil

import (
	"io/fs"
	"syscall"
)

// openNonBlock keeps an open from waiting on a FIFO a site's user created.
const openNonBlock = syscall.O_NONBLOCK

// oDirectory makes an open fail on anything but a folder (a FIFO swapped in
// for a folder is not opened, so it cannot block).
const oDirectory = syscall.O_DIRECTORY

// sameFile reports whether two FileInfos are of the same file (device and
// inode).
func sameFile(a, b fs.FileInfo) bool {
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && sa.Dev == sb.Dev && sa.Ino == sb.Ino
}
