//go:build unix

package backup

import "syscall"

// openFlags open a file to back up without following a symbolic link put
// in its place, and without waiting on a FIFO (a website's user can make
// both in its own folder at any time).
const openFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
