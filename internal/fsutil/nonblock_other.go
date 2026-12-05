//go:build !unix

package fsutil

import "io/fs"

const (
	openNonBlock = 0
	oDirectory   = 0
)

// sameFile cannot tell on this platform (the panel runs on Linux only).
func sameFile(a, b fs.FileInfo) bool { return true }
