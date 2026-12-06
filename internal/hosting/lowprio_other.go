//go:build !linux

package hosting

// lowPriority runs fn; priorities are Linux's (lowprio_linux.go).
func lowPriority(fn func()) { fn() }
