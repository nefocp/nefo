//go:build !linux

package bindfilter

import "errors"

var errUnsupported = errors.New("the bind filter needs Linux")

// Ensure pins the programs: Linux only.
func Ensure(ports []int) error { return errUnsupported }

// Prune unpins programs: Linux only.
func Prune(keep map[string]bool) {}

// Attached reports whether a unit has the filter: Linux only.
func Attached(controlGroup string) (bool, error) { return false, errUnsupported }

// AttachNow attaches the filter to a running unit: Linux only.
func AttachNow(controlGroup string, ports []int) error { return errUnsupported }

// ProbeMain is "nefo bindfilter probe": Linux only.
func ProbeMain(attach bool) int { return 2 }

func ensureDir() error                        { return errUnsupported }
func ensureOne(family int, ports []int) error { return errUnsupported }
func cgroup2() bool                           { return false }

// AttachSelf attaches the filter to the caller's unit: Linux only.
func AttachSelf(ports []int) error { return errUnsupported }

// AttachParent attaches the filter to the caller's slice: Linux only.
func AttachParent() error { return errUnsupported }

// ExecMain is "nefo bindfilter exec": Linux only.
func ExecMain(args []string) error { return errUnsupported }
