//go:build !linux

package backup

// LowerPriority does nothing outside Linux (see lowprio_linux.go).
func LowerPriority() {}
