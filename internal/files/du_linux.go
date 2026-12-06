//go:build linux

package files

import (
	"io/fs"
	"os"
	"runtime"
	"syscall"
)

// freeSpace returns the bytes that can still be written on the disk of the
// open folder f.
func freeSpace(f *os.File) (int64, bool) {
	c, err := f.SyscallConn()
	if err != nil {
		return 0, false
	}
	var st syscall.Statfs_t
	var serr error
	if err := c.Control(func(fd uintptr) { serr = syscall.Fstatfs(int(fd), &st) }); err != nil || serr != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}

// statOf returns what the disk usage walker needs from an Lstat.
func statOf(fi fs.FileInfo) fsStat {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fsStat{blocks: fi.Size()}
	}
	return fsStat{ok: true, dev: uint64(st.Dev), ino: st.Ino, nlink: uint64(st.Nlink), blocks: st.Blocks * 512}
}

// LowPriority runs fn on an operating system thread of its own with the
// lowest CPU priority (nice 19) and the lowest level of the best-effort I/O
// class (ionice -c2 -n7), so a long walk of the disk yields to the websites
// yet still moves on a busy disk (the idle class could wait for ever). The
// thread ends with fn:
// nothing else ever runs on it with these priorities. (If it was the
// process's main thread, Go parks it for good instead: it stays at nice 19
// but never runs anything again.)
func LowPriority(fn func()) {
	done := make(chan struct{})
	var panicked any
	go func() {
		defer close(done)
		// A panic goes on in the caller, where the job or the request
		// handler recovers it.
		defer func() { panicked = recover() }()
		// Never unlocked: Go ends the thread when this goroutine returns.
		runtime.LockOSThread()
		tid := syscall.Gettid()
		syscall.Setpriority(syscall.PRIO_PROCESS, tid, 19)
		const ioprioWhoProcess, ioprioClassBestEffort, ioprioClassShift, ioprioLowest = 1, 2, 13, 7
		syscall.Syscall(syscall.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), ioprioClassBestEffort<<ioprioClassShift|ioprioLowest)
		fn()
	}()
	<-done
	if panicked != nil {
		panic(panicked)
	}
}
