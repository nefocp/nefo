//go:build !linux && !darwin

package dbtrash

import "errors"

// freeBytes is unknown here: the panel manages databases on Linux.
func freeBytes(string) (uint64, error) { return 0, errors.New("free disk space unknown") }
