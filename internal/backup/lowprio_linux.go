package backup

import (
	"runtime"
	"syscall"
)

// LowerPriority makes the calling goroutine's work (reading and packing
// files, and the programs it starts, such as the database dumps) yield to
// the websites: CPU niceness 10 and the lowest I/O priority of the
// best-effort class, as ionice -c2 -n7 would. The goroutine stays on its
// thread for good, so the lowered thread is never lent to other work: Go
// ends a locked thread with its goroutine. Scheduled backups call it at
// their start; it costs nothing at rest.
func LowerPriority() {
	runtime.LockOSThread()
	tid := syscall.Gettid()
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, tid, 10)
	const ioprioWhoProcess, ioprioClassBE, ioprioClassShift = 1, 2, 13
	syscall.Syscall(syscall.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), ioprioClassBE<<ioprioClassShift|7)
}
