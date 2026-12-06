//go:build !linux

package systools

import "errors"

// diskFree is only available on Linux.
func diskFree(string) (uint64, string, error) {
	return 0, "", errors.New("disk space is only known on Linux")
}

// fsUsage is only available on Linux.
func fsUsage(string) (int64, int64, int64, error) {
	return 0, 0, 0, errors.New("disk space is only known on Linux")
}
