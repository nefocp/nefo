//go:build !linux

package files

import (
	"io/fs"
	"os"
)

// freeSpace is only known on Linux.
func freeSpace(*os.File) (int64, bool) { return 0, false }

// statOf returns what the disk usage walker needs from an Lstat: elsewhere
// than on Linux (development machines), only the size.
func statOf(fi fs.FileInfo) fsStat { return fsStat{blocks: fi.Size()} }

// LowPriority runs fn; lowering the priority is only done on Linux.
func LowPriority(fn func()) { fn() }
